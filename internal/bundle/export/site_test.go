package export_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/bundle/export"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/diffs"
	"github.com/inclaro/concordia/internal/exceptions"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/prove"
)

func TestBuildSiteWritesSelfContainedStaticPortalWithRealCoverage(t *testing.T) {
	t.Parallel()

	outDir := filepath.Join(t.TempDir(), "site")

	summary, err := export.BuildSite(outDir, newTestSiteInput())
	if err != nil {
		t.Fatalf("BuildSite: %v", err)
	}

	assertSiteSummaryMetrics(t, summary)
	assertSiteIntentCoverage(t, summary.IntentCoverage)
	assertPortalFilesExist(t, outDir)
	assertPortalHTML(t, outDir)
	assertPortalJSON(t, outDir)
}

func newTestSiteInput() *export.SiteInput {
	run := &conformance.Run{
		SchemaVersion: conformance.ResultSchemaVersion,
		Summary:       conformance.RunSummary{Verdict: conformance.VerdictViolation},
		IntentCoverage: &conformance.IntentCoverage{
			Nodes:         conformance.IntentProvenanceCounts{Total: 4, Ratified: 3, Inferred: 1},
			Relationships: conformance.IntentProvenanceCounts{Total: 2, Ratified: 1, Unmarked: 1},
		},
		Rules: []conformance.RuleResult{
			{
				RuleID:   "ARCH-001",
				Verdict:  conformance.VerdictViolation,
				Coverage: &conformance.Coverage{Files: observation.FileCoverage{Ratio: 0.80}},
			},
			{
				RuleID:   "ARCH-002",
				Verdict:  conformance.VerdictPass,
				Coverage: &conformance.Coverage{Files: observation.FileCoverage{Ratio: 1.00}},
			},
		},
		Findings: []conformance.Finding{
			{RuleID: "ARCH-001", Message: "prohibited edge", Disposition: exceptions.DispositionActive},
			{RuleID: "ARCH-001", Message: "expired waiver edge", Disposition: exceptions.DispositionExpiredWaiver},
		},
		Reconciliation: []conformance.ReconciliationEntry{
			{From: "web", To: "payments-db", Classification: conformance.ClassContradiction, EdgeCount: 2},
		},
	}

	return &export.SiteInput{
		Title:       "Payments Portal </script><script>alert(1)</script>",
		GeneratedAt: "2026-12-09T12:00:00Z",
		Run:         run,
		Witnesses: []diffs.BehavioralWitness{
			{ID: "wit-abc123", Kind: diffs.WitnessReachability, Severity: diffs.WitnessHigh, Summary: "web -> payments-db", RatifyCommand: "concordia ratify --witness wit-abc123"},
		},
		ProofCard: &prove.ProofCard{
			Proven: 1,
			Rules: []prove.RuleProof{
				{
					RuleID: "ARCH-001",
					Status: prove.StatusProven,
					Mutants: []prove.MutantResult{
						{Operator: "inject-edge", Verdict: "violation", Killed: true},
					},
				},
			},
		},
	}
}

func assertSiteSummaryMetrics(t *testing.T, summary *export.SiteSummary) {
	t.Helper()

	// Real coverage average of 0.80 and 1.00 is 90.0%.
	if summary.CoveragePercent < 89.9 || summary.CoveragePercent > 90.1 {
		t.Fatalf("CoveragePercent = %.2f, want 90.0", summary.CoveragePercent)
	}

	assertEqualInt(t, "ActiveFindings", summary.ActiveFindings, 2)
	assertEqualInt(t, "ObservedPairs", summary.ObservedPairs, 1)
	assertEqualInt(t, "WitnessCount", summary.WitnessCount, 1)
	assertEqualInt(t, "ProvenRules", summary.ProvenRules, 1)
}

func assertSiteIntentCoverage(t *testing.T, coverage *conformance.IntentCoverage) {
	t.Helper()

	if coverage == nil {
		t.Fatal("expected IntentCoverage on SiteSummary, got nil")
	}

	const wantRatifiedNodes = 3

	assertEqualInt(t, "IntentCoverage.Nodes.Ratified", coverage.Nodes.Ratified, wantRatifiedNodes)
	assertEqualInt(t, "IntentCoverage.Relationships.Ratified", coverage.Relationships.Ratified, 1)
}

func assertEqualInt(t *testing.T, field string, got, want int) {
	t.Helper()

	if got != want {
		t.Fatalf("%s = %d, want %d", field, got, want)
	}
}

func assertPortalFilesExist(t *testing.T, outDir string) {
	t.Helper()

	expected := []string{
		"index.html",
		"data/results.json",
		"data/stats.json",
		"data/witnesses.json",
		"data/proof-card.json",
		"data/portal.json",
	}

	for _, rel := range expected {
		if _, err := os.Stat(filepath.Join(outDir, filepath.FromSlash(rel))); err != nil {
			t.Errorf("missing expected portal file %s: %v", rel, err)
		}
	}
}

func assertPortalHTML(t *testing.T, outDir string) {
	t.Helper()

	htmlBytes, err := os.ReadFile(filepath.Join(outDir, "index.html"))
	if err != nil {
		t.Fatalf("read index.html: %v", err)
	}

	htmlText := string(htmlBytes)
	if strings.Contains(htmlText, "</script><script>alert(1)") {
		t.Fatal("unsafe inline script escape detected in index.html")
	}

	for _, token := range []string{"wit-abc123", "ARCH-001", "Ratified Intent"} {
		if !strings.Contains(htmlText, token) {
			t.Errorf("index.html missing embedded portal data: %s", token)
		}
	}
}

func assertPortalJSON(t *testing.T, outDir string) {
	t.Helper()

	portalJSON, err := os.ReadFile(filepath.Join(outDir, "data", "portal.json"))
	if err != nil {
		t.Fatalf("read data/portal.json: %v", err)
	}

	if !strings.Contains(string(portalJSON), `"intentCoverage"`) {
		t.Errorf("data/portal.json missing intentCoverage")
	}
}
