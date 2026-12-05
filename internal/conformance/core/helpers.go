package core

import (
	"slices"
	"strings"
)

// QualityRulePrefix separates scenario rules from policy rule identifiers.
const QualityRulePrefix = "quality:"

// IsQualityRule identifies a scenario or required-quality-area rule.
func IsQualityRule(ruleID string) bool { return strings.HasPrefix(ruleID, QualityRulePrefix) }

// UnknownReasonOrder gives the reason's priority; an unknown value sorts last.
func UnknownReasonOrder(reason UnknownReason) int {
	if index := slices.Index(unknownReasons, reason); index >= 0 {
		return index
	}

	return len(unknownReasons)
}
