package core

import (
	"github.com/inclaro/concordia/internal/exceptions"
)

// ScopedWaiver is the record of one scoped waiver in `exceptions.scopedWaivers` of results.json and in
// `exceptions/scoped.json` of the bundle. It holds no free text of the waiver (reason, issue) and no evidence
// content: only the scope, the approver, the verification result, the expiry, the state of each compensating
// evidence reference, and the fingerprints of the findings that the waiver covered.
type ScopedWaiver struct {
	ID    string           `json:"id"`
	Rule  string           `json:"rule"`
	Scope exceptions.Scope `json:"scope"`
	Owner string           `json:"owner"`
	// Expires is YYYY-MM-DD.
	Expires string `json:"expires"`
	// State is `active` or `expired`.
	State string `json:"state"`
	// Digest is the digest of the canonical entry: what approver verification compared.
	Digest   string              `json:"digest"`
	Approver exceptions.Approver `json:"approver"`
	// Verification is the result of approver verification. A waiver that is not verified is not applied.
	Verification exceptions.Verification `json:"verification"`
	// CompensatingEvidence has one value for each reference of the waiver, in file order. Never nil.
	CompensatingEvidence []exceptions.EvidenceResult `json:"compensatingEvidence"`
	// CoveredFindings are the fingerprints of the findings that the waiver is the disposition of, sorted. Never nil.
	CoveredFindings []string `json:"coveredFindings"`
}
