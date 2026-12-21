package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/calibrate"
	"github.com/inclaro/concordia/internal/conformance/core"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/summarize"
	"github.com/inclaro/concordia/internal/testutil"
)

type calibrateFixture struct {
	dir string
}

type fileExpectation struct {
	label   string
	relPath []string
	wants   []string
	forbids []string
}

type ratificationExpectation struct {
	id   string
	want bool
}

func TestCalibratePlanAndApplyEndToEnd(t *testing.T) {
	t.Parallel()

	fx := newCalibrateFixture(t, map[string]string{
		"summary.json": `{
  "schemaVersion": "1.0",
  "modules": [],
  "strata": [
    {"id": "edge:analytics->billing", "kind": "git-cochange-outlier", "title": "Low co-change", "detail": "0% co-change", "from": "analytics", "to": "billing", "edgeCount": 2, "riskScore": 75}
  ],
  "stats": {"modules": 2, "crossModuleEdges": 1, "cycles": 0, "strataCount": 1}
}`,
		"answers.json": `{"answers": [{"questionId": "Q-01", "choice": "A", "rationale": "Analytics must read from warehouse"}, {"questionId": "Q-02", "choice": "A"}]}`,
	})

	fx.mustRun(t, []string{"calibrate", "--plan", "--from-summary", "summary.json", "--format", "json", "--output", "plan.json"})
	fx.mustRun(t, []string{"calibrate", "--plan-file", "plan.json", "--apply", "answers.json", "--ratified-by", "alice@example.com"})

	fx.assertFile(t, &fileExpectation{
		label:   "policy",
		relPath: []string{"policies", "calibrated.policy.yaml"},
		wants:   []string{"CAL-001"},
	})
	fx.assertFile(t, &fileExpectation{
		label:   "attestation",
		relPath: []string{"governance", "attestations", "ATT-001.yaml"},
		wants:   []string{"ratifiedBy: alice@example.com"},
	})
}

func TestCalibrateInteractivePatchCALMAndWriteBaseline(t *testing.T) {
	t.Parallel()

	fx := newCalibrateFixture(t, map[string]string{
		"concordia.yaml": `metadata:
  name: cal-test
observation:
  projects:
    - {name: cal-test, root: .}
architecture:
  source: architecture/system.calm.json
exceptions:
  baseline: exceptions/concordia.baseline.json
`,
		"architecture/system.calm.json": `{
  "$schema": "https://calm.finos.org/release/1.3/meta/calm.json",
  "nodes": [
    {"unique-id": "analytics", "node-type": "service", "name": "Analytics", "description": "Analytics"},
    {"unique-id": "billing", "node-type": "service", "name": "Billing", "description": "Billing"}
  ],
  "relationships": []
}`,
		"summary.json": `{
  "schemaVersion": "1.0",
  "modules": [],
  "strata": [
    {"id": "edge:analytics->billing", "kind": "git-cochange-outlier", "title": "Low co-change", "detail": "0% co-change", "from": "analytics", "to": "billing", "edgeCount": 2, "riskScore": 75}
  ],
  "stats": {"modules": 2, "crossModuleEdges": 1, "cycles": 0, "strataCount": 1}
}`,
	})

	res := fx.mustRunWith(t, &runConfig{
		Dir:   fx.dir,
		Stdin: "B\nA\n",
	}, []string{"calibrate", "--from-summary", "summary.json", "--patch-calm", "--write-baseline", "--ratified-by", "alice@example.com"})

	assertContainsAnyNeedle(t, res.Stdout, []string{"Observed:", "Observed in codebase:"})

	fx.assertFile(t, &fileExpectation{
		label:   "patched calm",
		relPath: []string{"architecture", "system.calm.json"},
		wants:   []string{"human-ratified"},
	})
	fx.assertFile(t, &fileExpectation{
		label:   "baseline",
		relPath: []string{"exceptions", "concordia.baseline.json"},
		wants:   []string{`"ruleId": "CAL-001"`},
	})
}

func TestCalibrateVigilanceProbesFromWorkspaceAndApply(t *testing.T) {
	t.Parallel()

	fx := newCalibrateFixture(t, map[string]string{
		"concordia.yaml": `metadata:
  name: vigilance-cli-test
observation:
  projects:
    - {name: vigilance-cli-test, root: .}
calibrate:
  vigilanceProbes:
    enabled: true
    rate: 0.25
`,
		"summary.json": `{
  "schemaVersion": "1.0",
  "modules": [],
  "strata": [
    {"id": "edge:analytics->billing", "kind": "git-cochange-outlier", "title": "Low co-change", "detail": "0% co-change", "from": "analytics", "to": "billing", "edgeCount": 2, "riskScore": 75}
  ],
  "stats": {"modules": 2, "crossModuleEdges": 1, "cycles": 0, "strataCount": 1}
}`,
	})

	fx.mustRun(t, []string{"calibrate", "--plan", "--from-summary", "summary.json", "--format", "json", "--output", "plan.json"})

	plan := fx.readPlan(t)
	if len(plan.VigilanceProbes) == 0 {
		t.Fatalf("expected workspace calibrate.vigilanceProbes to inject probes into plan")
	}

	answersJSON := `{"answers": [{"questionId": "Q-01", "choice": "A"}, {"questionId": "` + plan.VigilanceProbes[0].ID + `", "choice": "B"}]}`
	testutil.WriteTree(t, fx.dir, map[string]string{"answers.json": answersJSON})

	applyRes := fx.mustRun(t, []string{"calibrate", "--plan-file", "plan.json", "--apply", "answers.json", "--format", "json"})
	if !strings.Contains(applyRes.Stdout, calibrate.VigilanceStatusRubberStamp) {
		t.Errorf("expected rubber-stamp-warning in apply output:\n%s", applyRes.Stdout)
	}
}

func TestCalibrateApplyUsesBindingSourceRootsAndPreservesKindsAndPatchPairs(t *testing.T) {
	t.Parallel()

	fx := newCalibrationRegressionFixture(t)

	fx.mustRun(t, []string{"calibrate", "--plan-file", "plan.json", "--apply", "answers.json", "--patch-calm", "--write-baseline", "--ratified-by", "alice@example.com"})
	fx.assertPolicyAndBaseline(t)
	fx.assertCALMRatification(t)
}

func newCalibrateFixture(t *testing.T, files map[string]string) *calibrateFixture {
	t.Helper()

	dir := t.TempDir()
	testutil.WriteTree(t, dir, files)

	return &calibrateFixture{dir: dir}
}

func newCalibrationRegressionFixture(t *testing.T) *calibrateFixture {
	t.Helper()

	return newCalibrateFixture(t, map[string]string{
		"concordia.yaml": `metadata:
  name: cal-regressions
observation:
  projects:
    - {name: cal-regressions, root: .}
architecture:
  source: architecture/system.calm.json
bindings:
  files:
    - bindings/bindings.json
exceptions:
  baseline: exceptions/concordia.baseline.json
`,
		"architecture/system.calm.json": `{
  "$schema": "https://calm.finos.org/release/1.3/meta/calm.json",
  "nodes": [
    {"unique-id": "web", "node-type": "service", "name": "Web", "description": "Web"},
    {"unique-id": "billing", "node-type": "service", "name": "Billing", "description": "Billing"},
    {"unique-id": "db-secret", "node-type": "database", "name": "Secret", "description": "Secret"},
    {"unique-id": "analytics", "node-type": "service", "name": "Analytics", "description": "Analytics"}
  ],
  "relationships": [
    {
      "unique-id": "rel-web-secret",
      "relationship-type": {"connects": {"source": {"node": "web"}, "destination": {"node": "db-secret"}}}
    },
    {
      "unique-id": "rel-analytics-billing",
      "relationship-type": {"connects": {"source": {"node": "analytics"}, "destination": {"node": "billing"}}}
    },
    {
      "unique-id": "rel-web-billing-unrelated",
      "relationship-type": {"connects": {"source": {"node": "web"}, "destination": {"node": "billing"}}}
    }
  ]
}`,
		"bindings/bindings.json": `{
  "bindings": [
    {
      "id": "bind-billing",
      "architectureRef": "calm:node:billing",
      "match": {"any": [{"kind": "sourceRoot", "value": "services/billing/**"}]}
    }
  ]
}`,
		"plan.json": buildCalibrationRegressionPlan(t),
		"answers.json": `{"answers": [
  {"questionId": "Q-01", "choice": "A"},
  {"questionId": "Q-02", "choice": "B"},
  {"questionId": "Q-03", "choice": "C"}
]}`,
	})
}

func buildCalibrationRegressionPlan(t *testing.T) string {
	t.Helper()

	plan := calibrate.Plan{
		SchemaVersion: calibrate.PlanSchemaVersion,
		Questions: []calibrate.Question{
			{
				ID:             "Q-01",
				Kind:           calibrate.QuestionAPIBoundary,
				Prompt:         "Access billing only through public API?",
				ObservedReveal: "Observed internal import",
				Subjects:       []string{"web"},
				Targets:        []string{"billing"},
				Examples: []summarize.ExampleEdge{
					{FromPath: "apps/web/main.go", ToPath: "services/billing/internal/repo.go", Kind: "imports"},
				},
				Options: []calibrate.Option{
					{Key: "A", Label: "publicApiOnly", RuleIntent: calibrate.IntentPublicAPIOnly},
				},
				InfoGain: 85,
			},
			{
				ID:             "Q-02",
				Kind:           calibrate.QuestionBoundaryForbid,
				Prompt:         "May web read db-secret?",
				ObservedReveal: "Observed secret ref",
				Subjects:       []string{"web"},
				Targets:        []string{"db-secret"},
				EdgeKinds:      []string{"references-secret"},
				Examples: []summarize.ExampleEdge{
					{
						FromPath:          "k8s/web.yaml",
						ToPath:            "k8s/secret.yaml",
						Kind:              "references-secret",
						FromQualifiedName: "k8s/Deployment/default/web",
						ToQualifiedName:   "k8s/Secret/default/db-secret",
					},
				},
				Options: []calibrate.Option{
					{Key: "B", Label: "Forbid and baseline", RuleIntent: calibrate.IntentForbidBaseline},
				},
				InfoGain: 80,
			},
			{
				ID:             "Q-03",
				Kind:           calibrate.QuestionBoundaryForbid,
				Prompt:         "May analytics call billing?",
				ObservedReveal: "Observed service call",
				Subjects:       []string{"analytics"},
				Targets:        []string{"billing"},
				EdgeKinds:      []string{"calls-service"},
				Options: []calibrate.Option{
					{Key: "C", Label: "Allow", RuleIntent: calibrate.IntentAllowDeclared},
				},
				InfoGain: 60,
			},
		},
		TotalCandidates: 3,
	}
	plan.Digest = calibrate.ComputePlanDigest(&plan)

	planBytes, err := json.MarshalIndent(&plan, "", "  ")
	if err != nil {
		t.Fatalf("marshal plan: %v", err)
	}

	return string(planBytes)
}

func (fx *calibrateFixture) mustRun(t *testing.T, args []string) result {
	t.Helper()

	return fx.mustRunWith(t, &runConfig{Dir: fx.dir}, args)
}

func (fx *calibrateFixture) mustRunWith(t *testing.T, cfg *runConfig, args []string) result {
	t.Helper()

	res := runWith(t, cfg, args...)
	if res.Code != 0 {
		t.Fatalf("command %v exit = %d, stderr = %q, stdout = %q", args, res.Code, res.Stderr, res.Stdout)
	}

	return res
}

func (fx *calibrateFixture) readFile(t *testing.T, relPath []string) []byte {
	t.Helper()

	parts := append([]string{fx.dir}, relPath...)

	raw, err := os.ReadFile(filepath.Join(parts...))
	if err != nil {
		t.Fatalf("read %s: %v", filepath.Join(relPath...), err)
	}

	return raw
}

func (fx *calibrateFixture) readPlan(t *testing.T) calibrate.Plan {
	t.Helper()

	var plan calibrate.Plan
	if err := json.Unmarshal(fx.readFile(t, []string{"plan.json"}), &plan); err != nil {
		t.Fatalf("decode plan.json: %v", err)
	}

	return plan
}

func (fx *calibrateFixture) assertFile(t *testing.T, exp *fileExpectation) {
	t.Helper()

	raw := fx.readFile(t, exp.relPath)
	exp.assertWants(t, raw)
	exp.assertForbids(t, raw)
}

func (exp *fileExpectation) assertWants(t *testing.T, raw []byte) {
	t.Helper()

	for _, want := range exp.wants {
		if !bytes.Contains(raw, []byte(want)) {
			t.Errorf("%s missing %q:\n%s", exp.label, want, string(raw))
		}
	}
}

func (exp *fileExpectation) assertForbids(t *testing.T, raw []byte) {
	t.Helper()

	for _, forbid := range exp.forbids {
		if bytes.Contains(raw, []byte(forbid)) {
			t.Errorf("%s unexpectedly contains %q:\n%s", exp.label, forbid, string(raw))
		}
	}
}

func (fx *calibrateFixture) assertPolicyAndBaseline(t *testing.T) {
	t.Helper()

	fx.assertFile(t, &fileExpectation{
		label:   "policy",
		relPath: []string{"policies", "calibrated.policy.yaml"},
		wants: []string{
			"services/billing/api/**",
			"services/billing/public/**",
			"references-secret",
		},
		forbids: []string{"- billing/api/**"},
	})

	wantFP := core.Fingerprint(core.Parts{
		RuleID:                   "CAL-002",
		SourceArchitectureID:     "web",
		TargetArchitectureID:     "db-secret",
		CanonicalEdgeKind:        string(observation.KindReferencesSecret),
		SourceQualifiedName:      "k8s/Deployment/default/web",
		TargetQualifiedName:      "k8s/Secret/default/db-secret",
		NormalizedRepositoryPath: "k8s/web.yaml",
	})
	fx.assertFile(t, &fileExpectation{
		label:   "baseline",
		relPath: []string{"exceptions", "concordia.baseline.json"},
		wants:   []string{wantFP},
	})
}

func (fx *calibrateFixture) assertCALMRatification(t *testing.T) {
	t.Helper()

	calmBytes := fx.readFile(t, []string{"architecture", "system.calm.json"})
	ratified := parseRatifiedRelationships(t, calmBytes)

	checks := []ratificationExpectation{
		{id: "rel-analytics-billing", want: true},
		{id: "rel-web-secret", want: false},
		{id: "rel-web-billing-unrelated", want: false},
	}
	for _, check := range checks {
		if ratified[check.id] != check.want {
			t.Errorf("%s ratified = %v, want %v:\n%s", check.id, ratified[check.id], check.want, string(calmBytes))
		}
	}
}

func parseRatifiedRelationships(t *testing.T, calmBytes []byte) map[string]bool {
	t.Helper()

	var doc map[string]any
	if err := json.Unmarshal(calmBytes, &doc); err != nil {
		t.Fatalf("unmarshal patched calm: %v", err)
	}

	rawRels, _ := doc["relationships"].([]any)
	ratified := make(map[string]bool, len(rawRels))

	for _, item := range rawRels {
		rel, _ := item.(map[string]any)
		id, _ := rel["unique-id"].(string)
		concordiaExt, _ := rel["concordia"].(map[string]any)
		_, hasProv := concordiaExt["provenance"]
		ratified[id] = hasProv
	}

	return ratified
}

func assertContainsAnyNeedle(t *testing.T, text string, needles []string) {
	t.Helper()

	for _, needle := range needles {
		if strings.Contains(text, needle) {
			return
		}
	}

	t.Errorf("interactive stdout missing reveal:\n%s", text)
}
