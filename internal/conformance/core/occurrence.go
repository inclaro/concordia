package core

import (
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
)

// OccurrenceClass says how an observed fact (or the absence of one) relates to an obligation.
type OccurrenceClass string

// BindingRef names a binding that a result relied on, with the status and the authority that it declares.
type BindingRef struct {
	ID        string `json:"id"`
	Status    string `json:"status,omitempty"`
	Authority string `json:"authority,omitempty"`
}

// OccurrenceResult is the result of one evidence occurrence (or of one absence) for one obligation. Two
// occurrences on one pair of endpoints give two results; a summary by pair never replaces them.
type OccurrenceResult struct {
	// Bound is the fact. nil for an absence.
	Bound *BoundEdge `json:"-"`
	// Key is the identity of the fact (observation.EdgeKey), used to say that some obligation decided it.
	Key string `json:"-"`
	// Edge is the fact, without its endpoints.
	Edge *EdgeRef `json:"edge,omitempty"`
	// Source and Target are the endpoints of the fact.
	Source   *ObservedRef `json:"source,omitempty"`
	Target   *ObservedRef `json:"target,omitempty"`
	Location *Location    `json:"location,omitempty"`
	// Bindings are the bindings that bound the subject-side entity: the evidence of the binding, its status, and its authority.
	Bindings []BindingRef `json:"bindings,omitempty"`
	// Anchor is the observed entity of the subject (a workload, for a `*-workload` direction). Empty for an absence with no entity.
	Anchor       string `json:"anchor,omitempty"`
	ObligationID string `json:"obligationId"`
	// Result is `pass`, `violation`, `unknown`, or `not-applicable`.
	Result RuleVerdict `json:"result"`
	// Reason is the one reason of an `unknown` result, from the closed set. Empty for the others.
	Reason  UnknownReason   `json:"reason,omitempty"`
	Class   OccurrenceClass `json:"class"`
	Subject string          `json:"subject"`
	// Environment is the environment of the obligation.
	Environment string                        `json:"environment,omitempty"`
	Kind        observation.CanonicalEdgeKind `json:"kind"`
	// Role is the evidence role of the fact.
	Role observation.EvidenceRole `json:"role,omitempty"`
	// Occurrence is the occurrence discriminator of the fact, for example a container name.
	Occurrence string `json:"occurrence,omitempty"`
	// Detail says why: what blocks a definite result, or what the fact is.
	Detail string `json:"detail,omitempty"`
	// NextAction is `resolve binding`, `supply evidence`, `fix analysis configuration`, or `fix implementation`.
	NextAction string `json:"nextAction,omitempty"`
	// Sources lists the places of the facts that disagree (class evidence-conflict).
	Sources []Location `json:"sources,omitempty"`
	// Decisive is false for a result that the verdict of the obligation does not use: a fact that another fact of the
	// same entity outweighs (an unknown selector next to a fact that satisfies), or an entity that another satisfying
	// entity outweighs under agreement `any` or multiplicity `exists`.
	Decisive bool `json:"decisive"`
}

// ObligationResult is the verdict of one obligation and the results of the occurrences behind it.
type ObligationResult struct {
	// Verdict is the verdict of the obligation: the worst of its decisive occurrence results (error, violation,
	// unknown, pass); `not-applicable` when nothing is decisive.
	Verdict RuleVerdict `json:"verdict"`
	// Reason is the one reason code of an `unknown` obligation (the first of its decisive results in the order of the closed set).
	Reason UnknownReason `json:"reason,omitempty"`
	// Detail is the detail of the result that gave Reason, or the reason of an error.
	Detail string `json:"detail,omitempty"`
	// Occurrences are the results of each occurrence, in the order of the evidence. Never nil.
	Occurrences []OccurrenceResult `json:"occurrences"`
	// SupersededBy lists the precedence entries that placed another rule above this one for this obligation. The
	// verdict stays visible and the obligation is left out of the verdict of the rule and of the gate.
	SupersededBy []policy.Supersession `json:"supersededBy,omitempty"`
	// Enforcement is the mode of the rule in the environment of the obligation (EnforcementConfig.Resolve). The gates
	// read it: only a `mandatory` obligation counts.
	Enforcement policy.Enforcement `json:"enforcement,omitempty"`
	Obligation
}

// Superseded says whether a precedence list placed another rule above the rule of this obligation.
func (r *ObligationResult) Superseded() bool { return len(r.SupersededBy) > 0 }

// Occurrence classes.
const (
	// OccurrenceMatching is a fact of the relation of the obligation: the relation kind, the direction, the target, and the environment.
	OccurrenceMatching OccurrenceClass = "matching"
	// OccurrenceAbsent is the absence of the necessary relation (`required`), or of any forbidden relation (`forbidden`).
	OccurrenceAbsent OccurrenceClass = "absent"
	// OccurrenceWrongDirection is a fact of the relation that runs in the reverse direction. It never satisfies the obligation.
	OccurrenceWrongDirection OccurrenceClass = "wrong-direction"
	// OccurrenceWrongEnvironment is a fact of the relation in an environment that the rule does not cover. It never satisfies the obligation.
	OccurrenceWrongEnvironment OccurrenceClass = "wrong-environment"
	// OccurrenceRoleMismatch is a fact whose evidence role the rule does not permit. It never satisfies the obligation.
	OccurrenceRoleMismatch OccurrenceClass = "role-mismatch"
	// OccurrenceNotPermitted is an observed relation that no rule of the pair allows or forbids and that the
	// allowed relation of the pair does not cover.
	OccurrenceNotPermitted OccurrenceClass = "not-permitted"
	// OccurrenceBindingGap is a fact with an endpoint that no binding maps to a CALM element.
	OccurrenceBindingGap OccurrenceClass = "binding-gap"
	// OccurrenceConflict is a set of facts of one role that disagree about one property.
	OccurrenceConflict OccurrenceClass = "evidence-conflict"
)
