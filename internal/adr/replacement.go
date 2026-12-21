package adr

import (
	"slices"

	"github.com/inclaro/concordia/internal/conformance"
)

// ReplacementResult is the result of GOV-ADR-002 for one registered decision (ADR-04, A12): whether the decision
// is the active governance that the register expects, and, for a historical decision, whether every link is
// transferred.
type ReplacementResult struct {
	Decision *Decision
	Verdict  conformance.RuleVerdict
	// Reason is the finding reason of a violation (`superseded`, `inactive`, `historical-link`) or the evidence
	// reason of an `unknown` (the applicability reason, `not-committed`, a no-revision or no-capability reason).
	Reason string
	// Subjects and Rules are what the finding names: for `superseded` the subjects and rules of the decision, for
	// `historical-link` the subjects and rules that no active decision declares and no `released` entry lists.
	Subjects []string
	Rules    []string
	// Candidates are the successors that the history names (effective links), never applied (`applied: false`).
	Candidates []conformance.CandidateSuccessor
}

// EvaluateReplacement reviews every registered decision against the expectation of its entry (design D6):
//
//   - `expect: active` and applicability `active` is `pass`; `superseded` is a `violation` with reason `superseded`
//     naming the subjects, the rules, and the candidate successors; `inactive` is a `violation` with reason `inactive`;
//   - `expect: historical` passes only when every governed subject and every enforcement rule is released (by
//     subject ref or by rule ref) or declared by another decision that justifies (applicability `active` and `expect:
//     active`); otherwise it is a `violation` with reason `historical-link` naming what was not transferred;
//   - a decision whose applicability is `ambiguous` or `unknown` (presence not committed, history anomaly, no
//     evidence) is `unknown`.
//
// A successor never receives the governance of the replaced decision: only the register does that.
func EvaluateReplacement(decisions []*Decision) []ReplacementResult {
	results := make([]ReplacementResult, len(decisions))
	for i, dec := range decisions {
		results[i] = evaluateDecisionReplacement(dec, decisions)
	}

	return results
}

func evaluateDecisionReplacement(dec *Decision, all []*Decision) ReplacementResult {
	res := ReplacementResult{
		Decision: dec, Subjects: []string{}, Rules: []string{}, Candidates: candidatesOf(dec),
	}

	switch {
	case dec.Applicability == ApplicabilityAmbiguous || dec.Applicability == ApplicabilityUnknown:
		res.Verdict, res.Reason = conformance.VerdictUnknown, dec.Reason
	case dec.Historical():
		evaluateHistoricalReplacement(&res, dec, all)
	case dec.Applicability == ApplicabilityActive:
		res.Verdict = conformance.VerdictPass
	case dec.Applicability == ApplicabilitySuperseded:
		res.Verdict, res.Reason = conformance.VerdictViolation, string(ReasonSuperseded)
		res.Subjects, res.Rules = slices.Clone(dec.Subjects), dec.RuleRefs()
	default:
		res.Verdict, res.Reason = conformance.VerdictViolation, string(ReasonInactive)
	}

	return res
}

func evaluateHistoricalReplacement(res *ReplacementResult, dec *Decision, all []*Decision) {
	res.Subjects, res.Rules = untransferred(dec, all)
	if len(res.Subjects)+len(res.Rules) == 0 {
		res.Verdict = conformance.VerdictPass

		return
	}

	res.Verdict, res.Reason = conformance.VerdictViolation, string(ReasonHistoricalLink)
}

// candidatesOf gives the successors named by effective history links, sorted by path; never nil.
func candidatesOf(dec *Decision) []conformance.CandidateSuccessor {
	effective := dec.EffectiveSuccessors()
	out := make([]conformance.CandidateSuccessor, 0, len(effective))

	for _, n := range effective {
		out = append(out, conformance.CandidateSuccessor{ID: n.ID, Path: n.Path, Applied: false})
	}

	return out
}

// untransferred gives the subjects and the rule refs of a historical decision that are neither released by its
// entry nor declared by another decision that justifies.
func untransferred(dec *Decision, all []*Decision) (subjects, rules []string) {
	released := releasedKeySet(dec.Entry)
	declaredSubjects, declaredRules := declaredByActiveDecisions(dec, all)

	subjects = filterUntransferred(dec.Subjects, released, declaredSubjects)
	rules = filterUntransferred(dec.RuleRefs(), released, declaredRules)

	return subjects, rules
}

func releasedKeySet(entry *Entry) map[string]bool {
	released := make(map[string]bool, len(entry.Released))
	for i := range entry.Released {
		released[entry.Released[i].Key()] = true
	}

	return released
}

func declaredByActiveDecisions(dec *Decision, all []*Decision) (subjects, rules map[string]bool) {
	subjects, rules = map[string]bool{}, map[string]bool{}

	for _, other := range all {
		if other == dec || !other.Justifies() {
			continue
		}

		addDecisionDeclarations(other, subjects, rules)
	}

	return subjects, rules
}

func addDecisionDeclarations(dec *Decision, subjects, rules map[string]bool) {
	for _, subject := range dec.Subjects {
		subjects[subject] = true
	}

	for _, ref := range dec.RuleRefs() {
		rules[ref] = true
	}
}

func filterUntransferred(items []string, released, declared map[string]bool) []string {
	out := []string{}

	for _, item := range items {
		if !released[item] && !declared[item] {
			out = append(out, item)
		}
	}

	return out
}
