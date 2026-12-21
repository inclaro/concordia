package observation_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/testutil"
)

// a01Graph has a manifest that uses an image no binding refers to, an edge of
// a native type that the table does not map (twice, in two files), and a
// MENTIONS edge whose property `count` CBM 0.12.1 cannot read with `r.count`.
func a01Graph() *testutil.FakeGraph {
	deployment := testutil.ResourceNode(&testutil.ResourceNodeSpec{ID: "1", Path: "k8s/prod/deployment.yaml", Group: "apps", Kind: "Deployment", Namespace: "payments", Name: "api"})
	image := testutil.ImageNode("2", "registry.example.com/payments/api")
	secret := testutil.ResourceNode(&testutil.ResourceNodeSpec{ID: "3", Path: "k8s/prod/secret.yaml", Group: "core", Kind: "Secret", Namespace: "payments", Name: "api-secrets"})
	section := testutil.InfraNode(&testutil.InfraNodeSpec{ID: "4", Label: "Section", QN: "docs.a.intro", Path: "docs/a.md"})
	target := testutil.FileNode("5", "docs/b.md")
	module := testutil.InfraNode(&testutil.InfraNodeSpec{ID: "6", Label: "Module", QN: "scripts.deploy", Path: "scripts/deploy.sh"})
	other := testutil.InfraNode(&testutil.InfraNodeSpec{ID: "7", Label: "Module", QN: "scripts.build", Path: "scripts/build.sh"})

	edges := []testutil.FakeEdge{
		testutil.NewEdge(&deployment, &image, "USAGE", map[string]string{"ref": "image", "container": "api", "image": "registry.example.com/payments/api:1.2.0", "line": "12"}),
		testutil.NewEdge(&deployment, &secret, "USAGE", map[string]string{"ref": "env"}),
		testutil.NewEdge(&section, &target, "MENTIONS", map[string]string{"syntax": "link", "count": "3", "line": "4", "via": "markdown", "tier": "exact"}),
		testutil.NewEdge(&module, &image, "PROVENANCE", map[string]string{"line": "6", "builder": "kaniko"}),
		testutil.NewEdge(&other, &image, "PROVENANCE", map[string]string{"line": "3"}),
	}

	nodes := []testutil.FakeNode{
		deployment, image, secret, section, target, module, other,
		testutil.FileNode("10", "k8s/prod/deployment.yaml"), testutil.FileNode("11", "scripts/deploy.sh"), testutil.FileNode("12", "scripts/build.sh"),
	}

	return testutil.NewFakeGraph("p", nodes, edges)
}

func fetchAll(t *testing.T, g *testutil.FakeGraph, maxRows int) observation.EvidenceQueryResult {
	t.Helper()

	_, p := setup(g, maxRows)
	ref := freeze(t, p)

	kinds := make([]string, 0, len(ref.Schema.EdgeTypes))
	for _, e := range ref.Schema.EdgeTypes {
		kinds = append(kinds, e.Type)
	}

	res, err := p.FetchEdges(t.Context(), ref, kinds)
	if err != nil {
		t.Fatalf("fetch edges: %v", err)
	}

	return res
}

// evFetch fetches the edges of the given kinds from a frozen graph.
func evFetch(t *testing.T, p *observation.CbmProvider, ref *observation.GraphSnapshotRef, kinds ...string) observation.EvidenceQueryResult {
	t.Helper()

	res, err := p.FetchEdges(t.Context(), ref, kinds)
	if err != nil {
		t.Fatalf("fetch edges: %v", err)
	}

	return res
}

// evLastEdge gives the last edge of the result that keep accepts, or nil.
func evLastEdge(res *observation.EvidenceQueryResult, keep func(*observation.EvidenceEdge) bool) *observation.EvidenceEdge {
	var found *observation.EvidenceEdge

	for _, e := range res.Edges {
		if keep(e) {
			found = e
		}
	}

	return found
}

// evDiagnostics gives the diagnostics of the result with the given code.
func evDiagnostics(res *observation.EvidenceQueryResult, code string) []diag.Diagnostic {
	var found []diag.Diagnostic

	for i := range res.Diagnostics {
		if res.Diagnostics[i].Code == code {
			found = append(found, res.Diagnostics[i])
		}
	}

	return found
}

func evQueryMatches(g *testutil.FakeGraph, match func(string) bool) bool {
	return slices.ContainsFunc(g.Queries, match)
}

func evIsKanikoFact(f *observation.EvidenceEdge) bool {
	return f.Kind == observation.KindUnsupported && f.NativeKind == "PROVENANCE" && f.Properties["builder"] == "kaniko"
}

func evRequireKanikoFact(t *testing.T, res *observation.EvidenceQueryResult) {
	t.Helper()

	obsEqual(t, "unsupported facts", len(res.Unsupported), 2)

	first := res.Unsupported[0]
	if !evIsKanikoFact(first) {
		// The order is (nativeKind, from QN, to QN, line, id): scripts.build comes first.
		first = res.Unsupported[1]
	}

	obsRequire(t, evIsKanikoFact(first), fmt.Sprintf("unsupported fact = %+v", first))
	obsRequire(t, first.SourceSpan != nil, fmt.Sprintf("unsupported fact has no source span: %+v", first))
	obsEqual(t, "unsupported fact path", first.SourceSpan.Path, "scripts/deploy.sh")
	obsEqual(t, "unsupported fact line", first.SourceSpan.Line, 6)
	obsEqual(t, "unsupported target", res.Nodes[first.To].QualifiedName, "__image__registry.example.com/payments/api")
}

func evRequireUnmappedProvenance(t *testing.T, res *observation.EvidenceQueryResult) {
	t.Helper()

	obsEqual(t, "unmapped PROVENANCE", res.UnmappedNativeEdges["PROVENANCE"], 2)
	obsEqual(t, "unmapped native kinds", len(res.UnmappedNativeEdges), 1)

	warnings := evDiagnostics(res, diag.OBS016)
	obsRequire(t, len(warnings) > 0, fmt.Sprintf("diagnostics = %+v", res.Diagnostics))

	warning := warnings[len(warnings)-1]
	obsEqual(t, "warning severity", warning.Severity, diag.SeverityWarning)
	obsContains(t, "warning message", warning.Message, "PROVENANCE")
	obsContains(t, "warning message", warning.Message, "2 edges")
}

func evRequireUnsupportedOutsideEdges(t *testing.T, res *observation.EvidenceQueryResult) {
	t.Helper()

	for _, e := range res.Edges {
		if e.NativeKind == "PROVENANCE" {
			t.Fatalf("unsupported edge in Edges: %+v", e)
		}
	}
}

// evRequireUnboundImage checks the image endpoint that has no binding: it is
// an unbound entity that keeps its location.
func evRequireUnboundImage(t *testing.T, res *observation.EvidenceQueryResult) {
	t.Helper()

	wantID := observation.ImageSynthID("registry.example.com/payments/api")
	i := slices.IndexFunc(res.Entities, func(n observation.ObservedNode) bool { return n.ObservedID == wantID })
	obsRequire(t, i >= 0, "the image entity is missing")

	image := res.Entities[i]
	obsEqual(t, "image resolution", image.Resolution, observation.ResolutionUnbound)
	obsEqual(t, "image file path", image.FilePath, "k8s/prod/deployment.yaml")
	obsEqual(t, "image start line", image.StartLine, 12)
}

func evUnknownNativeEdgeAndUnboundImage(t *testing.T) {
	_, p := setup(a01Graph(), 0)
	ref := freeze(t, p)
	generation := ref.GraphGeneration

	res := evFetch(t, p, ref, "USAGE", "MENTIONS")

	// The generation digest is not changed by fetching the unsupported edges.
	obsEqual(t, "generation", ref.GraphGeneration, generation)

	if err := p.VerifyFrozen(t.Context(), ref); err != nil {
		t.Fatalf("the graph generation changed: %v", err)
	}

	evRequireKanikoFact(t, &res)
	evRequireUnmappedProvenance(t, &res)
	evRequireUnsupportedOutsideEdges(t, &res)
	evRequireUnboundImage(t, &res)
}

func evUnmappedEdgesPaging(t *testing.T) {
	g := a01Graph()
	third := testutil.InfraNode(&testutil.InfraNodeSpec{ID: "8", Label: "Module", QN: "scripts.test", Path: "scripts/test.sh"})
	image := g.Edges[0].To

	g.Nodes = append(g.Nodes, third, testutil.FileNode("13", "scripts/test.sh"))
	g.Edges = append(g.Edges, testutil.NewEdge(&third, image, "PROVENANCE", map[string]string{"line": "9"}))
	g.PageRows = 1

	// Three unmapped rows and a page of two: the part is divided by source file.
	res := fetchAll(t, g, 2)

	obsEqual(t, "unsupported facts", len(res.Unsupported), 3)
	obsEqual(t, "unmapped PROVENANCE", res.UnmappedNativeEdges["PROVENANCE"], 3)
}

func evRowCountMismatch(t *testing.T) {
	g := a01Graph()
	g.NoCursor = true
	g.PageRows = 1

	_, p := setup(g, 0)
	ref := freeze(t, p)

	_, err := p.FetchEdges(t.Context(), ref, nil)
	wantDiag(t, err, "CO-OBS-010", diag.AdapterFailure)
}

func evUnmappedTypesFetchedUnasked(t *testing.T) {
	_, p := setup(smallGraph(), 0)
	ref := freeze(t, p)

	res := evFetch(t, p, ref, "IMPORTS")

	obsEqual(t, "unsupported facts", len(res.Unsupported), 1)
	obsEqual(t, "unsupported native kind", res.Unsupported[0].NativeKind, "HAS_BRANCH")
}

func TestFetchEdgesKeepsUnmappedNativeEdgesAsUnsupportedFacts(t *testing.T) {
	t.Run("A01 an unknown native edge and an unbound image endpoint", evUnknownNativeEdgeAndUnboundImage)
	t.Run("fetches unmapped edges with paging and checks the row count", evUnmappedEdgesPaging)
	t.Run("a row count that does not agree is CO-OBS-010", evRowCountMismatch)
	t.Run("unmapped native types are fetched although no kind asks for them", evUnmappedTypesFetchedUnasked)
}

func TestFetchEdgesReadsPropertiesThatCbmCannotQuery(t *testing.T) {
	g := a01Graph()
	res := fetchAll(t, g, 0)

	mention := evLastEdge(&res, func(e *observation.EvidenceEdge) bool { return e.NativeKind == "MENTIONS" })
	obsRequire(t, mention != nil, "no MENTIONS edge")
	obsEqual(t, "mention kind", mention.Kind, observation.KindMentions)
	obsEqual(t, "mention count", mention.Properties["count"], "3")
	obsEqual(t, "mention line", mention.Properties["line"], "4")

	for _, q := range g.Queries {
		if strings.Contains(q, "r.count") {
			t.Fatalf("query reads r.count: %s", q)
		}
	}

	obsRequire(t, evQueryMatches(g, func(q string) bool { return strings.Contains(q, "properties(r)") }), "no query reads properties(r)")
}

func evReadsTargetKindOutsideUsage(q string) bool {
	return strings.Contains(q, "b.kind") && !strings.Contains(q, "r:USAGE")
}

func TestFetchEdgesReadsTheTargetKindOnlyWhereARuleNeedsIt(t *testing.T) {
	g := a01Graph()
	res := fetchAll(t, g, 0)

	secret := evLastEdge(&res, func(e *observation.EvidenceEdge) bool {
		return e.NativeKind == "USAGE" && e.Properties["ref"] == "env"
	})
	obsRequire(t, secret != nil, "no secret reference")
	obsEqual(t, "secret kind", secret.Kind, observation.KindReferencesSecret)
	obsEqual(t, "secret target kind facet", secret.Facets["targetKind"], "Secret")
	obsEqual(t, "secret target node kind", res.Nodes[secret.To].Kind, "Secret")

	i := slices.IndexFunc(g.Queries, evReadsTargetKindOutsideUsage)
	obsRequire(t, i < 0, "a query that no rule needs reads the target kind")
}

// evSupersedesGraph has two decisions, the newer one superseding the older
// one, and a resource node with an edge that carries the OVERRIDE type.
func evSupersedesGraph() *testutil.FakeGraph {
	older := testutil.InfraNode(&testutil.InfraNodeSpec{
		ID: "1", Label: "ADR", QN: "docs.adr.0001.__adr__", Path: "docs/adr/0001-use-self-hosted-postgres.md",
		Props: map[string]string{
			"adr_id": "ADR-1", "title": "Use self-hosted Postgres", "status": "superseded", "status_text": "Superseded by [0002](0002-use-managed-postgres.md)",
			"date": "2025-01-10", "superseded_by": "0002-use-managed-postgres.md", "docstring": "do not keep me",
		},
	})
	newer := testutil.InfraNode(&testutil.InfraNodeSpec{
		ID: "2", Label: "ADR", QN: "docs.adr.0002.__adr__", Path: "docs/adr/0002-use-managed-postgres.md",
		Props: map[string]string{
			"adr_id": "ADR-2", "title": "Use managed Postgres", "status": "accepted", "status_text": "Accepted", "date": "2025-06-01",
		},
	})
	deployment := testutil.ResourceNode(&testutil.ResourceNodeSpec{ID: "3", Path: "k8s/prod/deployment.yaml", Group: "apps", Kind: "Deployment", Namespace: "payments", Name: "api"})

	edges := []testutil.FakeEdge{
		testutil.NewEdge(&newer, &older, "SUPERSEDES", map[string]string{"via": "markdown", "syntax": "supersedes", "tier": "exact", "line": "7", "count": "1"}),
		testutil.NewEdge(&deployment, &deployment, "OVERRIDE", map[string]string{"via": "patch"}),
	}

	return testutil.NewFakeGraph("p", []testutil.FakeNode{older, newer, deployment}, edges)
}

func evRequireSupersededProperties(t *testing.T, res *observation.EvidenceQueryResult) {
	t.Helper()

	supersedes := res.Edges[1]
	if supersedes.NativeKind != "SUPERSEDES" || supersedes.Kind != observation.KindSupersedes {
		supersedes = res.Edges[0]
	}

	// The direction is new to old.
	obsEqual(t, "supersedes from", res.Nodes[supersedes.From].Properties["adr_id"], "ADR-2")
	obsEqual(t, "supersedes to", res.Nodes[supersedes.To].Properties["adr_id"], "ADR-1")

	to := res.Nodes[supersedes.To]
	obsEqual(t, "superseded_by", to.Properties["superseded_by"], "0002-use-managed-postgres.md")
	obsEqual(t, "status_text", to.Properties["status_text"], "Superseded by [0002](0002-use-managed-postgres.md)")

	_, kept := to.Properties["docstring"]
	obsRequire(t, !kept, fmt.Sprintf("an unrelated property was kept: %v", to.Properties))
}

func evRequireDecisionEntities(t *testing.T, res *observation.EvidenceQueryResult) {
	t.Helper()

	// The decision entity is identified by its file path, not by adr_id.
	ids := make([]string, 0, len(res.Entities))
	for i := range res.Entities {
		ids = append(ids, res.Entities[i].ObservedID)
	}

	want := []string{
		observation.ADRSynthID("docs/adr/0001-use-self-hosted-postgres.md"),
		observation.ADRSynthID("docs/adr/0002-use-managed-postgres.md"),
	}
	if !slices.Equal(ids, want) {
		t.Fatalf("entities = %v, want %v", ids, want)
	}
}

func TestFetchEdgesKeepsNodePropertiesVerbatim(t *testing.T) {
	res := fetchAll(t, evSupersedesGraph(), 0)

	obsEqual(t, "edges", len(res.Edges), 2)
	evRequireSupersededProperties(t, &res)

	// Resource nodes keep obj_key.
	obsEqual(t, "obj_key", res.Nodes["cbm:p:3"].Properties["obj_key"], "apps/Deployment/payments/api")

	evRequireDecisionEntities(t, &res)
}

func TestFetchEdgesAmbiguousFactsGiveADiagnostic(t *testing.T) {
	deployment := testutil.ResourceNode(&testutil.ResourceNodeSpec{ID: "1", Path: "k8s/prod/deployment.yaml", Group: "apps", Kind: "Deployment", Namespace: "payments", Name: "api"})
	target := testutil.ResourceNode(&testutil.ResourceNodeSpec{ID: "2", Path: "k8s/prod/secret.yaml", Group: "core", Kind: "Secret", Namespace: "payments", Name: "s"})
	edges := []testutil.FakeEdge{
		testutil.NewEdge(&deployment, &target, "USAGE", map[string]string{"ref": "projected"}),
		testutil.NewEdge(&deployment, &target, "DEPENDS_ON", map[string]string{"tool": "x"}),
	}

	res := fetchAll(t, testutil.NewFakeGraph("p", []testutil.FakeNode{deployment, target}, edges), 0)

	for _, e := range res.Edges {
		obsEqual(t, "edge kind", e.Kind, observation.KindAmbiguous)
		obsEqual(t, "edge resolution", e.Resolution, observation.ResolutionAmbiguous)
	}

	ambiguity := evDiagnostics(&res, diag.OBS019)
	obsRequire(t, len(ambiguity) == 2, fmt.Sprintf("diagnostics = %+v", res.Diagnostics))

	messages := ambiguity[0].Message + ambiguity[1].Message
	obsContains(t, "ambiguity messages", messages, "USAGE")
	obsContains(t, "ambiguity messages", messages, "DEPENDS_ON")
}

func evDiagramGraph() *testutil.FakeGraph {
	diagram := testutil.DiagramNode(&testutil.DiagramNodeSpec{ID: "1", Path: "docs/arch.md", Section: "Containers", Ordinal: 2, Kind: "flowchart", Format: "mermaid"})
	sequence := testutil.DiagramNode(&testutil.DiagramNodeSpec{ID: "2", Path: "docs/arch.md", Section: "Containers", Ordinal: 1, Kind: "sequence", Format: "mermaid"})
	web := testutil.DiagramElementLabeled(&testutil.DiagramElementSpec{ID: "3", Diagram: &diagram, ElementID: "web", ElementKind: "node", Label: "Web App"})
	orders := testutil.DiagramElementNode(&testutil.DiagramElementSpec{ID: "4", Diagram: &diagram, ElementID: "orders", ElementKind: "node"})
	lonely := testutil.DiagramElementLabeled(&testutil.DiagramElementSpec{ID: "5", Diagram: &diagram, ElementID: "cache", ElementKind: "node", Label: "Cache"})
	edges := []testutil.FakeEdge{testutil.DiagramArrowEdge(&testutil.DiagramEdgeSpec{Tail: &web, Head: &orders, Label: "HTTPS", Style: "arrow", Line: 9})}

	return testutil.NewFakeGraph("p", []testutil.FakeNode{diagram, sequence, web, orders, lonely}, edges)
}

func evRequireDiagramBlocks(t *testing.T, res *observation.EvidenceQueryResult) {
	t.Helper()

	// No arrow ends at a Diagram node: the adapter fetches the blocks itself, with kind and format.
	block, ok := res.Nodes["cbm:p:1"]
	obsRequire(t, ok, fmt.Sprintf("diagram block = %+v", block))
	obsEqual(t, "block label", block.Label, observation.LabelDiagram)
	obsEqual(t, "block diagram_kind", block.Properties["diagram_kind"], "flowchart")
	obsEqual(t, "block format", block.Properties["format"], "mermaid")

	obsEqual(t, "second block diagram_kind", res.Nodes["cbm:p:2"].Properties["diagram_kind"], "sequence")
}

func evRequireElementLabels(t *testing.T, res *observation.EvidenceQueryResult) {
	t.Helper()

	// The label text is the provider `name`; the node ID is the name of a node without a label.
	obsEqual(t, "label of web", res.Nodes["cbm:p:3"].Properties["name"], "Web App")
	obsEqual(t, "name of orders", res.Nodes["cbm:p:4"].Properties["name"], "orders")

	// An element that no arrow touches is still evidence.
	cache, kept := res.Nodes["cbm:p:5"]
	obsRequire(t, kept, "the element without an arrow is missing")
	obsEqual(t, "cache element_id", cache.Properties["element_id"], "cache")
	obsEqual(t, "cache name", cache.Properties["name"], "Cache")
}

func evRequireNoDiagramNodes(t *testing.T, res *observation.EvidenceQueryResult) {
	t.Helper()

	for id := range res.Nodes {
		label := res.Nodes[id].Label
		if label == observation.LabelDiagram || label == observation.LabelDiagramElement {
			t.Fatalf("node %s has the label %s", id, label)
		}
	}
}

func TestFetchEdgesKeepsDiagramBlocksAndElementLabels(t *testing.T) {
	res := fetchAll(t, evDiagramGraph(), 0)

	evRequireDiagramBlocks(t, &res)
	evRequireElementLabels(t, &res)

	// A graph without diagram elements fetches no diagram nodes.
	plain := fetchAll(t, a01Graph(), 0)
	evRequireNoDiagramNodes(t, &plain)
}

// evLoneDecisionGraph has a decision node that no edge touches, next to a
// file node with a DEFINES edge.
func evLoneDecisionGraph() (graph *testutil.FakeGraph, props map[string]string) {
	lone := testutil.ADRNode("1", "docs/adr/0009-lone.md", map[string]string{
		"adr_id": "ADR-9", "title": "ADR-0009: Lone", "status": "superseded", "status_text": "Superseded",
		"date": "2026-01-01", "deciders": "Ada, Bob", "superseded_by": "0010-next.md",
	})
	other := testutil.ADRNode("2", "docs/adr/0010-next.md", map[string]string{"adr_id": "ADR-10", "status": "accepted"})
	file := testutil.FileNode("3", "docs/adr/0009-lone.md")
	edge := testutil.NewEdge(&file, &file, "DEFINES", nil)

	return testutil.NewFakeGraph("p", []testutil.FakeNode{lone, other, file}, []testutil.FakeEdge{edge}), lone.Props
}

func TestFetchEdgesReadsDecisionNodesThatNoEdgeTouches(t *testing.T) {
	g, props := evLoneDecisionGraph()
	_, p := setup(g, 0)
	ref := freeze(t, p)

	without := evFetch(t, p, ref, "DEFINES")
	_, found := without.Nodes["cbm:p:1"]
	obsRequire(t, !found, fmt.Sprintf("a fetch that does not ask for SUPERSEDES collected a decision node: %v", without.Nodes))

	with := evFetch(t, p, ref, "DEFINES", "SUPERSEDES")

	node, found := with.Nodes["cbm:p:1"]
	obsRequire(t, found, "the decision node is missing")
	obsEqual(t, "decision label", node.Label, "ADR")
	obsEqual(t, "decision file path", node.FilePath, "docs/adr/0009-lone.md")
	obsEqual(t, "decision start line", node.StartLine, 1)

	for key, want := range props {
		obsEqual(t, "property "+key, node.Properties[key], want)
	}

	_, found = with.Nodes["cbm:p:2"]
	obsRequire(t, found, "the second decision node is missing")
}

func evA01MappedOnlyGraph() *testutil.FakeGraph {
	g := a01Graph()
	kept := make([]testutil.FakeEdge, 0, len(g.Edges))

	for _, e := range g.Edges {
		if e.Type != "PROVENANCE" {
			kept = append(kept, e)
		}
	}

	g.Edges = kept

	return g
}

func evRequireNoProvenanceQueries(t *testing.T, g *testutil.FakeGraph) {
	t.Helper()

	if evQueryMatches(g, func(q string) bool { return strings.Contains(q, "PROVENANCE") }) {
		t.Fatalf("unexpected PROVENANCE query in %v", g.Queries)
	}
}

func evMappedOnlySkipsUnmapped(t *testing.T) {
	_, defaultProvider := setup(a01Graph(), 0)
	defaultRef := freeze(t, defaultProvider)
	wantDefault := evFetch(t, defaultProvider, defaultRef, "USAGE", "MENTIONS")
	evRequireUnmappedProvenance(t, &wantDefault)

	_, baseProvider := setup(evA01MappedOnlyGraph(), 0)
	baseRef := freeze(t, baseProvider)
	wantBase := evFetch(t, baseProvider, baseRef, "USAGE", "MENTIONS")

	mappedGraph := a01Graph()
	_, mappedProvider := setup(mappedGraph, 0)
	mappedRef := freeze(t, mappedProvider)

	got, err := mappedProvider.FetchEdgesWithOptions(
		t.Context(),
		mappedRef,
		[]string{"USAGE", "MENTIONS", "PROVENANCE"},
		observation.FetchOptions{MappedOnly: true},
	)
	if err != nil {
		t.Fatalf("fetch mapped only: %v", err)
	}

	evRequireNoProvenanceQueries(t, mappedGraph)
	obsEqual(t, "unsupported facts", len(got.Unsupported), 0)
	obsEqual(t, "unmapped native edges", len(got.UnmappedNativeEdges), 0)
	obsEqual(t, "CO-OBS-016 warnings", len(evDiagnostics(&got, diag.OBS016)), 0)
	obsDeepEqual(t, "mapped nodes", got.Nodes, wantBase.Nodes)
	obsDeepEqual(t, "mapped edges", got.Edges, wantDefault.Edges)
}

func evMappedOnlyWithUnmappedRequest(t *testing.T) {
	g := a01Graph()
	_, p := setup(g, 0)
	ref := freeze(t, p)

	got, err := p.FetchEdgesWithOptions(t.Context(), ref, []string{"PROVENANCE"}, observation.FetchOptions{MappedOnly: true})
	if err != nil {
		t.Fatalf("fetch mapped only: %v", err)
	}

	evRequireNoProvenanceQueries(t, g)
	obsEqual(t, "edges", len(got.Edges), 0)
	obsEqual(t, "unsupported facts", len(got.Unsupported), 0)
	obsEqual(t, "unmapped native edges", len(got.UnmappedNativeEdges), 0)
	obsEqual(t, "CO-OBS-016 warnings", len(evDiagnostics(&got, diag.OBS016)), 0)
}

func TestFetchEdgesWithOptionsMappedOnly(t *testing.T) {
	t.Run("skips unmapped queries and matches mapped baseline", evMappedOnlySkipsUnmapped)
	t.Run("returns empty result when only unmapped types are requested", evMappedOnlyWithUnmappedRequest)
}

func evPathPrefixGraph() *testutil.FakeGraph {
	fileA := testutil.FileNode("1", "pkg/a/file.go")
	fileSub1 := testutil.FileNode("2", "pkg/a/sub/one.go")
	fileSub2 := testutil.FileNode("3", "pkg/a/sub/two.go")
	fileB := testutil.FileNode("4", "pkg/b.go")
	fileC := testutil.FileNode("5", "pkg/c.go")
	fnA := testutil.InfraNode(&testutil.InfraNodeSpec{ID: "20", Label: "Function", QN: "pkg.a.fnA", Path: "pkg/a/file.go"})
	fnSub1 := testutil.InfraNode(&testutil.InfraNodeSpec{ID: "21", Label: "Function", QN: "pkg.a.sub.fn1", Path: "pkg/a/sub/one.go"})
	fnSub2 := testutil.InfraNode(&testutil.InfraNodeSpec{ID: "22", Label: "Function", QN: "pkg.a.sub.fn2", Path: "pkg/a/sub/two.go"})
	fnB := testutil.InfraNode(&testutil.InfraNodeSpec{ID: "23", Label: "Function", QN: "pkg.b.fnB", Path: "pkg/b.go"})
	fnC := testutil.InfraNode(&testutil.InfraNodeSpec{ID: "24", Label: "Function", QN: "pkg.c.fnC", Path: "pkg/c.go"})
	deployment := testutil.ResourceNode(&testutil.ResourceNodeSpec{ID: "10", Path: "k8s/prod/deployment.yaml", Group: "apps", Kind: "Deployment", Namespace: "payments", Name: "api"})
	image := testutil.ImageNode("30", "registry.example.com/payments/api")
	section := testutil.InfraNode(&testutil.InfraNodeSpec{ID: "12", Label: "Section", QN: "docs.a.intro", Path: "docs/a.md"})
	docsB := testutil.FileNode("13", "docs/b.md")
	module := testutil.InfraNode(&testutil.InfraNodeSpec{ID: "14", Label: "Module", QN: "scripts.deploy", Path: "scripts/deploy.sh"})

	nodes := []testutil.FakeNode{
		fileA, fileSub1, fileSub2, fileB, fileC,
		fnA, fnSub1, fnSub2, fnB, fnC,
		deployment, image, section, docsB, module,
		testutil.FileNode("11", "k8s/prod/deployment.yaml"),
		testutil.FileNode("15", "scripts/deploy.sh"),
	}

	edges := []testutil.FakeEdge{
		testutil.NewEdge(&fnA, &fnB, "CALLS", nil),
		testutil.NewEdge(&fnSub1, &fnB, "CALLS", nil),
		testutil.NewEdge(&fnSub2, &fnB, "CALLS", nil),
		testutil.NewEdge(&fnB, &fnC, "CALLS", nil),
		testutil.NewEdge(&fnC, &fnA, "CALLS", nil),
		testutil.NewEdge(&fileA, &fileB, "IMPORTS", nil),
		testutil.NewEdge(&fileSub1, &fileB, "IMPORTS", nil),
		testutil.NewEdge(&fileB, &fileC, "IMPORTS", nil),
		testutil.NewEdge(&fileC, &fileA, "IMPORTS", nil),
		testutil.NewEdge(&fileA, &fnA, "DEFINES", nil),
		testutil.NewEdge(&fileC, &fnC, "DEFINES", nil),
		testutil.NewEdge(&fileB, &fnB, "DEFINES_METHOD", nil),
		testutil.NewEdge(&fileC, &fnC, "DEFINES_METHOD", nil),
		testutil.NewEdge(&deployment, &image, "USAGE", map[string]string{"ref": "image", "container": "api", "image": "registry.example.com/payments/api:1.2.0", "line": "12"}),
		testutil.NewEdge(&section, &docsB, "MENTIONS", map[string]string{"syntax": "link", "count": "1", "line": "4", "via": "markdown", "tier": "exact"}),
		testutil.NewEdge(&module, &image, "PROVENANCE", map[string]string{"line": "6"}),
	}

	return testutil.NewFakeGraph("p", nodes, edges)
}

func evDirtyPathPrefixes() []string {
	return []string{"./pkg/a/", "pkg/a/sub/", "pkg/a/file.go", "pkg/b.go", "pkg/b.go"}
}

func evIsScopedEdgeQuery(q string) bool {
	return strings.Contains(q, ":CALLS]") ||
		strings.Contains(q, ":IMPORTS]") ||
		strings.Contains(q, ":DEFINES]") ||
		strings.Contains(q, ":DEFINES_METHOD]")
}

func evIsUnscopedEdgeQuery(q string) bool {
	return strings.Contains(q, ":USAGE]") ||
		strings.Contains(q, ":MENTIONS]") ||
		strings.Contains(q, ":PROVENANCE]")
}

func evRequireDisjointPrefixQueries(t *testing.T, queries []string) {
	t.Helper()

	seenCounts := map[string]bool{}

	for _, q := range queries {
		if strings.Contains(q, "RETURN count(r)") {
			obsRequire(t, !seenCounts[q], "duplicate count query: "+q)
			seenCounts[q] = true
		}

		if evIsScopedEdgeQuery(q) && !strings.Contains(q, "RETURN count(r)") {
			hasDisjoint := strings.Contains(q, "WHERE a.file_path STARTS WITH 'pkg/a/'") ||
				strings.Contains(q, "WHERE a.file_path = 'pkg/b.go'")
			obsRequire(t, hasDisjoint, "scoped code query missing normalized prefix: "+q)
			obsRequire(t, !strings.Contains(q, "./pkg/a/"), "query kept dirty ./ prefix: "+q)
			obsRequire(t, !strings.Contains(q, "pkg/a/sub/"), "query kept redundant dir prefix: "+q)
			obsRequire(t, !strings.Contains(q, "pkg/a/file.go"), "query kept redundant file prefix: "+q)
		}

		if evIsUnscopedEdgeQuery(q) {
			obsRequire(t, !strings.Contains(q, "WHERE a.file_path"), "unscoped edge query restricted by path: "+q)
		}
	}
}

func evEdgeCountByNative(edges []*observation.EvidenceEdge, nativeKind string) int {
	count := 0

	for _, e := range edges {
		if e.NativeKind == nativeKind {
			count++
		}
	}

	return count
}

func evIsScopedNativeKind(kind string) bool {
	return slices.Contains([]string{"CALLS", "IMPORTS", "DEFINES", "DEFINES_METHOD"}, kind)
}

func evSetupPrefixed(g *testutil.FakeGraph, maxRows int) *observation.CbmProvider {
	client := observation.NewFakeClient(g.Handler, "")

	return observation.NewCbmProvider(observation.CbmProviderOptions{
		Client:            client,
		ExecutableVersion: "0.12.1",
		MaxRows:           maxRows,
		PrefixMinRows:     1,
	})
}

func evPathPrefixesNormalizeAndScope(t *testing.T) {
	g := evPathPrefixGraph()
	p := evSetupPrefixed(g, 0)
	ref := freeze(t, p)

	kinds := []string{"CALLS", "IMPORTS", "DEFINES", "DEFINES_METHOD", "USAGE", "MENTIONS", "PROVENANCE"}

	res, err := p.FetchEdgesWithOptions(t.Context(), ref, kinds, observation.FetchOptions{PathPrefixes: evDirtyPathPrefixes()})
	if err != nil {
		t.Fatalf("fetch with path prefixes: %v", err)
	}

	evRequireDisjointPrefixQueries(t, g.Queries)
	obsEqual(t, "CALLS edges", evEdgeCountByNative(res.Edges, "CALLS"), 4)
	obsEqual(t, "IMPORTS edges", evEdgeCountByNative(res.Edges, "IMPORTS"), 3)
	obsEqual(t, "DEFINES edges", evEdgeCountByNative(res.Edges, "DEFINES"), 1)
	obsEqual(t, "DEFINES_METHOD edges", evEdgeCountByNative(res.Edges, "DEFINES_METHOD"), 1)
	obsEqual(t, "USAGE edges", evEdgeCountByNative(res.Edges, "USAGE"), 1)
	obsEqual(t, "MENTIONS edges", evEdgeCountByNative(res.Edges, "MENTIONS"), 1)
	obsEqual(t, "PROVENANCE unsupported", len(res.Unsupported), 1)

	for _, e := range res.Edges {
		if evIsScopedNativeKind(e.NativeKind) {
			obsRequire(t, res.Nodes[e.From].FilePath != "pkg/c.go", fmt.Sprintf("excluded file edge leaked: %+v", e))
		}
	}
}

func evPathPrefixesDivideDirectory(t *testing.T) {
	g := evPathPrefixGraph()
	p := evSetupPrefixed(g, 2)
	ref := freeze(t, p)

	res, err := p.FetchEdgesWithOptions(t.Context(), ref, []string{"CALLS"}, observation.FetchOptions{
		MappedOnly:   true,
		PathPrefixes: evDirtyPathPrefixes(),
	})
	if err != nil {
		t.Fatalf("fetch divided prefixes: %v", err)
	}

	obsEqual(t, "divided CALLS edges", evEdgeCountByNative(res.Edges, "CALLS"), 4)
	obsRequire(t, evQueryMatches(g, func(q string) bool {
		return strings.Contains(q, "WHERE a.file_path = 'pkg/a/file.go'")
	}), "expected divide query for pkg/a/file.go")
	obsRequire(t, evQueryMatches(g, func(q string) bool {
		return strings.Contains(q, "WHERE a.file_path STARTS WITH 'pkg/a/sub/'")
	}), "expected divide query for pkg/a/sub/")
}

func evPathPrefixesRowCountChecks(t *testing.T) {
	mismatchGraph := evPathPrefixGraph()
	mismatchGraph.NoCursor = true
	mismatchGraph.PageRows = 1

	mismatchProvider := evSetupPrefixed(mismatchGraph, 0)
	mismatchRef := freeze(t, mismatchProvider)

	_, err := mismatchProvider.FetchEdgesWithOptions(t.Context(), mismatchRef, []string{"CALLS"}, observation.FetchOptions{
		MappedOnly:   true,
		PathPrefixes: []string{"pkg/a/"},
	})
	wantDiag(t, err, "CO-OBS-010", diag.AdapterFailure)

	overflowGraph := evPathPrefixGraph()
	overflowGraph.Edges = append(overflowGraph.Edges, testutil.NewEdge(&overflowGraph.Nodes[5], &overflowGraph.Nodes[9], "CALLS", nil))

	overflowProvider := evSetupPrefixed(overflowGraph, 1)
	overflowRef := freeze(t, overflowProvider)

	_, err = overflowProvider.FetchEdgesWithOptions(t.Context(), overflowRef, []string{"CALLS"}, observation.FetchOptions{
		MappedOnly:   true,
		PathPrefixes: []string{"pkg/a/file.go"},
	})
	wantDiag(t, err, "CO-OBS-010", diag.AdapterFailure)
}

func evPathPrefixesBelowThresholdUsesUnscoped(t *testing.T) {
	g := evPathPrefixGraph()
	_, p := setup(g, 0)
	ref := freeze(t, p)

	res, err := p.FetchEdgesWithOptions(t.Context(), ref, []string{"CALLS"}, observation.FetchOptions{
		MappedOnly:   true,
		PathPrefixes: []string{"pkg/a/"},
	})
	if err != nil {
		t.Fatalf("fetch below threshold: %v", err)
	}

	obsEqual(t, "CALLS edges", evEdgeCountByNative(res.Edges, "CALLS"), 5)
	obsRequire(t, !evQueryMatches(g, func(q string) bool { return strings.Contains(q, "WHERE a.file_path") }),
		fmt.Sprintf("expected unscoped query below default PrefixMinRows: %v", g.Queries))
}

func evPathPrefixesUnquotableFallsBackToUnscoped(t *testing.T) {
	g := evPathPrefixGraph()
	p := evSetupPrefixed(g, 0)
	ref := freeze(t, p)

	res, err := p.FetchEdgesWithOptions(t.Context(), ref, []string{"CALLS"}, observation.FetchOptions{
		MappedOnly:   true,
		PathPrefixes: []string{"pkg/o'reilly/"},
	})
	if err != nil {
		t.Fatalf("fetch with unquotable prefix: %v", err)
	}

	obsEqual(t, "CALLS edges", evEdgeCountByNative(res.Edges, "CALLS"), 5)
	obsRequire(t, !evQueryMatches(g, func(q string) bool { return strings.Contains(q, "WHERE a.file_path") }),
		fmt.Sprintf("expected unscoped query for unquotable prefix: %v", g.Queries))
}

func TestFetchEdgesWithOptionsPathPrefixes(t *testing.T) {
	t.Run("normalizes overlapping prefixes and scopes only code edge types", evPathPrefixesNormalizeAndScope)
	t.Run("divides directory prefix exceeding maxRows", evPathPrefixesDivideDirectory)
	t.Run("preserves CO-OBS-010 row count checks", evPathPrefixesRowCountChecks)
	t.Run("uses single unscoped query below PrefixMinRows", evPathPrefixesBelowThresholdUsesUnscoped)
	t.Run("falls back to unscoped query for unquotable prefix", evPathPrefixesUnquotableFallsBackToUnscoped)
}
