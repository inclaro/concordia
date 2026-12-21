package conformance

import (
	"context"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/exceptions"
)

// Changed scopes of a rule result.
const (
	changedScopeReduced = "reduced"
	changedScopeFull    = "full"
)

type changedFileSet struct {
	seen  map[string]struct{}
	files []string
}

func (c *changedFileSet) add(paths []string) {
	for _, path := range paths {
		if _, ok := c.seen[path]; ok {
			continue
		}

		c.seen[path] = struct{}{}
		c.files = append(c.files, path)
	}
}

// freezeChanged reads the changed files of each selected project and sets state.changed.
func freezeChanged(ctx context.Context, state *frozen, ref string) error {
	collector := changedFileSet{
		seen:  map[string]struct{}{},
		files: []string{},
	}

	for i := range state.projects {
		if err := collectProjectChanged(ctx, &state.projects[i], ref, &collector); err != nil {
			return err
		}
	}

	slices.SortFunc(collector.files, canonjson.CompareUTF16)

	state.changed = &RunChanged{Ref: ref, Base: state.lead().changedBase, Files: collector.files}

	return nil
}

func collectProjectChanged(ctx context.Context, proj *frozenProject, ref string, collector *changedFileSet) error {
	set, err := proj.git.ChangedFiles(ctx, ref)
	if err != nil {
		return err
	}

	proj.changedBase = set.Base
	collector.add(proj.prefixed(set.Files))

	return nil
}

// reduceToChangedFiles keeps the rules and findings of the changed files when the run is a `--changed` run, and
// notes the rules of full scope and the empty change set. Without a change set it returns its input.
func reduceToChangedFiles(state *frozen, ruleResults []RuleResult, findings []Finding) (resultRules []RuleResult, resultFindings []Finding, resultDiagnostics []diag.Diagnostic) {
	if state.changed == nil {
		return ruleResults, findings, nil
	}

	set := make(map[string]struct{}, len(state.changed.Files))
	for _, f := range state.changed.Files {
		set[f] = struct{}{}
	}

	ruleResults, findings = reduceToChanged(ruleResults, findings, set)

	var diagnostics []diag.Diagnostic

	if full := fullScopeRules(ruleResults); len(full) > 0 {
		diagnostics = append(diagnostics, diag.New(diag.CON027, diag.Params{"rules": strings.Join(full, ", ")}))
	}

	if len(set) == 0 {
		diagnostics = append(diagnostics, diag.New(diag.CON029, nil))
	}

	return ruleResults, findings, diagnostics
}

// reduceToChanged limits the rules with edge findings to the findings that touch the changed files.
func reduceToChanged(rules []RuleResult, findings []Finding, changed map[string]struct{}) (resultRules []RuleResult, resultFindings []Finding) {
	out := slices.Clone(rules)
	reduced := markChangedScope(out)
	kept, counts, filteredTotal, filteredBaselined := filterChangedFindings(findings, reduced, changed)

	for i := range out {
		if !reduced[out[i].RuleID] {
			continue
		}

		updateReducedVerdict(&out[i], counts[out[i].RuleID], filteredTotal[out[i].RuleID], filteredBaselined[out[i].RuleID])
	}

	return out, kept
}

func markChangedScope(rules []RuleResult) map[string]bool {
	reduced := map[string]bool{}

	for i := range rules {
		if !rules[i].Family.EdgeFindings() {
			rules[i].ChangedScope = changedScopeFull

			continue
		}

		rules[i].ChangedScope = changedScopeReduced
		reduced[rules[i].RuleID] = true
	}

	return reduced
}

type changedFilter struct {
	counts            map[string]int
	filteredTotal     map[string]int
	filteredBaselined map[string]int
	kept              []Finding
}

func (f *changedFilter) recordFiltered(finding *Finding) {
	if finding.Kind == KindBindingGap {
		return
	}

	f.filteredTotal[finding.RuleID]++

	if finding.Disposition == exceptions.DispositionBaselined {
		f.filteredBaselined[finding.RuleID]++
	}
}

func (f *changedFilter) recordKept(finding *Finding) {
	f.kept = append(f.kept, *finding)

	if finding.Kind != KindBindingGap {
		f.counts[finding.RuleID]++
	}
}

func filterChangedFindings(
	findings []Finding, reduced map[string]bool, changed map[string]struct{},
) (kept []Finding, counts, filteredTotal, filteredBaselined map[string]int) {
	acc := changedFilter{
		kept:              make([]Finding, 0, len(findings)),
		counts:            map[string]int{},
		filteredTotal:     map[string]int{},
		filteredBaselined: map[string]int{},
	}

	for i := range findings {
		finding := &findings[i]
		if reduced[finding.RuleID] && !touchesChanged(finding, changed) {
			acc.recordFiltered(finding)

			continue
		}

		acc.recordKept(finding)
	}

	return acc.kept, acc.counts, acc.filteredTotal, acc.filteredBaselined
}

func updateReducedVerdict(rule *RuleResult, keptCount, totalFiltered, baselinedFiltered int) {
	rule.FindingCount = keptCount

	if rule.Verdict != VerdictViolation || rule.FindingCount != 0 {
		return
	}

	if shouldMarkReducedUnknown(rule.Reasons, totalFiltered, baselinedFiltered) {
		rule.Verdict = VerdictUnknown

		return
	}

	rule.Verdict = VerdictPass
}

func shouldMarkReducedUnknown(reasons []Reason, totalFiltered, baselinedFiltered int) bool {
	if len(reasons) == 0 {
		return false
	}

	if totalFiltered <= 0 || totalFiltered != baselinedFiltered {
		return true
	}

	return !onlyCoverageReasons(reasons)
}

func onlyCoverageReasons(reasons []Reason) bool {
	if len(reasons) == 0 {
		return false
	}

	for _, reason := range reasons {
		if !isCoverageReasonCode(reason.Code) {
			return false
		}
	}

	return true
}

func isCoverageReasonCode(code string) bool {
	switch code {
	case diag.CON021, diag.CON023, diag.CON026:
		return true
	default:
		return false
	}
}

// fullScopeRules gives the sorted IDs of the full-scope rules that gave an answer.
func fullScopeRules(rules []RuleResult) []string {
	var ids []string

	for i := range rules {
		r := &rules[i]
		if r.ChangedScope != changedScopeFull {
			continue
		}

		switch r.Verdict {
		case VerdictPass, VerdictViolation, VerdictUnknown:
			ids = append(ids, r.RuleID)
		case VerdictNotApplicable, VerdictError:
		}
	}

	slices.SortFunc(ids, canonjson.CompareUTF16)

	return ids
}

func touchesChanged(finding *Finding, changed map[string]struct{}) bool {
	if locationTouchesChanged(finding.Location, changed) {
		return true
	}

	if relatedTouchesChanged(finding.RelatedLocations, changed) {
		return true
	}

	return evidencePathTouchesChanged(finding.EvidencePath, changed)
}

func hasChangedPath(changed map[string]struct{}, path string) bool {
	_, ok := changed[path]

	return ok
}

func locationTouchesChanged(loc *Location, changed map[string]struct{}) bool {
	return loc != nil && hasChangedPath(changed, loc.Path)
}

func relatedTouchesChanged(locs []Location, changed map[string]struct{}) bool {
	for _, loc := range locs {
		if hasChangedPath(changed, loc.Path) {
			return true
		}
	}

	return false
}

func evidencePathTouchesChanged(steps []EvidenceStep, changed map[string]struct{}) bool {
	for i := range steps {
		if evidenceStepTouchesChanged(&steps[i], changed) {
			return true
		}
	}

	return false
}

func evidenceStepTouchesChanged(step *EvidenceStep, changed map[string]struct{}) bool {
	if step.Node != nil && hasChangedPath(changed, step.Node.FilePath) {
		return true
	}

	if step.Edge == nil {
		return false
	}

	return locationTouchesChanged(step.Edge.Location, changed)
}
