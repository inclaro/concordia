package conformance_test

import (
	"testing"

	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/exceptions"
	"github.com/inclaro/concordia/internal/observation"
)

func TestCheckPreservesLegacyV2BaselineAndWaiverDispositions(t *testing.T) {
	t.Parallel()

	onlyBoundary := func(o *conformance.CheckOptions) { o.Rules = []string{"CO-BND-001"} }

	setup := newSetup(t, nil, nil)
	first := setup.mustCheck(t, onlyBoundary)

	if len(first.Findings) != 1 {
		t.Fatalf("expected 1 boundary finding, got %d", len(first.Findings))
	}

	parts := conformance.Parts{
		RuleID:                   first.Findings[0].RuleID,
		SourceArchitectureID:     first.Findings[0].Source.ArchitectureID,
		TargetArchitectureID:     first.Findings[0].Target.ArchitectureID,
		CanonicalEdgeKind:        string(observation.KindImports),
		SourceQualifiedName:      first.Findings[0].Source.Observed.QualifiedName,
		TargetQualifiedName:      first.Findings[0].Target.Observed.QualifiedName,
		NormalizedRepositoryPath: billingFile,
	}

	legacyFP := conformance.LegacyFingerprint(parts)
	if legacyFP == first.Findings[0].Fingerprint {
		t.Fatalf("expected v3 fingerprint to differ from legacy v2 fingerprint")
	}

	// Simulate an existing concordia-fingerprint/2 baseline entry without partialFingerprint.
	writeBaseline(t, setup.dir, nil, exceptions.BaselineEntry{
		Fingerprint: legacyFP,
		RuleID:      first.Findings[0].RuleID,
		Owner:       "o",
		Reason:      "r",
		CreatedAt:   "2026-01-01T00:00:00Z",
	})

	run := setup.mustCheck(t, onlyBoundary)

	if run.Findings[0].Disposition != exceptions.DispositionBaselined {
		t.Fatalf("expected legacy v2 baseline entry to keep finding baselined, got %s", run.Findings[0].Disposition)
	}

	if len(run.Exceptions.ResolvedBaselineEntries) != 0 {
		t.Fatalf("expected no resolved entries for matched v2 baseline, got %v", run.Exceptions.ResolvedBaselineEntries)
	}

	// Simulate an existing concordia-fingerprint/2 finding waiver.
	waiversYAML := "waivers:\n  - {id: WV-V2, finding: \"" + legacyFP + "\", rule: CO-BND-001, owner: o, reason: r, expires: 2099-12-31}\n"
	waivedRun := newSetup(t, map[string]string{"exceptions/waivers.yaml": waiversYAML}, nil).mustCheck(t, onlyBoundary)

	if waivedRun.Findings[0].Disposition != exceptions.DispositionWaived {
		t.Fatalf("expected legacy v2 waiver to waive v3 finding, got %s", waivedRun.Findings[0].Disposition)
	}

	if len(waivedRun.Exceptions.OrphanedWaivers) != 0 {
		t.Fatalf("expected no orphaned waivers, got %v", waivedRun.Exceptions.OrphanedWaivers)
	}
}
