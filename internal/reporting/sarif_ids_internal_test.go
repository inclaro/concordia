package reporting

import (
	"testing"

	"github.com/inclaro/concordia/internal/conformance"
)

func TestRelatedLocationIDsStartAtOne(t *testing.T) {
	t.Parallel()

	locations := relatedLocationsOf(&conformance.Finding{RelatedLocations: []conformance.Location{{Path: "one.go"}, {Path: "two.go"}}})
	for i, location := range locations {
		object, ok := location.(obj)
		if !ok {
			t.Fatalf("location = %T", location)
		}

		if got := object[keyID]; got != i+1 {
			t.Errorf("id = %v, want %d", got, i+1)
		}
	}
}
