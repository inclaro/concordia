package cli_test

import (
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

func TestCalibratePlanAndApplyEndToEnd(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	testutil.WriteTree(t, dir, map[string]string{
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

	planRes := runIn(t, dir, "calibrate", "--plan", "--from-summary", "summary.json", "--format", "json", "--output", "plan.json")
	if planRes.Code != 0 {
		t.Fatalf("calibrate --plan exit = %d, stderr = %q", planRes.Code, planRes.Stderr)
	}

	applyRes := runIn(t, dir, "calibrate", "--plan-file", "plan.json", "--apply", "answers.json", "--ratified-by", "alice@example.com")
	if applyRes.Code != 0 {
		t.Fatalf("calibrate --apply exit = %d, stderr = %q", applyRes.Code, applyRes.Stderr)
	}

	policyData, err := os.ReadFile(filepath.Join(dir, "policies", "calibrated.policy.yaml"))
	if err != nil {
		t.Fatalf("read policy: %v", err)
	}

	if !strings.Contains(string(policyData), "CAL-001") {
		t.Errorf("policy missing CAL-001:\n%s", string(policyData))
	}

	attData, err := os.ReadFile(filepath.Join(dir, "governance", "attestations", "ATT-001.yaml"))
	if err != nil {
		t.Fatalf("read attestation: %v", err)
	}

	if !strings.Contains(string(attData), "ratifiedBy: alice@example.com") {
		t.Errorf("attestation missing ratifiedBy:\n%s", string(attData))
	}
}

func TestCalibrateInteractivePatchCALMAndWriteBaseline(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	testutil.WriteTree(t, dir, map[string]string{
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

	res := runWith(t, &runConfig{
		Dir:   dir,
		Stdin: "B\nA\n",
	}, "calibrate", "--from-summary", "summary.json", "--patch-calm", "--write-baseline", "--ratified-by", "alice@example.com")
	if res.Code != 0 {
		t.Fatalf("interactive calibrate exit = %d, stderr = %q, stdout = %q", res.Code, res.Stderr, res.Stdout)
	}

	if !strings.Contains(res.Stdout, "Observed:") && !strings.Contains(res.Stdout, "Observed in codebase:") {
		t.Errorf("interactive stdout missing reveal:\n%s", res.Stdout)
	}

	calmData, err := os.ReadFile(filepath.Join(dir, "architecture", "system.calm.json"))
	if err != nil {
		t.Fatalf("read patched calm: %v", err)
	}

	if !strings.Contains(string(calmData), "human-ratified") {
		t.Errorf("CALM not patched with human-ratified provenance:\n%s", string(calmData))
	}

	baseData, err := os.ReadFile(filepath.Join(dir, "exceptions", "concordia.baseline.json"))
	if err != nil {
		t.Fatalf("read baseline: %v", err)
	}

	if !strings.Contains(string(baseData), `"ruleId": "CAL-001"`) {
		t.Errorf("baseline missing CAL-001 entry:\n%s", string(baseData))
	}
}

func TestCalibrateApplyUsesBindingSourceRootsAndPreservesKindsAndPatchPairs(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeCalibrationRegressionWorkspace(t, dir, buildCalibrationRegressionPlan(t))

	res := runIn(t, dir, "calibrate", "--plan-file", "plan.json", "--apply", "answers.json", "--patch-calm", "--write-baseline", "--ratified-by", "alice@example.com")
	if res.Code != 0 {
		t.Fatalf("calibrate --apply exit = %d, stderr = %q, stdout = %q", res.Code, res.Stderr, res.Stdout)
	}

	assertCalibratedPolicyAndBaseline(t, dir)
	assertCalibratedCALMRatification(t, dir)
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

func writeCalibrationRegressionWorkspace(t *testing.T, dir, planJSON string) {
	t.Helper()

	testutil.WriteTree(t, dir, map[string]string{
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
		"plan.json": planJSON,
		"answers.json": `{"answers": [
  {"questionId": "Q-01", "choice": "A"},
  {"questionId": "Q-02", "choice": "B"},
  {"questionId": "Q-03", "choice": "C"}
]}`,
	})
}

func assertCalibratedPolicyAndBaseline(t *testing.T, dir string) {
	t.Helper()

	policyBytes, err := os.ReadFile(filepath.Join(dir, "policies", "calibrated.policy.yaml"))
	if err != nil {
		t.Fatalf("read policy: %v", err)
	}

	policyText := string(policyBytes)
	if !strings.Contains(policyText, "services/billing/api/**") || !strings.Contains(policyText, "services/billing/public/**") {
		t.Errorf("policy missing bound billing sourceRoots:\n%s", policyText)
	}

	if strings.Contains(policyText, "- billing/api/**") {
		t.Errorf("policy still contains naive <nodeId>/api/** root:\n%s", policyText)
	}

	if !strings.Contains(policyText, "references-secret") {
		t.Errorf("policy missing preserved references-secret edge kind:\n%s", policyText)
	}

	baseBytes, err := os.ReadFile(filepath.Join(dir, "exceptions", "concordia.baseline.json"))
	if err != nil {
		t.Fatalf("read baseline: %v", err)
	}

	wantFP := core.Fingerprint(core.Parts{
		RuleID:                   "CAL-002",
		SourceArchitectureID:     "web",
		TargetArchitectureID:     "db-secret",
		CanonicalEdgeKind:        string(observation.KindReferencesSecret),
		SourceQualifiedName:      "k8s/Deployment/default/web",
		TargetQualifiedName:      "k8s/Secret/default/db-secret",
		NormalizedRepositoryPath: "k8s/web.yaml",
	})
	if !strings.Contains(string(baseBytes), wantFP) {
		t.Errorf("baseline missing real conformance fingerprint %s:\n%s", wantFP, string(baseBytes))
	}
}

func assertCalibratedCALMRatification(t *testing.T, dir string) {
	t.Helper()

	calmBytes, err := os.ReadFile(filepath.Join(dir, "architecture", "system.calm.json"))
	if err != nil {
		t.Fatalf("read patched calm: %v", err)
	}

	var doc map[string]any
	if err := json.Unmarshal(calmBytes, &doc); err != nil {
		t.Fatalf("unmarshal patched calm: %v", err)
	}

	rawRels, _ := doc["relationships"].([]any)
	ratified := map[string]bool{}

	for _, item := range rawRels {
		rel, _ := item.(map[string]any)
		id, _ := rel["unique-id"].(string)
		concordiaExt, _ := rel["concordia"].(map[string]any)
		_, hasProv := concordiaExt["provenance"]
		ratified[id] = hasProv
	}

	if !ratified["rel-analytics-billing"] {
		t.Errorf("rel-analytics-billing should be ratified:\n%s", string(calmBytes))
	}

	if ratified["rel-web-secret"] {
		t.Errorf("forbidden rel-web-secret must NOT be ratified:\n%s", string(calmBytes))
	}

	if ratified["rel-web-billing-unrelated"] {
		t.Errorf("unrelated rel-web-billing-unrelated must NOT be ratified:\n%s", string(calmBytes))
	}
}
