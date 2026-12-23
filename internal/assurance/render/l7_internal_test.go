package render

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/digest"
)

func TestCopyLargeFileDigest(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	content := strings.Repeat("x", 1<<20)
	mustWrite(t, filepath.Join(root, "large"), content)

	c, w := newTestCopier(t, root)
	if gap := c.copyFile(copyTarget{src: filepath.Join(root, "large"), rel: "large"}); gap != nil {
		t.Fatal(gap)
	}

	if c.files["large"] != digest.OfBytes([]byte(content)) {
		t.Fatal("copied digest differs")
	}

	got, err := os.ReadFile(filepath.Join(w.in, "large"))
	if err != nil || string(got) != content {
		t.Fatalf("copy differs: %v", err)
	}
}

func TestClusterBindingDoesNotDefaultSubjectNamespace(t *testing.T) {
	t.Parallel()

	res := Resource{ID: ResourceID{Kind: kindClusterBinding}}
	doc := map[string]any{"kind": kindClusterBinding, "subjects": []any{map[string]any{"kind": kindServiceAccount, "name": "bot"}}}
	readRBACKind(&res, doc, "default", func(_, detail string) { t.Fatal(detail) })

	if got := res.Binding.Subjects[0].Namespace; got != "" {
		t.Fatalf("subject namespace = %q", got)
	}
}

func TestLegacyExtensionsDeploymentIsWorkload(t *testing.T) {
	t.Parallel()

	res := Resource{ID: ResourceID{Group: groupExtensions, Kind: "Deployment"}}
	doc := map[string]any{"spec": map[string]any{"template": map[string]any{"spec": map[string]any{}}}}
	readTyped(&res, doc, "default", func(_, detail string) { t.Fatal(detail) })

	if res.Workload == nil {
		t.Fatal("legacy Deployment has no workload")
	}
}

func TestPeerRejectsNonMappingIPBlock(t *testing.T) {
	t.Parallel()

	_, err := readPeer(map[string]any{"ipBlock": "10.0.0.0/8"})
	if !errors.Is(err, errUnsupported) || !strings.Contains(err.Error(), "ipBlock is not a mapping") {
		t.Fatalf("error = %v", err)
	}
}
