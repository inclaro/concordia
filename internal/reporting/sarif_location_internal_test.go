package reporting

import (
	"reflect"
	"testing"

	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/testutil"
)

// Only a finding about rendered documents falls back to the declared rendering source of its environment. A
// check-result finding of the same environment has no rendered source, so SARIF never points it at the chart.
func TestOnlyRenderedFindingsAreLocatedAtTheRenderingSource(t *testing.T) {
	t.Parallel()

	claimRule := conformance.RuleResult{RuleID: "ASR-REN-001", Plan: policy.RulePlan{Predicate: policy.Predicate{
		Family: policy.FamilyAssuranceClaim, AssuranceClaim: &policy.ClaimRequirement{ID: "complete-resource-set"},
	}}}
	checkRule := conformance.RuleResult{RuleID: "CHK-001", Plan: policy.RulePlan{Predicate: policy.Predicate{
		Family: policy.FamilyCheckResult, CheckResult: &policy.CheckResultRequirement{Check: "unit-tests"},
	}}}

	run := &conformance.Run{
		Rules:     []conformance.RuleResult{claimRule, checkRule},
		Assurance: &conformance.AssuranceReport{Rendered: []conformance.RenderedEntry{{Environment: "production", Source: "deploy/chart"}}},
	}

	rendered := primaryLocation(run, &conformance.Finding{RuleID: "ASR-REN-001", Environment: "production"})
	if rendered == nil || rendered.Path != "deploy/chart" {
		t.Errorf("rendered finding location = %+v, want deploy/chart", rendered)
	}

	if check := primaryLocation(run, &conformance.Finding{RuleID: "CHK-001", Environment: "production"}); check != nil {
		t.Errorf("check-result finding location = %+v, want none", check)
	}
}

func TestCodeFlowsSkipsEmptyEvidenceSteps(t *testing.T) {
	t.Parallel()

	if got := codeFlowsOf(&conformance.Finding{EvidencePath: []conformance.EvidenceStep{{}}}); got != nil {
		t.Fatalf("empty evidence produced a code flow: %#v", got)
	}
}

func TestCodeFlowsPreservesValidEvidenceAmongEmptySteps(t *testing.T) {
	t.Parallel()

	finding := testutil.SampleRun().Findings[0]

	want := codeFlowsOf(&finding)

	if len(want) == 0 {
		t.Fatal("fixture has no evidence flow")
	}

	mixed := make([]conformance.EvidenceStep, 1, 1+2*len(finding.EvidencePath))
	for _, step := range finding.EvidencePath {
		mixed = append(mixed, step, conformance.EvidenceStep{})
	}

	finding.EvidencePath = mixed
	if got := codeFlowsOf(&finding); !reflect.DeepEqual(got, want) {
		t.Errorf("mixed evidence flow = %#v, want %#v", got, want)
	}
}
