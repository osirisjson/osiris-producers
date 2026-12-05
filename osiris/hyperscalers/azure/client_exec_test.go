// client_exec_test.go - Tests for the Azure CLI execution helpers of
// the OSIRIS JSON Microsoft Azure producer: classification of az error
// output as transient (retried) or permanent (returned at once), the
// item count logged for each collected type and the flags of the ACR
// replication read.

package azure

import (
	"errors"
	"strings"
	"testing"
)

func TestIsTransientAZError(t *testing.T) {
	transient := []string{
		"ERROR: [SSL: UNEXPECTED_EOF_WHILE_READING] EOF occurred in violation of protocol (_ssl.c:1006)",
		"ERROR: ('Connection aborted.', RemoteDisconnected('Remote end closed connection without response'))",
		"ERROR: (TooManyRequests) Too many requests, retry later",
		"ERROR: (ServiceUnavailable) The service is temporarily unavailable",
		"ERROR: HTTPSConnectionPool(host='management.example.com', port=443): Read timed out. (read timeout=60)",
	}
	permanent := []string{
		"ERROR: (AuthorizationFailed) The client does not have authorization to perform action",
		"ERROR: AADSTS530003: Your device is required to be managed to access this resource.",
		"ERROR: (ResourceNotFound) The Resource 'LAB-VM01' was not found.",
		"ERROR: unrecognized arguments: --bogus",
		"",
	}
	for _, s := range transient {
		if !isTransientAZError(s) {
			t.Errorf("must be retried: %q", s)
		}
	}
	for _, s := range permanent {
		if isTransientAZError(s) {
			t.Errorf("must not be retried: %q", s)
		}
	}
}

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
	c := NewClient(nativeTestSub, quietLogger())
	c.azExec = func(args []string) ([]byte, string, error) {
		line := strings.Join(args, " ")
		sent = append(sent, line)
		if !strings.Contains(line, "--registry labacr01") {
			return nil, "ERROR: the following arguments are required: --registry/-r", errors.New("exit status 2")
		}
		return []byte(`[{"id":"` + reg + `/replications/westeurope","name":"westeurope","location":"westeurope","provisioningState":"Succeeded"},` +
			`{"id":"` + reg + `/replications/northeurope","name":"northeurope","location":"northeurope","provisioningState":"Succeeded","zoneRedundancy":"Enabled"}]`), "", nil
	}
	regs := []ContainerRegistry{{ID: reg, Name: "labacr01", ResourceGroup: "LAB-RG", Location: "westeurope"}}
	c.collectACRReplications(regs)
	if len(sent) != 1 || !strings.HasPrefix(sent[0], "acr replication list --registry labacr01 --resource-group LAB-RG") {
		t.Fatalf("az commands: %q", sent)
	}
	if len(regs[0].Replications) != 1 || regs[0].Replications[0].Location != "northeurope" {
		t.Errorf("replications outside the home region: %+v", regs[0].Replications)
	}
}
