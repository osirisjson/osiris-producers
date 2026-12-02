// golden_test.go - Source-to-golden contract tests for the HPE Aruba
// Networking Central OSIRIS JSON producer.
//
// Each scenario under
// testdata/osiris/network/hpe/arubacentral/<scenario>/api mirrors the
// API paths it answers: <path>.json is a 200 response, an empty
// <path>.<code> file is that HTTP status and any other path answers
// 404. The real client and collector replay a scenario with a fixed
// clock, each site's document is compared byte for byte with
// purpose/<site>/golden_<purpose>.json. The same scenario replayed with
// every list in reverse order must produce identical bytes, except with
// raw export: raw items keep the vendor's response order by design and
// are outside the byte-stability profile. Semantic assertions then
// check the graph contract independently of the golden bytes.
//
// Regenerate goldens with OSIRIS_UPDATE_GOLDEN=1 and validate them with
// scripts/validate_golden.sh before review.

package arubacentral

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.osirisjson.org/producers/pkg/sdk"
	"go.osirisjson.org/producers/pkg/testharness"
)

const goldenRoot = "../../../../testdata/osiris/network/hpe/arubacentral"

// fixtureAPI serves a scenario's api directory. With reverse set,
// every "items" array and top-level array is served in reverse order.
type fixtureAPI struct {
	t       *testing.T
	dir     string
	reverse bool
	paths   []string
}

func (f *fixtureAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		f.t.Errorf("non-GET request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	f.paths = append(f.paths, r.URL.Path)
	// The request path is confined to the scenario directory: a path
	// that is not local is rejected and every read goes through an
	// os.Root, which refuses to resolve outside it.
	rel := filepath.FromSlash(strings.TrimPrefix(r.URL.Path, "/"))
	if !filepath.IsLocal(rel) {
		f.t.Errorf("request path %q leaves the fixture directory", r.URL.Path)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	root, err := os.OpenRoot(f.dir)
	if err != nil {
		f.t.Errorf("open fixture directory: %v", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	defer root.Close()
	for _, code := range []int{403, 404, 500, 429} {
		if _, err := root.Stat(rel + "." + strconv.Itoa(code)); err == nil {
			w.WriteHeader(code)
			return
		}
	}
	data, err := root.ReadFile(rel + ".json")
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if f.reverse {
		data = reverseJSON(f.t, data)
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

func reverseJSON(t *testing.T, data []byte) []byte {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	switch x := v.(type) {
	case []any:
		slices.Reverse(x)
	case map[string]any:
		if it, ok := x["items"].([]any); ok {
			slices.Reverse(it)
		}
	}
	out, _ := json.Marshal(v)
	return out
}

// runScenario collects every site of a scenario and returns the
// documents and results keyed by site ID.
func runScenario(t *testing.T, scenario, purpose string, raw, reverse bool, sourceID string) (map[string]*sdk.Document, map[string]*siteResult) {
	t.Helper()
	api := &fixtureAPI{t: t, dir: filepath.Join(goldenRoot, scenario, "api"), reverse: reverse}
	client := testClient(api)
	cfg := &Config{Purpose: purpose, IncludeRawBody: raw, SafeFailureMode: sdk.FailClosed, Cluster: "eucentral3", SourceID: sourceID}
	sites, err := client.ListSites(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Sites = allSiteRefs(sites)
	p := NewProducer(cfg, client)
	docs := map[string]*sdk.Document{}
	results := map[string]*siteResult{}
	for _, s := range cfg.Sites {
		ctx := testharness.NewTestContext(t, testharness.WithConfig(&sdk.ProducerConfig{SafeFailureMode: sdk.FailClosed, Purpose: purpose}))
		doc, res := p.collectSite(context.Background(), ctx, s)
		docs[s.ID], results[s.ID] = doc, res
	}
	return docs, results
}

func slugName(s string) string { return strings.ToLower(strings.ReplaceAll(s, "-", "_")) }

func TestGoldenScenarios(t *testing.T) {
	cases := []struct {
		scenario, purpose, suffix string
		raw                       bool
	}{
		{"lab_campus", "documentation", "documentation", false},
		{"lab_campus", "audit", "audit", false},
		{"lab_campus", "audit", "audit_raw", true},
		{"partial_permissions", "documentation", "documentation", false},
	}
	for _, tc := range cases {
		t.Run(tc.scenario+"/"+tc.suffix, func(t *testing.T) {
			docs, results := runScenario(t, tc.scenario, tc.purpose, tc.raw, false, "")
			rdocs, _ := runScenario(t, tc.scenario, tc.purpose, tc.raw, true, "")
			for id, doc := range docs {
				name := slugName(results[id].SiteName)
				if doc == nil {
					t.Fatalf("site %s failed: %s", name, results[id].Fatal)
				}
				testharness.AssertGolden(t, doc, filepath.Join(goldenRoot, tc.scenario, "purpose", name, "golden_"+tc.suffix+".json"))
				if tc.raw {
					continue
				}
				a, _ := sdk.MarshalDocument(doc)
				b, _ := sdk.MarshalDocument(rdocs[id])
				if !bytes.Equal(a, b) {
					t.Errorf("site %s: output depends on response order", name)
				}
			}
		})
	}
}

// index helpers for semantic assertions.
type docIndex struct {
	res   map[string]sdk.Resource
	conns []sdk.Connection
	grps  map[string]sdk.Group
}

func indexDoc(doc *sdk.Document) docIndex {
	x := docIndex{res: map[string]sdk.Resource{}, grps: map[string]sdk.Group{}, conns: doc.Topology.Connections}
	for _, r := range doc.Topology.Resources {
		x.res[r.ID] = r
	}
	for _, g := range doc.Topology.Groups {
		x.grps[g.ID] = g
	}
	return x
}

func (x docIndex) connsOfType(t string) []sdk.Connection {
	var out []sdk.Connection
	for _, c := range x.conns {
		if c.Type == t {
			out = append(out, c)
		}
	}
	return out
}

func (x docIndex) groupsOfType(t string) []sdk.Group {
	var out []sdk.Group
	for _, g := range x.grps {
		if g.Type == t {
			out = append(out, g)
		}
	}
	return out
}

func TestContractLabCampus(t *testing.T) {
	docs, results := runScenario(t, "lab_campus", "documentation", false, false, "")
	m := &mapper{}
	mxp := indexDoc(docs["1001"])

	t.Run("managed AP keeps its record although seen first as a neighbor", func(t *testing.T) {
		ap := mxp.res[m.deviceID("TST0000011")]
		if ap.Type != "osiris.hpe.arubacentral.accesspoint" || ap.Status != "active" || ap.Provider.Model != "TEST-AP-635" {
			t.Errorf("AP = %+v", ap)
		}
	})
	t.Run("provider type and model are distinct", func(t *testing.T) {
		sw := mxp.res[m.deviceID("TST0000004")]
		if sw.Provider.Type != "SWITCH" || sw.Provider.Model != "TEST-6300M" || sw.Provider.Name != providerName {
			t.Errorf("provider = %+v", sw.Provider)
		}
	})
	t.Run("parallel reciprocal links stay distinct", func(t *testing.T) {
		n := 0
		for _, c := range mxp.connsOfType("network") {
			if c.Properties["relation"] == "neighbor" && strings.Contains(c.Source, "TST0000004/interface/") && strings.Contains(c.Target, "TST0000005/interface/") {
				n++
				if c.Properties["observations"] != 2 {
					t.Errorf("link %s merged %v observations, want 2", c.Name, c.Properties["observations"])
				}
			}
		}
		if n != 2 {
			t.Errorf("VSX pair links = %d, want 2", n)
		}
	})
	t.Run("one VSX connection with canonical orientation", func(t *testing.T) {
		v := mxp.connsOfType(vsxConnectionType)
		if len(v) != 1 || v[0].Properties["source_role"] != "primary" {
			t.Fatalf("vsx = %+v", v)
		}
	})
	t.Run("no self edges and self neighbor reported", func(t *testing.T) {
		for _, c := range mxp.conns {
			if c.Source == c.Target {
				t.Errorf("self edge %s", c.ID)
			}
		}
		found := false
		for _, o := range results["1001"].omissionList() {
			if strings.Contains(o.Reason, "own neighbor") {
				found = true
			}
		}
		if !found {
			t.Error("self neighbor observation not reported")
		}
	})
	t.Run("stack members own their ports without cross-wiring", func(t *testing.T) {
		a, b := m.id("TST0000001", "interface", "1/1/1"), m.id("TST0000002", "interface", "1/1/1")
		if _, ok := mxp.res[a]; !ok {
			t.Fatal("conductor port missing")
		}
		if _, ok := mxp.res[b]; !ok {
			t.Fatal("member port with reused label missing")
		}
		stacks := mxp.groupsOfType("osiris.hpe.arubacentral.stack")
		if len(stacks) != 1 || len(stacks[0].Members) != 3 {
			t.Errorf("stacks = %+v", stacks)
		}
	})
	t.Run("offline member stays inactive despite hardware fault", func(t *testing.T) {
		if s := mxp.res[m.deviceID("TST0000003")].Status; s != "inactive" {
			t.Errorf("status = %q", s)
		}
		if s := mxp.res[m.deviceID("TST0000001")].Status; s != "degraded" {
			t.Errorf("conductor with a failed fan = %q, want degraded", s)
		}
	})
	t.Run("site closure excludes foreign wireless and devices", func(t *testing.T) {
		for id, r := range mxp.res {
			if strings.Contains(id, "TST0000031") || strings.Contains(id, "TST0000041") || r.Name == "TEST-GUEST" || r.Name == "TEST-UNUSED" {
				t.Errorf("foreign object %s in MXP", id)
			}
		}
		if _, ok := mxp.res[m.id("wlan", "w-1")]; !ok {
			t.Error("broadcast WLAN missing")
		}
		for _, g := range mxp.groupsOfType("logical.devicegroup") {
			if g.Name == "LAB-GROUP-UNUSED" {
				t.Error("device group without a site member exported")
			}
		}
	})
	t.Run("tunnel resolves to the managed gateway and IDs stay distinct", func(t *testing.T) {
		tun := mxp.connsOfType(tunnelConnectionType)
		if len(tun) != 3 {
			t.Fatalf("tunnels = %d, want 3", len(tun))
		}
		toGW := 0
		for _, c := range tun {
			if c.Target == m.deviceID("TST0000021") {
				toGW++
			}
		}
		if toGW != 1 {
			t.Errorf("tunnels to the managed gateway = %d", toGW)
		}
	})
	t.Run("uplinks are local interfaces", func(t *testing.T) {
		for id, r := range mxp.res {
			if r.Type == "osiris.hpe.arubacentral.uplinkendpoint" {
				t.Errorf("invented uplink endpoint %s", id)
			}
		}
		if p := mxp.res[m.id("TST0000021", "port", "GE0/0/1")]; p.Properties["role"] != "uplink" {
			t.Errorf("uplink port not marked: %+v", p.Properties)
		}
		if _, ok := mxp.res[m.id("TST0000021", "uplink", "LAB-CELL0")]; !ok {
			t.Error("uplink without a port not modeled locally")
		}
	})
	t.Run("documentation clients hide host names", func(t *testing.T) {
		c := mxp.res[m.id("client", "00:00:5e:00:53:c1")]
		if c.Name != "00:00:5e:00:53:c1" || c.Properties["host_name"] != nil {
			t.Errorf("client = %+v", c)
		}
	})
	t.Run("every group member and endpoint resolves", func(t *testing.T) {
		for _, c := range mxp.conns {
			if _, ok := mxp.res[c.Source]; !ok {
				t.Errorf("dangling source %s", c.Source)
			}
			if _, ok := mxp.res[c.Target]; !ok {
				t.Errorf("dangling target %s", c.Target)
			}
		}
	})
	t.Run("outcomes", func(t *testing.T) {
		if o := results["1001"].Outcome; o != outcomePartial {
			t.Errorf("MXP outcome = %q (omitted records make it partial)", o)
		}
		if o := results["1003"].Outcome; o != outcomeComplete {
			t.Errorf("empty site outcome = %q, want complete", o)
		}
		if docs["1003"] == nil || len(docs["1003"].Topology.Resources) != 1 {
			t.Error("empty site should publish its site resource only")
		}
	})
}

func TestContractSourceIDScopesIdentity(t *testing.T) {
	a, _ := runScenario(t, "lab_campus", "documentation", false, false, "")
	b, _ := runScenario(t, "lab_campus", "documentation", false, false, "tenant-b")
	ids := map[string]bool{}
	for _, r := range a["1001"].Topology.Resources {
		ids[r.ID] = true
	}
	for _, r := range b["1001"].Topology.Resources {
		if ids[r.ID] {
			t.Fatalf("ID %s shared across source scopes", r.ID)
		}
		if r.Provider.System != "tenant-b" {
			t.Errorf("provider.system = %q", r.Provider.System)
		}
	}
	if len(a["1001"].Topology.Groups) == 0 || a["1001"].Topology.Groups[0].ID == b["1001"].Topology.Groups[0].ID {
		t.Error("group IDs not scoped by source")
	}
}

func TestContractPartialPermissions(t *testing.T) {
	docs, results := runScenario(t, "partial_permissions", "documentation", false, false, "")
	res := results["1001"]
	if res.Outcome != outcomePartial || docs["1001"] == nil {
		t.Fatalf("outcome = %q", res.Outcome)
	}
	want := []string{epClients, epGateways, epSwitchHardware}
	if got := res.incompleteEndpoints(); !slices.Equal(got, want) {
		t.Errorf("incomplete = %v, want %v", got, want)
	}
	if d := docs["1001"].Metadata.Scope.Description; !strings.Contains(d, "partial") || !strings.Contains(d, epGateways) {
		t.Errorf("description = %q", d)
	}
}

func TestContractNoStubWhenSwitchListFails(t *testing.T) {
	api := newFakeAPI(t)
	api.json(epSites, items(`{"scopeId":"1001","scopeName":"MXP"}`))
	api.status(epSwitches, http.StatusForbidden)
	client := testClient(api)
	p := NewProducer(&Config{Purpose: "documentation", SafeFailureMode: sdk.FailClosed, Sites: []SiteRef{{ID: "1001", Name: "MXP"}}}, client)
	doc, res := p.collectSite(context.Background(), testharness.NewTestContext(t), SiteRef{ID: "1001", Name: "MXP"})
	if doc != nil || res.Outcome != outcomeFailed {
		t.Fatalf("doc = %v, outcome = %q", doc != nil, res.Outcome)
	}
}
