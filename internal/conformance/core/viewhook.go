package core

import (
	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/workspace"
)

// ViewInput is the state of a run that the view checks read (`internal/views`): the model and the evidence as the
// reconciliation sees them, the merged evidence with its entities and derived `placed-in` facts, the bindings,
// the rules, the predicate coverage and the reconciliation result. It is plain data; no rule result, finding,
// disposition, waiver, or baseline is in it, so a committed artifact does not depend on them.
type ViewInput struct {
	// Workspace is the loaded workspace (the view definitions, the environments, the projects).
	Workspace *workspace.Workspace
	// Reconcile is the input of the reconciliation of the run: the model, the binding set, the evidence and the
	// supported edge kinds.
	Reconcile *ReconcileInput
	// Evidence is the merged evidence of the run, with the synthesized entities and the derived `placed-in` facts.
	Evidence *observation.EvidenceQueryResult
	// Bindings are the bindings of the workspace.
	Bindings []binding.Binding
	// Policies are the compiled rules of the run.
	Policies []policy.RulePlan
	// Coverage are the predicate coverage records of the run.
	Coverage []observation.PredicateCoverage
	// Reconciliation is the classification of the declared relationships.
	Reconciliation []ReconciliationEntry
}
