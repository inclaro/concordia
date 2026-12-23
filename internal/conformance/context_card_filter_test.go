package conformance_test

import (
	"testing"

	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/policy"
)

func TestFilterPlansForFilesRetainsNonSourceRootBoundRules(t *testing.T) {
	t.Parallel()

	model := &intent.ArchitectureModel{
		Nodes: []intent.NodeDeclaration{
			{ID: "billing", NodeType: "service"},
			{ID: "payments", NodeType: "service"},
		},
	}
	bindings := []binding.Binding{
		{
			ID:              "bind-billing-pkg",
			ArchitectureRef: "calm:node:billing",
			Match:           []binding.Match{{Kind: binding.MatchPackage, Value: "com.acme.billing"}},
		},
	}
	plans := []policy.RulePlan{
		{
			RuleID:   "ARCH-PKG-001",
			Subjects: []string{"billing"},
			Targets:  []string{"payments"},
		},
	}

	kept := conformance.FilterPlansForFiles(&conformance.PlanFilterInput{
		Model:    model,
		Bindings: bindings,
		Plans:    plans,
		Paths:    []string{"src/billing/Charge.java"},
	})
	if len(kept) != 1 || kept[0].RuleID != "ARCH-PKG-001" {
		t.Fatalf("expected non-sourceRoot rule ARCH-PKG-001 to be retained, got %+v", kept)
	}
}
