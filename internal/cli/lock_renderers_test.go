package cli_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeRenderer writes an executable shell script that prints the version text.
func fakeRenderer(t *testing.T, name, versionText string) string {
	t.Helper()

	if runtime.GOOS == "windows" {
		t.Skip("the fake renderer is a shell script")
	}

	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho '"+versionText+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	return path
}

type rendererLockCase struct {
	env map[string]string
	dir string
}

// update runs `lock update` in the workspace with the renderer overrides of env.
func (c *rendererLockCase) update(t *testing.T) result {
	t.Helper()

	return runWith(t, &runConfig{Dir: c.dir, Deps: cbmVersion("0.12.1"), Env: c.env}, "lock", "update")
}

// appendKustomizeSource adds the kustomize assurance source to concordia.yaml.
func (c *rendererLockCase) appendKustomizeSource(t *testing.T) {
	t.Helper()

	workspaceText := readFile(t, c.dir, "concordia.yaml")

	extra := `
environments:
  - {id: staging, sources: [deploy/**]}
assurance:
  rendering:
    sources:
      - {environment: staging, tool: kustomize, path: deploy/overlays/staging}
`
	if err := os.WriteFile(filepath.Join(c.dir, "concordia.yaml"), []byte(workspaceText+extra), 0o600); err != nil {
		t.Fatal(err)
	}
}

// assertPinsOnlyKustomize reports whether the lock pins kustomize v5.8.3 and no helm.
func (c *rendererLockCase) assertPinsOnlyKustomize(t *testing.T) {
	t.Helper()

	lock := readFile(t, c.dir, ".concordia.lock")
	pinsKustomize := strings.Contains(lock, "renderers:") && strings.Contains(lock, "kustomize:") && strings.Contains(lock, "version: v5.8.3")

	if !pinsKustomize || strings.Contains(lock, "helm:") {
		t.Fatalf("lock:\n%s", lock)
	}
}

type rendererUpdateExpect struct {
	res   result
	label string
	parts []string
}

func assertRendererUpdate(t *testing.T, exp *rendererUpdateExpect) {
	t.Helper()

	if exp.res.Code != 0 {
		t.Fatalf("%s: exit code = %d, stdout = %q, stderr = %q", exp.label, exp.res.Code, exp.res.Stdout, exp.res.Stderr)
	}

	for _, part := range exp.parts {
		if !strings.Contains(exp.res.Stdout, part) {
			t.Fatalf("%s: exit code = %d, stdout = %q, stderr = %q", exp.label, exp.res.Code, exp.res.Stdout, exp.res.Stderr)
		}
	}
}

func TestLockUpdatePinsOnlyTheRenderersThatASourceUses(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("the fake renderers are shell scripts")
	}

	dir := t.TempDir()
	if res := initIn(t, dir, cbmVersion("0.12.1")); res.Code != 0 {
		t.Fatalf("init: exit code = %d, stderr = %q", res.Code, res.Stderr)
	}

	tc := &rendererLockCase{
		dir: dir,
		env: map[string]string{
			"KUSTOMIZE": fakeRenderer(t, "kustomize", "v5.8.3"),
			// helm is not used by a source: it must not be probed, so a broken override is no problem.
			"HELM": "/nonexistent/helm",
		},
	}
	tc.appendKustomizeSource(t)

	assertRendererUpdate(t, &rendererUpdateExpect{
		label: "first update",
		res:   tc.update(t),
		parts: []string{"pinned kustomize v5.8.3 "},
	})
	tc.assertPinsOnlyKustomize(t)

	assertRendererUpdate(t, &rendererUpdateExpect{
		label: "second update",
		res:   tc.update(t),
		parts: []string{"unchanged kustomize v5.8.3"},
	})

	// A new build of the renderer is a new pin.
	tc.env["KUSTOMIZE"] = fakeRenderer(t, "kustomize", "v5.9.0")

	assertRendererUpdate(t, &rendererUpdateExpect{
		label: "third update",
		res:   tc.update(t),
		parts: []string{"updated kustomize v5.8.3 ", "-> v5.9.0 "},
	})
}

func TestLockUpdateWithoutAnAssuranceKeyWritesNoRendererPin(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if res := initIn(t, dir, cbmVersion("0.12.1")); res.Code != 0 {
		t.Fatalf("init: exit code = %d, stderr = %q", res.Code, res.Stderr)
	}

	res := runWith(t, &runConfig{Dir: dir, Deps: cbmVersion("0.12.1")}, "lock", "update")
	if res.Code != 0 || strings.Contains(readFile(t, dir, ".concordia.lock"), "renderers") {
		t.Fatalf("exit code = %d, stdout = %q, stderr = %q", res.Code, res.Stdout, res.Stderr)
	}
}

func TestLockUpdateWithAMissingRendererExitsWith5(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if res := initIn(t, dir, cbmVersion("0.12.1")); res.Code != 0 {
		t.Fatalf("init: exit code = %d, stderr = %q", res.Code, res.Stderr)
	}

	if err := os.WriteFile(filepath.Join(dir, "concordia.yaml"), []byte(readFile(t, dir, "concordia.yaml")+`
environments:
  - {id: prod, sources: [deploy/**]}
assurance:
  rendering:
    sources: [{environment: prod, tool: helm, path: deploy/chart}]
`), 0o600); err != nil {
		t.Fatal(err)
	}

	res := runWith(t, &runConfig{Dir: dir, Deps: cbmVersion("0.12.1"), Env: map[string]string{"HELM": "/nonexistent/helm"}}, "lock", "update")
	if res.Code != 5 || !strings.Contains(res.Stderr, "CO-PRV-003") {
		t.Fatalf("exit code = %d, stderr = %q", res.Code, res.Stderr)
	}
}
