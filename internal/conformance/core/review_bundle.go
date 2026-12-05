package core

import (
	"github.com/inclaro/concordia/internal/assessment"
	"github.com/inclaro/concordia/internal/workspace"
)

// ReviewEvidence is what the evaluation bundle records about the review evaluation of a run (design D13): the
// verification results, the authority configuration that verification used, the trust anchor, and the evidence
// references that can no longer be resolved. It is not part of results.json.
type ReviewEvidence struct {
	Evaluation *assessment.Evaluation
	// Authorities is the authority configuration that verification used: the trust anchor's when it is readable.
	Authorities []workspace.Authority
	// AnchorRef and AnchorRevision are the configured trust anchor and its commit; the revision is empty when
	// the anchor could not be read.
	AnchorRef, AnchorRevision string
	AuthorityDigest           string
	// NotReproducible lists the evidence references that cannot be resolved or whose content differs from the
	// recorded digest.
	NotReproducible []UnresolvedEvidence
}

// UnresolvedEvidence is an evidence reference of an assessment that cannot be resolved. A historical
// reproduction of the assessment is not available for it.
type UnresolvedEvidence struct {
	Assessment string `json:"assessment"`
	Evidence   string `json:"evidence"`
	Ref        string `json:"ref"`
	// Digest is the digest that the document records; empty when it records none.
	Digest string `json:"digest,omitempty"`
	// Reason is `missing` or `digest-differs`.
	Reason string `json:"reason"`
}
