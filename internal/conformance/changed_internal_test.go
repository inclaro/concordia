package conformance

import (
	"slices"
	"testing"

	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/exceptions"
	"github.com/inclaro/concordia/internal/policy"
)

type wantReducedRule struct {
	scope   string
	verdict RuleVerdict
	count   int
}

func assertReducedRule(t *testing.T, got *RuleResult, want wantReducedRule) {
	t.Helper()

	if got.ChangedScope != want.scope {
		t.Errorf("%s scope = %q, want %q", got.RuleID, got.ChangedScope, want.scope)
	}

	if got.FindingCount != want.count {
		t.Errorf("%s finding count = %d, want %d", got.RuleID, got.FindingCount, want.count)
	}

	if got.Verdict != want.verdict {
		t.Errorf("%s verdict = %s, want %s", got.RuleID, got.Verdict, want.verdict)
	}
}

func TestReduceToChangedKeepsFullScopeRules(t *testing.T) {
	t.Parallel()

	rules := []RuleResult{
		{RuleID: "R1", Family: policy.FamilyBoundary, Verdict: VerdictViolation, FindingCount: 2},
		{RuleID: "R2", Family: policy.FamilyAcyclic, Verdict: VerdictPass},
		{RuleID: "R3", Family: policy.FamilyDeclaredOnly, Verdict: VerdictViolation, FindingCount: 1},
		{RuleID: "R4", Family: policy.FamilyDeclaredOnly, Verdict: VerdictViolation, FindingCount: 1, Reasons: []Reason{{Code: "CO-CON-021"}}},
	}
	findings := []Finding{
		{RuleID: "R1", Location: &Location{Path: "a.go", Line: 1}},
		{RuleID: "R1", Location: &Location{Path: "b.go", Line: 1}},
		{RuleID: "R3", Location: &Location{Path: "b.go"}},
		{RuleID: "R4", Location: &Location{Path: "b.go"}},
	}

	out, kept := reduceToChanged(rules, findings, map[string]struct{}{"a.go": {}})

	if len(kept) != 1 || kept[0].Location.Path != "a.go" {
		t.Fatalf("kept %+v", kept)
	}

	assertReducedRule(t, &out[0], wantReducedRule{scope: "reduced", count: 1, verdict: VerdictViolation})
	assertReducedRule(t, &out[1], wantReducedRule{scope: "full", count: 0, verdict: VerdictPass})
	assertReducedRule(t, &out[2], wantReducedRule{scope: "reduced", count: 0, verdict: VerdictPass})
	assertReducedRule(t, &out[3], wantReducedRule{scope: "reduced", count: 0, verdict: VerdictUnknown})

	if got := fullScopeRules(out); !slices.Equal(got, []string{"R2"}) {
		t.Errorf("full %v", got)
	}
}

func TestReduceToChangedDoesNotCountBindingGapsAsViolations(t *testing.T) {
	t.Parallel()

	rules := []RuleResult{{
		RuleID: "R1", Family: policy.FamilyBoundary, Verdict: VerdictViolation,
		FindingCount: 1, Reasons: []Reason{{Code: "CO-CON-021"}},
	}}
	findings := []Finding{
		{RuleID: "R1", Location: &Location{Path: "unchanged.go"}},
		{RuleID: "R1", Kind: KindBindingGap, Location: &Location{Path: "changed.go"}},
	}

	out, kept := reduceToChanged(rules, findings, map[string]struct{}{"changed.go": {}})

	if len(kept) != 1 {
		t.Fatalf("kept %+v, want only the changed binding gap", kept)
	}

	if kept[0].Kind != KindBindingGap || kept[0].Location.Path != "changed.go" {
		t.Errorf("kept %+v, want the changed binding gap", kept[0])
	}

	if out[0].Verdict != VerdictUnknown || out[0].FindingCount != 0 {
		t.Errorf("rule %+v, want unknown with no violation findings", out[0])
	}
}

func TestReduceToChangedMatchesEvidenceAndRelated(t *testing.T) {
	t.Parallel()

	f := Finding{
		RuleID: "R", Location: &Location{Path: "x.go"}, RelatedLocations: []Location{{Path: "r.go"}},
		EvidencePath: []EvidenceStep{{Edge: &StepEdge{Location: &Location{Path: "e.go"}}}},
	}

	for _, p := range []string{"x.go", "r.go", "e.go"} {
		if !touchesChanged(&f, map[string]struct{}{p: {}}) {
			t.Errorf("%s not touched", p)
		}
	}

	if touchesChanged(&f, map[string]struct{}{"z.go": {}}) {
		t.Error("z.go touched")
	}
}

func TestReduceToChangedBaselinedWithCoverageReasonsPasses(t *testing.T) {
	t.Parallel()

	rules := []RuleResult{
		{
			RuleID: "R-pass-021", Family: policy.FamilyBoundary, Verdict: VerdictViolation,
			FindingCount: 1, Reasons: []Reason{{Code: diag.CON021}},
		},
		{
			RuleID: "R-pass-026", Family: policy.FamilyBoundary, Verdict: VerdictViolation,
			FindingCount: 1, Reasons: []Reason{{Code: diag.CON026}},
		},
		{
			RuleID: "R-pass-023", Family: policy.FamilyBoundary, Verdict: VerdictViolation,
			FindingCount: 1, Reasons: []Reason{{Code: diag.CON023}},
		},
		{
			RuleID: "R-pass-all", Family: policy.FamilyBoundary, Verdict: VerdictViolation,
			FindingCount: 1, Reasons: []Reason{{Code: diag.CON021}, {Code: diag.CON026}, {Code: diag.CON023}},
		},
		{
			RuleID: "R-unbaselined", Family: policy.FamilyBoundary, Verdict: VerdictViolation,
			FindingCount: 1, Reasons: []Reason{{Code: diag.CON023}},
		},
		{
			RuleID: "R-noncoverage", Family: policy.FamilyBoundary, Verdict: VerdictViolation,
			FindingCount: 1, Reasons: []Reason{{Code: diag.BND005}},
		},
	}
	findings := []Finding{
		{RuleID: "R-pass-021", Disposition: exceptions.DispositionBaselined, Location: &Location{Path: "unchanged.go"}},
		{RuleID: "R-pass-026", Disposition: exceptions.DispositionBaselined, Location: &Location{Path: "unchanged.go"}},
		{RuleID: "R-pass-023", Disposition: exceptions.DispositionBaselined, Location: &Location{Path: "unchanged.go"}},
		{RuleID: "R-pass-all", Disposition: exceptions.DispositionBaselined, Location: &Location{Path: "unchanged.go"}},
		{RuleID: "R-unbaselined", Disposition: exceptions.DispositionActive, Location: &Location{Path: "unchanged.go"}},
		{RuleID: "R-noncoverage", Disposition: exceptions.DispositionBaselined, Location: &Location{Path: "unchanged.go"}},
	}

	out, kept := reduceToChanged(rules, findings, map[string]struct{}{"changed.go": {}})
	if len(kept) != 0 {
		t.Fatalf("kept %+v, want empty", kept)
	}

	want := map[string]RuleVerdict{
		"R-pass-021":    VerdictPass,
		"R-pass-026":    VerdictPass,
		"R-pass-023":    VerdictPass,
		"R-pass-all":    VerdictPass,
		"R-unbaselined": VerdictUnknown,
		"R-noncoverage": VerdictUnknown,
	}
	for i := range out {
		if out[i].Verdict != want[out[i].RuleID] {
			t.Errorf("%s verdict = %s, want %s", out[i].RuleID, out[i].Verdict, want[out[i].RuleID])
		}
	}
}
