package cli_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/cli"
	"github.com/inclaro/concordia/internal/testutil"
)

type hookCall struct {
	env   map[string]string
	dir   string
	stdin string
	args  []string
}

func runHook(t *testing.T, call *hookCall) (code int, stdout, stderr string) {
	t.Helper()

	var outBuf, errBuf bytes.Buffer

	code = cli.Run(t.Context(), call.args, &cli.RunOptions{
		IO: &cli.IO{
			Stdin:  strings.NewReader(call.stdin),
			Stdout: &outBuf,
			Stderr: &errBuf,
			Cwd:    call.dir,
			Env:    call.env,
		},
		Build: cli.BuildInfo{Version: "test"},
	})

	return code, outBuf.String(), errBuf.String()
}

func assertPreEditBlocked(t *testing.T, dir, payload string) {
	t.Helper()

	code, stdout, stderr := runHook(t, &hookCall{
		dir:   dir,
		stdin: payload,
		env:   map[string]string{},
		args:  []string{"hook", "pre-edit"},
	})
	if code != 2 {
		t.Fatalf("blocked pre-edit exit = %d, want 2 (stdout=%q stderr=%q)", code, stdout, stderr)
	}

	if !strings.Contains(stderr, "PERM-PATH-001") {
		t.Errorf("stderr missing PERM-PATH-001: %q", stderr)
	}

	var decision struct {
		Decision string `json:"decision"`
		Code     string `json:"code"`
	}
	if err := json.Unmarshal([]byte(stdout), &decision); err != nil {
		t.Fatalf("decode decision: %v", err)
	}

	if decision.Decision != "block" || decision.Code != "PERM-PATH-001" {
		t.Errorf("decision = %+v, want block/PERM-PATH-001", decision)
	}
}

func assertHookAllowed(t *testing.T, call *hookCall) {
	t.Helper()

	code, stdout, _ := runHook(t, call)
	if code != 0 || !strings.Contains(stdout, `"allow"`) {
		t.Fatalf("hook %v exit = %d, stdout = %q", call.args, code, stdout)
	}
}

func TestHookPreEditBlocksProtectedPathsAndAllowsArchitectMode(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	testutil.WriteTree(t, dir, map[string]string{
		"concordia.yaml": `apiVersion: concordia.io/v1alpha1
kind: Workspace
metadata: {name: demo}
architecture: {source: docs/arch/system.calm.json}
observation:
  projects:
    - {name: demo, root: .}
`,
	})

	payload := `{"tool_name":"Edit","tool_input":{"file_path":"policies/core.policy.yaml"}}`
	assertPreEditBlocked(t, dir, payload)

	// Custom workspace architecture path is also protected.
	customPayload := `{"tool_name":"Write","tool_input":{"file_path":"docs/arch/system.calm.json"}}`
	assertPreEditBlocked(t, dir, customPayload)

	// Architect mode explicitly permits editing governance files.
	assertHookAllowed(t, &hookCall{
		dir:   dir,
		stdin: payload,
		env:   map[string]string{"CONCORDIA_ARCHITECT_MODE": "1"},
		args:  []string{"hook", "pre-edit"},
	})

	// Normal application code edits are allowed.
	codePayload := `{"tool_name":"Edit","tool_input":{"file_path":"services/billing/invoice.go"}}`
	assertHookAllowed(t, &hookCall{
		dir:   dir,
		stdin: codePayload,
		env:   map[string]string{},
		args:  []string{"hook", "pre-edit"},
	})
}

func TestHookPostEditFailsOpenWithoutCBM(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	testutil.WriteTree(t, dir, map[string]string{
		"concordia.yaml": `apiVersion: concordia.io/v1alpha1
kind: Workspace
metadata: {name: demo}
architecture: {source: architecture/a.calm.json}
observation:
  executable: /nonexistent/codebase-memory-mcp
  projects:
    - {name: demo, root: .}
`,
	})

	payload := `{"tool_name":"Edit","tool_input":{"file_path":"services/billing/invoice.go"}}`
	assertHookAllowed(t, &hookCall{
		dir:   dir,
		stdin: payload,
		env:   map[string]string{},
		args:  []string{"hook", "post-edit"},
	})
}
