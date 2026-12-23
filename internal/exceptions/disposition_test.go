package exceptions_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/exceptions"
)

func TestDispositions(t *testing.T) {
	t.Parallel()

	now := at(t, "2026-06-01T00:00:00Z")

	t.Run("active waiver, expired waiver, baseline, active", func(t *testing.T) {
		t.Parallel()

		r := exceptions.ApplyDispositions(&exceptions.DispositionInput{
			Findings: []exceptions.Key{finding(1), finding(2), finding(3), finding(4)},
			Baseline: baselineOf(3),
			Waivers:  []exceptions.Waiver{waiver(1, "2026-12-31", idOne), waiver(2, "2026-05-31", "WV-2")},
			Now:      now,
		})

		want := []exceptions.Assignment{
			{Disposition: exceptions.DispositionWaived, Ref: idOne},
			{Disposition: exceptions.DispositionExpiredWaiver, Ref: "WV-2"},
			{Disposition: exceptions.DispositionBaselined, Ref: "baseline"},
			{Disposition: exceptions.DispositionActive},
		}
		wantAssignments(t, r.Assignments, want)
		wantDiagnosticCodes(t, &r, codeExpired)
	})

	t.Run("waiver wins over baseline", func(t *testing.T) {
		t.Parallel()

		r := exceptions.ApplyDispositions(&exceptions.DispositionInput{Findings: []exceptions.Key{finding(1)}, Baseline: baselineOf(1), Waivers: []exceptions.Waiver{waiver(1, "2026-12-31", idOne)}, Now: now})
		wantFirstDisposition(t, &r, exceptions.DispositionWaived)
	})

	t.Run("an active waiver wins over an expired one", func(t *testing.T) {
		t.Parallel()

		r := exceptions.ApplyDispositions(&exceptions.DispositionInput{Findings: []exceptions.Key{finding(1)}, Waivers: []exceptions.Waiver{waiver(1, "2026-01-01", "WV-1"), waiver(1, "2026-12-31", "WV-2")}, Now: now})

		want := []exceptions.Assignment{{Disposition: exceptions.DispositionWaived, Ref: "WV-2"}}
		wantAssignments(t, r.Assignments, want)
		wantNoWarnings(t, &r)
	})

	t.Run("of two expired waivers the later expiry is the reference", func(t *testing.T) {
		t.Parallel()

		r := exceptions.ApplyDispositions(&exceptions.DispositionInput{Findings: []exceptions.Key{finding(1)}, Waivers: []exceptions.Waiver{waiver(1, "2026-03-01", "WV-2"), waiver(1, "2026-01-01", "WV-1")}, Now: now})

		want := []exceptions.Assignment{{Disposition: exceptions.DispositionExpiredWaiver, Ref: "WV-2"}}
		wantAssignments(t, r.Assignments, want)
		wantDiagnosticCodes(t, &r, codeExpired)
	})

	t.Run("a waiver for another rule does not match", func(t *testing.T) {
		t.Parallel()

		other := waiver(1, "2026-12-31", idOne)
		other.Rule = ruleTwo

		r := exceptions.ApplyDispositions(&exceptions.DispositionInput{Findings: []exceptions.Key{finding(1)}, Waivers: []exceptions.Waiver{other}, Now: now})
		wantFirstDisposition(t, &r, exceptions.DispositionActive)
		wantOrphaned(t, &r, idOne)
	})
}

func TestDispositionsReportResolvedBaselineEntriesAndOrphans(t *testing.T) {
	t.Parallel()

	now := at(t, "2026-06-01T00:00:00Z")

	t.Run("resolved baseline entries and orphaned waivers", func(t *testing.T) {
		t.Parallel()

		r := exceptions.ApplyDispositions(&exceptions.DispositionInput{Findings: []exceptions.Key{finding(1)}, Baseline: baselineOf(1, 9), Waivers: []exceptions.Waiver{waiver(7, "2026-12-31", idOne)}, Now: now, RulesRun: []string{ruleOne}})
		wantResolved(t, &r, fp(9))
		wantOrphaned(t, &r, idOne)

		if !slices.Contains(codes(r.Diagnostics), "CO-EXC-003") {
			t.Errorf("diagnostics = %v", codes(r.Diagnostics))
		}
	})

	t.Run("rulesRun limits resolved baseline entries", func(t *testing.T) {
		t.Parallel()

		none := exceptions.ApplyDispositions(&exceptions.DispositionInput{Findings: []exceptions.Key{finding(1)}, Baseline: baselineOf(1, 9), Now: now, RulesRun: []string{}})
		wantResolved(t, &none)

		other := exceptions.ApplyDispositions(&exceptions.DispositionInput{Findings: []exceptions.Key{finding(1)}, Baseline: baselineOf(1, 9), Now: now, RulesRun: []string{ruleTwo}})
		wantResolved(t, &other)
	})
}

func TestWaiverExpiryBoundary(t *testing.T) {
	t.Parallel()

	w := waiver(1, "2026-12-31", idOne)
	if !exceptions.IsWaiverActive(&w, at(t, "2026-12-31T23:59:00Z")) {
		t.Error("waiver must be active on the last day")
	}

	if exceptions.IsWaiverActive(&w, at(t, "2027-01-01T00:00:00Z")) {
		t.Error("waiver must be expired at the start of the next day")
	}
}

func TestBaselineExpiryBoundary(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		now     string
		expired bool
	}{
		{name: "midday", now: "2026-07-01T12:00:00Z"},
		{name: "last instant", now: "2026-07-01T23:59:59.999999999Z"},
		{name: "next midnight", now: "2026-07-02T00:00:00Z", expired: true},
		{name: "offset before boundary", now: "2026-07-02T01:00:00+02:00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			base := baselineOf(1)
			base.Findings[0].ExpiresAt = "2026-07-01"

			r := exceptions.ApplyDispositions(&exceptions.DispositionInput{Findings: []exceptions.Key{finding(1)}, Baseline: base, Now: at(t, tc.now)})
			if !tc.expired {
				wantFirstDisposition(t, &r, exceptions.DispositionBaselined)
				wantNoWarnings(t, &r)

				return
			}

			wantFirstDisposition(t, &r, exceptions.DispositionActive)
			wantDiagnosticCodes(t, &r, "CO-EXC-012")

			if len(r.Diagnostics) != 1 {
				t.Fatalf("diagnostics = %v", r.Diagnostics)
			}

			want := "baseline entry expired: " + base.Findings[0].Fingerprint + " (expired 2026-07-01)"
			if r.Diagnostics[0].Message != want {
				t.Errorf("message = %q, want %q", r.Diagnostics[0].Message, want)
			}
		})
	}
}

func wantDiagnosticCodes(t *testing.T, r *exceptions.Result, want ...string) {
	t.Helper()

	if got := codes(r.Diagnostics); !slices.Equal(got, want) {
		t.Errorf("diagnostics = %v", got)
	}
}

func wantFirstDisposition(t *testing.T, r *exceptions.Result, want exceptions.Disposition) {
	t.Helper()

	if r.Assignments[0].Disposition != want {
		t.Errorf("disposition = %v", r.Assignments[0])
	}
}

func wantNoWarnings(t *testing.T, r *exceptions.Result) {
	t.Helper()

	if len(r.Diagnostics) != 0 || len(r.OrphanedWaivers) != 0 {
		t.Errorf("diagnostics = %v, orphaned = %v", codes(r.Diagnostics), r.OrphanedWaivers)
	}
}

func wantOrphaned(t *testing.T, r *exceptions.Result, want ...string) {
	t.Helper()

	if !slices.Equal(r.OrphanedWaivers, want) {
		t.Errorf("orphaned = %v", r.OrphanedWaivers)
	}
}

func wantResolved(t *testing.T, r *exceptions.Result, want ...string) {
	t.Helper()

	if !slices.Equal(r.ResolvedBaselineEntries, want) {
		t.Errorf("resolved = %v", r.ResolvedBaselineEntries)
	}
}

func TestBaselinePartialFingerprintFallback(t *testing.T) {
	t.Parallel()

	base := baselineOf(1)
	base.Findings[0].PartialFingerprint = "sha256:" + strings.Repeat("a", 64)

	// Finding has a shifted exact fingerprint (e.g., after re-index) but same partial fingerprint and rule.
	shifted := exceptions.Key{
		Fingerprint:        fp(99),
		PartialFingerprint: base.Findings[0].PartialFingerprint,
		RuleID:             base.Findings[0].RuleID,
	}

	r := exceptions.ApplyDispositions(&exceptions.DispositionInput{Findings: []exceptions.Key{shifted}, Baseline: base, Now: at(t, "2026-06-01T00:00:00Z"), RulesRun: []string{base.Findings[0].RuleID}})
	wantFirstDisposition(t, &r, exceptions.DispositionBaselined)
	wantResolved(t, &r)
}

func TestLegacyFingerprintBaselineAndWaiverMatch(t *testing.T) {
	t.Parallel()

	now := at(t, "2026-06-01T00:00:00Z")
	base := baselineOf(1)
	key := exceptions.Key{
		Fingerprint:        fp(101),
		LegacyFingerprints: []string{base.Findings[0].Fingerprint},
		RuleID:             base.Findings[0].RuleID,
	}

	// Legacy baseline entry without PartialFingerprint keeps finding baselined and not resolved.
	r := exceptions.ApplyDispositions(&exceptions.DispositionInput{Findings: []exceptions.Key{key}, Baseline: base, Now: now, RulesRun: []string{key.RuleID}})
	wantFirstDisposition(t, &r, exceptions.DispositionBaselined)
	wantResolved(t, &r)

	// Legacy finding waiver keeps finding waived and not orphaned.
	w := waiver(2, "2026-12-31", "WV-LEGACY")
	wKey := exceptions.Key{
		Fingerprint:        fp(202),
		LegacyFingerprints: []string{w.Finding},
		RuleID:             w.Rule,
	}
	wr := exceptions.ApplyDispositions(&exceptions.DispositionInput{Findings: []exceptions.Key{wKey}, Waivers: []exceptions.Waiver{w}, Now: now, RulesRun: []string{w.Rule}})
	wantAssignments(t, wr.Assignments, []exceptions.Assignment{{Disposition: exceptions.DispositionWaived, Ref: "WV-LEGACY"}})
	wantOrphaned(t, &wr)
}

func TestApplyDispositionsNilInput(t *testing.T) {
	t.Parallel()

	r := exceptions.ApplyDispositions(nil)
	wantAssignments(t, r.Assignments, nil)
	wantResolved(t, &r)
	wantNoWarnings(t, &r)
}
