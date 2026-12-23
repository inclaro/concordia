package impact

import "testing"

func TestDispositionKindTieBreaker(t *testing.T) {
	ds := []Disposition{{Kind: "a", Identity: "x", Type: DispositionRetired, Verified: true}, {Identity: "x", Type: DispositionRetired, Verified: true}}

	got, ok := findDisposition(ds, &Change{Kind: "a", Identity: "x"})
	if !ok || got.Kind != "" {
		t.Fatalf("disposition=%+v, %v", got, ok)
	}
}
