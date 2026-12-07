// client_graph_test.go - tests for the Resource Graph and ARM reads of
// the OSIRIS JSON Microsoft Azure producer collectors (client.go):
// every skip-token page is read and queries/ARM URLs carry the
// subscription GUID even when the subscription was selected by its
// display name.
//
// Azure is answered by a local test server. All identifiers are
// synthetic.

package azure

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// graphPagesServer answers Resource Graph queries with the given
// response pages in order: the first request must carry no skip token,
// every later one the token of the page before.
func graphPagesServer(t *testing.T, pages ...string) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	i := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != resourceGraphPath {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			io.WriteString(w, `{"value":[]}`)
			return
		}
		var req graphRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		defer mu.Unlock()
		if (i == 0) != (req.Options.SkipToken == "") {
			t.Errorf("page %d: skip token %q", i+1, req.Options.SkipToken)
		}
		if i >= len(pages) {
			t.Errorf("more pages requested than exist")
			io.WriteString(w, `{"data":[]}`)
			return
		}
		io.WriteString(w, pages[i])
		i++
	}))
	t.Cleanup(srv.Close)
	return srv
}

// serverClient is a client for subscription sub answered by srv.
func serverClient(t *testing.T, sub string, srv *httptest.Server) *Client {
	t.Helper()
	c := NewClient(sub, quietLogger())
	c.native = newNativeBackend(testTransport(t, srv), quietLogger())
	return c
}

func TestGraphCollectorsFollowEveryPage(t *testing.T) {
	sub := nativeTestSub
	rg := "/subscriptions/" + sub + "/resourceGroups/LAB-RG/providers/"

	t.Run("arc extensions", func(t *testing.T) {
		c := serverClient(t, sub, graphPagesServer(t,
			`{"data":[{"id":"`+rg+`Microsoft.HybridCompute/machines/LAB-ARC1/extensions/LAB-EXT1","name":"LAB-EXT1"}],"$skipToken":"p2"}`,
			`{"data":[{"id":"`+rg+`Microsoft.HybridCompute/machines/LAB-ARC1/extensions/LAB-EXT2","name":"LAB-EXT2"}]}`))
		data := &SubscriptionData{ArcMachines: []ArcMachine{{ID: rg + "Microsoft.HybridCompute/machines/LAB-ARC1"}}}
		c.collectArcExtensions(data)
		if got := len(data.ArcMachines[0].Extensions); got != 2 {
			t.Fatalf("extensions on the machine: %d, want 2", got)
		}
	})

	t.Run("key vault enrichment", func(t *testing.T) {
		c := serverClient(t, sub, graphPagesServer(t,
			`{"data":[{"id":"`+rg+`Microsoft.KeyVault/vaults/LAB-KV1","type":"microsoft.keyvault/vaults","tlsVersion":"1.2"}],"$skipToken":"p2"}`,
			`{"data":[{"id":"`+rg+`Microsoft.KeyVault/vaults/LAB-KV2","type":"microsoft.keyvault/vaults","tlsVersion":"1.2"}]}`))
		vault := func(name string) KeyVault {
			return KeyVault{ID: rg + "Microsoft.KeyVault/vaults/" + name,
				Properties: &KeyVaultProperties{VaultURI: "https://" + name + ".vault.example.com/"}}
		}
		data := &SubscriptionData{KeyVaults: []KeyVault{vault("LAB-KV1"), vault("LAB-KV2")}}
		c.collectKVAndSQLEnrichments(data)
		for _, kv := range data.KeyVaults {
			if kv.Properties.MinimumTLSVersion != "1.2" {
				t.Errorf("%s not enriched from its page", kv.ID)
			}
		}
	})
}

// TestDisplayNameSubscriptionUsesGUID selects the subscription by its
// display name. Resource Graph queries and ARM URLs must still carry
// the resolved GUID, or they match nothing.
func TestDisplayNameSubscriptionUsesGUID(t *testing.T) {
	const name = "LAB-SUB-NAME"
	vm := "/subscriptions/" + nativeTestSub + "/resourceGroups/LAB-RG/providers/Microsoft.Compute/virtualMachines/LAB-VM01"
	var mu sync.Mutex
	var graph, rest int
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if strings.Contains(r.URL.Path, name) {
			t.Errorf("display name used where Azure expects the GUID: %s", r.URL.Path)
		}
		if r.Method == http.MethodPost && r.URL.Path == resourceGraphPath {
			graph++
			var req graphRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatal(err)
			}
			if len(req.Subscriptions) != 1 || req.Subscriptions[0] != nativeTestSub ||
				!strings.Contains(req.Query, "subscriptionId =~ '"+nativeTestSub+"'") || strings.Contains(req.Query, name) {
				t.Errorf("query not scoped to the subscription GUID: %+v", req)
			}
			if strings.Contains(req.Query, "project id, kind") {
				io.WriteString(w, `{"data":[{"id":"`+vm+`","kind":""}]}`)
				return
			}
			io.WriteString(w, `{"data":[]}`)
			return
		}
		rest++
		if !strings.HasPrefix(r.URL.Path, "/subscriptions/"+nativeTestSub+"/") {
			t.Errorf("ARM URL without the subscription GUID: %s", r.URL.Path)
		}
		io.WriteString(w, `{"value":[]}`)
	}))
	defer srv.Close()
	c := serverClient(t, name, srv)
	c.purpose = "audit"
	c.armSubscriptionID = nativeTestSub
	data := &SubscriptionData{VirtualMachines: []VirtualMachine{{ID: vm}}}
	c.collectFlowLogs(data)
	c.fillVMPowerStates(data.VirtualMachines)
	c.collectGraphEnvelopes(data)
	c.collectResourceTimestamps(data)
	if graph != 3 || rest != 1 {
		t.Errorf("graph queries=%d (want 3), ARM requests=%d (want 1)", graph, rest)
	}
}
