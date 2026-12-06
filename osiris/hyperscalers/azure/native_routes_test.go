// native_routes_test.go - Tests for the native effective route table
// read (long-running ARM action) of the OSIRIS JSON Microsoft Azure
// producer hybrid acquisition backend.
package azure

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// effectiveRouteServer fakes ARM for three network interfaces:
// LAB-NIC01 is not attached to a running virtual machine (400),
// LAB-NIC02 answers as a long-running operation (202, one running
// poll, then the result from the Location URL) and LAB-NIC03 answers
// at once (200). status, when set, is the answer to every request.
func effectiveRouteServer(t *testing.T, status int, reqs *[]string) *httptest.Server {
	t.Helper()
	nic := "/subscriptions/" + nativeTestSub + "/resourceGroups/LAB-RG/providers/Microsoft.Network/networkInterfaces/"
	route := func(prefix string) string {
		return `{"value":[{"name":"LAB-UDR01","source":"User","state":"Active","addressPrefix":["` + prefix +
			`"],"nextHopIpAddress":["192.0.2.4"],"nextHopType":"VirtualAppliance","disableBgpRoutePropagation":false}],"nextLink":null}`
	}
	var mu sync.Mutex
	polls := 0
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*reqs = append(*reqs, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if status != 0 {
			w.WriteHeader(status)
			io.WriteString(w, `{"error":{"code":"AuthorizationFailed","message":"denied"}}`)
			return
		}
		if r.Method == http.MethodPost {
			if v := r.URL.Query().Get("api-version"); v != "2022-01-01" {
				t.Errorf("effective route table api-version %q", v)
			}
		}
		switch r.Method + " " + r.URL.Path {
		case "POST " + nic + "LAB-NIC01/effectiveRouteTable":
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":{"code":"NicMustBeAttachedToRunningVm","message":"not attached"}}`)
		case "POST " + nic + "LAB-NIC02/effectiveRouteTable":
			w.Header().Set("Location", srv.URL+"/subscriptions/"+nativeTestSub+"/providers/Microsoft.Network/locations/westeurope/operationResults/op1?api-version=2022-01-01")
			w.WriteHeader(http.StatusAccepted)
		case "GET /subscriptions/" + nativeTestSub + "/providers/Microsoft.Network/locations/westeurope/operationResults/op1":
			mu.Lock()
			polls++
			running := polls == 1
			mu.Unlock()
			if running {
				w.WriteHeader(http.StatusAccepted)
				return
			}
			io.WriteString(w, route("198.51.100.0/24"))
		case "POST " + nic + "LAB-NIC03/effectiveRouteTable":
			io.WriteString(w, route("203.0.113.0/24"))
		default:
			t.Errorf("unexpected ARM request %s %s", r.Method, r.URL.RequestURI())
			http.NotFound(w, r)
		}
	}))
	return srv
}

// effectiveRouteClient is a hybrid client on srv that fails the test
// when it calls the Azure CLI.
func effectiveRouteClient(t *testing.T, srv *httptest.Server) (*Client, *nativeBackend) {
	t.Helper()
	old := armPollFrequency
	armPollFrequency = time.Millisecond
	t.Cleanup(func() { armPollFrequency = old })
	n := newNativeBackend(testTransport(t, srv), quietLogger())
	c := NewClient(nativeTestSub, quietLogger())
	c.armSubscriptionID = nativeTestSub
	c.native = n
	c.azExec = func(args []string) ([]byte, string, error) {
		t.Errorf("az called: %v", args)
		return nil, "", io.EOF
	}
	return c, n
}

func labNICs() []NetworkInterface {
	return []NetworkInterface{
		{Name: "LAB-NIC01", ResourceGroup: "LAB-RG"},
		{Name: "LAB-NIC02", ResourceGroup: "LAB-RG"},
		{Name: "LAB-NIC03", ResourceGroup: "LAB-RG"},
	}
}

func TestHybridEffectiveRoutes(t *testing.T) {
	var reqs []string
	srv := effectiveRouteServer(t, 0, &reqs)
	defer srv.Close()
	c, n := effectiveRouteClient(t, srv)

	nics := labNICs()
	c.collectEffectiveRoutes(nics)
	if len(nics[0].EffectiveRoutes) != 0 {
		t.Errorf("routes for a NIC not attached to a running VM: %+v", nics[0].EffectiveRoutes)
	}
	for i, prefix := range map[int]string{1: "198.51.100.0/24", 2: "203.0.113.0/24"} {
		r := nics[i].EffectiveRoutes
		if len(r) != 1 || len(r[0].AddressPrefix) != 1 || r[0].AddressPrefix[0] != prefix || r[0].NextHopType != "VirtualAppliance" ||
			r[0].Source != "User" || len(r[0].NextHopIPAddress) != 1 {
			t.Errorf("%s routes %+v, want one route to %s", nics[i].Name, r, prefix)
		}
	}
	polls := 0
	for _, r := range reqs {
		if strings.HasPrefix(r, "GET ") && strings.HasSuffix(r, "/operationResults/op1") {
			polls++
		}
	}
	if polls != 2 || len(reqs) != 5 {
		t.Errorf("requests %v, want 3 actions and 2 polls of the running operation", reqs)
	}
	s := n.stats[effectiveRoutesCommand]
	if s == nil || s.calls != 3 || s.items != 2 || s.failed != 1 || s.errors["400/NicMustBeAttachedToRunningVm"] != 1 {
		t.Errorf("stats %+v", s)
	}
}

func TestHybridEffectiveRoutesWithoutPermission(t *testing.T) {
	var reqs []string
	srv := effectiveRouteServer(t, http.StatusForbidden, &reqs)
	defer srv.Close()
	c, n := effectiveRouteClient(t, srv)

	nics := labNICs()
	c.collectEffectiveRoutes(nics)
	if len(reqs) != 1 {
		t.Errorf("requests %v, want collection to stop after the first denial", reqs)
	}
	for _, nic := range nics {
		if len(nic.EffectiveRoutes) != 0 {
			t.Errorf("routes without permission: %+v", nic)
		}
	}
	if s := n.stats[effectiveRoutesCommand]; s == nil || s.errors["403/AuthorizationFailed"] != 1 {
		t.Errorf("denial not counted: %+v", s)
	}
}

func TestPostActionRejectsForeignPollingURL(t *testing.T) {
	var foreign []string
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		foreign = append(foreign, r.URL.Path)
	}))
	defer other.Close()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", other.URL+"/operationResults/op1")
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	c, _ := effectiveRouteClient(t, srv)
	_, _, err := c.execShow("network nic show-effective-route-table --name LAB-NIC02 --resource-group LAB-RG")
	if err == nil || !strings.Contains(err.Error(), "not the ARM endpoint") {
		t.Errorf("err = %v, want the polling URL rejected", err)
	}
	if len(foreign) != 0 {
		t.Errorf("request sent to another host: %v", foreign)
	}
}

func TestServeEffectiveRoutesLeavesOtherFlags(t *testing.T) {
	n := newNativeBackend(nil, quietLogger())
	for _, cmd := range []string{
		"network nic show-effective-route-table --name LAB-NIC01",
		"network nic show-effective-route-table --ids /subscriptions/" + nativeTestSub,
		"network nic show-effective-route-table --name LAB-NIC01 --resource-group LAB-RG --no-wait true",
	} {
		if _, handled, _ := n.effectiveRoutes(cmd, nativeTestSub); handled {
			t.Errorf("%q handled", cmd)
		}
	}
}
