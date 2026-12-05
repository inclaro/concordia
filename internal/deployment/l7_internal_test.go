package deployment

import (
	"reflect"
	"testing"

	"github.com/inclaro/concordia/internal/observation"
)

func TestActionCoversCleanedChartPath(t *testing.T) {
	t.Parallel()

	action := Action{TargetKind: TargetChart, Target: "charts/app"}
	if !action.Covers("./charts/app/templates/a.yaml") {
		t.Fatal("chart action does not cover cleaned path")
	}
}

func TestUniquePlacementsMergesEvidence(t *testing.T) {
	t.Parallel()

	got := uniquePlacements([]HostingTarget{
		{Identity: "ns", FactID: "b", Locations: []Location{{Path: "b.yaml"}}, Subjects: []string{"b", "a"}},
		{Identity: "ns", FactID: "a", Locations: []Location{{Path: "a.yaml"}}, Subjects: []string{"a"}},
	})
	if len(got) != 1 {
		t.Fatalf("placements = %+v", got)
	}

	if !reflect.DeepEqual(got[0].Locations, []Location{{Path: "a.yaml"}, {Path: "b.yaml"}}) || !reflect.DeepEqual(got[0].Subjects, []string{"a", "b"}) {
		t.Fatalf("merged placement = %+v", got[0])
	}
}

func TestBuildEntitiesSortsAndDeduplicatesLocations(t *testing.T) {
	t.Parallel()

	def := BuildDefinition{Path: "z", Commands: []BuildCommand{{Location: Location{Path: "a"}}, {Location: Location{Path: "z"}}}}

	got := buildEntities(&def, observation.ResolutionExact)
	if !reflect.DeepEqual(got[0].Locations, []Location{{Path: "a"}, {Path: "z"}}) {
		t.Fatalf("locations = %+v", got[0].Locations)
	}
}
