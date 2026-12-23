package diffs

import (
	"cmp"
	"fmt"
	"path"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy/packs"
	"github.com/inclaro/concordia/internal/workspace"
)

type policyRefPath string

type policyRefMatcher struct {
	toByPath map[string]int
	toRefs   []conformance.InputRef
	used     []bool
}

type ruleOverrideDiff struct {
	prev       *workspace.RuleOverride
	next       *workspace.RuleOverride
	packUse    string
	ruleID     string
	defaultSev diag.Severity
}

func workspaceAndPolicyWitnesses(input *WitnessInput) []BehavioralWitness {
	wsp := workspaceGovernanceWitnesses(input.FromWorkspace, input.ToWorkspace)
	pol := runPolicyWitnesses(input)

	out := make([]BehavioralWitness, 0, len(wsp)+len(pol))
	out = append(out, wsp...)
	out = append(out, pol...)

	return out
}

func workspaceGovernanceWitnesses(fromWsp, toWsp *workspace.Workspace) []BehavioralWitness {
	if fromWsp == nil || toWsp == nil {
		return nil
	}

	checkW := checkSettingsWitnesses(&fromWsp.Check, &toWsp.Check)
	exclW := excludeGlobWitnesses(fromWsp.Observation.Projects, toWsp.Observation.Projects)
	packW := policyPackWitnesses(fromWsp.Policies.Packs, toWsp.Policies.Packs)
	fileW := policyFileGlobWitnesses(&fromWsp.Policies, &toWsp.Policies)

	out := make([]BehavioralWitness, 0, len(checkW)+len(exclW)+len(packW)+len(fileW)+1)
	if fromWsp.Observation.Executable != toWsp.Observation.Executable && toWsp.Observation.Executable != "" {
		out = append(out, governanceWitness(&governanceSpec{
			severity: WitnessHigh,
			key:      "observation.executable",
			summary:  fmt.Sprintf("observation.executable modified (%q -> %q): verify binary pin before running checks", fromWsp.Observation.Executable, toWsp.Observation.Executable),
			evidence: fmt.Sprintf("observation.executable: %q -> %q", fromWsp.Observation.Executable, toWsp.Observation.Executable),
		}))
	}

	out = append(out, checkW...)
	out = append(out, exclW...)
	out = append(out, packW...)
	out = append(out, fileW...)

	return out
}

func checkSettingsWitnesses(fromCheck, toCheck *workspace.Check) []BehavioralWitness {
	out := []BehavioralWitness{}

	if unknownStrictness(toCheck.Unknown) < unknownStrictness(fromCheck.Unknown) {
		out = append(out, governanceWitness(&governanceSpec{
			severity: WitnessHigh,
			key:      "check.unknown",
			summary:  fmt.Sprintf("check.unknown weakened (%s -> %s)", fromCheck.Unknown, toCheck.Unknown),
			evidence: fmt.Sprintf("check.unknown: %s -> %s", fromCheck.Unknown, toCheck.Unknown),
		}))
	}

	if toCheck.MinimumCoverage < fromCheck.MinimumCoverage {
		out = append(out, governanceWitness(&governanceSpec{
			severity: WitnessMedium,
			key:      "check.minimumCoverage",
			summary:  fmt.Sprintf("check.minimumCoverage lowered (%.2f -> %.2f)", fromCheck.MinimumCoverage, toCheck.MinimumCoverage),
			evidence: fmt.Sprintf("check.minimumCoverage: %.2f -> %.2f", fromCheck.MinimumCoverage, toCheck.MinimumCoverage),
		}))
	}

	if failOnStrictness(toCheck.FailOn) < failOnStrictness(fromCheck.FailOn) {
		out = append(out, governanceWitness(&governanceSpec{
			severity: WitnessHigh,
			key:      "check.failOn",
			summary:  fmt.Sprintf("check.failOn weakened (%s -> %s)", fromCheck.FailOn, toCheck.FailOn),
			evidence: fmt.Sprintf("check.failOn: %s -> %s", fromCheck.FailOn, toCheck.FailOn),
		}))
	}

	if fromCheck.Rollback == nil && toCheck.Rollback != nil {
		out = append(out, governanceWitness(&governanceSpec{
			severity: WitnessHigh,
			key:      "check.rollback",
			summary:  "check.rollback enabled (typed obligations downgraded to shadow)",
			evidence: "check.rollback added: " + toCheck.Rollback.Reason,
		}))
	}

	out = append(out, enforcementWeakeningWitnesses(fromCheck.Enforcement, toCheck.Enforcement)...)

	return out
}

func excludeGlobWitnesses(fromProjects, toProjects []workspace.Project) []BehavioralWitness {
	fromExcludes := projectExcludeIndex(fromProjects)
	out := []BehavioralWitness{}

	for i := range toProjects {
		proj := &toProjects[i]

		prevSet, existed := fromExcludes[proj.Name]
		if !existed {
			continue
		}

		out = append(out, addedProjectExcludeWitnesses(proj, prevSet)...)
	}

	return out
}

func projectExcludeIndex(projects []workspace.Project) map[string]map[string]struct{} {
	index := make(map[string]map[string]struct{}, len(projects))
	for i := range projects {
		proj := &projects[i]
		index[proj.Name] = projectExcludeSet(proj)
	}

	return index
}

func projectExcludeSet(proj *workspace.Project) map[string]struct{} {
	set := make(map[string]struct{}, len(proj.Exclude))
	for _, glob := range proj.Exclude {
		set[glob] = struct{}{}
	}

	return set
}

func addedProjectExcludeWitnesses(proj *workspace.Project, prevSet map[string]struct{}) []BehavioralWitness {
	var out []BehavioralWitness

	for _, glob := range proj.Exclude {
		if _, had := prevSet[glob]; had {
			continue
		}

		out = append(out, governanceWitness(&governanceSpec{
			severity: WitnessMedium,
			key:      "exclude:" + proj.Name + ":" + glob,
			summary:  fmt.Sprintf("New observation exclude glob %q added to project %s", glob, proj.Name),
			evidence: fmt.Sprintf("observation.projects[%s].exclude += %q", proj.Name, glob),
		}))
	}

	return out
}

func policyPackWitnesses(fromPacks, toPacks []workspace.PolicyPackUse) []BehavioralWitness {
	toIndex := make(map[string]*workspace.PolicyPackUse, len(toPacks))
	for i := range toPacks {
		toIndex[toPacks[i].Use] = &toPacks[i]
	}

	out := []BehavioralWitness{}

	for i := range fromPacks {
		prev := &fromPacks[i]

		next, exists := toIndex[prev.Use]
		if !exists {
			out = append(out, governanceWitness(&governanceSpec{
				severity: WitnessHigh,
				key:      "pack-removed:" + prev.Use,
				summary:  fmt.Sprintf("Policy pack %s removed from workspace", prev.Use),
				evidence: "policies.packs removed: " + prev.Use,
			}))

			continue
		}

		out = append(out, ruleOverrideWitnesses(prev, next)...)
	}

	return out
}

func policyFileGlobWitnesses(fromPolicies, toPolicies *workspace.Policies) []BehavioralWitness {
	if len(fromPolicies.Files) == 0 {
		return nil
	}

	toSet := policyFileSet(toPolicies)
	seen := make(map[string]struct{}, len(fromPolicies.Files))
	out := []BehavioralWitness{}

	for _, glob := range fromPolicies.Files {
		if glob == "" {
			continue
		}

		if _, dup := seen[glob]; dup {
			continue
		}

		seen[glob] = struct{}{}

		if _, exists := toSet[glob]; !exists {
			out = append(out, governanceWitness(&governanceSpec{
				severity: WitnessHigh,
				key:      "policy-file-glob-removed:" + glob,
				summary:  fmt.Sprintf("Policy file glob %q removed from workspace", glob),
				evidence: "policies.files removed: " + glob,
			}))
		}
	}

	return out
}

func policyFileSet(policies *workspace.Policies) map[string]struct{} {
	out := make(map[string]struct{}, len(policies.Files))
	for _, glob := range policies.Files {
		out[glob] = struct{}{}
	}

	return out
}

func hasRunPolicies(input *WitnessInput) bool {
	if input.FromRun == nil || input.ToRun == nil {
		return false
	}

	return len(input.FromRun.Inputs.Policies) > 0
}

func runPolicyWitnesses(input *WitnessInput) []BehavioralWitness {
	if !hasRunPolicies(input) {
		return nil
	}

	matcher := newPolicyRefMatcher(input.ToRun.Inputs.Policies)
	modified, missing := matcher.diffFrom(input.FromRun.Inputs.Policies)
	removedPacks := removedPackSet(input.FromWorkspace, input.ToWorkspace)

	return append(modified, matcher.missingWitnesses(missing, removedPacks)...)
}

func newPolicyRefMatcher(toRefs []conformance.InputRef) *policyRefMatcher {
	toByPath := make(map[string]int, len(toRefs))
	for i := range toRefs {
		norm := policyRefPath(toRefs[i].Path).normalized()
		if _, exists := toByPath[norm]; !exists {
			toByPath[norm] = i
		}
	}

	return &policyRefMatcher{
		toByPath: toByPath,
		toRefs:   toRefs,
		used:     make([]bool, len(toRefs)),
	}
}

func (m *policyRefMatcher) diffFrom(
	fromRefs []conformance.InputRef,
) (modified []BehavioralWitness, missing []conformance.InputRef) {
	modified = []BehavioralWitness{}
	missing = []conformance.InputRef{}

	for i := range fromRefs {
		prev := fromRefs[i]
		norm := policyRefPath(prev.Path).normalized()

		idx, exists := m.toByPath[norm]
		if !exists {
			missing = append(missing, prev)

			continue
		}

		m.used[idx] = true

		if witness, changed := modifiedPolicyWitness(&prev, &m.toRefs[idx]); changed {
			modified = append(modified, witness)
		}
	}

	return modified, missing
}

func modifiedPolicyWitness(prev, next *conformance.InputRef) (BehavioralWitness, bool) {
	if prev.Digest == "" || next.Digest == prev.Digest {
		return BehavioralWitness{}, false
	}

	norm := policyRefPath(prev.Path).normalized()

	return governanceWitness(&governanceSpec{
		severity: WitnessHigh,
		key:      "policy-source-modified:" + norm,
		summary:  fmt.Sprintf("Policy source %s modified or replaced", prev.Path),
		evidence: fmt.Sprintf("inputs.policies[%s]: %s -> %s", prev.Path, prev.Digest, cmp.Or(next.Digest, absentLabel)),
	}), true
}

func (m *policyRefMatcher) missingWitnesses(
	missing []conformance.InputRef,
	removedPacks map[string]struct{},
) []BehavioralWitness {
	out := make([]BehavioralWitness, 0, len(missing))

	for i := range missing {
		prev := &missing[i]
		norm := policyRefPath(prev.Path).normalized()

		if _, packReported := removedPacks[norm]; packReported {
			continue
		}

		if m.matchByDigest(prev) {
			continue
		}

		out = append(out, governanceWitness(&governanceSpec{
			severity: WitnessHigh,
			key:      "policy-source-removed:" + norm,
			summary:  fmt.Sprintf("Policy source %s removed or replaced", prev.Path),
			evidence: fmt.Sprintf("inputs.policies removed: %s (%s)", prev.Path, cmp.Or(prev.Digest, absentLabel)),
		}))
	}

	return out
}

func (m *policyRefMatcher) matchByDigest(prev *conformance.InputRef) bool {
	if prev.Digest == "" {
		return false
	}

	for i := range m.toRefs {
		if m.used[i] || m.toRefs[i].Digest != prev.Digest {
			continue
		}

		m.used[i] = true

		return true
	}

	return false
}

func removedPackSet(fromWsp, toWsp *workspace.Workspace) map[string]struct{} {
	if fromWsp == nil || toWsp == nil {
		return nil
	}

	if len(fromWsp.Policies.Packs) == 0 {
		return nil
	}

	toPacks := make(map[string]struct{}, len(toWsp.Policies.Packs))
	for i := range toWsp.Policies.Packs {
		toPacks[policyRefPath(toWsp.Policies.Packs[i].Use).normalized()] = struct{}{}
	}

	removed := map[string]struct{}{}

	for i := range fromWsp.Policies.Packs {
		use := policyRefPath(fromWsp.Policies.Packs[i].Use).normalized()
		if _, exists := toPacks[use]; !exists {
			removed[use] = struct{}{}
		}
	}

	return removed
}

func (p policyRefPath) normalized() string {
	raw := string(p)
	if raw == "" || strings.HasPrefix(raw, packs.Prefix) {
		return raw
	}

	if strings.Contains(raw, "://") {
		return raw
	}

	return path.Clean(strings.ReplaceAll(raw, "\\", "/"))
}

func ruleOverrideWitnesses(prev, next *workspace.PolicyPackUse) []BehavioralWitness {
	ruleSet := make(map[string]struct{}, len(prev.Rules)+len(next.Rules))
	for id := range prev.Rules {
		ruleSet[id] = struct{}{}
	}

	for id := range next.Rules {
		ruleSet[id] = struct{}{}
	}

	defaults := builtinRuleDefaults(prev)
	out := make([]BehavioralWitness, 0, len(ruleSet))

	for ruleID := range ruleSet {
		prevRule := prev.Rules[ruleID]
		nextRule := next.Rules[ruleID]
		diff := ruleOverrideDiff{
			prev:       &prevRule,
			next:       &nextRule,
			packUse:    prev.Use,
			ruleID:     ruleID,
			defaultSev: defaults[ruleID],
		}
		out = append(out, diff.witnesses()...)
	}

	return out
}

func builtinRuleDefaults(pack *workspace.PolicyPackUse) map[string]diag.Severity {
	name, isBuiltin := strings.CutPrefix(pack.Use, packs.Prefix)
	if !isBuiltin {
		return nil
	}

	raw, ok := packs.Source(name)
	if !ok {
		return nil
	}

	var doc struct {
		Rules []struct {
			ID       string `yaml:"id"`
			Severity string `yaml:"severity"`
		} `yaml:"rules"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil
	}

	out := make(map[string]diag.Severity, len(doc.Rules))
	for _, rule := range doc.Rules {
		if rule.ID != "" && rule.Severity != "" {
			out[rule.ID] = diag.Severity(rule.Severity)
		}
	}

	return out
}

func (d *ruleOverrideDiff) witnesses() []BehavioralWitness {
	out := []BehavioralWitness{}

	if d.newlyDisabled() {
		out = append(out, d.ruleGovernanceWitness(&governanceSpec{
			severity: WitnessHigh,
			key:      "rule-disabled:" + d.packUse + ":" + d.ruleID,
			summary:  fmt.Sprintf("Rule %s disabled in pack %s", d.ruleID, d.packUse),
			evidence: fmt.Sprintf("policies.packs[%s].rules.%s.enabled: true -> false", d.packUse, d.ruleID),
		}))
	}

	fallbackSev := cmp.Or(d.defaultSev, diag.SeverityError)
	prevSev := cmp.Or(diag.Severity(d.prev.Severity), fallbackSev)
	nextSev := cmp.Or(diag.Severity(d.next.Severity), fallbackSev)

	if severityStrictness(nextSev) < severityStrictness(prevSev) {
		out = append(out, d.ruleGovernanceWitness(&governanceSpec{
			severity: WitnessMedium,
			key:      "rule-severity:" + d.packUse + ":" + d.ruleID,
			summary:  fmt.Sprintf("Rule %s severity lowered (%s -> %s)", d.ruleID, prevSev, nextSev),
			evidence: fmt.Sprintf("policies.packs[%s].rules.%s.severity: %s -> %s", d.packUse, d.ruleID, prevSev, nextSev),
		}))
	}

	if d.prev.Evidence != nil || d.next.Evidence != nil {
		out = append(out, d.evidenceWitnesses()...)
	}

	return out
}

func (d *ruleOverrideDiff) newlyDisabled() bool {
	if d.next.Enabled == nil || *d.next.Enabled {
		return false
	}

	return d.prev.Enabled == nil || *d.prev.Enabled
}

func (d *ruleOverrideDiff) evidenceWitnesses() []BehavioralWitness {
	out := []BehavioralWitness{}
	prevConf, prevUnknown := ruleEvidenceValues(d.prev.Evidence)
	nextConf, nextUnknown := ruleEvidenceValues(d.next.Evidence)

	if confidenceStrictness(nextConf) < confidenceStrictness(prevConf) {
		fromLabel := cmp.Or(prevConf, observation.ConfidenceResolved)
		toLabel := cmp.Or(nextConf, observation.ConfidenceResolved)
		out = append(out, d.ruleGovernanceWitness(&governanceSpec{
			severity: WitnessMedium,
			key:      "rule-confidence:" + d.packUse + ":" + d.ruleID,
			summary:  fmt.Sprintf("Rule %s minimumConfidence lowered (%s -> %s)", d.ruleID, fromLabel, toLabel),
			evidence: fmt.Sprintf("policies.packs[%s].rules.%s.evidence.minimumConfidence: %s -> %s", d.packUse, d.ruleID, fromLabel, toLabel),
		}))
	}

	if unknownStrictness(nextUnknown) < unknownStrictness(prevUnknown) {
		fromLabel := cmp.Or(prevUnknown, workspace.UnknownFail)
		toLabel := cmp.Or(nextUnknown, workspace.UnknownFail)
		out = append(out, d.ruleGovernanceWitness(&governanceSpec{
			severity: WitnessHigh,
			key:      "rule-on-unknown:" + d.packUse + ":" + d.ruleID,
			summary:  fmt.Sprintf("Rule %s onUnknown weakened (%s -> %s)", d.ruleID, fromLabel, toLabel),
			evidence: fmt.Sprintf("policies.packs[%s].rules.%s.evidence.onUnknown: %s -> %s", d.packUse, d.ruleID, fromLabel, toLabel),
		}))
	}

	return out
}

func (d *ruleOverrideDiff) ruleGovernanceWitness(spec *governanceSpec) BehavioralWitness {
	witness := governanceWitness(spec)
	witness.RuleID = d.ruleID

	return witness
}

func ruleEvidenceValues(ev *workspace.RuleEvidenceOverride) (observation.Confidence, workspace.UnknownPolicy) {
	if ev == nil {
		return "", ""
	}

	return observation.Confidence(ev.MinimumConfidence), workspace.UnknownPolicy(ev.OnUnknown)
}

func failOnStrictness(sev diag.Severity) int {
	switch sev {
	case diag.SeverityInfo:
		return strictHigh
	case diag.SeverityWarning:
		return strictMedium
	case diag.SeverityError, "":
		return strictLow
	default:
		return strictUnknown
	}
}

func severityStrictness(sev diag.Severity) int {
	switch sev {
	case "", diag.SeverityError:
		return strictHigh
	case diag.SeverityWarning:
		return strictMedium
	case diag.SeverityInfo:
		return strictLow
	default:
		return strictUnknown
	}
}

func confidenceStrictness(conf observation.Confidence) int {
	if conf == "" {
		return observation.ConfidenceResolved.Rank()
	}

	return conf.Rank()
}
