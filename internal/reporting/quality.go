package reporting

import (
	"fmt"
	"strings"

	"github.com/inclaro/concordia/internal/conformance"
)

// qualityOpen says whether the quality evaluation area of the run must not be read as a pass: it is `unknown` or
// `violation` (OUT-03). The pretty report names such an area before the summary line, so that a clean `conformance`
// section never shows one overall pass while a mandatory scenario has no evidence.
func qualityOpen(run *conformance.Run) bool {
	switch conformance.RuleVerdict(run.Areas.QualityEvaluation.Verdict) {
	case conformance.VerdictUnknown, conformance.VerdictViolation:
		return true
	case conformance.VerdictPass, conformance.VerdictNotApplicable, conformance.VerdictError:
	}

	return false
}

// verdictWithReason is a verdict with its closed reason in parentheses.
func verdictWithReason(verdict conformance.RuleVerdict, reason conformance.UnknownReason) string {
	if reason == "" {
		return string(verdict)
	}

	return string(verdict) + " (" + string(reason) + ")"
}

// qualityRows are the rows of the Quality evaluation section: one row for each scenario with the mode of its result
// (the modes are never merged), the coverage of each area, the findings that are still open next to their areas, and
// a note for each decision that a scenario names and that is not active.
func qualityRows(run *conformance.Run) []string {
	report := run.Assurance
	if report == nil {
		return nil
	}

	rows := qualityScenarioRows(report.Quality)
	rows = append(rows, qualityAreaRows(report.QualityAreas)...)

	return sanitized(rows)
}

func qualityScenarioRows(entries []conformance.QualityEntry) []string {
	rows := make([]string, 0, len(entries))

	for i := range entries {
		entry := &entries[i]

		rows = append(rows, fmt.Sprintf("  %s (%s, %s, %s): %s",
			entry.Scenario, entry.Mode, entry.Enforcement, entry.Area, verdictWithReason(entry.Verdict, entry.Reason)))
		rows = append(rows, qualityLinkRows(entry)...)
	}

	return rows
}

func qualityLinkRows(entry *conformance.QualityEntry) []string {
	var rows []string

	for _, link := range entry.Links {
		if link.Status != "active" {
			rows = append(rows, fmt.Sprintf("    %s: decision %s is %s", entry.Scenario, link.Canonical, linkText(&link)))
		}
	}

	return rows
}

type qualityCoverage struct {
	covered   []string
	uncovered []string
}

func (c *qualityCoverage) add(area *conformance.QualityAreaEntry) {
	switch {
	case len(area.Scenarios) > 0:
		c.covered = append(c.covered, area.Area+" "+strings.ReplaceAll(area.Verdict, "-", " "))
	case area.Required:
		c.uncovered = append(c.uncovered, area.Area+" (required: "+strings.ReplaceAll(area.Verdict, "-", " ")+")")
	default:
		c.uncovered = append(c.uncovered, area.Area)
	}
}

func qualityAreaRows(areas []conformance.QualityAreaEntry) []string {
	var (
		coverage qualityCoverage
		open     []string
	)

	for i := range areas {
		area := &areas[i]
		coverage.add(area)
		open = appendOpenFindings(open, area)
	}

	var rows []string

	if len(coverage.covered) > 0 {
		rows = append(rows, "  Areas with a scenario: "+strings.Join(coverage.covered, ", "))
	}

	if len(coverage.uncovered) > 0 {
		rows = append(rows, "  Areas without a scenario: "+strings.Join(coverage.uncovered, ", "))
	}

	return append(rows, open...)
}

func appendOpenFindings(open []string, area *conformance.QualityAreaEntry) []string {
	for i := range area.Findings {
		finding := &area.Findings[i]
		if finding.Status == "open" {
			open = append(open, fmt.Sprintf("  Open %s %s next to %s: %s", finding.Type, finding.ID, area.Area, finding.Statement))
		}
	}

	return open
}

// linkText says what an addressedBy link that does not count as active tells.
func linkText(link *conformance.QualityLink) string {
	switch {
	case link.State == "superseded" || link.State == "inactive":
		return "not active (" + link.State + "); review the rationale"
	case link.Detail != "":
		return "unknown (" + link.Detail + ")"
	}

	return "unknown"
}
