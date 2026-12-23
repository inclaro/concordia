package conformance

import (
	"testing"
	"time"

	"github.com/inclaro/concordia/internal/exceptions"
	"github.com/inclaro/concordia/internal/observation"
)

func TestPartialFingerprintOfSeparatesSymbolsAndOccurrences(t *testing.T) {
	t.Parallel()

	base := Finding{
		Fingerprint:  "sha256:base-exact",
		RuleID:       "CO-POL-020",
		Kind:         KindObligationViolation,
		Environment:  "prod",
		ObligationID: "ob-1",
		Occurrence:   "container=api",
		Location:     &Location{Path: "k8s/prod/deployment.yaml", Line: 10},
		Edge:         &EdgeRef{Kind: observation.KindUsesImage},
		Source: Endpoint{
			ArchitectureID: "api",
			Observed:       &ObservedRef{QualifiedName: "k8s::apps/Deployment/prod/api"},
		},
		Target: Endpoint{
			ArchitectureID: "image",
			Observed:       &ObservedRef{QualifiedName: "registry.example.com/shop/api"},
		},
	}

	basePartial := partialFingerprintOf(&base)

	// Qualification-prefix shift with identical leaf symbols and occurrence produces the same partial fingerprint.
	shifted := base
	shifted.Fingerprint = "sha256:shifted-exact"
	shifted.Source.Observed = &ObservedRef{QualifiedName: "cluster.k8s.Deployment.api"}
	shifted.Target.Observed = &ObservedRef{QualifiedName: "mirror.internal/api"}

	if got := partialFingerprintOf(&shifted); got != basePartial {
		t.Fatalf("prefix shift changed partial fingerprint: %s vs %s", got, basePartial)
	}

	// Different leaf symbol in the same file/rule/pair/occurrence must not match.
	diffSymbol := base
	diffSymbol.Fingerprint = "sha256:diff-sym-exact"
	diffSymbol.Target.Observed = &ObservedRef{QualifiedName: "registry.example.com/shop/worker"}

	// Different occurrence in the same file/rule/pair/symbol must not match.
	diffOcc := base
	diffOcc.Fingerprint = "sha256:diff-occ-exact"
	diffOcc.Occurrence = "container=sidecar"

	baseline := &exceptions.Baseline{
		SchemaVersion: exceptions.BaselineVersion,
		Findings: []exceptions.BaselineEntry{{
			Fingerprint:        base.Fingerprint,
			PartialFingerprint: basePartial,
			RuleID:             base.RuleID,
			Owner:              "team-platform",
			Reason:             "Inherited",
			CreatedAt:          "2026-01-01T00:00:00Z",
		}},
	}

	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	ran := []string{base.RuleID}

	shiftRes := exceptions.ApplyDispositions(&exceptions.DispositionInput{Findings: findingKeys([]Finding{shifted}), Baseline: baseline, Now: now, RulesRun: ran})
	if shiftRes.Assignments[0].Disposition != exceptions.DispositionBaselined {
		t.Fatalf("expected shifted finding to be baselined, got %s", shiftRes.Assignments[0].Disposition)
	}

	diffSymRes := exceptions.ApplyDispositions(&exceptions.DispositionInput{Findings: findingKeys([]Finding{diffSymbol}), Baseline: baseline, Now: now, RulesRun: ran})
	if diffSymRes.Assignments[0].Disposition != exceptions.DispositionActive {
		t.Fatalf("expected different symbol to stay active, got %s", diffSymRes.Assignments[0].Disposition)
	}

	diffOccRes := exceptions.ApplyDispositions(&exceptions.DispositionInput{Findings: findingKeys([]Finding{diffOcc}), Baseline: baseline, Now: now, RulesRun: ran})
	if diffOccRes.Assignments[0].Disposition != exceptions.DispositionActive {
		t.Fatalf("expected different occurrence to stay active, got %s", diffOccRes.Assignments[0].Disposition)
	}
}
