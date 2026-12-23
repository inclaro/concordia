package binding

import "testing"

func TestBuildOwnerTerminatesAtRoot(t *testing.T) {
	t.Parallel()

	if owner, ok := buildOwner(map[string]struct{}{"pkg": {}}, "/src/app.go"); owner != "" || ok {
		t.Fatalf("buildOwner = (%q, %t), want no owner", owner, ok)
	}
}

func TestBuildOwnerKeepsRootPackage(t *testing.T) {
	t.Parallel()

	for _, root := range []string{"", "/"} {
		t.Run("root="+root, func(t *testing.T) {
			t.Parallel()

			if owner, ok := buildOwner(map[string]struct{}{root: {}}, root+"src/app.go"); owner != root || !ok {
				t.Fatalf("buildOwner = (%q, %t), want (%q, true)", owner, ok, root)
			}
		})
	}
}
