package calibrate_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/calibrate"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/workspace"
)

func TestCompilePublicAPIOnlyPassesPolicySchemaAndResolvesKnownCALMNodes(t *testing.T) {
	t.Parallel()

	plan := newPublicAPIReviewPlan()

	compiled, err := calibrate.Compile(plan, []calibrate.Answer{
		{QuestionID: "Q-01", Choice: "A"},
		{QuestionID: "Q-02", Choice: "B"},
		{QuestionID: "Q-03", Choice: "A"},
	}, &calibrate.CompileOptions{
		KnownCALMNodes: map[string]struct{}{
			"web":      {},
			"billing":  {},
			"payments": {},
		},
		RatifiedBy: "lead-arch",
		CreatedAt:  "2026-12-10T00:00:00Z",
	})
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	assertPublicAPIReviewAttestation(t, compiled)
	assertCompiledPolicyPackValid(t, compiled.PolicyYAML)
}

func newPublicAPIReviewPlan() *calibrate.Plan {
	plan := &calibrate.Plan{
		SchemaVersion: calibrate.PlanSchemaVersion,
		Questions: []calibrate.Question{
			{
				ID:       "Q-01",
				Kind:     calibrate.QuestionAPIBoundary,
				Subjects: []string{"web"},
				Targets:  []string{"billing"},
				Options: []calibrate.Option{
					{Key: "A", Label: "publicApiOnly", RuleIntent: calibrate.IntentPublicAPIOnly},
				},
			},
			{
				ID:       "Q-02",
				Kind:     calibrate.QuestionBoundaryForbid,
				Subjects: []string{"web"},
				Targets:  []string{"payments"},
				Options: []calibrate.Option{
					{Key: "B", Label: "baseline", RuleIntent: calibrate.IntentForbidBaseline},
				},
			},
			{
				ID:       "Q-03",
				Kind:     calibrate.QuestionBoundaryForbid,
				Subjects: []string{"services/unbound-dir"},
				Targets:  []string{"payments"},
				Options: []calibrate.Option{
					{Key: "A", Label: "forbid", RuleIntent: calibrate.IntentForbid},
				},
			},
		},
	}
	plan.Digest = calibrate.ComputePlanDigest(plan)

	return plan
}

func assertPublicAPIReviewAttestation(t *testing.T, compiled *calibrate.CompiledOutput) {
	t.Helper()

	// Q-03 must be skipped with a warning because services/unbound-dir is not a known CALM node.
	if len(compiled.Attestation.GeneratedRules) != 2 {
		t.Fatalf("GeneratedRules = %v, want 2 (Q-01 and Q-02 only)", compiled.Attestation.GeneratedRules)
	}

	if len(compiled.Attestation.BaselinePendingRules) != 1 || compiled.Attestation.BaselinePendingRules[0] != "CAL-002" {
		t.Fatalf("BaselinePendingRules = %v, want [CAL-002]", compiled.Attestation.BaselinePendingRules)
	}

	if !strings.Contains(compiled.PolicyYAML, "sourceRoots:") || strings.Contains(compiled.PolicyYAML, "apiSourceRoots:") {
		t.Fatalf("expected nested api.sourceRoots in policy YAML:\n%s", compiled.PolicyYAML)
	}

	if len(compiled.Attestation.ConsistencyWarnings) == 0 || !strings.Contains(compiled.Attestation.ConsistencyWarnings[0], "services/unbound-dir") {
		t.Fatalf("expected unresolved module warning, got %v", compiled.Attestation.ConsistencyWarnings)
	}
}

func assertCompiledPolicyPackValid(t *testing.T, policyYAML string) {
	t.Helper()

	// Validate the generated YAML directly through Concordia's real policy loader and compiler!
	dir := t.TempDir()
	packFile := filepath.Join(dir, "calibrated.policy.yaml")

	if err := os.WriteFile(packFile, []byte(policyYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	files, problems, err := policy.LoadWorkspaceFiles(&workspace.Workspace{
		Root:     dir,
		Policies: workspace.Policies{Files: []string{"calibrated.policy.yaml"}},
	})
	if err != nil {
		t.Fatalf("policy.LoadWorkspaceFiles failed on compiled YAML: %v\n%s", err, policyYAML)
	}

	if len(problems) != 0 {
		t.Fatalf("compiled PolicyPack loader problems: %+v\n%s", problems, policyYAML)
	}

	model := &intent.ArchitectureModel{
		Nodes: []intent.NodeDeclaration{
			{ID: "web", NodeType: "service"},
			{ID: "billing", NodeType: "service"},
			{ID: "payments", NodeType: "service"},
		},
	}

	compRes, err := policy.CompilePolicies(files, model, policy.ProviderCaps{SupportedCanonicalKinds: observation.CanonicalEdgeKinds()}, nil)
	if err != nil {
		t.Fatalf("policy.CompilePolicies failed: %v\n%s", err, policyYAML)
	}

	if len(compRes.Diagnostics) != 0 || len(compRes.Plans) != 2 {
		t.Fatalf("compiled PolicyPack failed compiler validation: diags=%+v plans=%d\n%s", compRes.Diagnostics, len(compRes.Plans), policyYAML)
	}
}
