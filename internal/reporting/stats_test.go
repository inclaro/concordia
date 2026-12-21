package reporting_test

import (
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/exceptions"
	"github.com/inclaro/concordia/internal/reporting"
)

func TestComputeStatsFlagsNoisyAndUnknownRules(t *testing.T) {
	t.Parallel()

	run1 := &conformance.Run{
		Rules: []conformance.RuleResult{
			{RuleID: "RULE-NOISY", Verdict: conformance.VerdictViolation},
			{RuleID: "RULE-CLEAN", Verdict: conformance.VerdictViolation},
			{RuleID: "RULE-UNK", Verdict: conformance.VerdictUnknown},
		},
		Findings: []conformance.Finding{
			{RuleID: "RULE-NOISY", Disposition: exceptions.DispositionBaselined},
			{RuleID: "RULE-NOISY", Disposition: exceptions.DispositionWaived},
			{RuleID: "RULE-NOISY", Disposition: exceptions.DispositionActive},
			{RuleID: "RULE-CLEAN", Disposition: exceptions.DispositionActive},
		},
		Exceptions: conformance.RunExceptions{
			Waivers: []conformance.AppliedWaiver{
				{ID: "WV-1", State: "expired", Rule: "RULE-NOISY"},
			},
		},
	}

	stats := reporting.ComputeStats([]*conformance.Run{run1}, reporting.DefaultFPThreshold)

	assertStatsReportCounts(t, &stats)
	assertLeadingNoisyRule(t, &stats.Rules[0])

	pretty := reporting.FormatStatsPretty(&stats)
	assertPrettyContainsTokens(t, pretty, []string{"RULE-NOISY", "noisy", "RULE-UNK", "high-unknown", "RULE-CLEAN", "healthy"})
}

func assertStatsReportCounts(t *testing.T, stats *reporting.StatsReport) {
	t.Helper()

	if stats.RunsAnalyzed != 1 {
		t.Fatalf("RunsAnalyzed = %d, want 1", stats.RunsAnalyzed)
	}

	if stats.NoisyRuleCount != 1 {
		t.Fatalf("NoisyRuleCount = %d, want 1", stats.NoisyRuleCount)
	}

	if stats.UnknownRuleCount != 1 {
		t.Fatalf("UnknownRuleCount = %d, want 1", stats.UnknownRuleCount)
	}

	if len(stats.Rules) != 3 {
		t.Fatalf("len(Rules) = %d, want 3", len(stats.Rules))
	}
}

func assertLeadingNoisyRule(t *testing.T, noisy *reporting.RuleHealth) {
	t.Helper()

	// Noisy rule must sort first.
	if noisy.RuleID != "RULE-NOISY" {
		t.Fatalf("first rule ID = %q, want RULE-NOISY (%+v)", noisy.RuleID, noisy)
	}

	if !noisy.Noisy {
		t.Fatalf("first rule not flagged noisy: %+v", noisy)
	}

	if noisy.ExpiredWaivers != 1 {
		t.Fatalf("ExpiredWaivers = %d, want 1 (%+v)", noisy.ExpiredWaivers, noisy)
	}

	if noisy.EffectiveFPRate < 0.65 || noisy.EffectiveFPRate > 0.68 {
		t.Fatalf("effectiveFpRate = %.3f, want ~0.667", noisy.EffectiveFPRate)
	}
}

func assertPrettyContainsTokens(t *testing.T, pretty string, tokens []string) {
	t.Helper()

	for _, token := range tokens {
		if !strings.Contains(pretty, token) {
			t.Errorf("pretty stats missing %q:\n%s", token, pretty)
		}
	}
}

func TestComputeStatsCountsUnknownIndependentlyOfNoisyStatus(t *testing.T) {
	t.Parallel()

	run1 := &conformance.Run{
		Rules: []conformance.RuleResult{{RuleID: "RULE-BOTH", Verdict: conformance.VerdictViolation}},
		Findings: []conformance.Finding{
			{RuleID: "RULE-BOTH", Disposition: exceptions.DispositionWaived},
		},
	}
	run2 := &conformance.Run{
		Rules: []conformance.RuleResult{{RuleID: "RULE-BOTH", Verdict: conformance.VerdictUnknown}},
	}

	stats := reporting.ComputeStats([]*conformance.Run{run1, run2}, reporting.DefaultFPThreshold)
	if stats.NoisyRuleCount != 1 || stats.UnknownRuleCount != 1 {
		t.Fatalf("expected NoisyRuleCount=1 and UnknownRuleCount=1, got %+v", stats)
	}
}
