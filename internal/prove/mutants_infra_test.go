package prove_test

import (
	"testing"

	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/prove"
)

func TestProveEffectiveAccessNetworkMutants(t *testing.T) {
	t.Parallel()

	model := &intent.ArchitectureModel{
		Nodes: []intent.NodeDeclaration{
			{ID: "gateway", Name: "Gateway"},
			{ID: "ledger-db", Name: "Ledger DB"},
		},
	}
	plan := policy.RulePlan{
		RuleID:   "PAY-NET-001",
		Name:     "Gateway cannot reach ledger DB on 5432",
		Severity: policy.SeverityError,
		Subjects: []string{"gateway"},
		Targets:  []string{"ledger-db"},
		Predicate: policy.Predicate{
			Family: policy.FamilyEffectiveAccess,
			EffectiveAccess: &policy.EffectiveAccess{
				Dimension: policy.DimensionNetwork,
				Expect:    policy.ExpectDenied,
				Ports:     []int{5432},
			},
		},
	}

	card := prove.Prove(&prove.Input{Model: model, Plans: []policy.RulePlan{plan}})
	rule := assertSingleProvenRule(t, card, 2)
	assertKilledMutant(t, rule.Mutants[0], "OPEN_NETPOL_PORT")
	assertKilledMutant(t, rule.Mutants[1], "OPEN_CLOUD_SG")
}

func TestProveEffectiveAccessRBACMutant(t *testing.T) {
	t.Parallel()

	model := &intent.ArchitectureModel{
		Nodes: []intent.NodeDeclaration{
			{ID: "web", Name: "Web"},
			{ID: "db-secret", Name: "DB Secret"},
		},
	}
	plan := policy.RulePlan{
		RuleID:   "PAY-RBAC-001",
		Name:     "Web must not be granted secret access",
		Severity: policy.SeverityError,
		Subjects: []string{"web"},
		Targets:  []string{"db-secret"},
		Predicate: policy.Predicate{
			Family: policy.FamilyEffectiveAccess,
			EffectiveAccess: &policy.EffectiveAccess{
				Dimension: policy.DimensionAuthorization,
				Expect:    policy.ExpectNotGranted,
			},
		},
	}

	card := prove.Prove(&prove.Input{Model: model, Plans: []policy.RulePlan{plan}})
	rule := assertSingleProvenRule(t, card, 1)
	assertKilledMutant(t, rule.Mutants[0], "GRANT_RBAC_VERB")
}

func TestProveTypedShareServiceAccountMutant(t *testing.T) {
	t.Parallel()

	model := &intent.ArchitectureModel{
		Nodes: []intent.NodeDeclaration{
			{ID: "controller", Name: "Controller"},
			{ID: "autoscaler-sa", Name: "Autoscaler SA"},
		},
	}

	killedPlan := policy.RulePlan{
		RuleID:   "KN-SEC-001",
		Name:     "Controller must not share autoscaler identity",
		Severity: policy.SeverityError,
		Subjects: []string{"controller"},
		Targets:  []string{"autoscaler-sa"},
		Predicate: policy.Predicate{
			Family: policy.FamilyTyped,
		},
		Obligation: &policy.ObligationSpec{
			Type:  policy.ObligationForbidden,
			Roles: policy.DefaultEvidenceRoles(),
			Relation: policy.RelationSpec{
				Kind:       observation.KindUsesRuntimeIdentity,
				Direction:  policy.DirectionFromSubject,
				TargetMode: policy.TargetExplicit,
				Target:     []string{"autoscaler-sa"},
			},
		},
	}

	requiredPlan := policy.RulePlan{
		RuleID:   "REQ-SA-001",
		Name:     "Controller requires runtime identity",
		Severity: policy.SeverityError,
		Subjects: []string{"controller"},
		Predicate: policy.Predicate{
			Family: policy.FamilyTyped,
		},
		Obligation: &policy.ObligationSpec{
			Type:  policy.ObligationRequired,
			Roles: policy.DefaultEvidenceRoles(),
			Relation: policy.RelationSpec{
				Kind:       observation.KindUsesRuntimeIdentity,
				Direction:  policy.DirectionFromSubject,
				TargetMode: policy.TargetExplicit,
				Target:     []string{"autoscaler-sa"},
			},
		},
	}

	rbacTypedPlan := policy.RulePlan{
		RuleID:   "RBAC-BIND-001",
		Name:     "Controller must not bind privileged role",
		Severity: policy.SeverityError,
		Subjects: []string{"controller"},
		Targets:  []string{"cluster-admin"},
		Predicate: policy.Predicate{
			Family: policy.FamilyTyped,
		},
		Obligation: &policy.ObligationSpec{
			Type:  policy.ObligationForbidden,
			Roles: policy.DefaultEvidenceRoles(),
			Relation: policy.RelationSpec{
				Kind:       observation.KindBindingAppliesToPrincipal,
				Direction:  policy.DirectionFromSubject,
				TargetMode: policy.TargetExplicit,
				Target:     []string{"cluster-admin"},
			},
		},
	}

	card := prove.Prove(&prove.Input{Model: model, Plans: []policy.RulePlan{killedPlan, rbacTypedPlan, requiredPlan}})
	if card.Proven != 2 || card.Unverifiable != 1 {
		t.Fatalf("expected Proven=2 Unverifiable=1, got %+v", card)
	}

	assertProvenRuleOperator(t, &card.Rules[0], "SHARE_SERVICE_ACCOUNT")
	assertProvenRuleOperator(t, &card.Rules[1], "GRANT_RBAC_VERB")
}

func assertSingleProvenRule(t *testing.T, card *prove.ProofCard, wantMutants int) *prove.RuleProof {
	t.Helper()

	if card.Proven != 1 || len(card.Rules) != 1 {
		t.Fatalf("expected 1 proven rule, got %+v", card)
	}

	rule := &card.Rules[0]
	if rule.Status != prove.StatusProven || len(rule.Mutants) != wantMutants {
		t.Fatalf("expected %d killed mutants for %s, got %+v", wantMutants, rule.RuleID, *rule)
	}

	return rule
}

func assertProvenRuleOperator(t *testing.T, rule *prove.RuleProof, wantOperator string) {
	t.Helper()

	if rule.Status != prove.StatusProven {
		t.Fatalf("expected %s killed, got %+v", wantOperator, *rule)
	}

	if len(rule.Mutants) == 0 {
		t.Fatalf("expected mutant for %s, got %+v", wantOperator, *rule)
	}

	assertKilledMutant(t, rule.Mutants[0], wantOperator)
}

func assertKilledMutant(t *testing.T, mutant prove.MutantResult, wantOperator string) {
	t.Helper()

	if mutant.Operator != wantOperator || !mutant.Killed {
		t.Fatalf("expected %s killed, got %+v", wantOperator, mutant)
	}
}
