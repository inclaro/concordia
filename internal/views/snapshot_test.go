package views_test

import (
	"reflect"
	"testing"

	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/views"
)

func TestSnapshotOfPlacementIsOnlyForDeployment(t *testing.T) {
	t.Parallel()

	for _, view := range []views.Definition{containerView("container"), deploymentView("deployment", "prod")} {
		t.Run(view.ID, func(t *testing.T) {
			t.Parallel()

			in := testInputs(t, "HTTPS", view)
			in.Observed.Coverage = []observation.PredicateCoverage{{}}
			in.Observed.Evidence.Nodes = map[string]observation.ObservedNode{
				"api": {ObservedID: "api", Label: "Resource", Kind: "Deployment", Environment: "prod", FilePath: "deploy/prod/api.yaml", Properties: map[string]string{"obj_key": "apps/Deployment/payments/api"}},
				"ns":  {ObservedID: "ns", Label: "Resource", Kind: "Namespace", Environment: "prod", FilePath: "deploy/prod/ns.yaml", Properties: map[string]string{"obj_key": "core/Namespace/_/payments"}},
			}
			observation.DerivePlacement(in.Observed.Evidence, nil)
			in.Observed.Reconcile.BindingSet.ByObserved["api"] = []string{"orders-service"}
			in.Observed.Reconcile.BindingSet.ByObserved["ns"] = []string{"prod-cluster"}
			in.Observed.Reconcile.BindingSet.UsedBy["api"] = []string{"api"}
			in.Observed.Reconcile.BindingSet.UsedBy["ns"] = []string{"ns"}
			in.Bindings = append(in.Bindings,
				binding.Binding{ID: "api", ArchitectureRef: "orders-service", Status: binding.StatusActive, Match: []binding.Match{{Kind: binding.MatchWorkload}}},
				binding.Binding{ID: "ns", ArchitectureRef: "prod-cluster", Status: binding.StatusActive, Match: []binding.Match{{Kind: binding.MatchInfraResource}}},
			)

			snap, err := views.SnapshotOf(in, &view)
			if err != nil {
				t.Fatal(err)
			}

			if !reflect.DeepEqual(snap.Coverage, in.Observed.Coverage) {
				t.Errorf("coverage = %v, want observed coverage %v", snap.Coverage, in.Observed.Coverage)
			}

			want := 0
			if view.Kind == views.KindDeployment {
				want = 1
			}

			assertEq(t, "placements", len(snap.Placements.Placements), want)
			assertEq(t, "placement gaps", len(snap.Placements.Gaps), 0)
		})
	}
}

func deploymentSnapshotWithNodeIDs(t *testing.T, view *views.Definition, workloadID, nsID string) *views.Snapshot {
	t.Helper()

	in := testInputs(t, "HTTPS", *view)
	in.Observed.Coverage = []observation.PredicateCoverage{{
		Predicate: string(observation.KindPlacedIn),
		Scope:     observation.CoverageScope{Environment: "prod"},
		Status:    observation.CoverageComplete,
	}}
	in.Observed.Evidence.Nodes = map[string]observation.ObservedNode{
		workloadID: {
			ObservedID: workloadID, Label: "Resource", Kind: "Deployment", Environment: "prod",
			FilePath: "deploy/prod/api.yaml", Properties: map[string]string{"obj_key": "apps/Deployment/payments/api"},
		},
		nsID: {
			ObservedID: nsID, Label: "Resource", Kind: "Namespace", Environment: "prod",
			FilePath: "deploy/prod/ns.yaml", Properties: map[string]string{"obj_key": "core/Namespace/_/payments"},
		},
	}
	observation.DerivePlacement(in.Observed.Evidence, nil)
	in.Observed.Reconcile.BindingSet.ByObserved[workloadID] = []string{"orders-service"}
	in.Observed.Reconcile.BindingSet.ByObserved[nsID] = []string{"prod-cluster"}
	in.Observed.Reconcile.BindingSet.UsedBy[workloadID] = []string{"b-api"}
	in.Observed.Reconcile.BindingSet.UsedBy[nsID] = []string{"b-ns"}
	in.Bindings = append(in.Bindings,
		binding.Binding{ID: "b-api", ArchitectureRef: "orders-service", Status: binding.StatusActive, Match: []binding.Match{{Kind: binding.MatchWorkload}}},
		binding.Binding{ID: "b-ns", ArchitectureRef: "prod-cluster", Status: binding.StatusActive, Match: []binding.Match{{Kind: binding.MatchInfraResource}}},
	)

	snap, err := views.SnapshotOf(in, view)
	if err != nil {
		t.Fatal(err)
	}

	return snap
}

func TestSnapshotOfDeploymentDigestIgnoresProviderNodeIDs(t *testing.T) {
	t.Parallel()

	view := deploymentView("deployment", "prod")
	snapA := deploymentSnapshotWithNodeIDs(t, &view, "cbm:proj:101", "cbm:proj:102")
	snapB := deploymentSnapshotWithNodeIDs(t, &view, "cbm:proj:901", "cbm:proj:902")

	assertEq(t, "modelProjection digest", snapA.Digests.Model, snapB.Digests.Model)
	assertEq(t, "semantic digest", snapA.Digests.Semantic, snapB.Digests.Semantic)
	assertEq(t, "placements count", len(snapA.Placements.Placements), 1)

	gotWorkload := snapA.Placements.Placements[0].Workload
	if gotWorkload == "cbm:proj:101" || gotWorkload == "" {
		t.Errorf("placement workload = %q, want stable scoped identity instead of raw provider ID", gotWorkload)
	}
}
