package exceptions

import (
	"slices"
	"time"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/diag"
)

// Disposition says how the exception registers treat a finding.
type Disposition string

// Disposition values. The text is the value in results.json.
const (
	DispositionActive        Disposition = "active"
	DispositionBaselined     Disposition = "baselined"
	DispositionWaived        Disposition = "waived"
	DispositionExpiredWaiver Disposition = "expired-waiver"
	baselineRef                          = "baseline"
)

// Key is the part of a finding that a disposition reads. A finding waiver reads Fingerprint and RuleID. A scoped
// waiver reads RuleID and the scope keys that it lists, and never reads Fingerprint. An empty Subject,
// Environment, or ObligationID means the finding has none, so a scope key that names one does not match it.
type Key struct {
	Fingerprint        string
	PartialFingerprint string
	RuleID             string
	Subject            string
	Environment        string
	ObligationID       string
	LegacyFingerprints []string
}

// Assignment is the disposition of one finding. Ref is the waiver ID, or
// "baseline"; it is empty (JSON null) for DispositionActive.
type Assignment struct {
	Disposition Disposition
	Ref         string
}

// Result is the result of ApplyDispositions.
type Result struct {
	// Assignments has one value for each finding, in the order of the input.
	Assignments []Assignment
	// ResolvedBaselineEntries are the fingerprints of baseline entries that are
	// no longer current, for the rules that ran. Sorted.
	ResolvedBaselineEntries []string
	// OrphanedWaivers are the IDs of waivers that match no current finding. Sorted.
	OrphanedWaivers []string
	// Diagnostics are CO-EXC-012 for expired baseline entries (register order),
	// then CO-EXC-006 for expired waivers in use (finding order), then orphaned
	// waiver warnings (ID order).
	Diagnostics []diag.Diagnostic
}

// DispositionInput holds the inputs to ApplyDispositions.
type DispositionInput struct {
	Findings []Key
	Baseline *Baseline
	Waivers  []Waiver
	Now      time.Time
	RulesRun []string
}

// ApplyDispositions gives the disposition of each finding: a waiver that matches and is active, else such a waiver that expired, else the baseline (fingerprint), else active. A finding waiver matches by fingerprint and rule. A scoped waiver matches by rule and each scope key that it lists, never by fingerprint. The caller passes only waivers whose approver it has verified. When two or more waivers match, an active waiver wins, then the later expiry, then the smaller ID. It never removes a finding.
//
// RulesRun limits the resolved-baseline detection to the rules that ran. A nil
// RulesRun means the rules of the findings; an empty one means no rule.
// A nil input, nil Baseline, or nil Waivers means no register.
func ApplyDispositions(input *DispositionInput) Result {
	if input == nil {
		input = &DispositionInput{}
	}

	run := newDispositionRun(input.Baseline, input.Waivers, input.Now)
	assignments := run.assignFindings(input.Findings)
	orphaned := orphanedWaivers(input.Waivers, run.used)

	return Result{
		Assignments:             assignments,
		ResolvedBaselineEntries: resolvedEntries(input.Findings, input.Baseline, input.RulesRun, run.allocated),
		OrphanedWaivers:         orphaned,
		Diagnostics:             append(run.diagnostics, orphanDiagnostics(input.Waivers, orphaned)...),
	}
}

// dispositionRun holds the registers and the state that ApplyDispositions builds while it walks the findings.
type dispositionRun struct {
	waivers       []waiverCandidate
	byRule        map[string][]int
	baselineExact map[string]struct{}
	partialQueues map[string][]string
	allocated     map[string]struct{}
	// used has the ID of each waiver that matched a finding.
	used map[string]struct{}
	// diagnostics holds expired baseline and waiver warnings.
	diagnostics []diag.Diagnostic
}

func newDispositionRun(baseline *Baseline, waivers []Waiver, now time.Time) dispositionRun {
	exact, partialQueues, expired := baselineFingerprints(baseline, now)

	run := dispositionRun{
		waivers:       prepareWaivers(waivers, now),
		byRule:        waiverRules(waivers),
		baselineExact: exact,
		partialQueues: partialQueues,
		allocated:     make(map[string]struct{}),
		used:          make(map[string]struct{}),
		diagnostics:   make([]diag.Diagnostic, 0, len(expired)),
	}
	for _, entry := range expired {
		run.diagnostics = append(run.diagnostics, diag.New(diag.EXC012, diag.Params{idKey: entry.Fingerprint, expiresKey: entry.ExpiresAt}))
	}

	return run
}

func (r *dispositionRun) assignFindings(findings []Key) []Assignment {
	assignments := make([]Assignment, len(findings))
	pendingPartial := make([]int, 0)

	// Pass 1: assign waivers and exact baseline matches first, reserving each
	// exact baseline entry even when a waiver takes precedence so it cannot
	// also suppress another finding via partial-fingerprint fallback.
	for i := range findings {
		assign, matchedExact := r.assignPrimary(&findings[i])
		assignments[i] = assign

		if needsPartialFallback(matchedExact, assign, &findings[i]) {
			pendingPartial = append(pendingPartial, i)
		}
	}

	// Pass 2: allow each unallocated active baseline entry to match at most one
	// remaining finding with the same PartialFingerprint.
	r.applyPartialFallbacks(findings, pendingPartial, assignments)

	return assignments
}

func (r *dispositionRun) applyPartialFallbacks(findings []Key, pending []int, assignments []Assignment) {
	for _, idx := range pending {
		if r.allocatePartial(findings[idx].PartialFingerprint) {
			assignments[idx] = Assignment{Disposition: DispositionBaselined, Ref: baselineRef}
		}
	}
}

func needsPartialFallback(matchedExact bool, assign Assignment, found *Key) bool {
	if matchedExact {
		return false
	}

	if assign.Disposition != DispositionActive {
		return false
	}

	return found.PartialFingerprint != ""
}

// assignPrimary resolves waivers and exact (or legacy) baseline fingerprints,
// returning true when a baseline entry handled the finding.
func (r *dispositionRun) assignPrimary(found *Key) (assignment Assignment, matchedExact bool) {
	_, hasExact := r.baselineExact[found.Fingerprint]
	if hasExact {
		// Reserve the active baseline entry regardless of whether a waiver wins.
		r.allocated[found.Fingerprint] = struct{}{}
	}

	legacyMatch := ""
	if !hasExact {
		legacyMatch = r.reserveLegacyBaseline(found.LegacyFingerprints)
	}

	matchedBaseline := hasExact || legacyMatch != ""

	matched, matchedActive := r.selectWaiver(found)

	switch {
	case matched != nil && matchedActive:
		return Assignment{Disposition: DispositionWaived, Ref: matched.ID}, matchedBaseline
	case matched != nil:
		r.diagnostics = append(r.diagnostics, diag.New(diag.EXC006, diag.Params{idKey: matched.ID, expiresKey: matched.Expires}))

		return Assignment{Disposition: DispositionExpiredWaiver, Ref: matched.ID}, matchedBaseline
	}

	if matchedBaseline {
		return Assignment{Disposition: DispositionBaselined, Ref: baselineRef}, true
	}

	return Assignment{Disposition: DispositionActive}, false
}

func (r *dispositionRun) reserveLegacyBaseline(legacy []string) string {
	for _, candidate := range legacy {
		if candidate == "" {
			continue
		}

		if _, ok := r.baselineExact[candidate]; !ok {
			continue
		}

		if _, used := r.allocated[candidate]; used {
			continue
		}

		r.allocated[candidate] = struct{}{}

		return candidate
	}

	return ""
}

// allocatePartial consumes the next unallocated active baseline entry with partialFP.
func (r *dispositionRun) allocatePartial(partialFP string) bool {
	queue := r.partialQueues[partialFP]
	for len(queue) > 0 {
		fp := queue[0]
		queue = queue[1:]

		if _, used := r.allocated[fp]; used {
			continue
		}

		r.allocated[fp] = struct{}{}
		r.partialQueues[partialFP] = queue

		return true
	}

	delete(r.partialQueues, partialFP)

	return false
}

// baselineFingerprints separates active fingerprints from expired entries. A nil baseline gives empty maps.
func baselineFingerprints(baseline *Baseline, now time.Time) (exact map[string]struct{}, partialQueues map[string][]string, expired []BaselineEntry) {
	exact = make(map[string]struct{})
	partialQueues = make(map[string][]string)

	if baseline == nil {
		return exact, partialQueues, expired
	}

	for _, entry := range baseline.Findings {
		day, _ := ParseDay(entry.ExpiresAt)
		if entry.ExpiresAt != "" && !now.Before(day.AddDate(0, 0, 1)) {
			expired = append(expired, entry)
			continue
		}

		exact[entry.Fingerprint] = struct{}{}
		if entry.PartialFingerprint != "" {
			partialQueues[entry.PartialFingerprint] = append(partialQueues[entry.PartialFingerprint], entry.Fingerprint)
		}
	}

	return exact, partialQueues, expired
}

// orphanDiagnostics gives the OrphanDiagnostic of each waiver whose ID is in orphaned, in the order of orphaned.
func orphanDiagnostics(waivers []Waiver, orphaned []string) []diag.Diagnostic {
	byID := make(map[string]*Waiver, len(waivers))

	for i := range waivers {
		byID[waivers[i].ID] = &waivers[i]
	}

	out := make([]diag.Diagnostic, 0, len(orphaned))

	for _, id := range orphaned {
		out = append(out, OrphanDiagnostic(byID[id]))
	}

	return out
}

// OrphanDiagnostic gives the warning for a waiver that matches no current finding: CO-EXC-010 for a scoped waiver,
// CO-EXC-003 for a finding waiver. The waiver stays in the register.
func OrphanDiagnostic(w *Waiver) diag.Diagnostic {
	if w != nil && w.IsScoped() {
		return diag.New(diag.EXC010, diag.Detail(w.ID+" (rule "+w.Rule+")"))
	}

	id := ""
	if w != nil {
		id = w.ID
	}

	return diag.New(diag.EXC003, diag.Params{idKey: id})
}

// Covers says whether the waiver covers the finding. A finding waiver needs the fingerprint and the rule. A
// scoped waiver needs the rule and each scope key that it lists; it never reads the fingerprint.
func (w *Waiver) Covers(found *Key) bool {
	if w.Rule != found.RuleID {
		return false
	}

	if w.Scope == nil {
		return w.matchesFinding(found)
	}

	return w.Scope.matchesFinding(found)
}

func (w *Waiver) matchesFinding(found *Key) bool {
	if w.Finding == found.Fingerprint {
		return true
	}

	return slices.Contains(found.LegacyFingerprints, w.Finding)
}

func (s *Scope) matchesFinding(found *Key) bool {
	if s.Subject != "" && s.Subject != found.Subject {
		return false
	}

	if s.Environment != "" && s.Environment != found.Environment {
		return false
	}

	if s.Obligation != "" && s.Obligation != found.ObligationID {
		return false
	}

	return true
}

// betterWaiver says whether candidate beats best: active first, then the later
// end (an invalid date is the earliest), then the smaller ID.
func betterWaiver(candidate, best *waiverCandidate) bool {
	if candidate.active != best.active {
		return candidate.active
	}

	if candidate.valid != best.valid {
		return candidate.valid
	}

	if candidate.valid && !candidate.end.Equal(best.end) {
		return candidate.end.After(best.end)
	}

	return canonjson.CompareUTF16(candidate.waiver.ID, best.waiver.ID) < 0
}

// resolvedEntries gives the sorted fingerprints of baseline entries that no
// current finding matched (by exact fingerprint or Pass 1/Pass 2 allocation),
// for the rules that ran.
func resolvedEntries(findings []Key, baseline *Baseline, rulesRun []string, allocated map[string]struct{}) []string {
	out := make([]string, 0)

	if baseline == nil {
		return out
	}

	exactCurrent := make(map[string]struct{}, len(findings))
	for i := range findings {
		exactCurrent[findings[i].Fingerprint] = struct{}{}
	}

	ran := rulesThatRan(findings, rulesRun)

	for _, entry := range baseline.Findings {
		_, ruleRan := ran[entry.RuleID]
		if !ruleRan {
			continue
		}

		if _, isExact := exactCurrent[entry.Fingerprint]; isExact {
			continue
		}

		if _, isAllocated := allocated[entry.Fingerprint]; isAllocated {
			continue
		}

		out = append(out, entry.Fingerprint)
	}

	slices.SortFunc(out, canonjson.CompareUTF16)

	return out
}

// rulesThatRan gives the set of rules that ran. A nil rulesRun means the rules of the findings.
func rulesThatRan(findings []Key, rulesRun []string) map[string]struct{} {
	ran := make(map[string]struct{})

	if rulesRun != nil {
		for _, rule := range rulesRun {
			ran[rule] = struct{}{}
		}

		return ran
	}

	for i := range findings {
		ran[findings[i].RuleID] = struct{}{}
	}

	return ran
}

// orphanedWaivers gives the sorted IDs of the waivers that are not in used.
func orphanedWaivers(waivers []Waiver, used map[string]struct{}) []string {
	out := make([]string, 0)

	for i := range waivers {
		if _, ok := used[waivers[i].ID]; !ok {
			out = append(out, waivers[i].ID)
		}
	}

	slices.SortFunc(out, canonjson.CompareUTF16)

	return out
}

// selectWaiver gives the best waiver for a finding (see betterWaiver) and whether it is
// active. It adds every matching waiver to used. It gives nil when none matches.
func (r *dispositionRun) selectWaiver(found *Key) (*Waiver, bool) {
	var matched *waiverCandidate

	for _, i := range r.byRule[found.RuleID] {
		candidate := &r.waivers[i]
		if !candidate.waiver.Covers(found) {
			continue
		}

		r.used[candidate.waiver.ID] = struct{}{}
		if matched == nil || betterWaiver(candidate, matched) {
			matched = candidate
		}
	}

	if matched == nil {
		return nil, false
	}

	return matched.waiver, matched.active
}

type waiverCandidate struct {
	end    time.Time
	waiver *Waiver
	valid  bool
	active bool
}

func prepareWaivers(waivers []Waiver, now time.Time) []waiverCandidate {
	out := make([]waiverCandidate, len(waivers))
	for i := range waivers {
		end, valid := waiverEnd(&waivers[i])
		out[i] = waiverCandidate{waiver: &waivers[i], end: end, valid: valid, active: valid && now.Before(end)}
	}

	return out
}

func waiverRules(waivers []Waiver) map[string][]int {
	byRule := make(map[string][]int)

	for i := range waivers {
		rule := waivers[i].Rule
		byRule[rule] = append(byRule[rule], i)
	}

	return byRule
}
