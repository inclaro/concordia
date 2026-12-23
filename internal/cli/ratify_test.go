package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/cli"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/diffs"
	"github.com/inclaro/concordia/internal/exceptions"
)

type cliResult struct {
	stdout string
	stderr string
	code   int
}

type ratifyFixture struct {
	dir         string
	baseResults string
	headResults string
	fingerprint string
	witnessID   string
}

type waiverValidationCase struct {
	name               string
	existingWaivers    string
	expires            string
	checkWaiversAbsent bool
}

func TestDiffWitnessesAndRatifyWritesHumanRatifiedRecord(t *testing.T) {
	t.Parallel()

	fx := newRatifyFixture(t)
	fx.writeRuns(
		t,
		&conformance.Run{
			SchemaVersion: conformance.ResultSchemaVersion,
			Run:           conformance.RunInfo{ID: "run-base"},
			Rules:         []conformance.RuleResult{},
			Reconciliation: []conformance.ReconciliationEntry{
				{From: "api", To: "orders", Classification: conformance.ClassConforming},
			},
			Findings: []conformance.Finding{},
		},
		&conformance.Run{
			SchemaVersion: conformance.ResultSchemaVersion,
			Run:           conformance.RunInfo{ID: "run-head"},
			Rules:         []conformance.RuleResult{},
			Reconciliation: []conformance.ReconciliationEntry{
				{From: "api", To: "orders", Classification: conformance.ClassConforming},
				{From: "web", To: "payments-db", Classification: conformance.ClassContradiction},
			},
			Findings: []conformance.Finding{
				{
					Fingerprint: "fp-1",
					RuleID:      "ARCH-NET-001",
					Message:     "web directly reaches payments-db",
					Disposition: exceptions.DispositionActive,
				},
			},
		},
	)

	witnesses := fx.runDiffWitnesses(t)
	if len(witnesses) != 2 {
		t.Fatalf("expected 2 witnesses, got %d: %+v", len(witnesses), witnesses)
	}

	fx.assertRatifyCommands(t, witnesses)

	targetID := witnesses[0].ID

	fx.mustRun(t, []string{
		"ratify",
		"--witness", targetID,
		"--from", fx.baseResults,
		"--to", fx.headResults,
		"--kind", "attestation",
		"--by", "lead-architect",
		"--reason", "Approved temporary migration bridge",
		"--format", "json",
	})

	ratRel := filepath.Join(".concordia", "ratifications", targetID+".yaml")
	fx.assertFileContains(t, ratRel, []string{
		"origin: human-ratified",
		"ratifiedBy: lead-architect",
		targetID,
		"Approved temporary migration bridge",
	})
}

func TestRatifyKindArchitectureAndWaiverApplyOutputs(t *testing.T) {
	t.Parallel()

	fx := setupArchitectureAndWaiverFixture(t)
	witnesses := fx.runDiffWitnesses(t)

	reachID := findWitnessIDByKind(t, witnesses, diffs.WitnessReachability)
	findID := findWitnessIDByKind(t, witnesses, diffs.WitnessFinding)

	fx.mustRun(t, []string{
		"ratify", "--witness", reachID, "--kind", "architecture",
		"--from", fx.baseResults, "--to", fx.headResults, "--by", "alice",
	})

	fx.assertFileContains(t, filepath.Join("architecture", "system.calm.json"), []string{
		"cal-rel-web-to-payments-db",
		"human-ratified",
	})

	fx.mustRun(t, []string{
		"ratify", "--witness", findID, "--kind", "waiver",
		"--from", fx.baseResults, "--to", fx.headResults,
		"--by", "alice", "--reason", "Accepted migration window",
	})

	fx.assertSingleWaiver(t, &exceptions.Waiver{
		Finding: fx.fingerprint,
		Rule:    "ARCH-NET-001",
	})
}

func TestRatifyWaiverValidatesBeforeWritingAnyFiles(t *testing.T) {
	t.Parallel()

	badRegister := "apiVersion: concordia.io/v1alpha1\nkind: WaiverRegister\nwaivers:\n  - id: WV-BAD\n"

	cases := []waiverValidationCase{
		{
			name:               "invalid expires writes neither waivers nor ratification record",
			expires:            "not-a-date",
			checkWaiversAbsent: true,
		},
		{
			name:            "invalid existing waiver register writes neither waivers nor ratification record",
			existingWaivers: badRegister,
			expires:         "2027-01-15",
		},
		{
			name:    "empty actor with invalid waiver register or architecture failure writes no ratification record",
			expires: "2027-13-01",
		},
	}

	for i := range cases {
		tc := cases[i]
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fx := setupWaiverValidationFixture(t, &tc)

			res := fx.run(t, []string{
				"ratify", "--witness", fx.witnessID, "--kind", "waiver",
				"--from", fx.baseResults, "--to", fx.headResults,
				"--expires", tc.expires,
			})
			if res.code == 0 {
				t.Fatalf("expected non-zero exit for --expires=%q, got 0", tc.expires)
			}

			fx.assertWaiverFailureSideEffects(t, &tc)
		})
	}
}

func newRatifyFixture(t *testing.T) *ratifyFixture {
	t.Helper()

	dir := t.TempDir()

	return &ratifyFixture{
		dir:         dir,
		baseResults: filepath.Join(dir, "base.json"),
		headResults: filepath.Join(dir, "head.json"),
	}
}

func setupArchitectureAndWaiverFixture(t *testing.T) *ratifyFixture {
	t.Helper()

	fx := newRatifyFixture(t)
	fx.fingerprint = "sha256:1111111111111111111111111111111111111111111111111111111111111111"

	wsYAML := `metadata:
  name: ratify-test
observation:
  projects:
    - {name: ratify-test, root: .}
architecture:
  source: architecture/system.calm.json
exceptions:
  waivers: exceptions/waivers.yaml
`
	calmJSON := `{
  "$schema": "https://calm.finos.org/release/1.3/meta/calm.json",
  "nodes": [
    {"unique-id": "web", "node-type": "service", "name": "Web", "description": "Web"},
    {"unique-id": "payments-db", "node-type": "database", "name": "Payments DB", "description": "Payments DB"}
  ],
  "relationships": []
}`

	fx.writeFile(t, "concordia.yaml", wsYAML)
	fx.writeFile(t, filepath.Join("architecture", "system.calm.json"), calmJSON)

	fx.writeRuns(
		t,
		emptyBaseRun(),
		&conformance.Run{
			SchemaVersion: conformance.ResultSchemaVersion,
			Run:           conformance.RunInfo{ID: "run-head"},
			Rules:         []conformance.RuleResult{},
			Reconciliation: []conformance.ReconciliationEntry{
				{From: "web", To: "payments-db", Classification: conformance.ClassContradiction},
			},
			Findings: []conformance.Finding{
				{Fingerprint: fx.fingerprint, RuleID: "ARCH-NET-001", Message: "web -> payments-db", Disposition: exceptions.DispositionActive},
			},
		},
	)

	return fx
}

func setupWaiverValidationFixture(t *testing.T, tc *waiverValidationCase) *ratifyFixture {
	t.Helper()

	fx := newRatifyFixture(t)
	fx.fingerprint = "sha256:2222222222222222222222222222222222222222222222222222222222222222"

	wsYAML := `metadata:
  name: ratify-validate
observation:
  projects:
    - {name: ratify-validate, root: .}
exceptions:
  waivers: exceptions/waivers.yaml
`

	fx.writeFile(t, "concordia.yaml", wsYAML)

	if tc.existingWaivers != "" {
		fx.writeFile(t, filepath.Join("exceptions", "waivers.yaml"), tc.existingWaivers)
	}

	fx.writeRuns(
		t,
		emptyBaseRun(),
		&conformance.Run{
			SchemaVersion:  conformance.ResultSchemaVersion,
			Run:            conformance.RunInfo{ID: "run-head"},
			Rules:          []conformance.RuleResult{},
			Reconciliation: []conformance.ReconciliationEntry{},
			Findings: []conformance.Finding{
				{Fingerprint: fx.fingerprint, RuleID: "ARCH-NET-001", Message: "web -> db", Disposition: exceptions.DispositionActive},
			},
		},
	)

	witnesses := fx.runDiffWitnesses(t)
	if len(witnesses) != 1 {
		t.Fatalf("expected 1 witness, got %d", len(witnesses))
	}

	fx.witnessID = witnesses[0].ID

	return fx
}

func emptyBaseRun() *conformance.Run {
	return &conformance.Run{
		SchemaVersion:  conformance.ResultSchemaVersion,
		Run:            conformance.RunInfo{ID: "run-base"},
		Rules:          []conformance.RuleResult{},
		Reconciliation: []conformance.ReconciliationEntry{},
		Findings:       []conformance.Finding{},
	}
}

func (fx *ratifyFixture) writeRuns(t *testing.T, baseRun, headRun *conformance.Run) {
	t.Helper()

	writeJSONFile(t, fx.baseResults, baseRun)
	writeJSONFile(t, fx.headResults, headRun)
}

func (fx *ratifyFixture) assertRatifyCommands(t *testing.T, witnesses []diffs.BehavioralWitness) {
	t.Helper()

	for i := range witnesses {
		wantCmd := "concordia ratify --witness " + witnesses[i].ID +
			" --from " + diffs.QuoteCLIArg(fx.baseResults) +
			" --to " + diffs.QuoteCLIArg(fx.headResults)
		if witnesses[i].RatifyCommand != wantCmd {
			t.Errorf("witness[%d].RatifyCommand = %q, want %q", i, witnesses[i].RatifyCommand, wantCmd)
		}
	}
}

func (fx *ratifyFixture) assertSingleWaiver(t *testing.T, want *exceptions.Waiver) {
	t.Helper()

	waivers, err := exceptions.ReadWaivers(filepath.Join(fx.dir, "exceptions", "waivers.yaml"))
	if err != nil {
		t.Fatalf("ReadWaivers: %v", err)
	}

	if len(waivers) != 1 {
		t.Fatalf("expected 1 waiver, got %+v", waivers)
	}

	if waivers[0].Finding != want.Finding {
		t.Errorf("waiver finding = %q, want %q", waivers[0].Finding, want.Finding)
	}

	if waivers[0].Rule != want.Rule {
		t.Errorf("waiver rule = %q, want %q", waivers[0].Rule, want.Rule)
	}
}

func (fx *ratifyFixture) assertWaiverFailureSideEffects(t *testing.T, tc *waiverValidationCase) {
	t.Helper()

	waiversRel := filepath.Join("exceptions", "waivers.yaml")
	if tc.checkWaiversAbsent {
		fx.assertNotExists(t, waiversRel)
	}

	if tc.existingWaivers != "" {
		got, err := os.ReadFile(filepath.Join(fx.dir, waiversRel))
		if err != nil {
			t.Fatal(err)
		}

		if string(got) != tc.existingWaivers {
			t.Errorf("waivers.yaml was modified on failure:\n%s", string(got))
		}
	}

	fx.assertNotExists(t, filepath.Join(".concordia", "ratifications", fx.witnessID+".yaml"))
}

func (fx *ratifyFixture) runDiffWitnesses(t *testing.T) []diffs.BehavioralWitness {
	t.Helper()

	res := fx.mustRun(t, []string{"diff", "--from", fx.baseResults, "--to", fx.headResults, "--witnesses", "--format", "json"})

	var report struct {
		Witnesses []diffs.BehavioralWitness `json:"witnesses"`
	}
	if err := json.Unmarshal([]byte(res.stdout), &report); err != nil {
		t.Fatalf("decode diff json: %v\n%s", err, res.stdout)
	}

	return report.Witnesses
}

func findWitnessIDByKind(t *testing.T, witnesses []diffs.BehavioralWitness, kind diffs.WitnessKind) string {
	t.Helper()

	for i := range witnesses {
		if witnesses[i].Kind == kind {
			return witnesses[i].ID
		}
	}

	t.Fatalf("witness of kind %q not found in %+v", kind, witnesses)

	return ""
}

func (fx *ratifyFixture) assertFileContains(t *testing.T, relPath string, wants []string) {
	t.Helper()

	fullPath := filepath.Join(fx.dir, relPath)

	raw, err := os.ReadFile(fullPath)
	if err != nil {
		t.Fatalf("read %s: %v", fullPath, err)
	}

	text := string(raw)
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("%s missing %q:\n%s", fullPath, want, text)
		}
	}
}

func (fx *ratifyFixture) assertNotExists(t *testing.T, relPath string) {
	t.Helper()

	fullPath := filepath.Join(fx.dir, relPath)
	if _, err := os.Stat(fullPath); !os.IsNotExist(err) {
		t.Errorf("%s must not be written on failure (stat err=%v)", relPath, err)
	}
}

func (fx *ratifyFixture) writeFile(t *testing.T, relPath, content string) {
	t.Helper()

	fullPath := filepath.Join(fx.dir, relPath)
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(fullPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeJSONFile(t *testing.T, path string, value any) {
	t.Helper()

	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal %s: %v", path, err)
	}

	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func (fx *ratifyFixture) mustRun(t *testing.T, args []string) cliResult {
	t.Helper()

	res := fx.run(t, args)
	if res.code != 0 {
		t.Fatalf("command %v failed (%d): stdout=%s stderr=%s", args, res.code, res.stdout, res.stderr)
	}

	return res
}

func (fx *ratifyFixture) run(t *testing.T, args []string) cliResult {
	t.Helper()

	var stdout, stderr strings.Builder

	io := cli.IO{
		Stdin:  strings.NewReader(""),
		Stdout: &stdout,
		Stderr: &stderr,
		Env:    map[string]string{"CONCORDIA_NOW": "2026-12-09T12:00:00Z"},
		Cwd:    fx.dir,
	}

	code := cli.Run(t.Context(), args, &cli.RunOptions{
		IO:    &io,
		Build: cli.BuildInfo{Version: "test"},
	})

	return cliResult{stdout: stdout.String(), stderr: stderr.String(), code: code}
}
