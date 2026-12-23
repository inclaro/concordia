package core

import (
	"github.com/inclaro/concordia/internal/policy"
)

// Placement is the CALM intent behind a placement obligation: the model declares the subject deployed in
// a container that the rule names as its target. The direction is the one of the CALM `deployed-in`
// relationship: each listed node (the `targets` of the RelationshipDeclaration) is deployed in the container.
// The subject is the placed node and the rule target is the container; a relation that places the container
// in the subject never satisfies the obligation and is evaluated as an unexpected placement.
type Placement struct {
	// RelationshipID is the CALM `deployed-in` relationship.
	RelationshipID string `json:"relationshipId"`
	// Container is the CALM ID of the container.
	Container string `json:"container"`
}

// Obligation is one obligation of a typed rule: what a rule needs, forbids, or allows for one subject in one
// environment. It comes from CALM intent, the rule scope, and the workspace environments. It never depends on
// the observed graph, so an empty or partial graph does not remove it.
type Obligation struct {
	// Placement is set for a placement obligation (see Placement). nil for the others.
	Placement *Placement `json:"placement,omitempty"`
	// ID is the first 16 hexadecimal characters of the SHA-256 of the rule ID, the subject ID, the environment,
	// and the relation key (policy.RelationKey), separated by the byte 0x1f.
	ID     string `json:"id"`
	RuleID string `json:"ruleId"`
	// Subject is the CALM ID of the subject.
	Subject string `json:"subject"`
	// Environment is the declared environment of the obligation. Empty when the workspace declares none and the rule scope names none.
	Environment string                 `json:"environment,omitempty"`
	Type        policy.ObligationType  `json:"type"`
	Scope       policy.ObligationScope `json:"scope"`
	Relation    policy.RelationSpec    `json:"relation"`
	// Bindings are the IDs of the active bindings that name the subject, sorted. It lets a result say what it relied on.
	Bindings []string `json:"bindings"`
	// EnvironmentUndeclared is true when the rule scope names an environment that the workspace does not declare:
	// the scope cannot be resolved, so the obligation is `unknown` and never `not-applicable`.
	EnvironmentUndeclared bool `json:"environmentUndeclared,omitempty"`
}

// Ref gives the form of the obligation that policy conflict detection uses.
func (o *Obligation) Ref(plan *policy.RulePlan) policy.ObligationRef {
	ref := policy.ObligationRef{
		ObligationID: o.ID, RuleID: o.RuleID, Subject: o.Subject, Environment: o.Environment, Relation: o.Relation, Type: o.Type,
	}

	if plan != nil && plan.Obligation != nil {
		ref.Applies = plan.Obligation.Applies
	}

	return ref
}
