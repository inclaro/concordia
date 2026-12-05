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
