// client_exec_test.go - Tests for collector helpers of the OSIRIS JSON
// Microsoft Azure producer: the item count logged for each collected
// type and the registry named by the ACR replication read.

package azure

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSliceLenCountsEveryCollectedType(t *testing.T) {
	mi := []SQLManagedInstance{{}, {}}
	vm := []SQLVirtualMachine{{}, {}, {}}
	vmss := []VMSS{{}}
	var empty []LogicWorkflow
	cases := []struct {
		name string
		v    any
		want int
	}{
		{"SQL managed instances", &mi, 2},
		{"SQL virtual machines", &vm, 3},
		{"scale sets", &vmss, 1},
		{"empty list", &empty, 0},
		{"nil pointer", (*[]VMSS)(nil), 0},
		{"not a pointer", mi, 0},
		{"pointer to a non-slice", new(int), 0},
	}
	for _, c := range cases {
		if got := sliceLen(c.v); got != c.want {
			t.Errorf("%s: sliceLen = %d, want %d", c.name, got, c.want)
		}
	}
}

func TestACRReplicationsNameTheRegistry(t *testing.T) {
	reg := "/subscriptions/" + nativeTestSub + "/resourceGroups/LAB-RG/providers/Microsoft.ContainerRegistry/registries/labacr01"
	var sent []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent = append(sent, r.URL.Path)
		if r.URL.Path != reg+"/replications" {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, `{"value":[{"id":"`+reg+`/replications/westeurope","name":"westeurope","location":"westeurope","properties":{"provisioningState":"Succeeded"}},`+
			`{"id":"`+reg+`/replications/northeurope","name":"northeurope","location":"northeurope","properties":{"provisioningState":"Succeeded","zoneRedundancy":"Enabled"}}]}`)
	}))
	defer srv.Close()
	c := serverClient(t, nativeTestSub, srv)
	regs := []ContainerRegistry{{ID: reg, Name: "labacr01", ResourceGroup: "LAB-RG", Location: "westeurope"}}
	c.collectACRReplications(regs)
	if len(sent) != 1 || sent[0] != reg+"/replications" {
		t.Fatalf("requests: %q", sent)
	}
	if len(regs[0].Replications) != 1 || regs[0].Replications[0].Location != "northeurope" {
		t.Errorf("replications outside the home region: %+v", regs[0].Replications)
	}
}
