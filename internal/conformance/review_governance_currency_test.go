package conformance_test

import (
	"testing"
	"time"

	"github.com/inclaro/concordia/internal/assessment"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/workspace"
)

func TestGovernanceApprovalCurrency(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.June, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name        string
		expires     time.Time
		revocation  string
		wantFinding bool
	}{
		{name: "active"},
		{name: "expired", expires: now.Add(-time.Hour), wantFinding: true},
		{name: "expires at evaluation", expires: now, wantFinding: true},
		{name: "future expiry", expires: now.Add(time.Hour)},
		{name: "applied revocation", revocation: "applied", wantFinding: true},
		{name: "unapplied revocation", revocation: "unapplied"},
		{name: "wrong record kind", revocation: "wrong kind"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			approval := &assessment.Approval{
				ID: "AP-GOV", Decision: assessment.DecisionApproved,
				Subject: assessment.ApprovalSubject{Digest: "sha256:change"},
				Expiry:  &assessment.Expiry{ExpiresAt: tc.expires},
			}
			set := &assessment.Set{Approvals: []*assessment.Approval{approval}}

			eval := &assessment.Evaluation{At: now, Verification: []assessment.Verification{{
				RecordID: approval.ID, Kind: assessment.RecordApproval, Authority: "gov", Applied: true,
			}}}
			if tc.revocation != "" {
				set.Revocations = []*assessment.Revocation{{ID: "RV-GOV", Approval: assessment.Ref{ID: approval.ID}}}

				kind := assessment.RecordRevocation
				if tc.revocation == "wrong kind" {
					kind = assessment.RecordApproval
				}

				eval.Verification = append(eval.Verification, assessment.Verification{
					RecordID: "RV-GOV", Kind: kind, Authority: "gov", Applied: tc.revocation != "unapplied",
				})
			}

			anchor := &assessment.Anchor{Config: &workspace.Assessments{Authorities: []workspace.Authority{{
				ID: "gov", Role: workspace.RoleGovernance,
			}}}}

			finding := conformance.GovernanceDispositionFinding(set, eval, anchor)
			if (finding != nil) != tc.wantFinding {
				t.Fatalf("governance finding = %+v, want finding %t", finding, tc.wantFinding)
			}

			if finding == nil {
				return
			}

			if finding.RuleID != "REV-GOV-001" {
				t.Errorf("finding rule = %s, want REV-GOV-001", finding.RuleID)
			}

			if finding.Result != conformance.VerdictViolation {
				t.Errorf("finding verdict = %s, want violation", finding.Result)
			}
		})
	}
}
