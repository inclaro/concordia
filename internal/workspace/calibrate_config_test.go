package workspace_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/inclaro/concordia/internal/workspace"
)

func TestWorkspaceCalibrateVigilanceProbesConfig(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	assertValidVigilanceProbesConfig(t, dir)
	assertInvalidVigilanceProbesConfigs(t, dir)
}

func assertValidVigilanceProbesConfig(t *testing.T, dir string) {
	t.Helper()

	valid := `metadata:
  name: calibrate-cfg
observation:
  projects:
    - {name: calibrate-cfg, root: .}
calibrate:
  vigilanceProbes:
    enabled: true
    rate: 0.25
`
	wsPath := filepath.Join(dir, "concordia.yaml")

	if err := os.WriteFile(wsPath, []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}

	wsp, err := workspace.Load(wsPath, "")
	if err != nil {
		t.Fatalf("Load valid calibrate config: %v", err)
	}

	if wsp.Calibrate == nil || wsp.Calibrate.VigilanceProbes == nil {
		t.Fatalf("expected Calibrate.VigilanceProbes to be populated, got %+v", wsp.Calibrate)
	}

	if !wsp.Calibrate.VigilanceProbes.Enabled || wsp.Calibrate.VigilanceProbes.Rate != 0.25 {
		t.Fatalf("unexpected VigilanceProbes config: %+v", wsp.Calibrate.VigilanceProbes)
	}
}

func assertInvalidVigilanceProbesConfigs(t *testing.T, dir string) {
	t.Helper()

	invalidCases := map[string]string{
		"unknown key": `metadata:
  name: bad-key
observation:
  projects:
    - {name: bad-key, root: .}
calibrate:
  vigilanceProbes:
    enabled: true
    bogus: 1
`,
		"out of range rate": `metadata:
  name: bad-rate
observation:
  projects:
    - {name: bad-rate, root: .}
calibrate:
  vigilanceProbes:
    enabled: true
    rate: 1.5
`,
	}

	for name, badYAML := range invalidCases {
		badPath := filepath.Join(dir, name+".yaml")
		if err := os.WriteFile(badPath, []byte(badYAML), 0o600); err != nil {
			t.Fatal(err)
		}

		if _, loadErr := workspace.Load(badPath, ""); loadErr == nil {
			t.Errorf("%s: expected schema validation error", name)
		}
	}
}
