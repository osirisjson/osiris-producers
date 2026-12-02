// sites_select_test.go - Tests for site selection and cluster
// detection: selectors by site ID or unique name, ambiguous names
// rejected, interactive picks, output slugs that can never form a dot
// segment and cluster probes that reject ambiguity.

package arubacentral

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

var testSites = []Site{
	{ScopeID: "1001", ScopeName: "MXP"},
	{ScopeID: "1002", ScopeName: "BRANCH-00"},
	{ScopeID: "1003", ScopeName: "BRANCH-00"},
	{ID: "1004", ScopeName: ".."},
}

func TestResolveSiteSelectors(t *testing.T) {
	got, err := resolveSiteSelectors(testSites, []string{"MXP", "1003", "1001"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "1001" || got[1].ID != "1003" {
		t.Errorf("got %+v", got)
	}
	if _, err := resolveSiteSelectors(testSites, []string{"BRANCH-00"}); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Errorf("ambiguous name err = %v", err)
	}
	if _, err := resolveSiteSelectors(testSites, []string{"OFFICE-00"}); err == nil {
		t.Error("unknown site accepted")
	}
}

func TestSelectSitesInteractive(t *testing.T) {
	got, err := selectSitesInteractive(testSites, strings.NewReader("1,3\n"))
	if err != nil || len(got) != 2 || got[1].ID != "1003" {
		t.Fatalf("got %+v, %v", got, err)
	}
	all, err := selectSitesInteractive(testSites, strings.NewReader("\n"))
	if err != nil || len(all) != 4 {
		t.Fatalf("blank selection = %+v, %v", all, err)
	}
}

func TestParseSiteSelection(t *testing.T) {
	got, err := parseSiteSelection("1,3-4,3", 5)
	if err != nil || len(got) != 3 || got[2] != 3 {
		t.Fatalf("got %v, %v", got, err)
	}
	for _, bad := range []string{"0", "6", "4-2", "x", ""} {
		if _, err := parseSiteSelection(bad, 5); err == nil {
			t.Errorf("parseSiteSelection(%q) accepted", bad)
		}
	}
}

func TestSiteSlugsNeverEscape(t *testing.T) {
	slugs := siteSlugs([]SiteRef{{ID: "1004", Name: ".."}, {ID: "1002", Name: "BRANCH 00"}, {ID: "1003", Name: "BRANCH/00"}, {ID: "1001", Name: ""}})
	if slugs["1004"] != "1004" {
		t.Errorf("dot name slug = %q", slugs["1004"])
	}
	if slugs["1002"] == slugs["1003"] {
		t.Errorf("colliding slugs not disambiguated: %v", slugs)
	}
	if slugs["1001"] != "1001" {
		t.Errorf("empty name slug = %q", slugs["1001"])
	}
	for _, s := range slugs {
		if strings.ContainsAny(s, `/\`) || s == "." || s == ".." {
			t.Errorf("unsafe slug %q", s)
		}
	}
}

func TestDetectClusterAmbiguityAndSingle(t *testing.T) {
	accept := func(hosts ...string) []clusterCandidate {
		var out []clusterCandidate
		for _, h := range []string{"a", "b", "c"} {
			out = append(out, clusterCandidate{cluster: h, baseURL: "https://" + h + ".example.com"})
		}
		_ = hosts
		return out
	}
	run := func(accepting map[string]bool) (string, error) {
		orig := http.DefaultTransport
		defer func() { http.DefaultTransport = orig }()
		http.DefaultTransport = handlerTransport{handlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if accepting[strings.Split(r.Host, ".")[0]] {
				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		})}
		c, _, err := detectClusterAmong(context.Background(), accept(), "test", time.Second)
		return c, err
	}
	if c, err := run(map[string]bool{"b": true}); err != nil || c != "b" {
		t.Errorf("single = %q, %v", c, err)
	}
	if _, err := run(map[string]bool{"a": true, "c": true}); err == nil || !strings.Contains(err.Error(), "several") {
		t.Errorf("ambiguous err = %v", err)
	}
	if _, err := run(nil); err == nil || !strings.Contains(err.Error(), "rejected") {
		t.Errorf("none err = %v", err)
	}
}
