package cli_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/prove"
	"github.com/inclaro/concordia/internal/testutil"
)

func TestPolicyProveCommandEmitsGuardrailProofCard(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	testutil.WriteTree(t, dir, map[string]string{
		"concordia.yaml": `apiVersion: concordia.io/v1alpha1
kind: Workspace
metadata: {name: demo}
architecture: {source: architecture/a.calm.json}
observation:
  projects:
    - {name: demo, root: .}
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

	pretty := runIn(t, dir, "policy", "prove")
	if pretty.Code != 0 {
		t.Fatalf("policy prove exit = %d, stderr = %q", pretty.Code, pretty.Stderr)
	}

	if !strings.Contains(pretty.Stdout, "[PROVEN] DEMO-001") {
		t.Errorf("pretty proof card missing [PROVEN] DEMO-001:\n%s", pretty.Stdout)
	}

	asJSON := runIn(t, dir, "policy", "prove", "--format", "json")
	if asJSON.Code != 0 {
		t.Fatalf("policy prove json exit = %d, stderr = %q", asJSON.Code, asJSON.Stderr)
	}

	var card prove.ProofCard
	if err := json.Unmarshal([]byte(asJSON.Stdout), &card); err != nil {
		t.Fatalf("decode proof card: %v", err)
	}

	if card.Proven != 1 || card.Weak != 0 {
		t.Fatalf("card = %+v, want 1 proven", card)
	}
}
