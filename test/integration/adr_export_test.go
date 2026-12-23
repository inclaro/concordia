package integration_test

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/bundle"
	"github.com/inclaro/concordia/internal/cli"
	"github.com/inclaro/concordia/internal/digest"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/workspace"
)

// adrCLI is a copy of the decision fixture that the CLI runs on, with a fake Git revision and the recording of the
// provider.
type adrCLI struct {
	dir  string
	deps cli.Deps
}

// adrPrepareRecording returns the path to the replay recording, applying edit to a temporary copy when non-nil.
func adrPrepareRecording(t *testing.T, edit func(recording string) string) string {
	t.Helper()

	if edit == nil {
		return adrRecordingFile
	}

	data, err := os.ReadFile(adrRecordingFile)
	if err != nil {
		t.Fatal(err)
	}

	recording := filepath.Join(t.TempDir(), "adr.json")
	if err := os.WriteFile(recording, []byte(edit(string(data))), 0o600); err != nil {
		t.Fatal(err)
	}

	return recording
}

// adrSnapshotDir lists and reads every regular file under dir for a FakeGit revision.
func adrSnapshotDir(t *testing.T, dir string) (files []string, content map[string]string) {
	t.Helper()

	content = map[string]string{}

	err := fs.WalkDir(os.DirFS(dir), ".", func(p string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() {
			return walkErr
		}

		data, readErr := os.ReadFile(filepath.Join(dir, filepath.FromSlash(p)))
		files = append(files, p)
		content[p] = string(data)

		return readErr
	})
	if err != nil {
		t.Fatalf("list the fixture: %v", err)
	}

	return files, content
}

// newADRCLI copies the fixture and the recording to a temporary directory. edit changes the text of the recording.
func newADRCLI(t *testing.T, edit func(recording string) string) *adrCLI {
	t.Helper()

	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(adrFixtureDir)); err != nil {
		t.Fatalf("copy the fixture: %v", err)
	}

	client, err := observation.LoadReplayClient(adrPrepareRecording(t, edit))
	if err != nil {
		t.Fatalf("load the recording: %v", err)
	}

	files, content := adrSnapshotDir(t, dir)
	rev := client.HeadSHA()

	return &adrCLI{dir: dir, deps: cli.Deps{
		NewClient: func(*workspace.Workspace, *cli.Context) observation.Client { return client },
		NewGit: func(string) workspace.GitPort {
			return &workspace.FakeGit{Rev: rev, Files: files, FilesAt: map[string]map[string]string{rev: content}}
		},
	}}
}

// run runs a concordia command in the copy and gives the exit code and the two output streams.
func (c *adrCLI) run(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()

	var out, errOut bytes.Buffer

	stdio := cli.IO{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut, Env: map[string]string{}, Cwd: c.dir}
	code = cli.Run(t.Context(), args, &cli.RunOptions{IO: &stdio, Deps: c.deps, Build: cli.BuildInfo{Version: "test"}})

	return code, out.String(), errOut.String()
}

// extract unpacks the bundle of the copy and gives its manifest and its directory.
func (c *adrCLI) extract(t *testing.T) (manifest *bundle.Manifest, dir string) {
	t.Helper()

	dir = t.TempDir()

	manifest, err := bundle.Open(filepath.Join(c.dir, "build", "concordia", "conformance.tar.gz"), dir)
	if err != nil {
		t.Fatalf("open the bundle: %v", err)
	}

	return manifest, dir
}

// adrRequireBundleRegister verifies that the bundle contains the workspace register verbatim and hashes it in the manifest.
func adrRequireBundleRegister(t *testing.T, workspaceDir, bundleDir string, manifest *bundle.Manifest) string {
	t.Helper()

	register, err := os.ReadFile(filepath.Join(workspaceDir, "governance", "decisions.yaml"))
	if err != nil {
		t.Fatal(err)
	}

	inBundle, err := os.ReadFile(filepath.Join(bundleDir, "inputs", "governance", "decisions.yaml"))
	if err != nil {
		t.Fatalf("the register is not under inputs/: %v", err)
	}

	if !bytes.Equal(inBundle, register) {
		t.Errorf("the register in the bundle differs from the file")
	}

	want := digest.OfBytes(register)
	if got := manifest.Integrity.Files["inputs/governance/decisions.yaml"]; got != want {
		t.Errorf("manifest digest of the register = %q, want %q", got, want)
	}

	return want
}

// adrRequireResultsDecisionDigest checks that results.json records governance/decisions.yaml with the expected digest.
func adrRequireResultsDecisionDigest(t *testing.T, bundleDir, want string) {
	t.Helper()

	results, err := os.ReadFile(filepath.Join(bundleDir, "results", "results.json"))
	if err != nil {
		t.Fatal(err)
	}

	var parsed struct {
		Inputs struct {
			Decisions []struct {
				Path   string `json:"path"`
				Digest string `json:"digest"`
			} `json:"decisions"`
		} `json:"inputs"`
	}

	if err := json.Unmarshal(results, &parsed); err != nil {
		t.Fatal(err)
	}

	for _, in := range parsed.Inputs.Decisions {
		if in.Path != "governance/decisions.yaml" {
			continue
		}

		if in.Digest != want {
			t.Errorf("inputs.decisions digest = %q, want %q", in.Digest, want)
		}

		return
	}

	t.Errorf("inputs.decisions = %+v, want governance/decisions.yaml", parsed.Inputs.Decisions)
}

// TestADRExportBundleHoldsTheRegister runs `check` and `export bundle` on the decision fixture: the register is an
// input of the bundle (`inputs/governance/decisions.yaml`) and the digest of the manifest is the digest of the file.
func TestADRExportBundleHoldsTheRegister(t *testing.T) {
	c := newADRCLI(t, nil)

	if code, stdout, stderr := c.run(t, "check"); code != 1 {
		t.Fatalf("check exit code = %d, want 1\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}

	if code, stdout, stderr := c.run(t, "export", "bundle"); code != 0 {
		t.Fatalf("export bundle exit code = %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}

	manifest, dir := c.extract(t)
	want := adrRequireBundleRegister(t, c.dir, dir, manifest)

	// The input digest of results.json is the same digest.
	adrRequireResultsDecisionDigest(t, dir, want)
}

// adrTitleSecret is a token-shaped value (`ghp_` and 36 characters) that the title of ADR-0003 holds in the recording.
const adrTitleSecret = "ghp_aB3dE5gH7jK9mN1pQ3rS5tU7vW9xY1zA3bC5"

// adrRequireRedactedCheck checks that stderr reports CO-REP-005 for both outputs and neither stream leaks the secret.
func adrRequireRedactedCheck(t *testing.T, stdout, stderr string) {
	t.Helper()

	if !strings.Contains(stderr, "CO-REP-005") {
		t.Errorf("stderr has no CO-REP-005 notice:\n%s", stderr)
	}

	for _, output := range []string{"finding", "summary"} {
		if !strings.Contains(stderr, output) {
			t.Errorf("stderr has no notice for the output %q:\n%s", output, stderr)
		}
	}

	if strings.Contains(stdout+stderr, adrTitleSecret) || strings.Contains(stdout+stderr, adrTitleSecret[:8]) {
		t.Errorf("the secret is in the output of check")
	}
}

// adrRequireRedactedResultsFile verifies that results.json keeps the title prefix while redacting the secret.
func adrRequireRedactedResultsFile(t *testing.T, dir string) {
	t.Helper()

	results, err := os.ReadFile(filepath.Join(dir, "build", "concordia", "results.json"))
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(string(results), adrTitleSecret[:8]) {
		t.Errorf("the secret is in results.json")
	}

	if !strings.Contains(string(results), "ADR-0003: Use token ") {
		t.Errorf("results.json lost the title around the secret")
	}
}

// adrRequireManifestTokenRedaction checks that the bundle manifest records a token redaction for results/results.json.
func adrRequireManifestTokenRedaction(t *testing.T, manifest *bundle.Manifest) {
	t.Helper()

	redacted := 0

	for _, r := range manifest.Redactions {
		if r.Path == "results/results.json" && r.Class == "token" {
			redacted += r.Count
		}
	}

	if redacted == 0 {
		t.Errorf("manifest redactions = %+v, want the title token in results/results.json", manifest.Redactions)
	}
}

// adrRequireNoSecretInDir walks dir and reports any file containing the secret prefix.
func adrRequireNoSecretInDir(t *testing.T, dir string) {
	t.Helper()

	err := filepath.WalkDir(dir, func(p string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() {
			return walkErr
		}

		data, readErr := os.ReadFile(p)
		if readErr == nil && bytes.Contains(data, []byte(adrTitleSecret[:8])) {
			t.Errorf("the secret is in the bundle file %s", p)
		}

		return readErr
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestADRTitleSecretIsRedactedAndReported puts a token in the title of ADR-0003: `check` reports the redaction
// (CO-REP-005 on stderr, no value), results.json holds the marker and no secret, and `export bundle` lists the
// redaction in the manifest and holds no secret in any file.
func TestADRTitleSecretIsRedactedAndReported(t *testing.T) {
	c := newADRCLI(t, func(recording string) string {
		return strings.ReplaceAll(recording, "ADR-0003: Orders owns its database", "ADR-0003: Use token "+adrTitleSecret+" for the registry")
	})

	code, stdout, stderr := c.run(t, "check")
	if code != 1 {
		t.Fatalf("check exit code = %d, want 1\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}

	adrRequireRedactedCheck(t, stdout, stderr)
	adrRequireRedactedResultsFile(t, c.dir)

	code, stdout, stderr = c.run(t, "export", "bundle")
	if code != 0 {
		t.Fatalf("export bundle exit code = %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}

	if !strings.Contains(stderr, "CO-REP-005") || strings.Contains(stdout+stderr, adrTitleSecret[:8]) {
		t.Errorf("export bundle stderr = %q", stderr)
	}

	manifest, dir := c.extract(t)
	adrRequireManifestTokenRedaction(t, manifest)
	adrRequireNoSecretInDir(t, dir)
}
