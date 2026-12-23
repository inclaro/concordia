package cli_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/cli"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/summarize"
	"github.com/inclaro/concordia/internal/testutil"
	"github.com/inclaro/concordia/internal/workspace"
)

func TestSummarizeFetchesInheritsAndImplementsEdges(t *testing.T) {
	t.Parallel()

	child := testutil.FakeNode{ID: "1", Label: "Class", QN: "services.billing.Child", Path: "services/billing/child.go", Line: 1}
	base := testutil.FakeNode{ID: "2", Label: "Class", QN: "services.core.Base", Path: "services/core/base.go", Line: 1}
	impl := testutil.FakeNode{ID: "3", Label: "Class", QN: "services.ledger.Impl", Path: "services/ledger/impl.go", Line: 1}
	iface := testutil.FakeNode{ID: "4", Label: "Interface", QN: "services.api.Store", Path: "services/api/store.go", Line: 1}
	graph := testutil.NewFakeGraph("demo", []testutil.FakeNode{child, base, impl, iface}, []testutil.FakeEdge{
		{Type: "INHERITS", From: &child, To: &base},
		{Type: "IMPLEMENTS", From: &impl, To: &iface},
	})

	dir := t.TempDir()
	testutil.WriteTree(t, dir, map[string]string{
		"concordia.yaml": `apiVersion: concordia.io/v1alpha1
kind: Workspace
metadata: {name: demo}
architecture: {source: architecture/sys.calm.json}
observation:
  projects: [{name: demo, root: ., include: [services/**]}]
bindings: {files: [bindings/b.yaml]}
`,
		"architecture/sys.calm.json": `{"$schema":"https://calm.finos.org/release/1.4/meta/calm.json","nodes":[` +
			`{"unique-id":"billing","node-type":"service","name":"B","description":"d"},` +
			`{"unique-id":"core","node-type":"service","name":"C","description":"d"},` +
			`{"unique-id":"ledger","node-type":"service","name":"L","description":"d"},` +
			`{"unique-id":"api","node-type":"service","name":"A","description":"d"}],` +
			`"relationships":[{"unique-id":"r","relationship-type":{"connects":{"source":{"node":"billing"},"destination":{"node":"core"}}}}]}`,
		"bindings/b.yaml": `apiVersion: concordia.io/v1alpha1
kind: BindingSet
bindings:
- {id: b-billing, architectureRef: "calm:node:billing", match: {any: [{sourceRoot: "services/billing/**"}]}}
- {id: b-core, architectureRef: "calm:node:core", match: {any: [{sourceRoot: "services/core/**"}]}}
- {id: b-ledger, architectureRef: "calm:node:ledger", match: {any: [{sourceRoot: "services/ledger/**"}]}}
- {id: b-api, architectureRef: "calm:node:api", match: {any: [{sourceRoot: "services/api/**"}]}}
`,
	})

	deps := summaryDeps(map[string]*testutil.FakeGraph{"demo": graph})
	res := runWith(t, &runConfig{Dir: dir, Deps: deps}, "summarize", "--git-commits", "0", "--format", "json")

	if res.Code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", res.Code, res.Stderr)
	}

	got := decodeSummary(t, res.Stdout)
	assertModuleLink(t, &got, "billing", "core")
	assertModuleLink(t, &got, "ledger", "api")
}

func TestSummarizePrefixesSecondaryProjectPaths(t *testing.T) {
	t.Parallel()

	primaryA := testutil.FakeNode{ID: "1", Label: "Class", QN: "services.app.A", Path: "services/app/a.go", Line: 1}
	primaryB := testutil.FakeNode{ID: "2", Label: "Class", QN: "services.lib.B", Path: "services/lib/b.go", Line: 1}
	secA := testutil.FakeNode{ID: "3", Label: "Class", QN: "services.payments.Svc", Path: "services/payments/svc.go", Line: 1}
	secB := testutil.FakeNode{ID: "4", Label: "Class", QN: "services.ledger.Store", Path: "services/ledger/store.go", Line: 1}

	primaryGraph := testutil.NewFakeGraph("primary", []testutil.FakeNode{primaryA, primaryB}, []testutil.FakeEdge{
		{Type: "CALLS", From: &primaryA, To: &primaryB},
	})
	secondaryGraph := testutil.NewFakeGraph("backend", []testutil.FakeNode{secA, secB}, []testutil.FakeEdge{
		{Type: "IMPORTS", From: &secA, To: &secB},
	})

	dir := t.TempDir()
	testutil.WriteTree(t, dir, map[string]string{
		"concordia.yaml": `apiVersion: concordia.io/v1alpha1
kind: Workspace
metadata: {name: multi}
architecture: {source: architecture/sys.calm.json}
observation:
  projects:
    - {name: primary, root: ., include: [services/**]}
    - {name: backend, root: backend, include: [services/**]}
bindings: {files: [bindings/b.yaml]}
`,
		"architecture/sys.calm.json": `{"$schema":"https://calm.finos.org/release/1.4/meta/calm.json","nodes":[` +
			`{"unique-id":"front","node-type":"service","name":"F","description":"d"},` +
			`{"unique-id":"pay","node-type":"service","name":"P","description":"d"},` +
			`{"unique-id":"led","node-type":"service","name":"L","description":"d"}],` +
			`"relationships":[{"unique-id":"r","relationship-type":{"connects":{"source":{"node":"pay"},"destination":{"node":"led"}}}}]}`,
		"bindings/b.yaml": `apiVersion: concordia.io/v1alpha1
kind: BindingSet
bindings:
- {id: b-front, architectureRef: "calm:node:front", match: {any: [{sourceRoot: "services/**"}]}}
- {id: b-pay, architectureRef: "calm:node:pay", match: {any: [{sourceRoot: "@backend/services/payments/**"}]}}
- {id: b-led, architectureRef: "calm:node:led", match: {any: [{sourceRoot: "@backend/services/ledger/**"}]}}
`,
	})

	deps := summaryDeps(map[string]*testutil.FakeGraph{"primary": primaryGraph, "backend": secondaryGraph})
	res := runWith(t, &runConfig{Dir: dir, Deps: deps}, "summarize", "--git-commits", "0", "--format", "json")

	if res.Code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", res.Code, res.Stderr)
	}

	got := decodeSummary(t, res.Stdout)
	assertModuleLink(t, &got, "pay", "led")

	for _, mod := range got.Modules {
		if mod.ID == "front" && len(mod.Outbound) != 0 {
			t.Errorf("primary binding unexpectedly captured secondary outbound edges: %+v", mod)
		}
	}
}

func summaryDeps(graphs map[string]*testutil.FakeGraph) cli.Deps {
	client := observation.NewFakeClient(func(tool string, args map[string]any) (any, error) {
		proj, _ := args["project"].(string)
		if g, ok := graphs[proj]; ok {
			return g.Handler(tool, args)
		}

		return map[string]any{}, nil
	}, "")

	return cli.Deps{
		NewClient: func(*workspace.Workspace, *cli.Context) observation.Client { return client },
		NewGit:    func(string) workspace.GitPort { return &workspace.FakeGit{Rev: "abc123"} },
	}
}

func decodeSummary(t *testing.T, raw string) summarize.Summary {
	t.Helper()

	var got summarize.Summary
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("decode summary %q: %v", raw, err)
	}

	return got
}

func assertModuleLink(t *testing.T, got *summarize.Summary, from, to string) {
	t.Helper()

	for _, mod := range got.Modules {
		if mod.ID != from {
			continue
		}

		if hasModuleLink(mod.Outbound, to) {
			return
		}

		t.Fatalf("module %s outbound = %v, want link to %s (all modules = %+v)", from, mod.Outbound, to, got.Modules)
	}

	t.Fatalf("module %s not found in %+v", from, got.Modules)
}

func hasModuleLink(outbound []string, target string) bool {
	return slices.ContainsFunc(outbound, func(out string) bool {
		return out == target || strings.HasSuffix(out, "/"+target)
	})
}
