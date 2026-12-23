package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/exceptions"
	"github.com/inclaro/concordia/internal/reporting"
)

func TestStatsCommandAggregatesHistoryDirectory(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	history := filepath.Join(dir, ".concordia", "runs")

	run1 := conformance.Run{
		SchemaVersion: conformance.ResultSchemaVersion,
		Run:           conformance.RunInfo{ID: "run-1"},
		Rules: []conformance.RuleResult{
			{RuleID: "ARCH-001", Verdict: conformance.VerdictViolation},
		},
		Findings: []conformance.Finding{
			{RuleID: "ARCH-001", Disposition: exceptions.DispositionWaived},
			{RuleID: "ARCH-001", Disposition: exceptions.DispositionActive},
		},
	}
	run2 := conformance.Run{
		SchemaVersion: conformance.ResultSchemaVersion,
		Run:           conformance.RunInfo{ID: "run-2"},
		Rules: []conformance.RuleResult{
			{RuleID: "ARCH-001", Verdict: conformance.VerdictViolation},
			{RuleID: "ARCH-002", Verdict: conformance.VerdictUnknown},
		},
		Findings: []conformance.Finding{
			{RuleID: "ARCH-001", Disposition: exceptions.DispositionBaselined},
		},
	}

	writeStatsHistoryRun(t, history, "run-1", &run1)
	writeStatsHistoryRun(t, history, "run-2", &run2)

	res := runIn(t, dir, "stats", "--format", "json")
	if res.Code != 0 {
		t.Fatalf("stats failed (%d): stdout=%s stderr=%s", res.Code, res.Stdout, res.Stderr)
	}

	var report reporting.StatsReport
	if err := json.Unmarshal([]byte(res.Stdout), &report); err != nil {
		t.Fatalf("decode stats json: %v\n%s", err, res.Stdout)
	}

	assertStatsSummary(t, &report)
}

func writeStatsHistoryRun(t *testing.T, historyDir, runID string, run *conformance.Run) {
	t.Helper()

	runDir := filepath.Join(historyDir, runID)
	if err := os.MkdirAll(runDir, 0o750); err != nil {
		t.Fatal(err)
	}

	writeJSONFile(t, filepath.Join(runDir, "results.json"), run)
	writeJSONFile(t, filepath.Join(runDir, "manifest.json"), map[string]string{"status": "complete"})
}

func assertStatsSummary(t *testing.T, report *reporting.StatsReport) {
	t.Helper()

	if report.RunsAnalyzed != 2 {
		t.Fatalf("RunsAnalyzed = %d, want 2 (%+v)", report.RunsAnalyzed, report)
	}

	if report.NoisyRuleCount != 1 {
		t.Fatalf("NoisyRuleCount = %d, want 1 (%+v)", report.NoisyRuleCount, report)
	}

	if report.UnknownRuleCount != 1 {
		t.Fatalf("UnknownRuleCount = %d, want 1 (%+v)", report.UnknownRuleCount, report)
	}
}
