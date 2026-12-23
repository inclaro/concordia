package conformance

import (
	"slices"

	"github.com/inclaro/concordia/internal/assurance/quality"
	"github.com/inclaro/concordia/internal/canonjson"
)

// qualityEntries makes the scenario section of the report, sorted by scenario id.
func qualityEntries(outcomes []qualityOutcome, links []quality.Link, fingerprints map[string][]string) []QualityEntry {
	out := make([]QualityEntry, 0, len(outcomes))

	for i := range outcomes {
		out = append(out, qualityEntryOf(&outcomes[i], links, fingerprints[outcomes[i].scenario.ID]))
	}

	slices.SortStableFunc(out, func(a, b QualityEntry) int { return canonjson.CompareUTF16(a.Scenario, b.Scenario) })

	return out
}

func qualityEntryOf(out *qualityOutcome, links []quality.Link, fingerprints []string) QualityEntry {
	scenario, res := out.scenario, &out.result
	scenarioLinks, reviewRationale := scenarioQualityLinks(links, scenario.ID)

	return QualityEntry{
		Scenario: scenario.ID, Area: scenario.Area, Mode: string(scenario.Mode), Environment: scenario.Environment,
		Enforcement: string(scenario.Enforcement), Verdict: RuleVerdict(res.Verdict), Reason: UnknownReason(res.Reason),
		Details: nonNilStrings(res.Details), Evidence: sortedQualityEvidence(out.evidence), RuleID: qualityRulePrefix + scenario.ID,
		Links: scenarioLinks, ReviewRationale: reviewRationale, Findings: sortedUniqueStrings(fingerprints),
		Location: scenario.Location,
	}
}

func sortedQualityEvidence(items []QualityEvidence) []QualityEvidence {
	evidence := slices.Clone(items)
	if evidence == nil {
		return []QualityEvidence{}
	}

	slices.SortStableFunc(evidence, func(a, b QualityEvidence) int {
		return canonjson.CompareUTF16(a.Kind+"\x00"+a.Ref, b.Kind+"\x00"+b.Ref)
	})

	return evidence
}

func scenarioQualityLinks(links []quality.Link, scenarioID string) ([]QualityLink, bool) {
	matched := []QualityLink{}
	reviewRationale := false

	for i := range links {
		if links[i].OwnerKind == ownerScenario && links[i].Owner == scenarioID {
			matched = append(matched, qualityLink(&links[i]))
			reviewRationale = reviewRationale || links[i].ReviewRationale
		}
	}

	return matched, reviewRationale
}

// qualityLink converts a link of the quality package.
func qualityLink(link *quality.Link) QualityLink {
	return QualityLink{
		ADR: link.ADR, Canonical: link.Canonical, Status: string(link.Status), State: string(link.State), Detail: link.Detail,
		ReviewRationale: link.ReviewRationale, Location: link.Location,
	}
}

// qualityAreaEntries makes the area section of the report, sorted by area name.
func qualityAreaEntries(coverage []quality.AreaCoverage, links []quality.Link, reported map[string][]string) []QualityAreaEntry {
	out := make([]QualityAreaEntry, 0, len(coverage))

	for i := range coverage {
		out = append(out, qualityAreaEntryOf(&coverage[i], links, reported[coverage[i].Area]))
	}

	slices.SortStableFunc(out, func(a, b QualityAreaEntry) int { return canonjson.CompareUTF16(a.Area, b.Area) })

	return out
}

func qualityAreaEntryOf(row *quality.AreaCoverage, links []quality.Link, reported []string) QualityAreaEntry {
	return QualityAreaEntry{
		Area: row.Area, Verdict: string(row.Verdict), Required: row.Required, Detail: row.Detail,
		Scenarios: qualityAreaScenarios(row.Scenarios), Findings: qualityAreaFindings(row.Findings, links),
		Reported: sortedUniqueStrings(reported),
	}
}

func qualityAreaScenarios(items []quality.AreaScenario) []QualityAreaScenario {
	out := make([]QualityAreaScenario, 0, len(items))
	for _, scenario := range items {
		out = append(out, QualityAreaScenario{ID: scenario.ID, Mode: string(scenario.Mode), Verdict: RuleVerdict(scenario.Verdict)})
	}

	return out
}

func qualityAreaFindings(items []quality.AreaFinding, links []quality.Link) []QualityFinding {
	out := make([]QualityFinding, 0, len(items))

	for i := range items {
		finding := &items[i]
		out = append(out, QualityFinding{
			ID: finding.ID, Type: string(finding.Type), Status: string(finding.Status), Statement: finding.Statement, Owner: finding.Owner,
			Scenarios: sortedUniqueStrings(finding.Scenarios), Links: findingQualityLinks(links, finding.ID),
		})
	}

	return out
}

func findingQualityLinks(links []quality.Link, findingID string) []QualityLink {
	out := []QualityLink{}

	for i := range links {
		if links[i].OwnerKind == ownerFinding && links[i].Owner == findingID {
			out = append(out, qualityLink(&links[i]))
		}
	}

	return out
}
