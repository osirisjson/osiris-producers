// helpers_test.go - Shared test helpers for the HPE Aruba Networking
// Central OSIRIS JSON producer: an in-memory HTTP transport that
// serves canned responses through an http.Handler (no listener, no
// network), a recording handler that rejects unexpected requests and
// non-GET methods and a client constructor with instant pacing and
// backoff.

package arubacentral

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// handlerTransport serves requests through h in memory.
type handlerTransport struct{ h http.Handler }

func (t handlerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	rec := httptest.NewRecorder()
	t.h.ServeHTTP(rec, req)
	return rec.Result(), nil
}

// fakeAPI is a GET-only fake of the endpoints a test needs. Routes map
// a request path to a response function, a request to an unknown path
// answers 404 and is recorded in unexpected.
type fakeAPI struct {
	t      *testing.T
	mu     sync.Mutex
	routes map[string]func(r *http.Request) (int, string)
	calls  map[string]int
	// unexpected lists requests to paths with no route.
	unexpected []string
	// tokenHeader is the last Authorization header seen.
	tokenHeader string
}

func newFakeAPI(t *testing.T) *fakeAPI {
	return &fakeAPI{t: t, routes: map[string]func(*http.Request) (int, string){}, calls: map[string]int{}}
}

// json registers a fixed 200 JSON response for path.
func (f *fakeAPI) json(path, body string) {
	f.routes[path] = func(*http.Request) (int, string) { return http.StatusOK, body }
}

func (f *fakeAPI) status(path string, code int) {
	f.routes[path] = func(*http.Request) (int, string) { return code, `{"message":"password: secret"}` }
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		f.t.Errorf("non-GET request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	f.mu.Lock()
	f.calls[r.URL.Path]++
	f.tokenHeader = r.Header.Get("Authorization")
	route, ok := f.routes[r.URL.EscapedPath()]
	if !ok {
		route, ok = f.routes[r.URL.Path]
	}
	if !ok {
		f.unexpected = append(f.unexpected, r.URL.Path)
	}
	f.mu.Unlock()
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	code, body := route(r)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write([]byte(body))
}

func (f *fakeAPI) count(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[path]
}

// testClient returns a client served by h with instant pacing and
// backoff, authenticated by a static test token.
func testClient(h http.Handler) *Client {
	c := NewClient("https://api.example.com", newStaticToken("test"), nil)
	c.httpClient = &http.Client{Transport: handlerTransport{h}, CheckRedirect: noRedirect}
	c.limiter.sleep = func(context.Context, time.Duration) error { return nil }
	c.sleep = func(context.Context, time.Duration) error { return nil }
	c.jitter = func(time.Duration) time.Duration { return 0 }
	return c
}

// items wraps JSON objects in a list envelope.
func items(objs ...string) string {
	return `{"items":[` + strings.Join(objs, ",") + `],"count":` + itoa(len(objs)) + `}`
}
