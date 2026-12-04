package conformance

import (
	"github.com/inclaro/concordia/internal/assessment"
	"github.com/inclaro/concordia/internal/impact"
	"github.com/inclaro/concordia/internal/policy"
)

// CanonicalDecisionID gives the external tests of this package the canonical decision id of the quality links.
var CanonicalDecisionID = canonicalDecisionID

// GovernanceDispositionFinding evaluates a relaxation with already verified records.
func GovernanceDispositionFinding(set *assessment.Set, eval *assessment.Evaluation, anchor *assessment.Anchor) *Finding {
	change := impact.SettingChange{Digest: "sha256:change"}
	run := &reviewRun{
		anchor: anchor, governance: []impact.SettingChange{change}, disposed: map[string]bool{},
	}
	run.markGovernanceDispositions(set, eval)
	unit := (&checker{}).relaxationUnit(run, &policy.RulePlan{RuleID: "REV-GOV-001"}, &change)

	return unit.finding
}
