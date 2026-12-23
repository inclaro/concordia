package exceptions_test

import (
	"testing"
	"time"

	"github.com/inclaro/concordia/internal/exceptions"
)

func TestPartialFingerprintMatchesAtMostOneUnmatchedFinding(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	baseline := &exceptions.Baseline{
		Findings: []exceptions.BaselineEntry{
			{
				RuleID:             "ARCH-001",
				Fingerprint:        "sha256:exact-old",
				PartialFingerprint: "sha256:partial-same-file",
			},
		},
	}

	assertExactMatchConsumesBaselineEntry(t, baseline, now)
	assertShiftedFindingsConsumeAtMostOneEntry(t, baseline, now)
}

func assertExactMatchConsumesBaselineEntry(t *testing.T, baseline *exceptions.Baseline, now time.Time) {
	t.Helper()

	// Case 1: Existing violation still present by exact fingerprint + brand new violation
	// sharing the same PartialFingerprint. The exact match consumes the baseline entry,
	// so the new violation MUST stay active.
	res := exceptions.ApplyDispositions(&exceptions.DispositionInput{
		Findings: []exceptions.Key{
			{RuleID: "ARCH-001", Fingerprint: "sha256:exact-old", PartialFingerprint: "sha256:partial-same-file"},
			{RuleID: "ARCH-001", Fingerprint: "sha256:exact-new", PartialFingerprint: "sha256:partial-same-file"},
		},
		Baseline: baseline,
		Now:      now,
		RulesRun: []string{"ARCH-001"},
	})

	if res.Assignments[0].Disposition != exceptions.DispositionBaselined {
		t.Fatalf("existing finding = %s, want baselined", res.Assignments[0].Disposition)
	}

	if res.Assignments[1].Disposition != exceptions.DispositionActive {
		t.Fatalf("new finding sharing partial key = %s, want active", res.Assignments[1].Disposition)
	}
}

func assertShiftedFindingsConsumeAtMostOneEntry(t *testing.T, baseline *exceptions.Baseline, now time.Time) {
	t.Helper()

	// Case 2: Original finding shifted its exact fingerprint (re-qualification) AND a second
	// new violation was added. Only ONE finding may consume the single baseline entry.
	res := exceptions.ApplyDispositions(&exceptions.DispositionInput{
		Findings: []exceptions.Key{
			{RuleID: "ARCH-001", Fingerprint: "sha256:shifted-1", PartialFingerprint: "sha256:partial-same-file"},
			{RuleID: "ARCH-001", Fingerprint: "sha256:shifted-2", PartialFingerprint: "sha256:partial-same-file"},
		},
		Baseline: baseline,
		Now:      now,
		RulesRun: []string{"ARCH-001"},
	})

	baselinedCount, activeCount := countPartialDispositions(res.Assignments)
	if baselinedCount != 1 || activeCount != 1 {
		t.Fatalf("expected 1 baselined + 1 active, got baselined=%d active=%d", baselinedCount, activeCount)
	}
}

func countPartialDispositions(assignments []exceptions.Assignment) (baselined, active int) {
	for _, assignment := range assignments {
		switch assignment.Disposition {
		case exceptions.DispositionBaselined:
			baselined++
		case exceptions.DispositionActive:
			active++
		case exceptions.DispositionWaived, exceptions.DispositionExpiredWaiver:
		}
	}

	return baselined, active
}

func TestExactBaselineReservedWhenWaiverWins(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	baseline := &exceptions.Baseline{
		Findings: []exceptions.BaselineEntry{
			{
				RuleID:             "ARCH-001",
				Fingerprint:        "sha256:a",
				PartialFingerprint: "sha256:p",
			},
		},
	}
	waivers := []exceptions.Waiver{
		{
			ID:      "W-1",
			Rule:    "ARCH-001",
			Finding: "sha256:a",
			Expires: "2027-01-01",
		},
	}

	res := exceptions.ApplyDispositions(&exceptions.DispositionInput{
		Findings: []exceptions.Key{
			{RuleID: "ARCH-001", Fingerprint: "sha256:a", PartialFingerprint: "sha256:p"},
			{RuleID: "ARCH-001", Fingerprint: "sha256:b", PartialFingerprint: "sha256:p"},
		},
		Baseline: baseline,
		Waivers:  waivers,
		Now:      now,
		RulesRun: []string{"ARCH-001"},
	})

	if res.Assignments[0].Disposition != exceptions.DispositionWaived {
		t.Fatalf("finding A = %s, want waived", res.Assignments[0].Disposition)
	}

	if res.Assignments[1].Disposition != exceptions.DispositionActive {
		t.Fatalf("finding B = %s, want active (exact baseline entry A reserved)", res.Assignments[1].Disposition)
	}

	if len(res.ResolvedBaselineEntries) != 0 {
		t.Fatalf("resolved = %v, want none", res.ResolvedBaselineEntries)
	}
}

func TestExpiredPartialDoesNotHideAllocatedActiveBaselineInResolved(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	baseline := &exceptions.Baseline{
		Findings: []exceptions.BaselineEntry{
			{
				RuleID:             "ARCH-001",
				Fingerprint:        "sha256:expired-e",
				PartialFingerprint: "sha256:p",
				ExpiresAt:          "2026-12-01",
			},
			{
				RuleID:             "ARCH-001",
				Fingerprint:        "sha256:active-a",
				PartialFingerprint: "sha256:p",
			},
		},
	}

	res := exceptions.ApplyDispositions(&exceptions.DispositionInput{
		Findings: []exceptions.Key{
			{RuleID: "ARCH-001", Fingerprint: "sha256:shifted-b", PartialFingerprint: "sha256:p"},
		},
		Baseline: baseline,
		Now:      now,
		RulesRun: []string{"ARCH-001"},
	})

	if res.Assignments[0].Disposition != exceptions.DispositionBaselined {
		t.Fatalf("finding B = %s, want baselined", res.Assignments[0].Disposition)
	}

	if len(res.ResolvedBaselineEntries) != 1 || res.ResolvedBaselineEntries[0] != "sha256:expired-e" {
		t.Fatalf("resolved = %v, want [sha256:expired-e] (active-a must stay allocated)", res.ResolvedBaselineEntries)
	}
}
