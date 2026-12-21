package prove_test

import (
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/prove"
)

func TestProveKillsBoundaryAcyclicAndPublicAPIMutants(t *testing.T) {
	t.Parallel()

	model := &intent.ArchitectureModel{
		Nodes: []intent.NodeDeclaration{
			{ID: "billing", NodeType: "service"},
			{ID: "shipping", NodeType: "service"},
			{ID: "analytics", NodeType: "service"},
		},
	}

	evReqs := policy.EvidenceRequirements{
		MinimumConfidence: observation.ConfidenceSyntactic,
		MinimumCoverage:   0.9,
		OnUnknown:         policy.UnknownFail,
	}

	plans := []policy.RulePlan{
		{
			RuleID: "R-BND", Name: "Forbid shipping->billing", Severity: policy.SeverityError,
			Predicate: policy.Predicate{Family: policy.FamilyBoundary, Allow: &policy.BoundaryAllow{}},
			Subjects:  []string{"shipping"}, Targets: []string{"billing"},
			Traversal:            policy.Traversal{Direction: "outbound", EdgeKinds: []observation.CanonicalEdgeKind{observation.KindImports}},
			EvidenceRequirements: evReqs,
		},
		{
			RuleID: "R-CYC", Name: "Acyclic billing/shipping", Severity: policy.SeverityError,
			Predicate:            policy.Predicate{Family: policy.FamilyAcyclic, CollapseBy: policy.CollapseByArchitectureBinding},
			Subjects:             []string{"billing", "shipping"},
			Traversal:            policy.Traversal{Direction: "outbound", EdgeKinds: []observation.CanonicalEdgeKind{observation.KindImports}},
			EvidenceRequirements: evReqs,
		},
		{
			RuleID: "R-API", Name: "Public API only for billing", Severity: policy.SeverityError,
			Predicate: policy.Predicate{Family: policy.FamilyPublicAPIOnly, APISourceRoots: []string{"services/billing/api/**"}},
			Subjects:  []string{"shipping"}, Targets: []string{"billing"},
			Traversal:            policy.Traversal{Direction: "outbound", EdgeKinds: []observation.CanonicalEdgeKind{observation.KindImports}},
			EvidenceRequirements: evReqs,
		},
		{
			RuleID: "R-CLAIM", Name: "Assurance claim", Severity: policy.SeverityError,
			Predicate:            policy.Predicate{Family: policy.FamilyAssuranceClaim},
			EvidenceRequirements: evReqs,
		},
	}

	card := prove.Prove(&prove.Input{Model: model, Plans: plans})
	assertProofCounts(t, card, proofCounts{proven: 3, weak: 0, unverifiable: 1})

	if card.Digest == "" {
		t.Fatal("expected non-empty proof digest")
	}

	pretty := prove.FormatPretty(card)
	for _, want := range []string{"[PROVEN] R-BND", "[PROVEN] R-CYC", "[PROVEN] R-API", "[UNVERIFIABLE] R-CLAIM"} {
		if !strings.Contains(pretty, want) {
			t.Errorf("pretty card missing %q:\n%s", want, pretty)
		}
	}
}

type proofCounts struct {
	proven       int
	weak         int
	unverifiable int
}

func assertProofCounts(t *testing.T, card *prove.ProofCard, want proofCounts) {
	t.Helper()

	got := proofCounts{
		proven:       card.Proven,
		weak:         card.Weak,
		unverifiable: card.Unverifiable,
	}
	if got != want {
		t.Fatalf("counts = proven:%d weak:%d unverifiable:%d, want %d/%d/%d\n%s",
			card.Proven, card.Weak, card.Unverifiable, want.proven, want.weak, want.unverifiable, prove.FormatPretty(card))
	}
}
