// client_graph_test.go - tests for the Resource Graph and ARM reads of
// the OSIRIS JSON Microsoft Azure producer Azure CLI path (client.go):
// every skip-token page is read and queries/ARM URLs carry the
// subscription GUID even when the subscription was selected by its
// display name.
//
// The az CLI is answered by the Client.azExec hook. All identifiers
// are synthetic.

package azure

import (
	"strings"
	"testing"
)

// azGraphPages answers az graph query with the given pages in order.
func azGraphPages(t *testing.T, pages ...string) func([]string) ([]byte, string, error) {
	t.Helper()
	i := 0
	return func(args []string) ([]byte, string, error) {
		if len(args) < 2 || args[0] != "graph" || args[1] != "query" {
			t.Errorf("unexpected az call: %v", args)
			return []byte(`{}`), "", nil
		}
		hasSkip := strings.Contains(strings.Join(args, " "), "--skip-token")
		if (i == 0) == hasSkip {
			t.Errorf("page %d: --skip-token present=%v", i+1, hasSkip)
		}
		if i >= len(pages) {
			t.Errorf("more pages requested than exist")
			return []byte(`{"data":[]}`), "", nil
		}
		p := pages[i]
		i++
		return []byte(p), "", nil
	}
}

func TestGraphCollectorsFollowEveryPage(t *testing.T) {
	sub := nativeTestSub
	rg := "/subscriptions/" + sub + "/resourceGroups/LAB-RG/providers/"

	t.Run("arc extensions", func(t *testing.T) {
		c := NewClient(sub, quietLogger())
		c.azExec = azGraphPages(t,
			`{"data":[{"id":"`+rg+`Microsoft.HybridCompute/machines/LAB-ARC1/extensions/LAB-EXT1","name":"LAB-EXT1"}],"skip_token":"p2"}`,
			`{"data":[{"id":"`+rg+`Microsoft.HybridCompute/machines/LAB-ARC1/extensions/LAB-EXT2","name":"LAB-EXT2"}],"skip_token":null}`)
		data := &SubscriptionData{ArcMachines: []ArcMachine{{ID: rg + "Microsoft.HybridCompute/machines/LAB-ARC1"}}}
		c.collectArcExtensions(data)
		if got := len(data.ArcMachines[0].Extensions); got != 2 {
			t.Fatalf("extensions on the machine: %d, want 2", got)
		}
	})

	t.Run("key vault enrichment", func(t *testing.T) {
		c := NewClient(sub, quietLogger())
		c.azExec = azGraphPages(t,
			`{"data":[{"id":"`+rg+`Microsoft.KeyVault/vaults/LAB-KV1","type":"microsoft.keyvault/vaults","tlsVersion":"1.2"}],"skip_token":"p2"}`,
			`{"data":[{"id":"`+rg+`Microsoft.KeyVault/vaults/LAB-KV2","type":"microsoft.keyvault/vaults","tlsVersion":"1.2"}]}`)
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
// display name, as az accepts it; Resource Graph queries and ARM URLs
// must still carry the resolved GUID, or they match nothing.
func TestDisplayNameSubscriptionUsesGUID(t *testing.T) {
	const name = "LAB-SUB-NAME"
	vm := "/subscriptions/" + nativeTestSub + "/resourceGroups/LAB-RG/providers/Microsoft.Compute/virtualMachines/LAB-VM01"
	var calls []string
	c := NewClient(name, quietLogger())
	c.purpose = "audit"
	c.armSubscriptionID = nativeTestSub
	c.azExec = func(args []string) ([]byte, string, error) {
		calls = append(calls, strings.Join(args, " "))
		if args[0] == "rest" {
			return []byte(`{"value":[]}`), "", nil
		}
		if strings.Contains(strings.Join(args, " "), "project id, kind") {
			return []byte(`{"data":[{"id":"` + vm + `","kind":""}]}`), "", nil
		}
		return []byte(`{"data":[]}`), "", nil
	}
	data := &SubscriptionData{VirtualMachines: []VirtualMachine{{ID: vm}}}
	c.collectFlowLogs(data)
	c.fillVMPowerStates(data.VirtualMachines)
	c.collectGraphEnvelopes(data)
	c.collectResourceTimestamps(data)

	var graph, rest int
	for _, call := range calls {
		switch {
		case strings.HasPrefix(call, "graph query"):
			graph++
			if !strings.Contains(call, "subscriptionId =~ '"+nativeTestSub+"'") {
				t.Errorf("KQL without the subscription GUID: %s", call)
			}
		case strings.HasPrefix(call, "rest"):
			rest++
			if !strings.Contains(call, "/subscriptions/"+nativeTestSub+"/") {
				t.Errorf("ARM URL without the subscription GUID: %s", call)
			}
		}
		if strings.Contains(call, "'"+name+"'") || strings.Contains(call, "/subscriptions/"+name) {
			t.Errorf("display name used where Azure expects the GUID: %s", call)
		}
	}
	if graph != 3 || rest != 1 {
		t.Errorf("graph queries=%d (want 3), REST calls=%d (want 1): %v", graph, rest, calls)
	}
}
