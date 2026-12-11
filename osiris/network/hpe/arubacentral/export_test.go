// export_test.go - End-to-end tests of runExport: one OSIRIS JSON
// document per collected site in the flat output directory and nothing
// else, no document for a failed site, no overwrite of an earlier run
// in the same second, a failed site making the run fail while the other
// documents stay published and --require-complete turning a partial
// site into a failed run.

package arubacentral

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"testing"
	"time"

	"go.osirisjson.org/producers/pkg/sdk"
	"go.osirisjson.org/producers/pkg/testharness"
)

func fixtureExport(t *testing.T, scenario string, sites []SiteRef, requireComplete bool, out string) error {
	t.Helper()
	return fixtureExportLog(t, scenario, sites, requireComplete, out, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

// fixtureExportLog is fixtureExport writing the run log to logger.
func fixtureExportLog(t *testing.T, scenario string, sites []SiteRef, requireComplete bool, out string, logger *slog.Logger) error {
	t.Helper()
	api := &fixtureAPI{t: t, dir: filepath.Join(goldenRoot, scenario, "api")}
	client := testClient(api)
	cfg := &Config{Purpose: "documentation", SafeFailureMode: sdk.FailClosed, OutputDir: out, Sites: sites, RequireComplete: requireComplete}
	clock := func() time.Time { return testharness.FixedTestTime }
	return runExport(context.Background(), cfg, client, logger, clock)
}

// outputFiles lists the file names in out, sorted.
func outputFiles(t *testing.T, out string) []string {
	t.Helper()
	entries, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			t.Errorf("unexpected directory %s in the flat output", e.Name())
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func TestRunExportPublishesOneDocumentPerSite(t *testing.T) {
	out := t.TempDir()
	sites := []SiteRef{{ID: "1001", Name: "MXP"}, {ID: "1003", Name: "OFFICE-00"}, {ID: "9999", Name: "FACTORY-00"}}
	if err := fixtureExport(t, "lab_campus", sites, false, out); err == nil {
		t.Fatal("a failed site did not fail the run")
	}
	stamp := filenameTimestamp(testharness.FixedTestTime)
	want := []string{
		filepath.Base(OutputPath(out, stamp, "MXP")),
		filepath.Base(OutputPath(out, stamp, "OFFICE-00")),
	}
	got := outputFiles(t, out)
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("output files = %v, want %v (no document for the failed site, nothing else)", got, want)
	}
	for _, name := range got {
		path := filepath.Join(out, name)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var doc sdk.Document
		if err := json.Unmarshal(data, &doc); err != nil || doc.Metadata.Scope == nil || doc.Metadata.Scope.Description == "" {
			t.Errorf("%s: not a self-describing document (%v)", name, err)
		}
		if runtime.GOOS != "windows" {
			if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
				t.Errorf("%s: mode %v", name, fi.Mode().Perm())
			}
		}
	}

	// A rerun in the same second keeps the first file.
	if err := fixtureExport(t, "lab_campus", sites[:1], false, out); err != nil {
		t.Fatalf("rerun failed: %v", err)
	}
	matches, _ := filepath.Glob(filepath.Join(out, "hpe-arubacentral-*-MXP*.json"))
	if len(matches) != 2 {
		t.Errorf("rerun files = %v, want the original and a numbered copy", matches)
	}
}

func TestRunExportRequireComplete(t *testing.T) {
	sites := []SiteRef{{ID: "1001", Name: "FACTORY-00"}}
	if err := fixtureExport(t, "partial_permissions", sites, false, t.TempDir()); err != nil {
		t.Fatalf("partial site failed the run without --require-complete: %v", err)
	}
	out := t.TempDir()
	if err := fixtureExport(t, "partial_permissions", sites, true, out); err == nil {
		t.Fatal("--require-complete accepted a partial site")
	}
	if files := outputFiles(t, out); len(files) != 1 {
		t.Errorf("partial document not published: %v", files)
	}
}

// TestRunExportLogsElapsed checks that every per-site outcome line
// (complete, partial and failed) and the run line carry the elapsed
// time as a machine-readable duration.
func TestRunExportLogsElapsed(t *testing.T) {
	rec, logger := testharness.NewLogRecorder()
	sites := []SiteRef{{ID: "1002", Name: "BRANCH-00"}, {ID: "1001", Name: "MXP"}, {ID: "9999", Name: "FACTORY-00"}}
	if err := fixtureExportLog(t, "lab_campus", sites, false, t.TempDir(), logger); err == nil {
		t.Fatal("a failed site did not fail the run")
	}
	for _, msg := range []string{"site collected", "site collected partially", "site failed", "export finished"} {
		rec.AssertDuration(t, msg, "elapsed")
	}
}
