package diffs

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/workspace"
)

type enforcementMode string

type enforcementSelector string

type dimValues []string

type enforcementDimAtom struct {
	val   string
	other bool
}

type enforcementAtom struct {
	pack   enforcementDimAtom
	family enforcementDimAtom
	env    enforcementDimAtom
	rule   enforcementDimAtom
}

type enforcementUniverse struct {
	packs    []enforcementDimAtom
	families []enforcementDimAtom
	envs     []enforcementDimAtom
	rules    []enforcementDimAtom
}

type enforcementUniverseBuilder struct {
	packs    dimValues
	families dimValues
	envs     dimValues
	rules    dimValues
}

type weakenedPairKey struct {
	fromIdx int
	toIdx   int
}

type weakenedPairMatch struct {
	rules map[string]struct{}
	key   weakenedPairKey
}

type enforcementCursor struct {
	entry *workspace.EnforcementEntry
	idx   int
}

type weakenedPairCollector struct {
	universe    *enforcementUniverse
	indexByPair map[weakenedPairKey]int
	fromList    []workspace.EnforcementEntry
	toList      []workspace.EnforcementEntry
	matches     []weakenedPairMatch
}

func enforcementWeakeningWitnesses(fromList, toList []workspace.EnforcementEntry) []BehavioralWitness {
	if len(fromList) == 0 {
		return nil
	}

	universe := newEnforcementUniverse(fromList, toList)
	matches := collectWeakenedEnforcementPairs(fromList, toList, &universe)
	out := make([]BehavioralWitness, 0, len(matches))

	for i := range matches {
		out = append(out, enforcementWeakeningWitness(fromList, toList, &matches[i]))
	}

	return out
}

func newEnforcementUniverse(fromList, toList []workspace.EnforcementEntry) enforcementUniverse {
	var builder enforcementUniverseBuilder

	builder.addList(fromList)
	builder.addList(toList)

	return builder.build()
}

func (a enforcementDimAtom) matches(selector enforcementSelector) bool {
	if selector == "" {
		return true
	}

	return !a.other && a.val == string(selector)
}

func (a enforcementDimAtom) matchesRules(rules []string) bool {
	if len(rules) == 0 {
		return true
	}

	return !a.other && slices.Contains(rules, a.val)
}

func (a *enforcementAtom) matchesEntry(entry *workspace.EnforcementEntry) bool {
	if !a.pack.matches(enforcementSelector(entry.Pack)) || !a.family.matches(enforcementSelector(entry.Family)) {
		return false
	}

	return a.env.matches(enforcementSelector(entry.Environment)) && a.rule.matchesRules(entry.Rules)
}

func (v *dimValues) addNonEmpty(val enforcementSelector) {
	if val != "" {
		*v = append(*v, string(val))
	}
}

func (v dimValues) uniqueAtoms() []enforcementDimAtom {
	sorted := slices.Clone(v)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)

	out := make([]enforcementDimAtom, 0, len(sorted)+1)
	for _, item := range sorted {
		out = append(out, enforcementDimAtom{val: item})
	}

	return append(out, enforcementDimAtom{other: true})
}

func (b *enforcementUniverseBuilder) addList(list []workspace.EnforcementEntry) {
	for i := range list {
		b.addEntry(&list[i])
	}
}

func (b *enforcementUniverseBuilder) addEntry(entry *workspace.EnforcementEntry) {
	b.packs.addNonEmpty(enforcementSelector(entry.Pack))
	b.families.addNonEmpty(enforcementSelector(entry.Family))
	b.envs.addNonEmpty(enforcementSelector(entry.Environment))

	for _, rule := range entry.Rules {
		b.rules.addNonEmpty(enforcementSelector(rule))
	}
}

func (b *enforcementUniverseBuilder) build() enforcementUniverse {
	return enforcementUniverse{
		packs:    b.packs.uniqueAtoms(),
		families: b.families.uniqueAtoms(),
		envs:     b.envs.uniqueAtoms(),
		rules:    b.rules.uniqueAtoms(),
	}
}

func collectWeakenedEnforcementPairs(
	fromList, toList []workspace.EnforcementEntry,
	universe *enforcementUniverse,
) []weakenedPairMatch {
	collector := weakenedPairCollector{
		universe:    universe,
		indexByPair: map[weakenedPairKey]int{},
		fromList:    fromList,
		toList:      toList,
	}

	for fromIdx := range fromList {
		collector.collectForEntry(&enforcementCursor{
			entry: &fromList[fromIdx],
			idx:   fromIdx,
		})
	}

	return collector.matches
}

func (c *weakenedPairCollector) collectForEntry(cursor *enforcementCursor) {
	scoped := c.universe.scopedFor(cursor.entry)
	atoms := scoped.atoms()

	for i := range atoms {
		c.evaluateAtom(cursor, &atoms[i])
	}
}

func (c *weakenedPairCollector) evaluateAtom(cursor *enforcementCursor, atom *enforcementAtom) {
	if firstMatchingEnforcement(c.fromList, atom) != cursor.idx {
		return
	}

	toIdx := firstMatchingEnforcement(c.toList, atom)

	var toEntry *workspace.EnforcementEntry
	if toIdx >= 0 {
		toEntry = &c.toList[toIdx]
	}

	if !isEnforcementModeWeakened(cursor.entry, toEntry) {
		return
	}

	c.recordMatch(weakenedPairKey{fromIdx: cursor.idx, toIdx: toIdx}, atom.rule)
}

func (c *weakenedPairCollector) recordMatch(pair weakenedPairKey, rule enforcementDimAtom) {
	idx, exists := c.indexByPair[pair]
	if !exists {
		idx = len(c.matches)
		c.indexByPair[pair] = idx
		c.matches = append(c.matches, weakenedPairMatch{key: pair, rules: map[string]struct{}{}})
	}

	if !rule.other {
		c.matches[idx].rules[rule.val] = struct{}{}
	}
}

func (u *enforcementUniverse) scopedFor(entry *workspace.EnforcementEntry) enforcementUniverse {
	return enforcementUniverse{
		packs:    pinnedOrUniverse(enforcementSelector(entry.Pack), u.packs),
		families: pinnedOrUniverse(enforcementSelector(entry.Family), u.families),
		envs:     pinnedOrUniverse(enforcementSelector(entry.Environment), u.envs),
		rules:    pinnedRulesOrUniverse(entry, u.rules),
	}
}

func (u *enforcementUniverse) atoms() []enforcementAtom {
	total := len(u.packs) * len(u.families) * len(u.envs) * len(u.rules)
	atoms := make([]enforcementAtom, 0, total)

	for _, pack := range u.packs {
		for _, family := range u.families {
			atoms = u.appendEnvRuleAtoms(atoms, pack, family)
		}
	}

	return atoms
}

func (u *enforcementUniverse) appendEnvRuleAtoms(
	dst []enforcementAtom,
	pack, family enforcementDimAtom,
) []enforcementAtom {
	for _, env := range u.envs {
		for _, rule := range u.rules {
			dst = append(dst, enforcementAtom{pack: pack, family: family, env: env, rule: rule})
		}
	}

	return dst
}

func pinnedOrUniverse(val enforcementSelector, fallback []enforcementDimAtom) []enforcementDimAtom {
	if val != "" {
		return []enforcementDimAtom{{val: string(val)}}
	}

	return fallback
}

func pinnedRulesOrUniverse(entry *workspace.EnforcementEntry, fallback []enforcementDimAtom) []enforcementDimAtom {
	if len(entry.Rules) == 0 {
		return fallback
	}

	out := make([]enforcementDimAtom, 0, len(entry.Rules))
	for _, rule := range entry.Rules {
		out = append(out, enforcementDimAtom{val: rule})
	}

	return out
}

func firstMatchingEnforcement(list []workspace.EnforcementEntry, atom *enforcementAtom) int {
	for i := range list {
		if atom.matchesEntry(&list[i]) {
			return i
		}
	}

	return -1
}

func isEnforcementModeWeakened(fromEntry, toEntry *workspace.EnforcementEntry) bool {
	if toEntry == nil || toEntry.Mode == "" {
		return fromEntry.Mode == modeMandatory
	}

	return enforcementStrictness(enforcementMode(toEntry.Mode)) < enforcementStrictness(enforcementMode(fromEntry.Mode))
}

func enforcementWeakeningWitness(
	fromList, toList []workspace.EnforcementEntry,
	match *weakenedPairMatch,
) BehavioralWitness {
	fromEntry := &fromList[match.key.fromIdx]

	scope := *fromEntry
	if match.key.toIdx >= 0 {
		scope = intersectEnforcementScope(fromEntry, &toList[match.key.toIdx])
	}

	if len(scope.Rules) > 0 && len(match.rules) > 0 {
		scope.Rules = filterMatchingRules(&scope, match.rules)
	}

	key := enforcementKey(&scope)
	if match.key.toIdx < 0 {
		return governanceWitness(&governanceSpec{
			severity: WitnessHigh,
			key:      "enforcement-removed:" + key,
			summary:  fmt.Sprintf("Mandatory enforcement entry removed for %s (typed rules revert to advisory)", key),
			evidence: fmt.Sprintf("check.enforcement[%s]: %s -> removed", key, fromEntry.Mode),
		})
	}

	nextMode := toList[match.key.toIdx].Mode

	return governanceWitness(&governanceSpec{
		severity: WitnessHigh,
		key:      "enforcement:" + key,
		summary:  fmt.Sprintf("Enforcement mode weakened for %s (%s -> %s)", key, fromEntry.Mode, nextMode),
		evidence: fmt.Sprintf("check.enforcement[%s]: %s -> %s", key, fromEntry.Mode, nextMode),
	})
}

func intersectEnforcementScope(fromEntry, toEntry *workspace.EnforcementEntry) workspace.EnforcementEntry {
	return workspace.EnforcementEntry{
		Pack:        cmp.Or(fromEntry.Pack, toEntry.Pack),
		Family:      cmp.Or(fromEntry.Family, toEntry.Family),
		Environment: cmp.Or(fromEntry.Environment, toEntry.Environment),
		Rules:       intersectEntryRules(fromEntry, toEntry),
	}
}

func intersectEntryRules(fromEntry, toEntry *workspace.EnforcementEntry) []string {
	if len(fromEntry.Rules) == 0 {
		return toEntry.Rules
	}

	if len(toEntry.Rules) == 0 {
		return fromEntry.Rules
	}

	var out []string

	for _, ruleID := range fromEntry.Rules {
		if slices.Contains(toEntry.Rules, ruleID) {
			out = append(out, ruleID)
		}
	}

	return out
}

func filterMatchingRules(scope *workspace.EnforcementEntry, matched map[string]struct{}) []string {
	out := make([]string, 0, len(scope.Rules))
	for _, rule := range scope.Rules {
		if _, ok := matched[rule]; ok {
			out = append(out, rule)
		}
	}

	return out
}

func enforcementKey(entry *workspace.EnforcementEntry) string {
	parts := []string{entry.Pack, entry.Family, entry.Environment, strings.Join(entry.Rules, ",")}

	return strings.Join(parts, "|")
}

func enforcementStrictness(mode enforcementMode) int {
	switch mode {
	case modeMandatory:
		return strictHigh
	case modeAdvisory:
		return strictMedium
	case modeShadow:
		return strictLow
	default:
		return strictUnknown
	}
}
