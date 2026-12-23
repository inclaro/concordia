package evidence_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/assurance/evidence"
	"github.com/inclaro/concordia/internal/assurance/sarif"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/workspace"
)

func TestLoadIngestsScannersAndTelemetryAndReportsMissingOrDigestMismatch(t *testing.T) {
	t.Parallel()

	sarifJSON := `{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"semgrep"}},"results":[{"ruleId":"go.sqli","level":"error","message":{"text":"sql injection"},"locations":[{"physicalLocation":{"artifactLocation":{"uri":"svc/db.go"},"region":{"startLine":12}}}]}]}]}`
	telJSON := `{"edges":[{"source":"web","target":"payments","protocol":"http","tls":false,"port":80}]}`
	dir := writeReportFiles(t, map[string]string{
		"semgrep.sarif":      sarifJSON,
		"service-graph.json": telJSON,
	})

	ev, err := evidence.Load(t.Context(), &evidence.Options{
		Root: dir,
		Assurance: &workspace.Assurance{
			Scanners: []workspace.AssuranceScanner{
				{ID: "semgrep-ok", Tool: "semgrep", Format: "sarif", File: "reports/semgrep.sarif", MapsToClaim: "check-outcome"},
				{ID: "semgrep-bad-sha", Tool: "semgrep", Format: "sarif", File: "reports/semgrep.sarif", MapsToClaim: "check-outcome", Environment: "production", SHA256: "sha256:0000000000000000000000000000000000000000000000000000000000000000"},
			},
			Telemetry: []workspace.AssuranceTelemetry{
				{ID: "prod-otel", Format: "otel-service-graph", File: "reports/service-graph.json", Environment: "production"},
				{ID: "missing-otel", Format: "otel-service-graph", File: "reports/missing.json", Environment: "production"},
			},
		},
	})
	if err != nil {
		t.Fatalf("evidence.Load: %v", err)
	}

	if len(ev.Scanners) != 2 {
		t.Fatalf("Scanners = %+v, want 2 reports (1 violation, 1 unknown)", ev.Scanners)
	}

	if ev.Scanners[0].Status != sarif.StatusViolation {
		t.Fatalf("Scanners[0].Status = %s, want violation", ev.Scanners[0].Status)
	}

	assertScannerReport(t, 1, ev.Scanners[1], &scannerReportExpectation{
		identity: scannerIdentity{
			status:      sarif.StatusUnknown,
			scannerID:   "semgrep-bad-sha",
			mapsToClaim: "check-outcome",
			environment: "production",
		},
		file:          "reports/semgrep.sarif",
		errorContains: "digest mismatch",
	})

	if len(ev.Telemetry) != 1 || len(ev.Telemetry[0].Edges) != 1 {
		t.Fatalf("Telemetry = %+v, want 1 snapshot with 1 edge", ev.Telemetry)
	}

	// Diagnostics should cover: scanner violation (PRV013), scanner digest mismatch (PRV009),
	// plaintext telemetry edge (PRV013), missing telemetry file (PRV011).
	assertDiagWithMessage(t, ev.Diagnostics, diag.PRV013, "semgrep-ok", "violation")
	assertDiagWithMessage(t, ev.Diagnostics, diag.PRV009, "semgrep-bad-sha", "digest mismatch")
	assertDiagWithMessage(t, ev.Diagnostics, diag.PRV013, "prod-otel", "plaintext runtime edge")
	assertDiagWithMessage(t, ev.Diagnostics, diag.PRV011, "reports/missing.json")
}

func TestLoadScannersAndTelemetryDiagnosticCodesAndUnknownReports(t *testing.T) {
	t.Parallel()

	dir := writeReportFiles(t, map[string]string{
		"malformed.sarif": `{}`,
		"bad-tel.json":    `{`,
	})

	ev, err := evidence.Load(t.Context(), &evidence.Options{
		Root: dir,
		Assurance: &workspace.Assurance{
			Scanners: []workspace.AssuranceScanner{
				{ID: "escape-scan", Tool: "semgrep", Format: "sarif", File: "../escape.sarif", MapsToClaim: "encrypted-in-transit", Environment: "production"},
				{ID: "missing-scan", Tool: "trivy", Format: "sarif", File: "reports/missing.sarif", MapsToClaim: "encrypted-in-transit", Environment: "production"},
				{ID: "bad-sarif", Tool: "checkov", Format: "sarif", File: "reports/malformed.sarif", MapsToClaim: "encrypted-in-transit", Environment: "production"},
			},
			Telemetry: []workspace.AssuranceTelemetry{
				{ID: "bad-otel", Format: "otel-service-graph", File: "reports/bad-tel.json", Environment: "production"},
			},
		},
	})
	if err != nil {
		t.Fatalf("evidence.Load: %v", err)
	}

	if len(ev.Scanners) != 3 {
		t.Fatalf("Scanners = %+v, want 3 unknown reports", ev.Scanners)
	}

	for i, wantID := range []string{"escape-scan", "missing-scan", "bad-sarif"} {
		assertScannerReport(t, i, ev.Scanners[i], &scannerReportExpectation{
			identity: scannerIdentity{
				status:      sarif.StatusUnknown,
				scannerID:   wantID,
				mapsToClaim: "encrypted-in-transit",
				environment: "production",
			},
			requireError: true,
		})
	}

	assertDiagWithMessage(t, ev.Diagnostics, diag.PRV002, "../escape.sarif")
	assertDiagWithMessage(t, ev.Diagnostics, diag.PRV011, "reports/missing.sarif")
	assertDiagWithMessage(t, ev.Diagnostics, diag.PRV009, "bad-sarif", "unsupported sarif version")
	assertDiagWithMessage(t, ev.Diagnostics, diag.PRV009, "bad-otel", "parse telemetry")
}

type scannerIdentity struct {
	status      sarif.Status
	scannerID   string
	mapsToClaim string
	environment string
}

type scannerReportExpectation struct {
	identity      scannerIdentity
	file          string
	errorContains string
	requireError  bool
}

func writeReportFiles(t *testing.T, files map[string]string) string {
	t.Helper()

	dir := t.TempDir()
	reportsDir := filepath.Join(dir, "reports")

	if err := os.MkdirAll(reportsDir, 0o750); err != nil {
		t.Fatal(err)
	}

	for name, content := range files {
		if err := os.WriteFile(filepath.Join(reportsDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	return dir
}

func assertScannerReport(t *testing.T, idx int, rep *sarif.Report, want *scannerReportExpectation) {
	t.Helper()

	got := scannerIdentity{
		status:      rep.Status,
		scannerID:   rep.ScannerID,
		mapsToClaim: rep.MapsToClaim,
		environment: rep.Environment,
	}
	if got != want.identity {
		t.Errorf("Scanners[%d] = %+v, want identity %+v", idx, rep, want.identity)
	}

	if want.file != "" && rep.File != want.file {
		t.Errorf("Scanners[%d].File = %q, want %q", idx, rep.File, want.file)
	}

	assertScannerReportError(t, idx, rep, want)
}

func assertScannerReportError(t *testing.T, idx int, rep *sarif.Report, want *scannerReportExpectation) {
	t.Helper()

	if want.errorContains != "" && !strings.Contains(rep.Error, want.errorContains) {
		t.Errorf("Scanners[%d].Error = %q, want substring %q", idx, rep.Error, want.errorContains)
	}

	if want.requireError && rep.Error == "" {
		t.Errorf("Scanners[%d] = %+v, want non-empty error", idx, rep)
	}
}

func assertDiagWithMessage(t *testing.T, diags []diag.Diagnostic, code string, substrs ...string) {
	t.Helper()

	for i := range diags {
		if diagMatches(&diags[i], code, substrs) {
			return
		}
	}

	t.Errorf("no %s diagnostic containing %v in %+v", code, substrs, diags)
}

func diagMatches(item *diag.Diagnostic, code string, substrs []string) bool {
	if item.Code != code {
		return false
	}

	for _, sub := range substrs {
		if !strings.Contains(item.Message, sub) {
			return false
		}
	}

	return true
}
