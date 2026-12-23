package calibrate_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/calibrate"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/conformance/core"
	"github.com/inclaro/concordia/internal/exceptions"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/summarize"
	"github.com/inclaro/concordia/internal/workspace"
)

type evalCalibratedInput struct {
	model      *intent.ArchitectureModel
	byObserved map[string][]string
	plans      []policy.RulePlan
	nodes      []observation.ObservedNode
	edges      []*observation.EvidenceEdge
}

func compileCalibratedPlans(t *testing.T, policyYAML string, model *intent.ArchitectureModel) []policy.RulePlan {
	t.Helper()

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
		t.Fatalf("LoadWorkspaceFiles: %v", err)
	}

	if len(problems) != 0 {
		t.Fatalf("LoadWorkspaceFiles problems: %+v", problems)
	}

	compRes, err := policy.CompilePolicies(files, model, policy.ProviderCaps{
		SupportedCanonicalKinds: observation.CanonicalEdgeKinds(),
	}, nil)
	if err != nil {
		t.Fatalf("CompilePolicies: %v", err)
	}

	if len(compRes.Diagnostics) != 0 {
		t.Fatalf("CompilePolicies diagnostics: %+v", compRes.Diagnostics)
	}

	return compRes.Plans
}

func evalCalibrated(t *testing.T, in *evalCalibratedInput) conformance.EvaluateOutput {
	t.Helper()

	nodeMap := make(map[string]observation.ObservedNode, len(in.nodes))
	files := make([]string, 0, len(in.nodes))

	for i := range in.nodes {
		nodeMap[in.nodes[i].ObservedID] = in.nodes[i]
		if in.nodes[i].FilePath != "" {
			files = append(files, in.nodes[i].FilePath)
		}
	}

	return conformance.Evaluate(&conformance.EvaluateInput{
		Plans: in.plans,
		ReconcileInput: conformance.ReconcileInput{
			Model: in.model,
			BindingSet: binding.Set{
				ByObserved: in.byObserved,
			},
			Evidence: conformance.EvidenceSet{
				Nodes: nodeMap,
				Edges: in.edges,
			},
			CoverageInputs: conformance.CoverageInputs{
				WorkspaceFiles: files,
				CbmFiles:       files,
			},
			BindingRootsByNode: map[string][]string{
				"web":     {"apps/web/**"},
				"billing": {"services/billing/**"},
			},
			SupportedCanonicalKinds: observation.CanonicalEdgeKinds(),
		},
	})
}

func TestPublicAPIOnlyUsesBoundNodeSourceRootsAndExampleFallback(t *testing.T) {
	t.Parallel()

	plan := newPublicAPIOnlyRegressionPlan()

	compiled, err := calibrate.Compile(plan, []calibrate.Answer{
		{QuestionID: "Q-01", Choice: "A"},
		{QuestionID: "Q-02", Choice: "A"},
		{QuestionID: "Q-03", Choice: "A"},
	}, &calibrate.CompileOptions{
		KnownCALMNodes: map[string]struct{}{"web": {}, "billing": {}, "shipping": {}, "ledger": {}},
		NodeSourceRoots: map[string][]string{
			"billing": {"services/billing/**"},
			"ledger":  {"services/ledger/api/**"},
		},
	})
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	model := &intent.ArchitectureModel{
		Nodes: []intent.NodeDeclaration{
			{ID: "web", NodeType: "service"},
			{ID: "billing", NodeType: "service"},
			{ID: "shipping", NodeType: "service"},
			{ID: "ledger", NodeType: "service"},
		},
	}

	plans := compileCalibratedPlans(t, compiled.PolicyYAML, model)
	assertPublicAPISourceRoots(t, plans)
	assertPublicAPIConformanceVerdicts(t, plans[:1], model)
}

func newPublicAPIOnlyRegressionPlan() *calibrate.Plan {
	plan := &calibrate.Plan{
		SchemaVersion: calibrate.PlanSchemaVersion,
		Questions: []calibrate.Question{
			{
				ID:       "Q-01",
				Kind:     calibrate.QuestionAPIBoundary,
				Subjects: []string{"web"},
				Targets:  []string{"billing"},
				Examples: []summarize.ExampleEdge{
					{FromPath: "apps/web/main.go", ToPath: "services/billing/internal/repo.go", Kind: "imports"},
				},
				Options: []calibrate.Option{
					{Key: "A", Label: "publicApiOnly", RuleIntent: calibrate.IntentPublicAPIOnly},
				},
			},
			{
				ID:       "Q-02",
				Kind:     calibrate.QuestionAPIBoundary,
				Subjects: []string{"web"},
				Targets:  []string{"shipping"},
				Examples: []summarize.ExampleEdge{
					{FromPath: "apps/web/main.go", ToPath: "packages/shipping-svc/internal/store.go", Kind: "imports"},
				},
				Options: []calibrate.Option{
					{Key: "A", Label: "publicApiOnly", RuleIntent: calibrate.IntentPublicAPIOnly},
				},
			},
			{
				ID:       "Q-03",
				Kind:     calibrate.QuestionAPIBoundary,
				Subjects: []string{"web"},
				Targets:  []string{"ledger"},
				Options: []calibrate.Option{
					{Key: "A", Label: "publicApiOnly", RuleIntent: calibrate.IntentPublicAPIOnly},
				},
			},
		},
	}
	plan.Digest = calibrate.ComputePlanDigest(plan)

	return plan
}

func assertPublicAPISourceRoots(t *testing.T, plans []policy.RulePlan) {
	t.Helper()

	if len(plans) != 3 {
		t.Fatalf("got %d plans, want 3", len(plans))
	}

	if got := plans[0].Predicate.APISourceRoots; !slices.Equal(got, []string{"services/billing/api/**", "services/billing/public/**"}) {
		t.Errorf("Q-01 APISourceRoots = %v, want bound services/billing roots", got)
	}

	if got := plans[1].Predicate.APISourceRoots; !slices.Equal(got, []string{"packages/shipping-svc/api/**", "packages/shipping-svc/public/**"}) {
		t.Errorf("Q-02 APISourceRoots = %v, want fallback from example path", got)
	}

	if got := plans[2].Predicate.APISourceRoots; !slices.Equal(got, []string{"services/ledger/api/**"}) {
		t.Errorf("Q-03 APISourceRoots = %v, want direct api root without double /api/**", got)
	}
}

func assertPublicAPIConformanceVerdicts(t *testing.T, plans []policy.RulePlan, model *intent.ArchitectureModel) {
	t.Helper()

	// Verify real conformance evaluation distinguishes public API vs internal path for bound billing node.
	nodes := []observation.ObservedNode{
		{ObservedID: "obs-web", QualifiedName: "web.Main", FilePath: "apps/web/main.go"},
		{ObservedID: "obs-bill-api", QualifiedName: "billing.API", FilePath: "services/billing/api/client.go"},
		{ObservedID: "obs-bill-int", QualifiedName: "billing.Repo", FilePath: "services/billing/internal/repo.go"},
	}
	byObs := map[string][]string{
		"obs-web":      {"web"},
		"obs-bill-api": {"billing"},
		"obs-bill-int": {"billing"},
	}

	passOut := evalCalibrated(t, &evalCalibratedInput{
		plans: plans,
		model: model,
		nodes: nodes,
		edges: []*observation.EvidenceEdge{
			{From: "obs-web", To: "obs-bill-api", Kind: observation.KindImports, Confidence: observation.ConfidenceResolved},
		},
		byObserved: byObs,
	})
	if passOut.RuleResults[0].Verdict != conformance.VerdictPass {
		t.Fatalf("public API call verdict = %s, want pass (reasons=%+v findings=%+v)",
			passOut.RuleResults[0].Verdict, passOut.RuleResults[0].Reasons, passOut.Findings)
	}

	failOut := evalCalibrated(t, &evalCalibratedInput{
		plans: plans,
		model: model,
		nodes: nodes,
		edges: []*observation.EvidenceEdge{
			{From: "obs-web", To: "obs-bill-int", Kind: observation.KindImports, Confidence: observation.ConfidenceResolved},
		},
		byObserved: byObs,
	})
	if failOut.RuleResults[0].Verdict != conformance.VerdictViolation {
		t.Fatalf("internal API call verdict = %s, want violation", failOut.RuleResults[0].Verdict)
	}
}

func TestForbidPreservesObservedEdgeKindsAndFallsBackToDefaults(t *testing.T) {
	t.Parallel()

	plan := calibrate.BuildPlan(newForbidEdgeKindSummary(), 10)
	assertPlanEdgeKinds(t, plan)

	compiled, err := calibrate.Compile(plan, []calibrate.Answer{
		{QuestionID: "Q-01", Choice: "A"},
		{QuestionID: "Q-02", Choice: "B"},
		{QuestionID: "Q-03", Choice: "A"},
	}, &calibrate.CompileOptions{
		KnownCALMNodes: map[string]struct{}{"web": {}, "db-secret": {}, "billing": {}, "analytics": {}},
	})
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	model := &intent.ArchitectureModel{
		Nodes: []intent.NodeDeclaration{
			{ID: "web", NodeType: "service"},
			{ID: "db-secret", NodeType: "database"},
			{ID: "billing", NodeType: "service"},
			{ID: "analytics", NodeType: "service"},
		},
	}

	plans := compileCalibratedPlans(t, compiled.PolicyYAML, model)
	assertCompiledRuleEdgeKinds(t, plans)
	assertSecretEdgeViolation(t, plans[:1], model)
}

func newForbidEdgeKindSummary() *summarize.Summary {
	return &summarize.Summary{
		SchemaVersion: summarize.SchemaVersion,
		Strata: []summarize.Stratum{
			{
				ID:        "data:web->db-secret",
				Kind:      summarize.StratumDataAccess,
				From:      "web",
				To:        "db-secret",
				RiskScore: 80,
				Examples: []summarize.ExampleEdge{
					{FromPath: "k8s/web.yaml", ToPath: "k8s/secret.yaml", Kind: string(observation.KindReferencesSecret)},
				},
			},
			{
				ID:        "edge:web->billing",
				Kind:      summarize.StratumCrossModule,
				From:      "web",
				To:        "billing",
				RiskScore: 70,
				Examples: []summarize.ExampleEdge{
					{FromPath: "services/web/client.go", ToPath: "services/billing/api.go", Kind: string(observation.KindCallsService)},
				},
			},
			{
				ID:        "edge:analytics->billing",
				Kind:      summarize.StratumGitOutlier,
				From:      "analytics",
				To:        "billing",
				RiskScore: 60,
			},
		},
	}
}

func assertPlanEdgeKinds(t *testing.T, plan *calibrate.Plan) {
	t.Helper()

	if len(plan.Questions) < 3 {
		t.Fatalf("expected at least 3 questions, got %d", len(plan.Questions))
	}

	if got := plan.Questions[0].EdgeKinds; !slices.Equal(got, []string{"references-secret"}) {
		t.Fatalf("Q-01 EdgeKinds = %v, want [references-secret]", got)
	}

	if got := plan.Questions[1].EdgeKinds; !slices.Equal(got, []string{"calls-service"}) {
		t.Fatalf("Q-02 EdgeKinds = %v, want [calls-service]", got)
	}

	if len(plan.Questions[2].EdgeKinds) != 0 {
		t.Fatalf("Q-03 EdgeKinds = %v, want empty when no examples observed", plan.Questions[2].EdgeKinds)
	}
}

func assertCompiledRuleEdgeKinds(t *testing.T, plans []policy.RulePlan) {
	t.Helper()

	if len(plans) != 3 {
		t.Fatalf("got %d plans, want 3", len(plans))
	}

	if got := plans[0].Traversal.EdgeKinds; !slices.Equal(got, []observation.CanonicalEdgeKind{observation.KindReferencesSecret}) {
		t.Errorf("CAL-001 EdgeKinds = %v, want [references-secret]", got)
	}

	if got := plans[1].Traversal.EdgeKinds; !slices.Equal(got, []observation.CanonicalEdgeKind{observation.KindCallsService}) {
		t.Errorf("CAL-002 EdgeKinds = %v, want [calls-service]", got)
	}

	wantDefault := []observation.CanonicalEdgeKind{observation.KindCalls, observation.KindImports}
	if got := plans[2].Traversal.EdgeKinds; !slices.Equal(got, wantDefault) {
		t.Errorf("CAL-003 EdgeKinds = %v, want fallback %v", got, wantDefault)
	}
}

func assertSecretEdgeViolation(t *testing.T, plans []policy.RulePlan, model *intent.ArchitectureModel) {
	t.Helper()

	// Verify CAL-001 actually catches a references-secret edge in conformance evaluation.
	out := evalCalibrated(t, &evalCalibratedInput{
		plans: plans,
		model: model,
		nodes: []observation.ObservedNode{
			{ObservedID: "obs-web", QualifiedName: "k8s/Deployment/default/web", FilePath: "k8s/web.yaml"},
			{ObservedID: "obs-sec", QualifiedName: "k8s/Secret/default/db", FilePath: "k8s/secret.yaml"},
		},
		edges: []*observation.EvidenceEdge{
			{From: "obs-web", To: "obs-sec", Kind: observation.KindReferencesSecret, Confidence: observation.ConfidenceResolved},
		},
		byObserved: map[string][]string{
			"obs-web": {"web"},
			"obs-sec": {"db-secret"},
		},
	})
	if out.RuleResults[0].Verdict != conformance.VerdictViolation {
		t.Fatalf("references-secret prohibition verdict = %s, want violation", out.RuleResults[0].Verdict)
	}
}

func TestWriteBaselineEntriesMatchesRealConformanceFindings(t *testing.T) {
	t.Parallel()

	ev := newBaselineConformanceEvidence()
	plan := buildBaselineConformancePlan(t, ev)
	answers := []calibrate.Answer{{QuestionID: plan.Questions[0].ID, Choice: "B", Rationale: "Legacy baseline"}}

	compiled, err := calibrate.Compile(plan, answers, &calibrate.CompileOptions{
		KnownCALMNodes: map[string]struct{}{"analytics": {}, "billing": {}},
		RatifiedBy:     "alice@example.com",
	})
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	baselineJSON, added, err := calibrate.WriteBaselineEntries(&calibrate.BaselineWriteInput{
		Plan:        plan,
		Answers:     answers,
		Attestation: &compiled.Attestation,
		Now:         "2026-12-16T00:00:00Z",
	})
	if err != nil {
		t.Fatalf("WriteBaselineEntries: %v", err)
	}

	if added != 1 {
		t.Fatalf("added = %d, want 1", added)
	}

	baseline, err := exceptions.ParseBaselineJSON(baselineJSON, "exceptions/concordia.baseline.json")
	if err != nil {
		t.Fatalf("ParseBaselineJSON: %v", err)
	}

	assertGeneratedBaselineEntry(t, &baseline)
	assertFindingBaselined(t, compiled.PolicyYAML, ev, &baseline)
}

func newBaselineConformanceEvidence() *observation.EvidenceQueryResult {
	return &observation.EvidenceQueryResult{
		Nodes: map[string]observation.ObservedNode{
			"n1": {ObservedID: "n1", QualifiedName: "analytics.Job.Run", FilePath: "services/analytics/job.go"},
			"n2": {ObservedID: "n2", QualifiedName: "billing.Repo.Read", FilePath: "services/billing/repo.go"},
		},
		Edges: []*observation.EvidenceEdge{
			{From: "n1", To: "n2", Kind: observation.KindCallsService, Confidence: observation.ConfidenceResolved},
		},
	}
}

func buildBaselineConformancePlan(t *testing.T, ev *observation.EvidenceQueryResult) *calibrate.Plan {
	t.Helper()

	summary := summarize.Build(&summarize.Input{
		Evidence: ev,
		BindingSet: &binding.Set{
			ByObserved: map[string][]string{
				"n1": {"analytics"},
				"n2": {"billing"},
			},
		},
	})

	plan := calibrate.BuildPlan(summary, 10)
	if len(plan.Questions) == 0 || len(plan.Questions[0].Examples) == 0 {
		t.Fatalf("expected summarized question with examples, got %+v", plan.Questions)
	}

	ex := plan.Questions[0].Examples[0]
	if ex.FromQualifiedName != "analytics.Job.Run" || ex.ToQualifiedName != "billing.Repo.Read" {
		t.Fatalf("ExampleEdge qualified names not preserved: %+v", ex)
	}

	return plan
}

func assertGeneratedBaselineEntry(t *testing.T, baseline *exceptions.Baseline) {
	t.Helper()

	wantParts := core.Parts{
		RuleID:                   "CAL-001",
		SourceArchitectureID:     "analytics",
		TargetArchitectureID:     "billing",
		CanonicalEdgeKind:        string(observation.KindCallsService),
		SourceQualifiedName:      "analytics.Job.Run",
		TargetQualifiedName:      "billing.Repo.Read",
		NormalizedRepositoryPath: "services/analytics/job.go",
	}
	if baseline.Findings[0].Fingerprint != core.Fingerprint(wantParts) {
		t.Fatalf("baseline Fingerprint = %s, want %s", baseline.Findings[0].Fingerprint, core.Fingerprint(wantParts))
	}

	if baseline.Findings[0].PartialFingerprint != core.PartialFingerprint(wantParts, "", "") {
		t.Fatalf("baseline PartialFingerprint = %s, want %s", baseline.Findings[0].PartialFingerprint, core.PartialFingerprint(wantParts, "", ""))
	}
}

func assertFindingBaselined(
	t *testing.T,
	policyYAML string,
	ev *observation.EvidenceQueryResult,
	baseline *exceptions.Baseline,
) {
	t.Helper()

	// Evaluate compiled policy against observed graph and apply dispositions with the generated baseline.
	model := &intent.ArchitectureModel{
		Nodes: []intent.NodeDeclaration{
			{ID: "analytics", NodeType: "service"},
			{ID: "billing", NodeType: "service"},
		},
	}
	plans := compileCalibratedPlans(t, policyYAML, model)

	out := evalCalibrated(t, &evalCalibratedInput{
		plans: plans,
		model: model,
		nodes: []observation.ObservedNode{ev.Nodes["n1"], ev.Nodes["n2"]},
		edges: ev.Edges,
		byObserved: map[string][]string{
			"n1": {"analytics"},
			"n2": {"billing"},
		},
	})
	if len(out.Findings) != 1 {
		t.Fatalf("got %d findings, want 1", len(out.Findings))
	}

	f := &out.Findings[0]
	dispRes := exceptions.ApplyDispositions(&exceptions.DispositionInput{
		Findings: []exceptions.Key{{
			Fingerprint:        f.Fingerprint,
			PartialFingerprint: baseline.Findings[0].PartialFingerprint,
			RuleID:             f.RuleID,
			Subject:            f.Subject,
			Environment:        f.Environment,
			ObligationID:       f.ObligationID,
			LegacyFingerprints: f.LegacyFingerprints,
		}},
		Baseline: baseline,
		Now:      time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC),
		RulesRun: []string{f.RuleID},
	})

	if dispRes.Assignments[0].Disposition != exceptions.DispositionBaselined {
		t.Fatalf("finding disposition = %s, want baselined (finding fp=%s, baseline fp=%s)",
			dispRes.Assignments[0].Disposition, f.Fingerprint, baseline.Findings[0].Fingerprint)
	}
}

func TestPatchCALMOnlyRatifiesAcceptedPairsNotForbiddenOrUnrelatedPairs(t *testing.T) {
	t.Parallel()

	calmRaw, plan := newPatchCALMRegressionFixture()
	answers := []calibrate.Answer{
		{QuestionID: "Q-01", Choice: "C"},
		{QuestionID: "Q-02", Choice: "A"},
	}
	att := &calibrate.ScenarioAttestation{ID: "ATT-REL-1", RatifiedBy: "alice@example.com"}

	patched, changes, err := calibrate.PatchCALM(calmRaw, plan, answers, att)
	if err != nil {
		t.Fatalf("PatchCALM: %v", err)
	}

	// 4 touched nodes + 1 explicitly accepted relationship (rel-analytics-billing).
	if changes != 5 {
		t.Fatalf("changes = %d, want 5 (4 nodes + 1 accepted relationship)", changes)
	}

	assertRatifiedRelationshipPairs(t, patched)
}

func newPatchCALMRegressionFixture() ([]byte, *calibrate.Plan) {
	calmRaw := []byte(`{
  "$schema": "https://calm.finos.org/release/1.3/meta/calm.json",
  "nodes": [
    {"unique-id": "analytics", "node-type": "service", "name": "Analytics", "description": "Analytics"},
    {"unique-id": "billing", "node-type": "service", "name": "Billing", "description": "Billing"},
    {"unique-id": "web", "node-type": "service", "name": "Web", "description": "Web"},
    {"unique-id": "payments", "node-type": "service", "name": "Payments", "description": "Payments"}
  ],
  "relationships": [
    {
      "unique-id": "rel-analytics-billing",
      "relationship-type": {"connects": {"source": {"node": "analytics"}, "destination": {"node": "billing"}}}
    },
    {
      "unique-id": "rel-billing-analytics",
      "relationship-type": {"connects": {"source": {"node": "billing"}, "destination": {"node": "analytics"}}}
    },
    {
      "unique-id": "rel-web-payments",
      "relationship-type": {"connects": {"source": {"node": "web"}, "destination": {"node": "payments"}}}
    },
    {
      "unique-id": "rel-analytics-payments",
      "relationship-type": {"connects": {"source": {"node": "analytics"}, "destination": {"node": "payments"}}}
    }
  ]
}`)

	plan := &calibrate.Plan{
		SchemaVersion: calibrate.PlanSchemaVersion,
		Questions: []calibrate.Question{
			{
				ID:       "Q-01",
				Kind:     calibrate.QuestionBoundaryForbid,
				Subjects: []string{"analytics"},
				Targets:  []string{"billing"},
				Options: []calibrate.Option{
					{Key: "A", Label: "Forbid", RuleIntent: calibrate.IntentForbid},
					{Key: "C", Label: "Allow", RuleIntent: calibrate.IntentAllowDeclared},
				},
			},
			{
				ID:       "Q-02",
				Kind:     calibrate.QuestionBoundaryForbid,
				Subjects: []string{"web"},
				Targets:  []string{"payments"},
				Options: []calibrate.Option{
					{Key: "A", Label: "Forbid", RuleIntent: calibrate.IntentForbid},
					{Key: "C", Label: "Allow", RuleIntent: calibrate.IntentAllowDeclared},
				},
			},
		},
	}
	plan.Digest = calibrate.ComputePlanDigest(plan)

	return calmRaw, plan
}

func assertRatifiedRelationshipPairs(t *testing.T, patched []byte) {
	t.Helper()

	var doc map[string]any
	if err := json.Unmarshal(patched, &doc); err != nil {
		t.Fatalf("unmarshal patched CALM: %v", err)
	}

	rawRels, _ := doc["relationships"].([]any)
	ratifiedByID := map[string]bool{}

	for _, item := range rawRels {
		rel, _ := item.(map[string]any)
		id, _ := rel["unique-id"].(string)
		concordiaExt, _ := rel["concordia"].(map[string]any)
		_, hasProv := concordiaExt["provenance"]
		ratifiedByID[id] = hasProv
	}

	if !ratifiedByID["rel-analytics-billing"] {
		t.Errorf("rel-analytics-billing should be ratified")
	}

	for _, forbiddenOrUnrelated := range []string{"rel-billing-analytics", "rel-web-payments", "rel-analytics-payments"} {
		if ratifiedByID[forbiddenOrUnrelated] {
			t.Errorf("%s must NOT be ratified (got concordia.provenance):\n%s", forbiddenOrUnrelated, string(patched))
		}
	}

	if strings.Contains(string(patched), "cal-rel-") {
		t.Errorf("unexpected duplicate relationship appended:\n%s", string(patched))
	}
}
