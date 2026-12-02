// transform_test.go - Unit tests for mapping rules: the status truth
// table (offline never becomes degraded, unknown never becomes
// active), presence-aware properties, the unmanaged-neighbor MAC
// decoder, neighbor resolution (reciprocal merge, parallel links,
// one-sided reports, self reports) and identity scoping.

package arubacentral

import (
	"strings"
	"testing"

	"go.osirisjson.org/producers/pkg/sdk"
)

func TestStatusTruthTable(t *testing.T) {
	m := &mapper{}
	cases := []struct {
		status, config string
		hwPoor         bool
		want           string
	}{
		{"ONLINE", "", false, "active"},
		{"ONLINE", "Out-of-sync", false, "degraded"},
		{"OFFLINE", "Failed", true, "inactive"},
		{"", "Out-of-sync", true, "unknown"},
		{"Maintenance", "", false, "unknown"},
	}
	for _, c := range cases {
		r, _ := m.TransformSwitch(Switch{SerialNumber: "TST0000001", Status: c.status})
		m.EnrichConfigHealth(&r, &ConfigHealthSummary{ConfigStatus: c.config}, nil)
		if c.hwPoor {
			EnrichSwitchHardware(&r, SwitchHardware{CPU: SwitchHealthStatus{Health: "Poor"}})
		}
		if r.Status != c.want {
			t.Errorf("status %q config %q hw %v = %q, want %q", c.status, c.config, c.hwPoor, r.Status, c.want)
		}
	}
}

func TestPresenceAwareProperties(t *testing.T) {
	m := &mapper{}
	zero := 0
	r, _ := m.TransformAccessPoint(AccessPoint{SerialNumber: "TST0000011", ClientCount: &zero})
	if v, ok := r.Properties["client_count"]; !ok || v != 0 {
		t.Errorf("reported zero dropped: %v", r.Properties)
	}
	if _, ok := r.Properties["wlan_count"]; ok {
		t.Error("absent field emitted")
	}
	site, _ := m.TransformSite(Site{ScopeID: "1001"})
	if site.Status != "unknown" {
		t.Errorf("site without health = %q, want unknown", site.Status)
	}
}

func TestUnmanagedDeviceMAC(t *testing.T) {
	if got := unmanagedDeviceMAC("tpd_" + "00005e005399"); got != "00:00:5e:00:53:99" {
		t.Errorf("got %q", got)
	}
	for _, bad := range []string{"TST0000001", "tpd_" + strings.Repeat("0", 11), "tpd_" + strings.Repeat("z", 12)} {
		if got := unmanagedDeviceMAC(bad); got != "" {
			t.Errorf("unmanagedDeviceMAC(%q) = %q", bad, got)
		}
	}
}

func TestResolveNeighbors(t *testing.T) {
	m := &mapper{}
	inSite := func(s string) bool { return s == "TST0000001" || s == "TST0000002" }
	ports := newInterfaceIndex()
	for _, s := range []string{"TST0000001", "TST0000002"} {
		for _, p := range []string{"1/1/1", "1/1/2"} {
			ports.add(s, p, m.id(s, "interface", p))
		}
	}
	obs := []neighborObservation{
		{LocalSerial: "TST0000001", LocalPort: "1/1/1", RemoteSerial: "TST0000002", RemotePort: "1/1/1"},
		{LocalSerial: "TST0000002", LocalPort: "1/1/1", RemoteSerial: "TST0000001", RemotePort: "1/1/1"},
		{LocalSerial: "TST0000002", LocalPort: "1/1/2", RemoteSerial: "TST0000001", RemotePort: "1/1/2"},
		// One-sided report of a link the other side reported fully.
		{LocalSerial: "TST0000001", LocalPort: "1/1/2", RemoteSerial: "TST0000002"},
		{LocalSerial: "TST0000001", LocalPort: "1/1/1", RemoteSerial: "TST0000001", RemotePort: "1/1/1"},
		{LocalSerial: "TST0000002", LocalPort: "1/1/3", RemoteSerial: "TST0000099", RemoteName: "FAKE-REMOTE", RemoteType: "Switch"},
	}
	got := m.resolveNeighbors(obs, inSite, ports)
	if len(got.Connections) != 3 || got.Self != 1 || len(got.Stubs) != 1 {
		t.Fatalf("connections %d self %d stubs %d", len(got.Connections), got.Self, len(got.Stubs))
	}
	if got.Stubs[0].Name != "FAKE-REMOTE" || got.Stubs[0].Status != "unknown" {
		t.Errorf("stub = %+v", got.Stubs[0])
	}
	// Reversing the observations yields the same connections.
	rev := make([]neighborObservation, len(obs))
	for i := range obs {
		rev[i] = obs[len(obs)-1-i]
	}
	again := m.resolveNeighbors(rev, inSite, ports)
	for i := range got.Connections {
		if got.Connections[i].ID != again.Connections[i].ID || got.Connections[i].Source != again.Connections[i].Source {
			t.Errorf("order-dependent link %d", i)
		}
	}
}

func TestIdentityScoping(t *testing.T) {
	plain, scoped := &mapper{}, &mapper{sourceID: "corp-eu"}
	if plain.deviceID("TST0000001") != "hpe.arubacentral::TST0000001" {
		t.Errorf("0.1.0-compatible device ID changed: %s", plain.deviceID("TST0000001"))
	}
	if plain.id("TST0000001", "interface", "1/1/1") != "hpe.arubacentral::TST0000001/interface/1/1/1" {
		t.Errorf("interface ID = %s", plain.id("TST0000001", "interface", "1/1/1"))
	}
	if scoped.deviceID("TST0000001") != "hpe.arubacentral::corp-eu/TST0000001" {
		t.Errorf("scoped ID = %s", scoped.deviceID("TST0000001"))
	}
	if plain.groupID("network.vlan", "x") == scoped.groupID("network.vlan", "x") {
		t.Error("group ID ignores the source scope")
	}
	if plain.id("wlan", "a|b") == plain.id("wlan", "a") {
		t.Error("reserved characters not escaped")
	}
	_ = sdk.Resource{}
}

func TestWLANCatalogResolution(t *testing.T) {
	m := &mapper{}
	cat := newWLANCatalog([]APWLAN{
		{ID: "w-1", WLANName: "LAB-WLAN"},
		{ID: "w-2", WLANName: "TEST-SHARED"},
		{ID: "w-3", WLANName: "TEST-SHARED"},
	}, true)
	if id, _, reason := cat.resolve(m, "w-1", "LAB-WLAN-RENAMED"); reason != "" || id != m.id("wlan", "w-1") {
		t.Errorf("native ID did not win over the name: %q %q", id, reason)
	}
	if id, _, reason := cat.resolve(m, "", "LAB-WLAN"); reason != "" || id != m.id("wlan", "w-1") {
		t.Errorf("unique name did not resolve: %q %q", id, reason)
	}
	if _, _, reason := cat.resolve(m, "", "TEST-SHARED"); reason != wlanUnresolvedAmbiguous {
		t.Errorf("shared name resolved: %q", reason)
	}
	if _, _, reason := cat.resolve(m, "", "TEST-UNKNOWN"); reason != wlanUnresolvedUnknown {
		t.Errorf("unknown name resolved: %q", reason)
	}
	offline := newWLANCatalog(nil, false)
	if id, _, reason := offline.resolve(m, "", "LAB-WLAN"); reason != "" || id != m.id("wlan-name", "LAB-WLAN") {
		t.Errorf("fallback without account list = %q %q", id, reason)
	}
}

func TestExpandPortNames(t *testing.T) {
	got := expandPortNames([]string{"1/1/1-1/1/3", "2/1/51", "1/1/9-2/1/10", "lag1", "Unassigned", "1/1/5-1/1/4"})
	want := []string{"1/1/1", "1/1/2", "1/1/3", "2/1/51", "1/1/9-2/1/10", "lag1", "Unassigned", "1/1/5-1/1/4"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("got %v", got)
	}
}

func TestSplitPortRefs(t *testing.T) {
	ports, lags := splitPortRefs([]string{"1/1/1-1/1/2", "lag10", "Unassigned", "lag1-lag3", "LAG2", "2/1/5"})
	if strings.Join(ports, ",") != "1/1/1-1/1/2,2/1/5" {
		t.Errorf("ports = %v", ports)
	}
	if strings.Join(lags, ",") != "lag1,lag2,lag3,lag10" {
		t.Errorf("lags = %v", lags)
	}
}
