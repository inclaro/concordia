package intent_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/intent"
)

func TestControlRequirementConfigPointers(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		requirement string
		wantPointer string
	}{
		{
			name:        "inline config root error",
			requirement: `"requirement-url":"https://calm.finos.org/release/1.3/meta/control-requirement.json","config":{"control-id":"api-access","description":"Only web calls API"}`,
			wantPointer: "/nodes/1/controls/api-access/requirements/0/config",
		},
		{
			name:        "inline config nested property error",
			requirement: `"requirement-url":"#/$defs/access","config":{"owner":42}`,
			wantPointer: "/nodes/1/controls/api-access/requirements/0/config/owner",
		},
		{
			name:        "config-url root error",
			requirement: `"requirement-url":"https://calm.finos.org/release/1.3/meta/control-requirement.json","config-url":"configs/missing-name.json"`,
			wantPointer: "/nodes/1/controls/api-access/requirements/0",
		},
		{
			name:        "config-url nested property error",
			requirement: `"requirement-url":"#/$defs/access","config-url":"configs/bad-owner.json"`,
			wantPointer: "/nodes/1/controls/api-access/requirements/0/owner",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dir := writeControlPointerFixture(t, tc.requirement)
			res := intent.LoadArchitecture(filepath.Join(dir, "arch.json"), intent.LoadContext{
				Root:     dir,
				Patterns: []string{filepath.Join(dir, "pattern.json")},
			})

			got := controlRulePointer(res.Diagnostics)
			if got != tc.wantPointer {
				t.Fatalf("pointer = %q, want %q (diagnostics = %+v)", got, tc.wantPointer, res.Diagnostics)
			}
		})
	}
}

func writeControlPointerFixture(t *testing.T, requirement string) string {
	t.Helper()

	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "configs")

	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}

	files := map[string]string{
		"configs/missing-name.json": `{"control-id":"api-access","description":"Only web calls API"}`,
		"configs/bad-owner.json":    `{"owner":42}`,
		"pattern.json":              `{"$defs":{"access":{"type":"object","properties":{"owner":{"type":"string"}}}}}`,
		"arch.json": `{
  "$schema": "https://calm.finos.org/release/1.3/meta/calm.json",
  "nodes": [
    {"unique-id": "web", "node-type": "webclient", "name": "Web", "description": "Web client"},
    {
      "unique-id": "api",
      "node-type": "service",
      "name": "API",
      "description": "API service",
      "controls": {
        "api-access": {
          "description": "API access control",
          "requirements": [{` + requirement + `}]
        }
      }
    }
  ],
  "relationships": [
    {"unique-id": "web-api", "description": "Web calls API", "relationship-type": {"connects": {"source": {"node": "web"}, "destination": {"node": "api"}}}}
  ]
}`,
	}

	for rel, content := range files {
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	return dir
}

func controlRulePointer(diags []diag.Diagnostic) string {
	for _, d := range diags {
		if d.Rule == "control-requirement-validation" && d.Source != nil {
			return d.Source.Pointer
		}
	}

	return ""
}
