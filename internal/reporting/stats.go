package reporting

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/exceptions"
)

const (
	// DefaultFPThreshold is the 10% effective false-positive threshold modeled
	// after Google Tricorder's developer-trust ceiling.
	DefaultFPThreshold = 0.10

	statsSchemaVersion = "1.0"
	statsPercentScale  = 100.0
	statusHealthy      = "healthy"
	statusNoisy        = "noisy"
	statusHighUnknown  = "high-unknown"
	waiverExpiredState = "expired"
)

// RuleHealth summarizes the signal quality and exception rate of one rule across
// one or more conformance runs.
type RuleHealth struct {
	RuleID          string  `json:"ruleId"`
	Status          string  `json:"status"`
	RunsObserved    int     `json:"runsObserved"`
	Active          int     `json:"active"`
	Baselined       int     `json:"baselined"`
	Waived          int     `json:"waived"`
	ExpiredWaivers  int     `json:"expiredWaivers"`
	UnknownRuns     int     `json:"unknownRuns"`
	TotalFindings   int     `json:"totalFindings"`
	EffectiveFPRate float64 `json:"effectiveFpRate"`
	Noisy           bool    `json:"noisy"`
}

// StatsReport is the output of `concordia stats`.
type StatsReport struct {
	SchemaVersion    string       `json:"schemaVersion"`
	Rules            []RuleHealth `json:"rules"`
	RunsAnalyzed     int          `json:"runsAnalyzed"`
	NoisyRuleCount   int          `json:"noisyRuleCount"`
	UnknownRuleCount int          `json:"unknownRuleCount"`
	FPThreshold      float64      `json:"fpThreshold"`
}

// ComputeStats aggregates per-rule active, baselined, waived, expired-waiver,
// and unknown counts across runs, flagging rules whose effective false-positive
// rate `(baselined + waived) / totalFindings` exceeds fpThreshold.
func ComputeStats(runs []*conformance.Run, fpThreshold float64) StatsReport {
	if fpThreshold <= 0 {
		fpThreshold = DefaultFPThreshold
	}

	byRule := map[string]*RuleHealth{}

	ensure := func(ruleID string) *RuleHealth {
		entry, exists := byRule[ruleID]
		if !exists {
			entry = &RuleHealth{RuleID: ruleID, Status: statusHealthy}
			byRule[ruleID] = entry
		}

		return entry
	}

	for _, run := range runs {
		if run == nil {
			continue
		}

		accumulateRun(run, ensure)
	}

	report := StatsReport{
		SchemaVersion: statsSchemaVersion,
		RunsAnalyzed:  countNonNilRuns(runs),
		FPThreshold:   fpThreshold,
		Rules:         make([]RuleHealth, 0, len(byRule)),
	}

	for _, entry := range byRule {
		finalizeRuleHealth(entry, fpThreshold, &report)
		report.Rules = append(report.Rules, *entry)
	}

	slices.SortFunc(report.Rules, func(left, right RuleHealth) int {
		return compareRuleHealth(&left, &right)
	})

	return report
}

func accumulateRun(run *conformance.Run, ensure func(string) *RuleHealth) {
	accumulateRunRules(run.Rules, ensure)
	accumulateRunFindings(run.Findings, ensure)
	accumulateExpiredWaivers(run.Exceptions.Waivers, ensure)
}

func accumulateRunRules(rules []conformance.RuleResult, ensure func(string) *RuleHealth) {
	for i := range rules {
		rule := &rules[i]
		entry := ensure(rule.RuleID)
		entry.RunsObserved++

		if rule.Verdict == conformance.VerdictUnknown {
			entry.UnknownRuns++
		}
	}
}

func accumulateRunFindings(findings []conformance.Finding, ensure func(string) *RuleHealth) {
	for i := range findings {
		finding := &findings[i]
		entry := ensure(finding.RuleID)
		entry.TotalFindings++
		recordFindingDisposition(entry, finding.Disposition)
	}
}

func recordFindingDisposition(entry *RuleHealth, disposition exceptions.Disposition) {
	switch disposition {
	case exceptions.DispositionBaselined:
		entry.Baselined++
	case exceptions.DispositionWaived:
		entry.Waived++
	case exceptions.DispositionActive, exceptions.DispositionExpiredWaiver:
		entry.Active++
	default:
		entry.Active++
	}
}

func accumulateExpiredWaivers(waivers []conformance.AppliedWaiver, ensure func(string) *RuleHealth) {
	for i := range waivers {
		waiver := &waivers[i]
		if waiver.State != waiverExpiredState || waiver.Rule == "" {
			continue
		}

		ensure(waiver.Rule).ExpiredWaivers++
	}
}

func finalizeRuleHealth(entry *RuleHealth, fpThreshold float64, report *StatsReport) {
	if entry.TotalFindings > 0 {
		suppressed := entry.Baselined + entry.Waived
		entry.EffectiveFPRate = float64(suppressed) / float64(entry.TotalFindings)
	}

	if entry.UnknownRuns > 0 {
		report.UnknownRuleCount++
	}

	switch {
	case entry.TotalFindings > 0 && entry.EffectiveFPRate > fpThreshold:
		entry.Noisy = true
		entry.Status = statusNoisy
		report.NoisyRuleCount++
	case entry.UnknownRuns > 0:
		entry.Status = statusHighUnknown
	default:
		entry.Status = statusHealthy
	}
}

func countNonNilRuns(runs []*conformance.Run) int {
	total := 0

	for _, run := range runs {
		if run != nil {
			total++
		}
	}

	return total
}

func compareRuleHealth(left, right *RuleHealth) int {
	if order := compareBoolDesc(left.Noisy, right.Noisy); order != 0 {
		return order
	}

	if order := cmp.Compare(right.EffectiveFPRate, left.EffectiveFPRate); order != 0 {
		return order
	}

	return canonjson.CompareUTF16(left.RuleID, right.RuleID)
}

func compareBoolDesc(left, right bool) int {
	if left == right {
		return 0
	}

	if left {
		return -1
	}

	return 1
}

// FormatStatsPretty renders a human-readable summary table of rule health telemetry.
func FormatStatsPretty(rep *StatsReport) string {
	var out strings.Builder

	fmt.Fprintf(&out, "Rule Health Telemetry (%d runs analyzed, FP threshold %.0f%%)\n", rep.RunsAnalyzed, rep.FPThreshold*statsPercentScale)
	fmt.Fprintf(&out, "Noisy rules: %d  |  Rules with unknown verdicts: %d\n\n", rep.NoisyRuleCount, rep.UnknownRuleCount)

	if len(rep.Rules) == 0 {
		out.WriteString("No rule results recorded.\n")

		return out.String()
	}

	out.WriteString("RULE\tSTATUS\tACTIVE\tBASELINED\tWAIVED\tEXPIRED\tUNKNOWN\tEFF-FP\n")

	for i := range rep.Rules {
		r := &rep.Rules[i]
		fmt.Fprintf(&out, "%s\t%s\t%d\t%d\t%d\t%d\t%d\t%.1f%%\n",
			r.RuleID, r.Status, r.Active, r.Baselined, r.Waived, r.ExpiredWaivers, r.UnknownRuns, r.EffectiveFPRate*statsPercentScale)
	}

	return out.String()
}
