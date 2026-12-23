package assessment

import (
	"slices"
	"testing"
)

func TestSelectorOfCompactsIdentityUnion(t *testing.T) {
	t.Parallel()

	dep := Dependency{Selector: map[string][]string{
		"identity": {"a"}, "identities": {"b", "a"},
	}}

	sel := selectorOf(dep, "production")
	if !slices.Equal(sel.Identities, []string{"a", "b"}) {
		t.Errorf("identities = %v, want [a b]", sel.Identities)
	}
}
