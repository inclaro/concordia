package core

func (c *RuleCounts) Add(verdict RuleVerdict) {
	switch verdict {
	case VerdictPass:
		c.Pass++
	case VerdictViolation:
		c.Violation++
	case VerdictUnknown:
		c.Unknown++
	case VerdictNotApplicable:
		c.NotApplicable++
	case VerdictError:
		c.Error++
	}
}
