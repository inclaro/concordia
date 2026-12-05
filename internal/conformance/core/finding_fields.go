package core

import (
	"github.com/inclaro/concordia/internal/observation"
)

// FindingDelta is the difference between the declared and the observed architecture that a finding relates
// to: the reconciliation entry of the pair of the finding (OUT-02 "related delta").
type FindingDelta struct {
	// Class is the reconciliation class of the pair: `undeclared`, `unobserved`, `contradiction`, or `unknown`.
	Class Classification `json:"class"`
	From  string         `json:"from"`
	To    string         `json:"to"`
	// RelationshipID is the CALM relationship of the pair, when the architecture declares one.
	RelationshipID string `json:"relationshipId,omitempty"`
	// ObservedKinds are the canonical kinds that were observed between the two elements, sorted, never nil.
	ObservedKinds []observation.CanonicalEdgeKind `json:"observedKinds"`
}

// FamilyLimit is the support of one evidence family that a finding depends on.
type FamilyLimit struct {
	Family   string                     `json:"family"`
	Level    observation.SupportLevel   `json:"level"`
	Maturity observation.FamilyMaturity `json:"maturity"`
	// LossModes are the known loss modes of the family, sorted, never nil.
	LossModes []string `json:"lossModes"`
}

// ProviderLimits names the capability profile of the run and the families (with their loss modes) that a
// finding depends on (OUT-02 "provider limits").
type ProviderLimits struct {
	Profile CbmProfile `json:"profile"`
	// Families are sorted by name, never nil. Empty when the finding depends on no family of the profile.
	Families []FamilyLimit `json:"families"`
}

// RelatedRef is a decision, view, or assessment that a finding relates to.
type RelatedRef struct {
	// Kind is `decision`, `view`, or `assessment`.
	Kind string `json:"kind"`
	ID   string `json:"id"`
}
