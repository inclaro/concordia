package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/digest"
	"github.com/inclaro/concordia/internal/workspace"
)

func TestCoverageExportConfinesLiteralRoot(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "workspace[")

	dir := filepath.Join(root, "build", "concordia")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	writeExportSafetyFile(t, filepath.Join(dir, "coverage.json"), "{}")

	outside := filepath.Join(t.TempDir(), "secret.json")
	writeExportSafetyFile(t, outside, "secret")

	if err := os.Symlink(outside, filepath.Join(dir, "coverage-x.json")); err != nil {
		t.Skip(err)
	}

	var stderr bytes.Buffer

	files := bundleFiles{app: &Context{IO: IO{Stderr: &stderr}}, wsp: &workspace.Workspace{Root: root}, byPath: map[string][]byte{}}
	if err := files.addCoverage(); err != nil {
		t.Fatal(err)
	}

	if string(files.byPath["coverage/coverage.json"]) != "{}" {
		t.Errorf("coverage absent: %v", files.byPath)
	}

	if _, ok := files.byPath["coverage/coverage-x.json"]; ok {
		t.Error("outside coverage included")
	}

	if !strings.Contains(stderr.String(), "CO-REP-006") {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func TestExportRedactsRecordedInputs(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	run := &conformance.Run{}
	run.Inputs.Traces = []conformance.InputRef{{Path: "trace.env", Digest: "original"}}
	run.Inputs.Decisions = []conformance.InputRef{{Path: "decision.yaml", Digest: "original"}}

	writeExportSafetyFile(t, filepath.Join(root, "trace.env"), "password=hunter2hunter2\n")
	writeExportSafetyFile(t, filepath.Join(root, "decision.yaml"), "password: hunter2hunter2\n")

	files := bundleFiles{app: &Context{}, wsp: &workspace.Workspace{Root: root}, run: run, byPath: map[string][]byte{}}
	if err := addInputs(files.app, files.wsp, run, files.byPath); err != nil {
		t.Fatal(err)
	}

	sums := map[string]string{}
	for _, ref := range bundleReferences(run, &exportBundleOptions{}, files.entries()) {
		sums[ref.Kind] = ref.Digest
	}

	for kind, name := range map[string]string{"trace": "trace.env", "decision": "decision.yaml"} {
		data := files.byPath["inputs/"+name]
		if len(data) == 0 || bytes.Contains(data, []byte("hunter2hunter2")) {
			t.Errorf("unsafe %s: %q", name, data)
		}

		if sums[kind] != digest.OfBytes(data) {
			t.Errorf("%s digest = %s", kind, sums[kind])
		}
	}
}

func TestModelValidateJUnitEscapesControlCharacters(t *testing.T) {
	t.Parallel()

	text := renderModelValidateJUnit([]diag.Diagnostic{diag.New(diag.INT001, diag.Detail("bad\x1b<&"))})
	if strings.ContainsRune(text, '\x1b') || !strings.Contains(text, "&lt;&amp;") {
		t.Errorf("unsafe XML: %q", text)
	}
}

func writeExportSafetyFile(t *testing.T, path, text string) {
	t.Helper()

	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}
