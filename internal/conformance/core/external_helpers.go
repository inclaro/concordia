package core

import (
	"fmt"
	"slices"

	"github.com/inclaro/concordia/internal/policy"
)

var externalFamilies = []policy.PredicateFamily{policy.FamilyEffectiveAccess, policy.FamilyCheckResult, policy.FamilyAssuranceClaim}

// IsExternal says whether a rule is evaluated by the assurance engines.
func IsExternal(plan *policy.RulePlan) bool {
	return slices.Contains(externalFamilies, plan.Predicate.Family)
}

// Normalize makes an outcome valid: an invalid verdict or unknown reason is an error.
func (o *ExternalOutcome) Normalize() {
	switch o.Verdict {
	case VerdictPass, VerdictViolation, VerdictNotApplicable, VerdictError:
		return
	case VerdictUnknown:
		if o.Reason.Valid() {
			return
		}

		o.Detail = fmt.Sprintf("an evaluator gave the result unknown with the reason %q, which is not in the closed set: %s", o.Reason, o.Detail)
	default:
		o.Detail = fmt.Sprintf("an evaluator gave the verdict %q, which is not a rule verdict: %s", o.Verdict, o.Detail)
	}

	o.Verdict, o.Reason = VerdictError, ""
}
