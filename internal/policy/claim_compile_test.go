package policy_test

import (
	"testing"

	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/policy"
)

func claimRule(body string) string {
	return rule("    require:\n      claim:\n" + body)
}

type claimCase struct {
	name, body, id, environment string
}

func assertClaimPlan(t *testing.T, plan *policy.RulePlan, want claimCase) {
	t.Helper()

	assertAdvisoryFamily(t, plan, policy.FamilyAssuranceClaim)
	assertNoEdgeFindings(t, plan)
	assertEmptyScope(t, plan)

	if got := plan.Predicate.AssuranceClaim; got.ID != want.id || got.Environment != want.environment {
		t.Errorf("claim = %+v", got)
	}
}

func TestCompilesAClaimRequirement(t *testing.T) {
	t.Parallel()

	// The registry is read at evaluation time, so a claim that is not registered compiles like one that is.
	for _, tc := range []claimCase{
		{"registered claim", "        id: exact-lineage\n", "exact-lineage", ""},
		{"claim with an environment", "        id: complete-resource-set\n        environment: production\n", "complete-resource-set", "production"},
		{"claim that no registry lists", "        id: slsa-build-level-3\n", "slsa-build-level-3", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			res := compileOne(t, pack(claimRule(tc.body)))
			wantCodes(t, &res)

			plan := requireSinglePlan(t, &res)
			assertClaimPlan(t, &plan, tc)
		})
	}
}

func TestAClaimRuleRefusesARuleSubject(t *testing.T) {
	t.Parallel()

	res := compileOne(t, pack(rule("    subject: {calmNodes: [billing]}\n    require:\n      claim: {id: exact-lineage}\n")))
	wantCodes(t, &res, diag.POL001)
}

func TestRejectsAClaimThatIsNotKebabCase(t *testing.T) {
	t.Parallel()

	for _, id := range []string{"ExactLineage", "exact_lineage", "-exact", "exact--lineage", "''"} {
		t.Run(id, func(t *testing.T) {
			t.Parallel()

			res := compileOne(t, pack(claimRule("        id: "+id+"\n")))
			if err := policy.ThrowOnErrors(res.Diagnostics); err == nil {
				t.Fatalf("no error for id %q", id)
			}

			if len(res.Plans) != 0 {
				t.Errorf("plans = %+v", res.Plans)
			}
		})
	}
}
