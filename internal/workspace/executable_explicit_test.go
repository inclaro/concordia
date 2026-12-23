package workspace_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/inclaro/concordia/internal/workspace"
)

func loadWorkspaceYAML(t *testing.T, dir, fileName, content string) *workspace.Workspace {
	t.Helper()

	path := filepath.Join(dir, fileName)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	wsp, err := workspace.Load(path, "")
	if err != nil {
		t.Fatal(err)
	}

	return wsp
}

func TestWorkspaceExecutableExplicitDistinguishesDefaultFromUserValue(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		file         string
		content      string
		wantExplicit bool
	}{
		{
			name:         "omitted",
			file:         "omitted.yaml",
			content:      "metadata:\n  name: omitted\nobservation:\n  projects:\n    - {name: omitted, root: .}\n",
			wantExplicit: false,
		},
		{
			name:         "explicit",
			file:         "explicit.yaml",
			content:      "metadata:\n  name: explicit\nobservation:\n  executable: " + workspace.DefaultExecutable + "\n  projects:\n    - {name: explicit, root: .}\n",
			wantExplicit: true,
		},
	}

	dir := t.TempDir()

	for _, tc := range cases {
		wsp := loadWorkspaceYAML(t, dir, tc.file, tc.content)
		if wsp.Observation.ExecutableExplicit != tc.wantExplicit || wsp.Observation.Executable != workspace.DefaultExecutable {
			t.Fatalf("%s executable = (%q, explicit=%v), want (%q, %v)", tc.name, wsp.Observation.Executable, wsp.Observation.ExecutableExplicit, workspace.DefaultExecutable, tc.wantExplicit)
		}
	}
}
