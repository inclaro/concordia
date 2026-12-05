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
		scenario, res := outcomes[i].scenario, &outcomes[i].result

		entry := QualityEntry{
			Scenario: scenario.ID, Area: scenario.Area, Mode: string(scenario.Mode), Environment: scenario.Environment,
			Enforcement: string(scenario.Enforcement), Verdict: RuleVerdict(res.Verdict), Reason: UnknownReason(res.Reason),
			Details: nonNilStrings(res.Details), Evidence: slices.Clone(outcomes[i].evidence), RuleID: qualityRulePrefix + scenario.ID,
			Links: []QualityLink{}, Findings: sortedUniqueStrings(fingerprints[scenario.ID]),
			Location: scenario.Location,
		}

		if entry.Evidence == nil {
			entry.Evidence = []QualityEvidence{}
		}

		slices.SortStableFunc(entry.Evidence, func(a, b QualityEvidence) int {
			return canonjson.CompareUTF16(a.Kind+"\x00"+a.Ref, b.Kind+"\x00"+b.Ref)
		})

		for j := range links {
			if links[j].OwnerKind == ownerScenario && links[j].Owner == scenario.ID {
				entry.Links = append(entry.Links, qualityLink(&links[j]))
				entry.ReviewRationale = entry.ReviewRationale || links[j].ReviewRationale
			}
		}

		out = append(out, entry)
	}

	slices.SortStableFunc(out, func(a, b QualityEntry) int { return canonjson.CompareUTF16(a.Scenario, b.Scenario) })

	return out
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
		row := &coverage[i]

		entry := QualityAreaEntry{
			Area: row.Area, Verdict: string(row.Verdict), Required: row.Required, Detail: row.Detail,
			Scenarios: make([]QualityAreaScenario, 0, len(row.Scenarios)), Findings: make([]QualityFinding, 0, len(row.Findings)),
			Reported: sortedUniqueStrings(reported[row.Area]),
		}

		for _, scenario := range row.Scenarios {
			entry.Scenarios = append(entry.Scenarios, QualityAreaScenario{ID: scenario.ID, Mode: string(scenario.Mode), Verdict: RuleVerdict(scenario.Verdict)})
		}

		for _, f := range row.Findings {
			finding := QualityFinding{
				ID: f.ID, Type: string(f.Type), Status: string(f.Status), Statement: f.Statement, Owner: f.Owner,
				Scenarios: sortedUniqueStrings(f.Scenarios), Links: []QualityLink{},
			}

			for j := range links {
				if links[j].OwnerKind == ownerFinding && links[j].Owner == f.ID {
					finding.Links = append(finding.Links, qualityLink(&links[j]))
				}
			}

			entry.Findings = append(entry.Findings, finding)
		}

		out = append(out, entry)
	}

	slices.SortStableFunc(out, func(a, b QualityAreaEntry) int { return canonjson.CompareUTF16(a.Area, b.Area) })

	return out
}
