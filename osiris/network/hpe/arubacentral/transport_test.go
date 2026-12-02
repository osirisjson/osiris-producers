// transport_test.go - Tests for request execution and pagination:
// cursor pages continue past a short page while "next" is present and
// fail on a repeated cursor; offset pages stop on a short page and
// fail on a repeated page; 429 and 5xx are retried within budget and
// honor Retry-After; 403 is never retried; 401 renews exactly once;
// oversized bodies, unknown envelopes and redirects fail; errors never
// carry the response body.

package arubacentral

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestListCursorContinuesPastShortPageWithNext(t *testing.T) {
	api := newFakeAPI(t)
	api.routes[epSwitches] = func(r *http.Request) (int, string) {
		switch r.URL.Query().Get("next") {
		case "":
			return 200, `{"items":[{"serialNumber":"TST0000001"}],"next":"c2","count":1}`
		case "c2":
			return 200, `{"items":[{"serialNumber":"TST0000002"}],"next":null,"count":1}`
		}
		return 400, `{}`
	}
	sws, _, err := testClient(api).ListSwitches(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(sws) != 2 || sws[1].SerialNumber != "TST0000002" {
		t.Fatalf("got %+v, want both pages", sws)
	}
}

func TestListCursorFailsOnRepeatedCursor(t *testing.T) {
	api := newFakeAPI(t)
	api.json(epSwitches, `{"items":[{"serialNumber":"TST0000001"}],"next":"same"}`)
	_, _, err := testClient(api).ListSwitches(context.Background())
	if errorKind(err) != kindPagination {
		t.Fatalf("err = %v, want pagination error", err)
	}
	if n := api.count(epSwitches); n != 2 {
		t.Errorf("requests = %d, want 2", n)
	}
}

func TestListCursorNumericCursor(t *testing.T) {
	api := newFakeAPI(t)
	api.routes[epClients] = func(r *http.Request) (int, string) {
		if r.URL.Query().Get("next") == "" {
			return 200, `{"items":[{"macAddress":"00:00:5E:00:53:01"}],"next":2}`
		}
		return 200, `{"items":[{"macAddress":"00:00:5E:00:53:02"}]}`
	}
	cl, _, err := testClient(api).ListClients(context.Background())
	if err != nil || len(cl) != 2 {
		t.Fatalf("got %d clients, %v", len(cl), err)
	}
}

func TestListOffsetStopsOnShortPageAndDetectsRepeat(t *testing.T) {
	full := make([]string, configPageLimit)
	for i := range full {
		full[i] = `{"scopeId":"` + itoa(i) + `","scopeName":"MXP"}`
	}
	api := newFakeAPI(t)
	api.routes[epSites] = func(r *http.Request) (int, string) {
		if r.URL.Query().Get("offset") == "0" {
			return 200, items(full...)
		}
		return 200, items(`{"scopeId":"last","scopeName":"BRANCH-00"}`)
	}
	sites, err := testClient(api).ListSites(context.Background())
	if err != nil || len(sites) != configPageLimit+1 {
		t.Fatalf("got %d sites, %v", len(sites), err)
	}

	repeat := newFakeAPI(t)
	repeat.json(epSites, items(full...))
	if _, err := testClient(repeat).ListSites(context.Background()); errorKind(err) != kindPagination {
		t.Fatalf("err = %v, want pagination error for an ignored offset", err)
	}
}

func TestDecodePageRejectsUnknownEnvelope(t *testing.T) {
	if _, _, _, err := decodePage([]byte(`{"data":[1]}`)); err == nil {
		t.Fatal("unknown envelope accepted")
	}
	if it, _, _, err := decodePage([]byte(`{"count":0}`)); err != nil || len(it) != 0 {
		t.Fatalf("empty envelope = %v, %v", it, err)
	}
	if it, _, _, err := decodePage([]byte(`{"response":{"items":[{"a":1}]}}`)); err != nil || len(it) != 1 {
		t.Fatalf("response envelope = %v, %v", it, err)
	}
}

func TestGetRetriesRateLimitHonoringRetryAfter(t *testing.T) {
	var n atomic.Int32
	api := newFakeAPI(t)
	api.routes[epSwitches] = func(*http.Request) (int, string) {
		if n.Add(1) == 1 {
			return http.StatusTooManyRequests, `{}`
		}
		return 200, items()
	}
	c := testClient(handlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Load() == 0 {
			w.Header().Set("Retry-After", "7")
		}
		api.ServeHTTP(w, r)
	}))
	var slept []time.Duration
	c.sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	if _, _, err := c.ListSwitches(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(slept) != 1 || slept[0] != 7*time.Second {
		t.Errorf("backoff = %v, want [7s]", slept)
	}
}

type handlerFunc func(http.ResponseWriter, *http.Request)

func (f handlerFunc) ServeHTTP(w http.ResponseWriter, r *http.Request) { f(w, r) }

func TestGetServerErrorRetryBudget(t *testing.T) {
	api := newFakeAPI(t)
	api.status(epSwitches, http.StatusServiceUnavailable)
	_, _, err := testClient(api).ListSwitches(context.Background())
	if errorKind(err) != kindServer {
		t.Fatalf("err = %v, want server error", err)
	}
	if n := api.count(epSwitches); n != maxAttempts {
		t.Errorf("attempts = %d, want %d", n, maxAttempts)
	}
}

func TestRetryAfterBeyondBudgetGivesUp(t *testing.T) {
	c := testClient(handlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	_, _, err := c.ListSwitches(context.Background())
	if errorKind(err) != kindRateLimited {
		t.Fatalf("err = %v, want rate limited", err)
	}
}

func TestRetryAfterHTTPDate(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	d, ok := retryAfter(now.Add(5*time.Second).Format(http.TimeFormat), now)
	if !ok || d != 5*time.Second {
		t.Fatalf("retryAfter = %v, %v", d, ok)
	}
}

func TestForbiddenIsNotRetriedAndBodyNotLeaked(t *testing.T) {
	api := newFakeAPI(t)
	api.status(epSwitches, http.StatusForbidden)
	_, _, err := testClient(api).ListSwitches(context.Background())
	if errorKind(err) != kindForbidden {
		t.Fatalf("err = %v, want forbidden", err)
	}
	if api.count(epSwitches) != 1 {
		t.Errorf("403 was retried")
	}
	if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "password") {
		t.Errorf("error leaks the response body: %v", err)
	}
}

// countingToken is a token source that counts renewals.
type countingToken struct {
	gen      atomic.Uint64
	renewals atomic.Int32
}

func (c *countingToken) Mode() string { return authModeCentral }
func (c *countingToken) Token(context.Context) (string, uint64, error) {
	g := c.gen.Load()
	return "token-" + itoa(int(g)), g, nil
}
func (c *countingToken) Invalidate(gen uint64) {
	if c.gen.CompareAndSwap(gen, gen+1) {
		c.renewals.Add(1)
	}
}

func TestUnauthorizedRenewsOnceThenFails(t *testing.T) {
	api := newFakeAPI(t)
	api.routes[epSwitches] = func(r *http.Request) (int, string) {
		if r.Header.Get("Authorization") == "Bearer token-1" {
			return 200, items()
		}
		return http.StatusUnauthorized, `{}`
	}
	c := testClient(api)
	tok := &countingToken{}
	c.auth = tok
	if _, _, err := c.ListSwitches(context.Background()); err != nil {
		t.Fatalf("renewal did not recover: %v", err)
	}
	if tok.renewals.Load() != 1 {
		t.Errorf("renewals = %d, want 1", tok.renewals.Load())
	}

	always := newFakeAPI(t)
	always.status(epSwitches, http.StatusUnauthorized)
	c2 := testClient(always)
	c2.auth = &countingToken{}
	if _, _, err := c2.ListSwitches(context.Background()); errorKind(err) != kindUnauthorized {
		t.Fatalf("err = %v, want unauthorized after one renewal", err)
	}
	if always.count(epSwitches) != 2 {
		t.Errorf("requests = %d, want 2", always.count(epSwitches))
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	c := testClient(handlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "api.example.com" {
			t.Errorf("request followed a redirect to %s", r.Host)
		}
		http.Redirect(w, r, "https://other.example.net/steal", http.StatusTemporaryRedirect)
	}))
	_, _, err := c.ListSwitches(context.Background())
	if errorKind(err) != kindRedirect {
		t.Fatalf("err = %v, want redirect error", err)
	}
}

func TestOversizedBodyFails(t *testing.T) {
	if _, err := readBounded(strings.NewReader(strings.Repeat("x", 11)), 10); !errors.Is(err, errBodyTooLarge) {
		t.Fatalf("err = %v, want errBodyTooLarge", err)
	}
	if b, err := readBounded(strings.NewReader("1234567890"), 10); err != nil || len(b) != 10 {
		t.Fatalf("exact-limit body = %q, %v", b, err)
	}
}

func TestCanceledContextStopsRequests(t *testing.T) {
	api := newFakeAPI(t)
	api.json(epSwitches, items())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := testClient(api).ListSwitches(ctx)
	if errorKind(err) != kindCanceled {
		t.Fatalf("err = %v, want canceled", err)
	}
	if api.count(epSwitches) != 0 {
		t.Errorf("request sent after cancellation")
	}
}

func TestRateLimiterSpacesRequests(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l := newRateLimiter(125 * time.Millisecond)
	l.now = func() time.Time { return now }
	var waits []time.Duration
	l.sleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	for range 3 {
		_ = l.wait(context.Background())
	}
	if len(waits) != 2 || waits[0] != 125*time.Millisecond || waits[1] != 250*time.Millisecond {
		t.Errorf("waits = %v, want [125ms 250ms]", waits)
	}
}

func TestExpandPathEscapesSegments(t *testing.T) {
	got := expandPath(epSwitchInterfaces, "TST/../x")
	if got != "/network-monitoring/v1/switches/TST%2F..%2Fx/interfaces" {
		t.Errorf("expandPath = %q", got)
	}
}

func TestParseNeighborsResponse(t *testing.T) {
	got, err := parseNeighborsResponse([]byte(`{"id":"TSTSTACK01","type":"SWITCH","neighbours":[{"serial":"TST0000011","memberSerial":"TST0000002","localPort":"2/1/1"}]}`))
	if err != nil || len(got) != 1 || got[0].MemberSerial != "TST0000002" {
		t.Fatalf("documented shape = %+v, %v", got, err)
	}
	if got, err := parseNeighborsResponse([]byte(`{"id":"TST0000001","neighbours":[]}`)); err != nil || len(got) != 0 {
		t.Fatalf("empty neighbours = %+v, %v", got, err)
	}
	if got, err := parseNeighborsResponse([]byte(`[{"serial":"TST0000011"}]`)); err != nil || len(got) != 1 {
		t.Fatalf("bare array = %+v, %v", got, err)
	}
	if _, err := parseNeighborsResponse([]byte(`{"id":"TST0000001","rows":[{"serial":"TST0000011"}]}`)); err == nil {
		t.Fatal("unknown shape read as an empty list")
	}
}

func TestListOffsetFollowsCappedPagesToTotal(t *testing.T) {
	api := newFakeAPI(t)
	api.routes[epSites] = func(r *http.Request) (int, string) {
		switch r.URL.Query().Get("offset") {
		case "0":
			return 200, `{"items":[{"scopeId":"1"},{"scopeId":"2"}],"count":2,"total":3}`
		case "2":
			return 200, `{"items":[{"scopeId":"3"}],"count":1,"total":3}`
		}
		return 200, `{"items":[],"count":0,"total":3}`
	}
	sites, err := testClient(api).ListSites(context.Background())
	if err != nil || len(sites) != 3 {
		t.Fatalf("got %d sites, %v", len(sites), err)
	}
	stuck := newFakeAPI(t)
	stuck.routes[epSites] = func(r *http.Request) (int, string) {
		if r.URL.Query().Get("offset") == "0" {
			return 200, `{"items":[{"scopeId":"1"}],"count":1,"total":5}`
		}
		return 200, `{"items":[],"count":0,"total":5}`
	}
	if _, err := testClient(stuck).ListSites(context.Background()); errorKind(err) != kindPagination {
		t.Fatalf("short list against total: err = %v", err)
	}
}
