package cli_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/testutil"
)

func runContextJSONCard(t *testing.T, dir, target string) conformance.ArchitectureCard {
	t.Helper()

	asJSON := runIn(t, dir, "context", "--format", "json", target)
	if asJSON.Code != 0 {
		t.Fatalf("json exit = %d, stderr = %q", asJSON.Code, asJSON.Stderr)
	}

	var card conformance.ArchitectureCard
	if err := json.Unmarshal([]byte(asJSON.Stdout), &card); err != nil {
		t.Fatalf("decode json card: %v\n%s", err, asJSON.Stdout)
	}

	return card
}

func requireCardNodeIDs(t *testing.T, card *conformance.ArchitectureCard, want ...string) {
	t.Helper()

	if len(card.Nodes) != len(want) {
		t.Fatalf("nodes = %+v, want %v", card.Nodes, want)
	}

	for i, id := range want {
		if card.Nodes[i].ID != id {
			t.Fatalf("nodes = %+v, want %v", card.Nodes, want)
		}
	}
}

func requireCardForbiddenRule(t *testing.T, card *conformance.ArchitectureCard, wantRuleID string) {
	t.Helper()

	if len(card.ForbiddenTargets) != 1 || card.ForbiddenTargets[0].RuleID != wantRuleID {
		t.Fatalf("constraints = %+v, want %s", card.ForbiddenTargets, wantRuleID)
	}
}

func TestContextCommandOutputsPrettyAndJSONCards(t *testing.T) {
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
bindings: {files: [bindings/b.yaml]}
policies: {files: [policies/p.yaml]}
`,
		"architecture/a.calm.json": `{
  "$schema": "https://calm.finos.org/release/1.2/meta/calm.json",
  "nodes": [
    {"unique-id": "billing", "node-type": "service", "name": "Billing", "description": "Billing"},
    {"unique-id": "shipping", "node-type": "service", "name": "Shipping", "description": "Shipping"}
  ],
  "relationships": [
    {"unique-id": "r1", "description": "billing calls shipping", "relationship-type": {"connects": {"source": {"node": "billing"}, "destination": {"node": "shipping"}}}}
  ]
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

	pretty := runIn(t, dir, "context", "services/shipping/main.go")
	if pretty.Code != 0 {
		t.Fatalf("pretty exit = %d, stderr = %q", pretty.Code, pretty.Stderr)
	}

	for _, want := range []string{"shipping", "DEMO-001", "Protected paths"} {
		if !strings.Contains(pretty.Stdout, want) {
			t.Errorf("pretty output missing %q:\n%s", want, pretty.Stdout)
		}
	}

	card := runContextJSONCard(t, dir, "services/shipping/main.go")
	requireCardNodeIDs(t, &card, "shipping")
	requireCardForbiddenRule(t, &card, "DEMO-001")
}

func TestContextCommandDirectoryTargetAndIndependentRule(t *testing.T) {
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
  - id: IND-001
    name: Billing and Shipping stay independent
    severity: error
    subject: {calmNodes: [billing, shipping]}
    independent: {edges: [IMPORTS, CALLS]}
`,
	})

	card := runContextJSONCard(t, dir, "services")
	requireCardNodeIDs(t, &card, "billing", "shipping")
	requireCardForbiddenRule(t, &card, "IND-001")
}
