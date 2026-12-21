package cli_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/cli"
	"github.com/inclaro/concordia/internal/testutil"
)

func setupMCPWorkspace(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	testutil.WriteTree(t, dir, map[string]string{
		"concordia.yaml": `apiVersion: concordia.io/v1alpha1
kind: Workspace
metadata: {name: demo}
architecture: {source: architecture/a.calm.json}
observation:
  projects:
    - {name: demo, root: .}
bindings: {files: [bindings/b.yaml]}
policies: {files: [policies/p.yaml]}
`,
		"architecture/a.calm.json": `{
  "$schema": "https://calm.finos.org/release/1.2/meta/calm.json",
  "nodes": [
    {"unique-id": "billing", "node-type": "service", "name": "Billing", "description": "Billing"},
    {"unique-id": "shipping", "node-type": "service", "name": "Shipping", "description": "Shipping"}
  ],
  "relationships": []
}`,
		"bindings/b.yaml": `apiVersion: concordia.io/v1alpha1
kind: BindingSet
bindings:
  - id: b1
    architectureRef: calm:node:billing
    match: {any: [{sourceRoot: "services/billing/**"}]}
  - id: b2
    architectureRef: calm:node:shipping
    match: {any: [{sourceRoot: "services/shipping/**"}]}
`,
		"policies/p.yaml": `apiVersion: concordia.io/v1alpha1
kind: PolicyPack
metadata: {id: demo, version: "1.0.0"}
rules:
  - id: DEMO-001
    name: Shipping must not call Billing
    severity: error
    subject: {calmNodes: [shipping]}
    forbid: {target: {calmNodes: [billing]}, edges: [IMPORTS, CALLS]}
`,
	})

	return dir
}

func runMCPStdio(t *testing.T, dir string, requests []string) []string {
	t.Helper()

	var stdout, stderr bytes.Buffer

	input := strings.Join(requests, "\n") + "\n"

	code := cli.Run(t.Context(), []string{"mcp"}, &cli.RunOptions{
		IO: &cli.IO{
			Stdin:  strings.NewReader(input),
			Stdout: &stdout,
			Stderr: &stderr,
			Cwd:    dir,
			Env:    map[string]string{},
		},
		Build: cli.BuildInfo{Version: "test"},
	})

	if code != 0 {
		t.Fatalf("mcp exit = %d, stderr = %q", code, stderr.String())
	}

	return strings.Split(strings.TrimSpace(stdout.String()), "\n")
}

func TestMCPInitializeToolsListAndOfflineTools(t *testing.T) {
	t.Parallel()

	dir := setupMCPWorkspace(t)

	lines := runMCPStdio(t, dir, []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"list_protected_paths","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"get_architecture_card","arguments":{"paths":["services/shipping/main.go"]}}}`,
	})
	if len(lines) != 4 {
		t.Fatalf("got %d responses, want 4:\n%s", len(lines), strings.Join(lines, "\n"))
	}

	var listResp struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &listResp); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}

	if len(listResp.Result.Tools) != 4 {
		t.Fatalf("tools count = %d, want 4", len(listResp.Result.Tools))
	}

	if !strings.Contains(lines[2], "concordia.yaml") {
		t.Errorf("list_protected_paths missing concordia.yaml: %s", lines[2])
	}

	if !strings.Contains(lines[3], "DEMO-001") || !strings.Contains(lines[3], "shipping") {
		t.Errorf("get_architecture_card missing DEMO-001/shipping: %s", lines[3])
	}
}
