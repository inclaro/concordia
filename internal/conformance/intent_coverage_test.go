package conformance_test

import (
	"testing"

	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/intent"
)

func TestComputeIntentCoverageOmittedWhenUnmarked(t *testing.T) {
	t.Parallel()

	model := &intent.ArchitectureModel{
		Nodes:         []intent.NodeDeclaration{{ID: "a"}, {ID: "b"}},
		Relationships: []intent.RelationshipDeclaration{{ID: "r1", Source: "a", Targets: []string{"b"}}},
	}

	if got := conformance.ComputeIntentCoverage(model); got != nil {
		t.Fatalf("expected nil IntentCoverage for unmarked model, got %+v", got)
	}
}

func TestComputeIntentCoverageTalliesOrigins(t *testing.T) {
	t.Parallel()

	model := &intent.ArchitectureModel{
		Nodes: []intent.NodeDeclaration{
			{ID: "a", Provenance: &intent.IntentProvenance{Origin: intent.OriginHumanRatified, RatifiedBy: "alice"}},
			{ID: "b", Provenance: &intent.IntentProvenance{Origin: intent.OriginAgentInferred}},
			{ID: "c"},
		},
		Relationships: []intent.RelationshipDeclaration{
			{ID: "r1", Provenance: &intent.IntentProvenance{Origin: intent.OriginHumanRatified}},
			{ID: "r2"},
		},
	}

	got := conformance.ComputeIntentCoverage(model)
	if got == nil {
		t.Fatal("expected non-nil IntentCoverage")
	}

	if got.Nodes != (conformance.IntentProvenanceCounts{Total: 3, Ratified: 1, Inferred: 1, Unmarked: 1}) {
		t.Fatalf("nodes coverage = %+v", got.Nodes)
	}

	if got.Relationships != (conformance.IntentProvenanceCounts{Total: 2, Ratified: 1, Inferred: 0, Unmarked: 1}) {
		t.Fatalf("relationships coverage = %+v", got.Relationships)
	}
}
