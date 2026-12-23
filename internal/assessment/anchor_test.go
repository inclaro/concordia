package assessment_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/assessment"
	"github.com/inclaro/concordia/internal/testutil"
	ws "github.com/inclaro/concordia/internal/workspace"
)

func TestReadAnchorWithoutGitIsUnreadable(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		source *assessment.AnchorSource
		name   string
	}{
		{name: "nil source"},
		{name: "nil git", source: &assessment.AnchorSource{Ref: "origin/main"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			anchor := assessment.ReadAnchor(t.Context(), tt.source)
			if anchor.Readable() || anchor.Unreadable == nil {
				t.Fatalf("anchor = %+v, want unreadable", anchor)
			}

			if anchor.Unreadable.Reason != assessment.ReasonTrustAnchorUnreadable || anchor.Unreadable.Detail != "the trust anchor needs a git repository" {
				t.Errorf("unreadable = %+v", anchor.Unreadable)
			}

			if anchor.Diagnostic == nil || anchor.Diagnostic.Code != "CO-ASM-007" {
				t.Errorf("diagnostic = %+v", anchor.Diagnostic)
			}
		})
	}
}

func TestReadAnchorUsesSubdirectoryWorkspace(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	const subdir = "services/payments"
	testutil.WriteTree(t, root, map[string]string{
		"concordia.yaml":           strings.ReplaceAll(protectedWorkspace("alice@example.com"), "security-review", "root-auth"),
		subdir + "/concordia.yaml": strings.ReplaceAll(protectedWorkspace("alice@example.com"), "security-review", "pay-auth"),
	})
	testutil.Git(t, root, "init")
	testutil.Git(t, root, "add", ".")
	testutil.Git(t, root, "commit", "-m", "anchor workspaces")

	dir := filepath.Join(root, filepath.FromSlash(subdir))

	anchor := assessment.ReadAnchor(t.Context(), &assessment.AnchorSource{
		Git: ws.NewCliGit(dir), Ref: "HEAD", WorkspacePath: filepath.Join(dir, "concordia.yaml"),
	})
	if !anchor.Readable() {
		t.Fatalf("anchor unreadable: %+v", anchor.Unreadable)
	}

	if _, ok := anchor.Authority("pay-auth"); !ok {
		t.Errorf("subdirectory authority missing: %+v", anchor.Config)
	}

	if _, ok := anchor.Authority("root-auth"); ok {
		t.Error("read the root workspace instead of the subdirectory workspace")
	}
}
