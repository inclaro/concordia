package core

import (
	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/observation"
)

// CoverageInputs are the file lists that file coverage needs.
type CoverageInputs struct {
	// Sizes are the sizes in bytes of the workspace files, by "/" path.
	Sizes          map[string]int64
	WorkspaceFiles []string
	Include        []string
	Exclude        []string
	// CbmFiles are the file paths of the CBM File nodes.
	CbmFiles   []string
	DirtyFiles []string
	// MinimumCoverage is the workspace `check.minimumCoverage`.
	MinimumCoverage float64
}

// EvidenceSet is the observed graph part that a run evaluates.
type EvidenceSet struct {
	Nodes map[string]observation.ObservedNode
	Edges []*observation.EvidenceEdge
}

// ReconcileInput is the input of Reconcile.
type ReconcileInput struct {
	Model *intent.ArchitectureModel
	// BindingRootsByNode are the `sourceRoot` globs of the bindings of each CALM node.
	BindingRootsByNode      map[string][]string
	SupportedCanonicalKinds []observation.CanonicalEdgeKind
	CoverageInputs          CoverageInputs
	Evidence                EvidenceSet
	BindingSet              binding.Set
}

// BoundEdge is a candidate edge whose endpoints both bind to at least one CALM ID.
type BoundEdge struct {
	Edge    *observation.EvidenceEdge
	From    observation.ObservedNode
	To      observation.ObservedNode
	FromIDs []string
	ToIDs   []string
}
