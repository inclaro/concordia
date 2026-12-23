package core

import (
	"slices"
)

// verdictOrder lists the verdicts from the worst to the best.
var verdictOrder = []RuleVerdict{VerdictError, VerdictViolation, VerdictUnknown, VerdictPass, VerdictNotApplicable}

// WorstVerdict gives the worst verdict, in the order error, violation, unknown,
// pass, not-applicable. It gives `not-applicable` for an empty list.
func WorstVerdict(verdicts []RuleVerdict) RuleVerdict {
	best := len(verdictOrder) - 1

	for _, v := range verdicts {
		if i := slices.Index(verdictOrder, v); i >= 0 {
			best = min(best, i)
		}
	}

	return verdictOrder[best]
}
