package calibrate_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/calibrate"
	"github.com/inclaro/concordia/internal/summarize"
)

type ruleIntentRejectCase struct {
	wantErr    error
	name       string
	kind       calibrate.QuestionKind
	ruleIntent string
}

func TestBuildPlanAndCompileGeneratesRulesAndDetectsInconsistency(t *testing.T) {
	t.Parallel()

	summary := &summarize.Summary{
		SchemaVersion: summarize.SchemaVersion,
		Strata: []summarize.Stratum{
			{
				ID: "cycle:1", Kind: summarize.StratumCycle, RiskScore: 100,
				Modules: []string{"billing", "shipping"}, Detail: "2 modules form a cycle",
			},
			{
				ID: "edge:analytics->billing", Kind: summarize.StratumGitOutlier, RiskScore: 75,
				From: "analytics", To: "billing", Detail: "0% co-change",
			},
		},
	}

	plan := calibrate.BuildPlan(summary, 10)
	if len(plan.Questions) != 3 {
		t.Fatalf("got %d questions, want 3 (cycle + boundary + consistency check): %+v", len(plan.Questions), plan.Questions)
	}

	if plan.Digest == "" {
		t.Fatal("expected non-empty plan digest")
	}

	assertConsistentCompilation(t, plan)
	assertInconsistentCompilation(t, plan)
}

func assertConsistentCompilation(t *testing.T, plan *calibrate.Plan) {
	t.Helper()

	// Consistent answers: forbid cycle, forbid analytics->billing, confirm CI should reject.
	consistent, err := calibrate.Compile(plan, []calibrate.Answer{
		{QuestionID: "Q-01", Choice: "A"},
		{QuestionID: "Q-02", Choice: "A"},
		{QuestionID: "Q-03", Choice: "A"},
	}, &calibrate.CompileOptions{RatifiedBy: "alice@example.com", CreatedAt: "2026-12-09"})
	if err != nil {
		t.Fatalf("Compile consistent: %v", err)
	}

	if len(consistent.Attestation.ConsistencyWarnings) != 0 {
		t.Errorf("unexpected consistency warnings: %v", consistent.Attestation.ConsistencyWarnings)
	}

	if len(consistent.Attestation.GeneratedRules) != 2 {
		t.Fatalf("generated rules = %v, want 2", consistent.Attestation.GeneratedRules)
	}

	for _, want := range []string{"kind: PolicyPack", "graphProperty: acyclic", "CAL-001", "CAL-002"} {
		if !strings.Contains(consistent.PolicyYAML, want) {
			t.Errorf("policy YAML missing %q:\n%s", want, consistent.PolicyYAML)
		}
	}
}

func assertInconsistentCompilation(t *testing.T, plan *calibrate.Plan) {
	t.Helper()

	// Contradictory answers: forbid in Q-02 but permit in Q-03 -> must warn!
	inconsistent, err := calibrate.Compile(plan, []calibrate.Answer{
		{QuestionID: "Q-02", Choice: "A"},
		{QuestionID: "Q-03", Choice: "B"},
	}, &calibrate.CompileOptions{RatifiedBy: "bob@example.com"})
	if err != nil {
		t.Fatalf("Compile inconsistent: %v", err)
	}

	if len(inconsistent.Attestation.ConsistencyWarnings) != 1 {
		t.Fatalf("consistency warnings = %v, want 1", inconsistent.Attestation.ConsistencyWarnings)
	}
}

func newValidCyclePlan() *calibrate.Plan {
	plan := &calibrate.Plan{
		SchemaVersion: calibrate.PlanSchemaVersion,
		Questions: []calibrate.Question{
			{
				ID:       "Q-01",
				Kind:     calibrate.QuestionCycle,
				Prompt:   "Should dependency cycles across [billing, shipping] be forbidden?",
				Subjects: []string{"billing", "shipping"},
				Options: []calibrate.Option{
					{Key: "A", Label: "Forbid cycles", RuleIntent: calibrate.IntentAcyclic},
					{Key: "B", Label: "Allow cycles", RuleIntent: calibrate.IntentAllowDeclared},
				},
			},
		},
		TotalCandidates: 1,
	}
	plan.Digest = calibrate.ComputePlanDigest(plan)

	return plan
}

func TestCompileRejectsSchemaVersionAndDigestTampering(t *testing.T) {
	t.Parallel()

	answers := []calibrate.Answer{{QuestionID: "Q-01", Choice: "A"}}

	cases := []struct {
		mutate  func(*calibrate.Plan)
		wantErr error
		name    string
	}{
		{
			name: "tampered ruleIntent with stale digest",
			mutate: func(plan *calibrate.Plan) {
				// Tamper option A on QuestionCycle to allow-declared without updating digest.
				plan.Questions[0].Options[0].RuleIntent = calibrate.IntentAllowDeclared
			},
			wantErr: calibrate.ErrInvalidPlanDigest,
		},
		{
			name: "missing digest",
			mutate: func(plan *calibrate.Plan) {
				plan.Digest = ""
			},
			wantErr: calibrate.ErrInvalidPlanDigest,
		},
		{
			name: "missing schemaVersion",
			mutate: func(plan *calibrate.Plan) {
				plan.SchemaVersion = ""
				plan.Digest = calibrate.ComputePlanDigest(plan)
			},
			wantErr: calibrate.ErrUnsupportedPlanVersion,
		},
		{
			name: "unsupported schemaVersion",
			mutate: func(plan *calibrate.Plan) {
				plan.SchemaVersion = "9.9"
				plan.Digest = calibrate.ComputePlanDigest(plan)
			},
			wantErr: calibrate.ErrUnsupportedPlanVersion,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			plan := newValidCyclePlan()
			tc.mutate(plan)

			out, err := calibrate.Compile(plan, answers, nil)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Compile error = %v, want %v", err, tc.wantErr)
			}

			if out != nil {
				t.Fatalf("expected nil CompiledOutput on error, got %+v", out)
			}
		})
	}
}

func TestCompileEnforcesQuestionKindRuleIntentAllowlist(t *testing.T) {
	t.Parallel()

	for _, tc := range disallowedRuleIntentCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			assertRejectedRuleIntent(t, tc)
		})
	}
}

func disallowedRuleIntentCases() []ruleIntentRejectCase {
	return []ruleIntentRejectCase{
		{
			name:       "cycle with forbid",
			kind:       calibrate.QuestionCycle,
			ruleIntent: calibrate.IntentForbid,
			wantErr:    calibrate.ErrInvalidRuleIntent,
		},
		{
			name:       "cycle with public-api-only",
			kind:       calibrate.QuestionCycle,
			ruleIntent: calibrate.IntentPublicAPIOnly,
			wantErr:    calibrate.ErrInvalidRuleIntent,
		},
		{
			name:       "api boundary with acyclic",
			kind:       calibrate.QuestionAPIBoundary,
			ruleIntent: calibrate.IntentAcyclic,
			wantErr:    calibrate.ErrInvalidRuleIntent,
		},
		{
			name:       "api boundary with forbid",
			kind:       calibrate.QuestionAPIBoundary,
			ruleIntent: calibrate.IntentForbid,
			wantErr:    calibrate.ErrInvalidRuleIntent,
		},
		{
			name:       "boundary forbid with acyclic",
			kind:       calibrate.QuestionBoundaryForbid,
			ruleIntent: calibrate.IntentAcyclic,
			wantErr:    calibrate.ErrInvalidRuleIntent,
		},
		{
			name:       "boundary forbid with confirm-forbidden",
			kind:       calibrate.QuestionBoundaryForbid,
			ruleIntent: calibrate.IntentConfirmForbidden,
			wantErr:    calibrate.ErrInvalidRuleIntent,
		},
		{
			name:       "consistency check with forbid",
			kind:       calibrate.QuestionConsistencyCheck,
			ruleIntent: calibrate.IntentForbid,
			wantErr:    calibrate.ErrInvalidRuleIntent,
		},
		{
			name:       "consistency check with allow-declared",
			kind:       calibrate.QuestionConsistencyCheck,
			ruleIntent: calibrate.IntentAllowDeclared,
			wantErr:    calibrate.ErrInvalidRuleIntent,
		},
		{
			name:       "unknown question kind",
			kind:       calibrate.QuestionKind("arbitrary-kind"),
			ruleIntent: calibrate.IntentForbid,
			wantErr:    calibrate.ErrInvalidQuestionKind,
		},
	}
}

func assertRejectedRuleIntent(t *testing.T, tc ruleIntentRejectCase) {
	t.Helper()

	plan := &calibrate.Plan{
		SchemaVersion: calibrate.PlanSchemaVersion,
		Questions: []calibrate.Question{
			{
				ID:       "Q-01",
				Kind:     tc.kind,
				Subjects: []string{"web"},
				Targets:  []string{"billing"},
				Options: []calibrate.Option{
					{Key: "A", Label: "Tampered", RuleIntent: tc.ruleIntent},
				},
			},
		},
	}
	plan.Digest = calibrate.ComputePlanDigest(plan)

	out, err := calibrate.Compile(plan, []calibrate.Answer{{QuestionID: "Q-01", Choice: "A"}}, nil)
	if !errors.Is(err, tc.wantErr) {
		t.Fatalf("Compile error = %v, want %v", err, tc.wantErr)
	}

	if out != nil {
		t.Fatalf("expected nil CompiledOutput on rejected plan, got %+v", out)
	}
}
