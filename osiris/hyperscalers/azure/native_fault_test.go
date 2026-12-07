// native_fault_test.go - fault and permission tests of the OSIRIS JSON
// Microsoft Azure producer native acquisition path: server errors that
// clear or persist, token refresh and credential failure, cancellation,
// result sets of several 1000-row pages and a denied read that must be
// reported as a failure, never as an empty collection.
//
// Azure is answered by local test servers.
// All identifiers are synthetic.

package azure

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/cloud"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"go.osirisjson.org/producers/pkg/testharness"
)

// faultTransport is an ARM transport for srv with cred and a fast
// retry policy of maxRetries retries.
func faultTransport(t *testing.T, srv *httptest.Server, cred azcore.TokenCredential, maxRetries int32) *armTransport {
	t.Helper()
	tr, err := newARMTransport(cred, &arm.ClientOptions{ClientOptions: policy.ClientOptions{
		Cloud: cloud.Configuration{
			ActiveDirectoryAuthorityHost: srv.URL,
			Services: map[cloud.ServiceName]cloud.ServiceConfiguration{
				cloud.ResourceManager: {Endpoint: srv.URL, Audience: "https://management.example.com"},
			},
		},
		Transport: srv.Client(),
		Retry:     policy.RetryOptions{MaxRetries: maxRetries, RetryDelay: time.Millisecond, MaxRetryDelay: time.Millisecond},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

const faultListPath = "/subscriptions/" + nativeTestSub + "/resourceGroups"

// TestARMRetriesServerErrors covers transient server errors: a 503 that
// clears is retried until the read succeeds, a 500 that persists fails
// the read after the retry budget with its ARM status and code.
func TestARMRetriesServerErrors(t *testing.T) {
	t.Run("clears", func(t *testing.T) {
		var tries atomic.Int32
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if tries.Add(1) <= 2 {
				w.WriteHeader(http.StatusServiceUnavailable)
				io.WriteString(w, `{"error":{"code":"ServiceUnavailable","message":"busy"}}`)
				return
			}
			io.WriteString(w, `{"value":[{"id":"/a"}]}`)
		}))
		defer srv.Close()
		items, _, err := faultTransport(t, srv, &staticCred{}, 3).list(context.Background(), faultListPath, "2024-11-01")
		if err != nil || len(items) != 1 {
			t.Fatalf("items=%d err=%v, want 1 item", len(items), err)
		}
		if n := tries.Load(); n != 3 {
			t.Errorf("%d tries, want 3", n)
		}
	})
	t.Run("persists", func(t *testing.T) {
		var tries atomic.Int32
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tries.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"error":{"code":"InternalServerError","message":"failed"}}`)
		}))
		defer srv.Close()
		n := newNativeBackend(faultTransport(t, srv, &staticCred{}, 3), quietLogger())
		_, _, handled, err := n.serve("group list", nativeTestSub)
		if !handled || err == nil {
			t.Fatalf("handled=%v err=%v, want a failed read", handled, err)
		}
		if got := tries.Load(); got != 4 {
			t.Errorf("%d tries, want 4 (1 + 3 retries)", got)
		}
		s := n.stats["group list"]
		if s == nil || s.failed != 1 || s.errors["500/InternalServerError"] != 1 {
			t.Errorf("stats %+v, want one failure 500/InternalServerError", s)
		}
	})
}

// rotatingCred issues a new token on every call, valid for 10
// milliseconds.
type rotatingCred struct{ calls atomic.Int32 }

func (c *rotatingCred) GetToken(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
	n := c.calls.Add(1)
	return azcore.AccessToken{Token: fmt.Sprintf("token-%d", n), ExpiresOn: time.Now().Add(10 * time.Millisecond)}, nil
}

// failingCred cannot issue a token.
type failingCred struct{}

func (failingCred) GetToken(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
	return azcore.AccessToken{}, errors.New("AADSTS700082: the refresh token has expired")
}

// TestARMTokenRefresh covers token expiry during a long read: a token
// that expired while a page was served is replaced before the next
// page, and a credential that can no longer issue a token fails the
// read instead of returning an empty list.
func TestARMTokenRefresh(t *testing.T) {
	t.Run("refreshed between pages", func(t *testing.T) {
		var mu sync.Mutex
		var seen []string
		var srv *httptest.Server
		srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			seen = append(seen, r.Header.Get("Authorization"))
			page := len(seen)
			mu.Unlock()
			time.Sleep(20 * time.Millisecond) // the token expires meanwhile
			if page < 3 {
				fmt.Fprintf(w, `{"value":[{"id":"/%d"}],"nextLink":"%s%s?api-version=2024-11-01&page=%d"}`, page, srv.URL, r.URL.Path, page+1)
				return
			}
			io.WriteString(w, `{"value":[{"id":"/3"}]}`)
		}))
		defer srv.Close()
		cred := &rotatingCred{}
		items, pages, err := faultTransport(t, srv, cred, -1).list(context.Background(), faultListPath, "2024-11-01")
		if err != nil || pages != 3 || len(items) != 3 {
			t.Fatalf("pages=%d items=%d err=%v", pages, len(items), err)
		}
		if seen[0] == seen[1] || seen[1] == seen[2] {
			t.Errorf("expired token reused: %v", seen)
		}
		for _, h := range seen {
			if !strings.HasPrefix(h, "Bearer token-") {
				t.Errorf("Authorization %q", h)
			}
		}
	})
	t.Run("credential fails", func(t *testing.T) {
		var requests atomic.Int32
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			io.WriteString(w, `{"value":[]}`)
		}))
		defer srv.Close()
		n := newNativeBackend(faultTransport(t, srv, failingCred{}, -1), quietLogger())
		out, _, handled, err := n.serve("group list", nativeTestSub)
		if !handled || err == nil || out != nil {
			t.Fatalf("handled=%v out=%s err=%v, want an error and no result", handled, out, err)
		}
		if !strings.Contains(err.Error(), "AADSTS700082") {
			t.Errorf("error does not name the sign-in failure: %v", err)
		}
		if requests.Load() != 0 {
			t.Error("request sent without a token")
		}
		if s := n.stats["group list"]; s == nil || s.failed != 1 {
			t.Errorf("stats %+v, want one failure", s)
		}
	})
}

// TestARMListStopsOnCancel cancels a read between two pages: the list
// stops and returns the cancellation, never the pages read so far as a
// complete result.
func TestARMListStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var requests atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 2 {
			cancel()
		}
		fmt.Fprintf(w, `{"value":[{"id":"/x"}],"nextLink":"%s%s?api-version=2024-11-01&page=next"}`, srv.URL, r.URL.Path)
	}))
	defer srv.Close()
	items, _, err := faultTransport(t, srv, &staticCred{}, 3).list(ctx, faultListPath, "2024-11-01")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if n := requests.Load(); n > 3 {
		t.Errorf("%d requests after cancellation, want the loop to stop", n)
	}
	if len(items) > 2 {
		t.Errorf("%d items, want only the pages read before cancellation", len(items))
	}
}

// TestLargeResultSets reads more than 1000 rows through ARM list paging
// and Resource Graph skip tokens: every row of every page is kept.
func TestLargeResultSets(t *testing.T) {
	rows := func(prefix string, from, n int) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = fmt.Sprintf(`{"id":"/subscriptions/%s/resourceGroups/RG-LAB-%s-%04d","name":"RG-LAB-%s-%04d"}`, nativeTestSub, prefix, from+i, prefix, from+i)
		}
		return strings.Join(parts, ",")
	}
	t.Run("ARM list", func(t *testing.T) {
		var srv *httptest.Server
		srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Query().Get("page") {
			case "":
				fmt.Fprintf(w, `{"value":[%s],"nextLink":"%s%s?api-version=2024-11-01&page=2"}`, rows("A", 0, 1000), srv.URL, r.URL.Path)
			case "2":
				fmt.Fprintf(w, `{"value":[%s],"nextLink":"%s%s?api-version=2024-11-01&page=3"}`, rows("A", 1000, 1000), srv.URL, r.URL.Path)
			default:
				fmt.Fprintf(w, `{"value":[%s]}`, rows("A", 2000, 500))
			}
		}))
		defer srv.Close()
		c := serverClient(t, nativeTestSub, srv)
		var groups []ResourceGroup
		if err := c.queryInto("group list", &groups); err != nil {
			t.Fatal(err)
		}
		if len(groups) != 2500 {
			t.Fatalf("%d resource groups, want 2500", len(groups))
		}
		seen := map[string]bool{}
		for _, g := range groups {
			seen[g.Name] = true
		}
		if len(seen) != 2500 || !seen["RG-LAB-A-0000"] || !seen["RG-LAB-A-2499"] {
			t.Errorf("%d distinct names, first or last row missing", len(seen))
		}
		if s := c.native.stats["group list"]; s == nil || s.pages != 3 || s.items != 2500 {
			t.Errorf("stats %+v, want 3 pages and 2500 items", s)
		}
	})
	t.Run("Resource Graph", func(t *testing.T) {
		srv := graphPagesServer(t,
			`{"data":[`+rows("G", 0, 1000)+`],"$skipToken":"p2"}`,
			`{"data":[`+rows("G", 1000, 1000)+`],"$skipToken":"p3"}`,
			`{"data":[`+rows("G", 2000, 1)+`]}`)
		c := serverClient(t, nativeTestSub, srv)
		got, err := graphQueryAll[struct {
			ID string `json:"id"`
		}](c, "resources | project id")
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2001 {
			t.Fatalf("%d rows, want 2001", len(got))
		}
		if !strings.HasSuffix(got[2000].ID, "RG-LAB-G-2000") {
			t.Errorf("last row %q", got[2000].ID)
		}
	})
}

// TestDeniedReadIsReported runs a full collection of the hub scenario
// in which Azure denies the virtual machine list (403) and fails the
// storage account list (500). The run completes, the other collectors
// are unaffected, and both reads are logged as failures with their ARM
// status, never as collected with a count of zero. A denied resource
// group list is fatal.
func TestDeniedReadIsReported(t *testing.T) {
	dir := filepath.Join(goldenRoot, "hub-spoke", "hub")
	sc := loadScenario(t, dir)
	run := func(t *testing.T, deny map[string]int) (*Client, string, error) {
		t.Helper()
		var buf bytes.Buffer
		var mu sync.Mutex
		ctx := testharness.NewTestContext(t, testharness.WithClock(func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) }))
		ctx.Logger = slog.New(slog.NewTextHandler(&lockedWriter{w: &buf, mu: &mu}, nil))
		srv := fixtureServer(t, dir, func(w http.ResponseWriter, r *http.Request) bool {
			for suffix, status := range deny {
				if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, suffix) {
					w.WriteHeader(status)
					code := map[int]string{http.StatusForbidden: "AuthorizationFailed", http.StatusInternalServerError: "InternalServerError"}[status]
					json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": "denied"}})
					return true
				}
			}
			return false
		})
		client := NewClient(sc.Subscription, ctx.Logger)
		client.native = newNativeBackend(testTransport(t, srv), ctx.Logger)
		client.native.graph = testGraphTransport(t, srv)
		p := NewProducer(SubscriptionTarget{SubscriptionID: sc.Subscription, SubscriptionName: sc.SubscriptionName},
			&Config{Purpose: "documentation"})
		p.client = client
		_, err := p.Collect(ctx)
		mu.Lock()
		defer mu.Unlock()
		return client, buf.String(), err
	}
	t.Run("partial", func(t *testing.T) {
		if _, logs, err := run(t, nil); err != nil || !strings.Contains(logs, `msg=collected type="virtual machines" count=`) {
			t.Fatalf("baseline run: err=%v, no virtual machine collection line", err)
		}
		client, logs, err := run(t, map[string]int{
			"/Microsoft.Compute/virtualMachines": http.StatusForbidden,
			"/Microsoft.Storage/storageAccounts": http.StatusInternalServerError,
		})
		if err != nil {
			t.Fatalf("a denied list must not fail the run: %v", err)
		}
		for _, typ := range []string{"virtual machines", "storage accounts"} {
			if !strings.Contains(logs, `msg="failed to collect resource type, skipping" type="`+typ+`"`) {
				t.Errorf("no skip warning for %s", typ)
			}
			if strings.Contains(logs, `msg=collected type="`+typ+`" count=0`) {
				t.Errorf("%s reported as collected with count 0", typ)
			}
		}
		if s := client.native.stats["vm list"]; s == nil || s.errors["403/AuthorizationFailed"] != 1 {
			t.Errorf("vm list stats %+v, want 403/AuthorizationFailed", s)
		}
		if s := client.native.stats["storage account list"]; s == nil || s.errors["500/InternalServerError"] != 1 {
			t.Errorf("storage account list stats %+v, want 500/InternalServerError", s)
		}
		if !strings.Contains(logs, `msg="collected resource groups"`) || !strings.Contains(logs, `type="virtual networks"`) {
			t.Error("other collectors did not run")
		}
	})
	t.Run("resource groups denied", func(t *testing.T) {
		_, _, err := run(t, map[string]int{"/resourcegroups": http.StatusForbidden, "/resourceGroups": http.StatusForbidden})
		if err == nil || !strings.Contains(err.Error(), "resource groups") {
			t.Fatalf("err = %v, want a fatal resource group error", err)
		}
	})
}

// lockedWriter serializes log writes from concurrent collectors.
type lockedWriter struct {
	w  io.Writer
	mu *sync.Mutex
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}
