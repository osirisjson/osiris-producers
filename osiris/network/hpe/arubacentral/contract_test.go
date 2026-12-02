// contract_test.go - Release contract tests for the HPE Aruba
// Networking Central OSIRIS JSON producer: end-to-end secret handling
// in both safe-failure modes (raw export included), the classification
// of 404 answers from offline devices and compatibility with precedent
// 0.1.0 identifiers (the families whose IDs are unchanged are
// recomputed with the 0.1.0 formulas and must be present).

package arubacentral

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"go.osirisjson.org/producers/pkg/sdk"
	"go.osirisjson.org/producers/pkg/testharness"
)

// secretAPI is a one-site account whose switch record carries
// placeholder credentials in its raw payload and a bearer-shaped name.
func secretAPI(t *testing.T) *fakeAPI {
	api := newFakeAPI(t)
	api.json(epSites, items(`{"scopeId":"1001","scopeName":"MXP"}`))
	api.json(epSwitches, `{"items":[{"serialNumber":"TST0000001","siteId":"1001","status":"ONLINE","deviceName":"Bearer abcdefgh12345678","mgmt":{"password":"changeme","nested":[{"api_key":"changeme"}]}}]}`)
	api.json(epAPs, `{"items":[]}`)
	api.json(epGateways, `{"items":[]}`)
	return api
}

func collectOne(t *testing.T, api *fakeAPI, cfg *Config) (*sdk.Document, *siteResult) {
	t.Helper()
	cfg.Sites = []SiteRef{{ID: "1001", Name: "MXP"}}
	p := NewProducer(cfg, testClient(api))
	ctx := testharness.NewTestContext(t, testharness.WithConfig(&sdk.ProducerConfig{SafeFailureMode: cfg.SafeFailureMode, Purpose: cfg.Purpose}))
	return p.collectSite(context.Background(), ctx, cfg.Sites[0])
}

func TestSecretsFailClosedRejectsSite(t *testing.T) {
	doc, res := collectOne(t, secretAPI(t), &Config{Purpose: "audit", IncludeRawBody: true, SafeFailureMode: sdk.FailClosed})
	if doc != nil || res.Outcome != outcomeFailed {
		t.Fatalf("fail-closed published a document with secrets (outcome %q)", res.Outcome)
	}
	if strings.Contains(res.Fatal, "changeme") || strings.Contains(res.Fatal, "abcdefgh") {
		t.Errorf("failure reason echoes a secret: %q", res.Fatal)
	}
}

func TestSecretsLogAndRedactNeverExports(t *testing.T) {
	doc, res := collectOne(t, secretAPI(t), &Config{Purpose: "audit", IncludeRawBody: true, SafeFailureMode: sdk.LogAndRedact})
	if doc == nil {
		t.Fatalf("log-and-redact failed the site: %s", res.Fatal)
	}
	data, err := sdk.MarshalDocument(doc)
	if err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{"changeme", "abcdefgh12345678"} {
		if strings.Contains(string(data), leaked) {
			t.Errorf("serialized document contains %q", leaked)
		}
	}
	if !strings.Contains(string(data), sdk.RedactedValue) {
		t.Error("no value was redacted")
	}
	if err := sdk.VerifyNoSecrets(doc); err != nil {
		t.Errorf("final scan: %v", err)
	}
}

func TestOfflineDeviceNotFoundIsClassified(t *testing.T) {
	api := newFakeAPI(t)
	api.json(epSites, items(`{"scopeId":"1001","scopeName":"MXP"}`))
	api.json(epSwitches, `{"items":[{"serialNumber":"TST0000001","siteId":"1001","status":"OFFLINE"},{"serialNumber":"TST0000002","siteId":"1001","status":"ONLINE"}]}`)
	api.json(epAPs, `{"items":[]}`)
	api.json(epGateways, `{"items":[]}`)
	_, res := collectOne(t, api, &Config{Purpose: "documentation", SafeFailureMode: sdk.FailClosed})
	if res.Outcome != outcomePartial {
		t.Fatalf("outcome = %q, want partial", res.Outcome)
	}
	for _, e := range res.endpointList() {
		if e.Endpoint != epSwitchInterfaces {
			continue
		}
		if e.Errors["not_found_device_offline"] != 1 || e.Errors["not_found"] != 1 {
			t.Errorf("interface errors = %v, want one offline and one plain not_found", e.Errors)
		}
		return
	}
	t.Fatal("interfaces endpoint not recorded")
}

// TestCompatibilityWith010 recomputes the 0.1.0 identifier formulas for
// the families whose identity is unchanged in 0.2.0 (without a source
// ID) and requires each to be present: devices, switch interfaces, AP
// and gateway ports, radios, sites, clients, site groups, VLAN, LAG and
// device groups. The families re-keyed on purpose (WLANs by native ID,
// neighbor links by port pair, VSX by canonical orientation, tunnels by
// destination MAC/IP, uplinks as local interfaces, BSSIDs by normalized
// MAC) are listed in the producer CHANGELOG migration notes.
func TestCompatibilityWith010(t *testing.T) {
	docs, _ := runScenario(t, "lab_campus", "documentation", false, false, "")
	mxp := indexDoc(docs["1001"])
	legacy := func(native string) string { return "hpe.arubacentral::" + native }
	resources := []string{
		legacy("TST0000001"),
		legacy("TST0000011"),
		legacy("TST0000021"),
		legacy("TST0000001/interface/1/1/1"),
		legacy("TST0000002/interface/2/1/1"),
		legacy("TST0000011/port/eth0"),
		legacy("TST0000021/port/GE0/0/0"),
		legacy("TST0000011/radio/1"),
		legacy("site/1001"),
		legacy("client/00:00:5e:00:53:c1"),
	}
	for _, id := range resources {
		if _, ok := mxp.res[id]; !ok {
			t.Errorf("0.1.0 resource ID %s missing", id)
		}
	}
	groups := []sdk.GroupIDInput{
		{Type: "logical.site", BoundaryToken: "1001"},
		{Type: "network.vlan", BoundaryToken: fmt.Sprintf("%s|vlan-%s", "TST0000001", "10")},
		{Type: "network.vlan", BoundaryToken: fmt.Sprintf("%s|vlan-%d", "TST0000021", 10)},
		{Type: "osiris.hpe.arubacentral.lag", BoundaryToken: "TST0000001|lag-lag1"},
		{Type: "logical.devicegroup", BoundaryToken: "LAB-GROUP-AP"},
	}
	for _, in := range groups {
		if _, ok := mxp.grps[sdk.GroupID(in)]; !ok {
			t.Errorf("0.1.0 group ID for %s %q missing", in.Type, in.BoundaryToken)
		}
	}
}

func TestUnauthorizedEndpointDoesNotFailSecretScan(t *testing.T) {
	api := newFakeAPI(t)
	api.json(epSites, items(`{"scopeId":"1001","scopeName":"MXP"}`))
	api.json(epSwitches, `{"items":[{"serialNumber":"TST0000001","siteId":"1001","status":"ONLINE","deployment":"Standalone"}]}`)
	api.json(epAPs, `{"items":[]}`)
	api.json(epGateways, `{"items":[]}`)
	api.routes[expandPath(epSwitchHardware, "TST0000001")] = func(*http.Request) (int, string) { return http.StatusUnauthorized, `{}` }
	doc, res := collectOne(t, api, &Config{Purpose: "documentation", SafeFailureMode: sdk.FailClosed})
	if doc == nil || res.Outcome != outcomePartial {
		t.Fatalf("doc = %v, outcome %q (%s)", doc != nil, res.Outcome, res.Fatal)
	}
}

func TestConfigHealthGateIsPerDeviceType(t *testing.T) {
	api := newFakeAPI(t)
	api.json(epSites, items(`{"scopeId":"1001","scopeName":"MXP"}`))
	var sws []string
	for i := 1; i <= 4; i++ {
		sws = append(sws, fmt.Sprintf(`{"serialNumber":"TST000000%d","siteId":"1001","status":"ONLINE","deployment":"Standalone"}`, i))
	}
	api.json(epSwitches, `{"items":[`+strings.Join(sws, ",")+`]}`)
	api.json(epAPs, `{"items":[{"serialNumber":"TST0000011","siteId":"1001","status":"ONLINE"}]}`)
	api.json(epGateways, `{"items":[]}`)
	api.json(expandPath(epConfigHealthSum, "TST0000011"), `{"configStatus":"Up-to-date"}`)
	api.json(expandPath(epConfigHealthIssue, "TST0000011"), `{}`)
	doc, _ := collectOne(t, api, &Config{Purpose: "documentation", SafeFailureMode: sdk.FailClosed})
	if api.count(expandPath(epConfigHealthSum, "TST0000004")) != 0 {
		t.Error("gate did not close after three switch 404s")
	}
	ap := indexDoc(doc).res[(&mapper{}).deviceID("TST0000011")]
	if ap.Properties["config_status"] != "Up-to-date" {
		t.Errorf("switch 404s closed the gate for access points: %v", ap.Properties)
	}
}
