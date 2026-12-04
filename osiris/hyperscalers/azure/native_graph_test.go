// native_graph_test.go - tests for the OSIRIS JSON Microsoft Azure
// producer native Resource Graph queries (native_graph.go) and the
// skip-token paging of the collectors that read them (client.go).
//
// A TLS test server stands in for Azure Resource Manager; the az path
// is answered by the Client.azExec hook. All identifiers are synthetic.

package azure

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseGraphQuery(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		query string
		first int
		skip  string
		ok    bool
	}{
		{"first page", []string{"graph", "query", "-q", "Resources", "--first", "1000"}, "Resources", 1000, "", true},
		{"next page", []string{"graph", "query", "-q", "Resources", "--first", "1000", "--skip-token", "tok"}, "Resources", 1000, "tok", true},
		{"no page size", []string{"graph", "query", "-q", "Resources"}, "Resources", 0, "", true},
		{"other command", []string{"rest", "--method", "GET"}, "", 0, "", false},
		{"unknown flag", []string{"graph", "query", "-q", "Resources", "--subscriptions", "x"}, "", 0, "", false},
		{"page size too large", []string{"graph", "query", "-q", "Resources", "--first", "5000"}, "", 0, "", false},
		{"missing value", []string{"graph", "query", "-q"}, "", 0, "", false},
		{"no query", []string{"graph", "query", "--first", "10"}, "", 0, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q, first, skip, ok := parseGraphQuery(tt.args)
			if ok != tt.ok || q != tt.query || first != tt.first || skip != tt.skip {
				t.Errorf("got (%q, %d, %q, %v), want (%q, %d, %q, %v)", q, first, skip, ok, tt.query, tt.first, tt.skip, tt.ok)
			}
		})
	}
}

// graphServer answers Resource Graph queries with two pages and
// records each request body.
func graphServer(t *testing.T, bodies *[]graphRequest) *httptest.Server {
	t.Helper()
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != resourceGraphPath ||
			r.URL.Query().Get("api-version") != resourceGraphAPIVersion {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.Error(w, "unexpected", http.StatusBadRequest)
			return
		}
		var req graphRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decoding request: %v", err)
		}
		*bodies = append(*bodies, req)
		if req.Options.SkipToken == "" {
			io.WriteString(w, `{"totalRecords":2,"count":1,"resultTruncated":"false","$skipToken":"page2",`+
				`"data":[{"id":"/subscriptions/`+nativeTestSub+`/resourceGroups/LAB-RG/providers/Microsoft.Network/networkWatchers/LAB-NW/flowLogs/LAB-FL1","name":"LAB-FL1","enabled":true}]}`)
			return
		}
		io.WriteString(w, `{"totalRecords":2,"count":1,"resultTruncated":"false",`+
			`"data":[{"id":"/subscriptions/`+nativeTestSub+`/resourceGroups/LAB-RG/providers/Microsoft.Network/networkWatchers/LAB-NW/flowLogs/LAB-FL2","name":"LAB-FL2","enabled":false}]}`)
	}))
}

func TestHybridServeGraph(t *testing.T) {
	var bodies []graphRequest
	srv := graphServer(t, &bodies)
	defer srv.Close()
	n := newNativeBackend(testTransport(t, srv), quietLogger())

	out, ok, err := n.serveGraph([]string{"graph", "query", "-q", "Resources | project id", "--first", "1000"}, nativeTestSub)
	if err != nil || !ok {
		t.Fatalf("serveGraph: ok=%v err=%v", ok, err)
	}
	var first map[string]any
	if err := json.Unmarshal(out, &first); err != nil {
		t.Fatal(err)
	}
	if first["skip_token"] != "page2" || first["count"] != float64(1) || first["total_records"] != float64(2) {
		t.Errorf("az output shape: %s", out)
	}
	if rows, _ := first["data"].([]any); len(rows) != 1 {
		t.Errorf("data: %s", out)
	}

	out, _, err = n.serveGraph([]string{"graph", "query", "-q", "Resources | project id", "--first", "1000", "--skip-token", "page2"}, nativeTestSub)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"skip_token":null`) {
		t.Errorf("last page must carry a null skip_token: %s", out)
	}

	if len(bodies) != 2 {
		t.Fatalf("requests: %d", len(bodies))
	}
	for i, b := range bodies {
		if len(b.Subscriptions) != 1 || b.Subscriptions[0] != nativeTestSub {
			t.Errorf("request %d not scoped to the subscription: %v", i, b.Subscriptions)
		}
		if b.Query != "Resources | project id" || b.Options.Top != 1000 || b.Options.ResultFormat != "objectArray" {
			t.Errorf("request %d: %+v", i, b)
		}
	}
	if bodies[1].Options.SkipToken != "page2" {
		t.Errorf("skip token not forwarded: %+v", bodies[1].Options)
	}
	if s := n.stats[graphFamily]; s == nil || s.calls != 2 || s.items != 2 || s.failed != 0 {
		t.Errorf("stats: %+v", s)
	}

	if _, ok, _ := n.serveGraph([]string{"rest", "--method", "GET", "--url", "/tenants"}, nativeTestSub); ok {
		t.Error("az rest served as a graph query")
	}
	if _, ok, err := n.serveGraph([]string{"graph", "query", "-q", "Resources"}, "LAB-SUB-NAME"); !ok || err == nil {
		t.Error("a subscription display name must be refused, not sent to Resource Graph")
	}
	if len(bodies) != 2 {
		t.Errorf("Resource Graph called for a refused request: %d", len(bodies))
	}
}

func TestHybridFlowLogsFollowEveryPage(t *testing.T) {
	var bodies []graphRequest
	srv := graphServer(t, &bodies)
	defer srv.Close()
	c := NewClient(nativeTestSub, quietLogger())
	c.armSubscriptionID = nativeTestSub
	c.native = newNativeBackend(testTransport(t, srv), quietLogger())
	c.azExec = func(args []string) ([]byte, string, error) {
		t.Errorf("az called: %v", args)
		return nil, "", io.EOF
	}

	data := &SubscriptionData{}
	c.collectFlowLogs(data)
	if len(data.FlowLogs) != 2 || data.FlowLogs[0].Name != "LAB-FL1" || data.FlowLogs[1].Name != "LAB-FL2" {
		t.Fatalf("flow logs: %+v", data.FlowLogs)
	}
	if !strings.Contains(bodies[0].Query, "order by id asc") {
		t.Errorf("paged query must have a stable order: %s", bodies[0].Query)
	}
}
