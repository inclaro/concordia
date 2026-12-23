package conformance

import (
	"slices"
	"testing"

	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
)

func TestLegacyBindingGapPreD12BaselineMatches(t *testing.T) {
	t.Parallel()

	bound := &BoundEdge{
		Edge: &observation.EvidenceEdge{
			ID:          "e1",
			Kind:        observation.KindImports,
			From:        "cbm:demo:101",
			To:          "cbm:demo:202",
			Environment: "production",
		},
		From:    observation.ObservedNode{ObservedID: "cbm:demo:101", QualifiedName: "demo.a", FilePath: "a.go", StartLine: 4, Label: "Function"},
		To:      observation.ObservedNode{ObservedID: "cbm:demo:202", ScopedID: "demo:Function:demo.b", QualifiedName: "demo.b", FilePath: "b.go", StartLine: 7, Label: "Function"},
		FromIDs: []string{"svc-a"},
	}

	plan := &policy.RulePlan{RuleID: "CORE-BND-001", Severity: policy.SeverityError}
	preD12FP := LegacyTypedFingerprint(&TypedParts{
		Parts: Parts{
			RuleID:                   plan.RuleID,
			SourceArchitectureID:     "svc-a",
			CanonicalEdgeKind:        "binding-gap",
			SourceQualifiedName:      bound.From.QualifiedName,
			TargetQualifiedName:      bound.To.QualifiedName,
			NormalizedRepositoryPath: bound.To.FilePath,
		},
		Environment: bound.Edge.Environment,
		Occurrence:  bound.Edge.To,
	})
	v3FP := TypedFingerprint(&TypedParts{
		Parts: Parts{
			RuleID:                   plan.RuleID,
			SourceArchitectureID:     "svc-a",
			CanonicalEdgeKind:        "binding-gap",
			SourceQualifiedName:      bound.From.QualifiedName,
			TargetQualifiedName:      bound.To.QualifiedName,
			NormalizedRepositoryPath: bound.To.FilePath,
		},
		Environment: bound.Edge.Environment,
		Occurrence:  bound.To.ScopedID,
	})

	finding := gapFinding(plan, bound.Edge.To, bound)
	if finding.Fingerprint != v3FP {
		t.Fatalf("finding fingerprint = %s, want %s", finding.Fingerprint, v3FP)
	}

	if !slices.Contains(finding.LegacyFingerprints, preD12FP) {
		t.Fatalf("LegacyFingerprints %v missing pre-D12 numeric endpoint fingerprint %s", finding.LegacyFingerprints, preD12FP)
	}
}
