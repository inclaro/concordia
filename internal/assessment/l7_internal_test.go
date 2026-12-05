package assessment

import "testing"

func TestLenientReferenceRequiresCurrentBoundDigest(t *testing.T) {
	t.Parallel()

	if got := refDifference("ref", map[string]string{"ref": "sha256:a"}, map[string]string{"ref": ""}, true); got == "" {
		t.Fatal("missing current digest accepted")
	}

	if got := refDifference("ref", map[string]string{"ref": ""}, map[string]string{"ref": "sha256:a"}, true); got != "" {
		t.Fatalf("unbound approval digest: %s", got)
	}
}
