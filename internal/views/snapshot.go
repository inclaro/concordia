package views

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/deployment"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/workspace"
)

// Snapshot is the semantic state of one view in one run, for a generated and for an authored view: the model
// projection, the observed projection, and the digests. It is what the semantic digest covers (design D5).
type Snapshot struct {
	// Model is the model projection. Observed is the observed projection, nil when the view compares only
	// against the declared projection (an explicit missing value in the manifest).
	Model    *Projection
	Observed *Projection
	Digests  Digests
	// Placements are the placement records for a deployment view, empty for other kinds or no observed evidence.
	Placements deployment.PlacementSet
	// Coverage is the predicate coverage of the run, empty when the inputs have no observed evidence.
	Coverage []observation.PredicateCoverage
}

// SnapshotOf builds the projections and the digests of a view from the inputs of a run. It runs no tool and
// writes nothing. A view that needs the observed evidence of the run (NeedsObserved) with inputs that have none
// gives an error that wraps ErrNoObservedEvidence.
func SnapshotOf(inputs *Inputs, view *Definition) (*Snapshot, error) {
	if NeedsObserved(view) && inputs.Observed == nil {
		return nil, fmt.Errorf("view %s: %w", view.ID, ErrNoObservedEvidence)
	}

	out := &Snapshot{}

	if inputs.Observed != nil {
		out.Coverage = inputs.Observed.Coverage
		if view.Kind == KindDeployment {
			envs := environmentsOf(inputs.Workspace)
			raw := deployment.Placements(&deployment.PlacementsInput{
				Evidence:     inputs.Observed.Evidence,
				BindingSet:   &inputs.Observed.Reconcile.BindingSet,
				Model:        inputs.Model,
				Bindings:     inputs.Bindings,
				Environments: envs,
			})
			out.Placements = canonicalizePlacementIdentities(raw, inputs.Observed.Evidence, envs)
		}
	}

	modelInput := &ModelInput{Model: inputs.Model, Bindings: inputs.Bindings}

	if view.Kind == KindDeployment {
		placement := ProjectPlacement(inputs.Model, out.Placements, view.Environment, out.Coverage)
		modelInput.Placement = &placement
	}

	out.Model = BuildModelProjection(view, modelInput)

	if slices.Contains(view.EffectiveAgainst(), workspace.CompareObserved) {
		out.Observed = ObserveProjection(view, &ObserveInput{Reconcile: inputs.Observed.Reconcile, Bindings: inputs.Bindings})
	}

	digests, err := ComputeDigests(&DigestInput{
		View: view, Model: inputs.Model, ModelProjection: out.Model, ObservedProjection: out.Observed,
		Bindings: inputs.Bindings, Controls: inputs.Model.Controls, Policies: inputs.Policies,
	})
	if err != nil {
		return nil, fmt.Errorf("view %s: digests: %w", view.ID, err)
	}

	out.Digests = digests

	return out, nil
}

// canonicalizePlacementIdentities replaces provider-assigned node IDs in placement Workload and HostingTarget
// fields with stable scoped identities so deployment view projections and digests do not shift when unrelated
// files change row IDs in the provider index.
func canonicalizePlacementIdentities(
	set deployment.PlacementSet, evidence *observation.EvidenceQueryResult, envs []deployment.Environment,
) deployment.PlacementSet {
	if evidence == nil || len(set.Placements) == 0 {
		return set
	}

	out := set
	out.Placements = slices.Clone(set.Placements)

	for i := range out.Placements {
		p := &out.Placements[i]
		p.Workload = stablePlacementID(p.Workload, p.Environment, evidence, envs)
		p.HostingTarget = stablePlacementID(p.HostingTarget, p.Environment, evidence, envs)
	}

	slices.SortFunc(out.Placements, func(a, b deployment.Placement) int {
		return cmp.Or(
			canonjson.CompareUTF16(a.Environment, b.Environment),
			canonjson.CompareUTF16(a.Node, b.Node),
			canonjson.CompareUTF16(a.Container, b.Container),
			canonjson.CompareUTF16(a.Workload, b.Workload),
			canonjson.CompareUTF16(a.HostingTarget, b.HostingTarget),
			comparePlacementReverse(a.Reverse, b.Reverse),
		)
	})

	return out
}

func stablePlacementID(observedID, env string, evidence *observation.EvidenceQueryResult, envs []deployment.Environment) string {
	node, found := placementObservedNode(evidence, observedID)
	if !found {
		return observedID
	}

	key, ok := observation.ObjKeyOf(&node)
	if !ok {
		key = node.Properties["obj_key"]
	}

	if key != "" {
		if scoped, err := observation.ScopedIDFromObjKey(env, envCluster(envs, env), key); err == nil {
			return scoped.String()
		}
	}

	if node.ScopedID != "" {
		return node.ScopedID
	}

	if node.QualifiedName != "" {
		return node.QualifiedName
	}

	return observedID
}

func placementObservedNode(evidence *observation.EvidenceQueryResult, id string) (observation.ObservedNode, bool) {
	if node, ok := evidence.Nodes[id]; ok {
		return node, true
	}

	for i := range evidence.Entities {
		if evidence.Entities[i].ObservedID == id {
			return evidence.Entities[i], true
		}
	}

	return observation.ObservedNode{}, false
}

func envCluster(envs []deployment.Environment, env string) string {
	for i := range envs {
		if envs[i].ID == env {
			return envs[i].Cluster
		}
	}

	return ""
}

func comparePlacementReverse(a, b bool) int {
	switch {
	case a == b:
		return 0
	case b:
		return -1
	default:
		return 1
	}
}
