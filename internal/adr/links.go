package adr

import (
	"fmt"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/policy"
)

type ruleIndex struct {
	declared map[string]map[string]struct{}
	versions map[string][]string
}

// ValidateLinks checks the `enforcedBy` links and the `released` rule refs of the register against the rules
// that the loaded packs declare. A link is valid when the pack id and version are loaded and declare the rule.
// The check uses CompileResult.DeclaredRules (every declared rule, before the `--rule` filter), so a filter never
// invalidates a link. An unknown rule, pack, or version gives a CO-ADR-004 error with exit code 2; a version
// mismatch names the loaded version.
func ValidateLinks(reg *Register, compiled *policy.CompileResult) error {
	idx := loadedRules(compiled)

	for i := range reg.Entries {
		if err := idx.checkEntry(&reg.Entries[i]); err != nil {
			return err
		}
	}

	return nil
}

func (idx ruleIndex) checkEntry(entry *Entry) error {
	if err := idx.checkEnforcedBy(entry); err != nil {
		return err
	}

	return idx.checkReleased(entry)
}

func (idx ruleIndex) checkEnforcedBy(entry *Entry) error {
	for _, link := range entry.EnforcedBy {
		if err := idx.checkLink(entry, link); err != nil {
			return err
		}
	}

	return nil
}

func (idx ruleIndex) checkReleased(entry *Entry) error {
	for j := range entry.Released {
		if err := idx.checkReleasedRule(entry, entry.Released[j].Rule); err != nil {
			return err
		}
	}

	return nil
}

func (idx ruleIndex) checkReleasedRule(entry *Entry, rule *RuleRef) error {
	if rule == nil {
		return nil
	}

	return idx.checkLink(entry, *rule)
}

// loadedRules indexes the compiled packs: the rule IDs of each `<pack id>@<version>`, and the loaded versions of
// each pack ID. A pack that declares no rule is still loaded.
func loadedRules(compiled *policy.CompileResult) ruleIndex {
	idx := ruleIndex{
		declared: map[string]map[string]struct{}{},
		versions: map[string][]string{},
	}

	for _, pack := range compiled.Packs {
		idx.ensurePack(policy.PackRef{ID: pack.ID, Version: pack.Version})
	}

	for _, rule := range compiled.DeclaredRules {
		idx.ensurePack(rule.Pack)[rule.RuleID] = struct{}{}
	}

	return idx
}

func (idx ruleIndex) ensurePack(ref policy.PackRef) map[string]struct{} {
	key := ref.ID + "@" + ref.Version
	if idx.declared[key] == nil {
		idx.declared[key] = map[string]struct{}{}
	}

	if !slices.Contains(idx.versions[ref.ID], ref.Version) {
		idx.versions[ref.ID] = append(idx.versions[ref.ID], ref.Version)
	}

	return idx.declared[key]
}

func (idx ruleIndex) checkLink(entry *Entry, link RuleRef) error {
	fail := func(detail string) error {
		return diag.Fail(diag.ADR004, diag.Detail(fmt.Sprintf("decision %s: %s", entry.ID, detail)),
			diag.WithSource(diag.Source{URI: entry.File, Line: link.Line}))
	}

	loaded, packKnown := idx.versions[link.PackID]
	if !packKnown {
		return fail(fmt.Sprintf("%s: pack %q is not loaded", link, link.PackID))
	}

	rules, versionKnown := idx.declared[link.PackID+"@"+link.PackVersion]
	if !versionKnown {
		return fail(fmt.Sprintf("%s: pack %q version %q is not loaded; loaded version %s", link, link.PackID, link.PackVersion, strings.Join(loaded, ", ")))
	}

	if _, ok := rules[link.Rule]; !ok {
		return fail(fmt.Sprintf("%s: pack %q version %q declares no rule %q", link, link.PackID, link.PackVersion, link.Rule))
	}

	return nil
}
