package cli_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/bundle/export"
	"github.com/inclaro/concordia/internal/cli"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/exceptions"
	"github.com/inclaro/concordia/internal/observation"
)

func TestExportSiteAndLocalUIHandlerServeStaticPortal(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	resultsFile := filepath.Join(dir, "results.json")
	siteDir := filepath.Join(dir, "portal")

	writeJSONFile(t, resultsFile, samplePortalRun())

	res := runIn(t, dir,
		"export", "site",
		"--results", resultsFile,
		"--dir", siteDir,
		"--title", "Local Audit Portal",
		"--format", "json",
	)
	if res.Code != 0 {
		t.Fatalf("export site failed (%d): stdout=%s stderr=%s", res.Code, res.Stdout, res.Stderr)
	}

	assertSiteSummaryCoverage(t, res.Stdout, 94.9, 95.1)
	assertPortalHandlerServesStaticSite(t, siteDir, "Local Audit Portal")
	assertExportSiteRequiresResults(t)
}

func samplePortalRun() *conformance.Run {
	return &conformance.Run{
		SchemaVersion: conformance.ResultSchemaVersion,
		Run:           conformance.RunInfo{ID: "run-site"},
		Summary:       conformance.RunSummary{Verdict: conformance.VerdictPass},
		Rules: []conformance.RuleResult{
			{
				RuleID:   "ARCH-PORTAL-1",
				Verdict:  conformance.VerdictPass,
				Coverage: &conformance.Coverage{Files: observation.FileCoverage{Ratio: 0.95}},
			},
		},
		Findings: []conformance.Finding{
			{RuleID: "ARCH-PORTAL-1", Message: "baseline item", Disposition: exceptions.DispositionBaselined},
		},
		Reconciliation: []conformance.ReconciliationEntry{
			{From: "api", To: "orders", Classification: conformance.ClassConforming, EdgeCount: 3},
		},
	}
}

func assertSiteSummaryCoverage(t *testing.T, raw string, minPct, maxPct float64) {
	t.Helper()

	var summary export.SiteSummary
	if err := json.Unmarshal([]byte(raw), &summary); err != nil {
		t.Fatalf("decode site summary: %v\n%s", err, raw)
	}

	if summary.CoveragePercent < minPct || summary.CoveragePercent > maxPct {
		t.Fatalf("CoveragePercent = %.2f, want 95.0", summary.CoveragePercent)
	}
}

func assertPortalHandlerServesStaticSite(t *testing.T, siteDir, title string) {
	t.Helper()

	// Verify localhost `concordia ui` handler serves the exact same static site.
	handler := cli.NewUIHandler(siteDir)

	for _, path := range []string{"/", "/data/results.json", "/data/stats.json", "/data/portal.json"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, http.NoBody)
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", path, rec.Code)
		}

		if path == "/" && !strings.Contains(rec.Body.String(), title) {
			t.Errorf("GET / missing portal title")
		}
	}
}

func assertExportSiteRequiresResults(t *testing.T) {
	t.Helper()

	// Exporting without --results and without a workspace report must fail rather than emit a passing audit.
	missingRes := runIn(t, t.TempDir(), "export", "site", "--format", "json")
	if missingRes.Code == 0 {
		t.Fatalf("expected non-zero exit when results are unavailable, got 0: %s", missingRes.Stdout)
	}
}
