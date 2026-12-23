package intent_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/testutil"
	"github.com/inclaro/concordia/internal/workspace"
)

const confinementPattern = `{"$ref":"https://calm.finos.org/release/1.3/meta/calm.json","nodes":[],"relationships":[]}`

func outsideReference(t *testing.T, kind string) (root, ref string) {
	t.Helper()

	parent := t.TempDir()
	testutil.WriteTree(t, parent, map[string]string{
		"outside.pattern.json":  confinementPattern,
		"workspace/placeholder": "",
	})
	root = filepath.Join(parent, "workspace")
	outside := filepath.Join(parent, "outside.pattern.json")

	switch kind {
	case "absolute":
		return root, outside
	case "symlink":
		if err := os.Symlink(outside, filepath.Join(root, "linked.json")); err != nil {
			t.Fatal(err)
		}

		return root, "linked.json"
	default:
		return root, "../outside.pattern.json"
	}
}

func writeConfinementDocument(t *testing.T, root, name string, doc map[string]any) string {
	t.Helper()

	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}

	testutil.WriteTree(t, root, map[string]string{name: string(data)})

	return filepath.Join(root, name)
}

func checkConfinedVersion(t *testing.T, root, file, want string) {
	t.Helper()

	version, err := intent.ReadSchemaVersion(root, file, filepath.Base(file))
	if err != nil {
		t.Fatal(err)
	}

	if version != want {
		t.Fatalf("schema version = %q; want %s", version, want)
	}
}

func TestLoadRefusesReferencesOutsideWorkspace(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"relative", "absolute", "symlink"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			root, ref := outsideReference(t, name)
			file := writeConfinementDocument(t, root, "a.calm.json", map[string]any{
				"$schema": ref, "nodes": []any{}, "relationships": []any{},
			})
			result := intent.LoadArchitecture(file, intent.LoadContext{Root: root})
			want := decoratorWant{code: diag.INT001, pointer: "/$schema", detail: "path leaves the root"}
			want.check(t, &result)
			checkConfinedVersion(t, root, file, workspace.DefaultCalmSchemaVersion)
		})
	}
}

func TestLoadRefusesNodeDetailsOutsideWorkspace(t *testing.T) {
	t.Parallel()

	root, ref := outsideReference(t, "relative")
	file := writeConfinementDocument(t, root, "a.calm.json", map[string]any{
		"$schema": intent.CalmSchemaID("1.3"),
		"nodes": []any{map[string]any{
			"unique-id": "web", "node-type": "service", "name": "Web", "description": "Web",
			"details": map[string]any{"detailed-architecture": ref},
		}},
		"relationships": []any{},
	})
	result := intent.LoadArchitecture(file, intent.LoadContext{Root: root})
	want := decoratorWant{
		code: diag.INT001, pointer: "/nodes/0/details/detailed-architecture", detail: "path leaves the root",
	}
	want.check(t, &result)
}

func TestReadSchemaVersionUsesConfinedPattern(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	testutil.WriteTree(t, root, map[string]string{"pattern.json": confinementPattern})

	for _, tc := range []struct {
		name string
		ref  string
		want string
	}{
		{name: "relative", ref: "pattern.json", want: "1.3"},
		{name: "absolute", ref: filepath.Join(root, "pattern.json"), want: "1.3"},
		{name: "missing", ref: "missing.json", want: workspace.DefaultCalmSchemaVersion},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			file := writeConfinementDocument(t, root, tc.name+".calm.json", map[string]any{"$schema": tc.ref})
			checkConfinedVersion(t, root, file, tc.want)
		})
	}
}
