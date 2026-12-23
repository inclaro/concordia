package policy

import (
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/edgekind"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/observation"
)

// Selector resolution.

type nodeIndex struct {
	ids   map[string]struct{}
	nodes []intent.NodeDeclaration
	// deployed are the CALM IDs that a `deployed-in` relationship lists as deployed nodes. Sorted, without duplicates.
	deployed []string
}

type nodeFilter []string

type selectorNodes struct {
	pointer string
	ids     []string
}

type selectorRequest struct {
	sel     rawSelector
	pointer string
	stack   []string
}

type refLookup struct {
	name    string
	pointer string
	stack   []string
}

type edgeKindRef struct {
	token   string
	pointer string
}

// newNodeIndex indexes the nodes of the model and finds the nodes that a `deployed-in` relationship lists. These are
// the subjects of `subject: {deployedIn: true}`.
func newNodeIndex(model *intent.ArchitectureModel) nodeIndex {
	index := nodeIndex{ids: map[string]struct{}{}, nodes: model.Nodes}

	for i := range model.Nodes {
		index.ids[model.Nodes[i].ID] = struct{}{}
	}

	for i := range model.Relationships {
		index.appendDeployed(&model.Relationships[i])
	}

	index.deployed = uniqSorted(index.deployed)

	return index
}

func (idx *nodeIndex) appendDeployed(rel *intent.RelationshipDeclaration) {
	if rel.Kind != intent.RelDeployedIn {
		return
	}

	for _, id := range rel.Targets {
		if _, ok := idx.ids[id]; ok {
			idx.deployed = append(idx.deployed, id)
		}
	}
}

func uniqSorted[T ~string](items []T) []T {
	out := slices.Clone(items)
	slices.SortFunc(out, func(a, b T) int { return canonjson.CompareUTF16(string(a), string(b)) })

	if out == nil {
		return []T{}
	}

	return slices.Compact(out)
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}

	return s
}

func stringsOf(v any) []string {
	list, _ := v.([]any)
	out := make([]string, 0, len(list))

	for _, item := range list {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}

	return out
}

// compiler holds the input of the rules of one policy file.
type compiler struct {
	named map[string]rawSelector
	// checkIDs are the check identifiers that a `require.checkResult` may name: the `check-ids` of the controls and
	// CompileOverrides.KnownCheckIDs.
	checkIDs    map[string]struct{}
	controls    ControlOverrideMap
	diagnostics *[]diag.Diagnostic
	pack        PackRef
	uri         string
	overrides   CompileOverrides
	index       nodeIndex
	caps        ProviderCaps
	// modelFree is set when there is no architecture model (DescribePack): CALM IDs and check IDs are not
	// checked, and a selector that needs the nodes resolves to none.
	modelFree bool
}

func (c *compiler) at(pointer string) diag.Option {
	return diag.WithSource(diag.Source{URI: c.uri, Pointer: pointer})
}

func (c *compiler) knownIDs(ref selectorNodes) *diag.Diagnostic {
	if c.modelFree {
		return nil
	}

	for _, id := range ref.ids {
		if _, ok := c.index.ids[id]; !ok {
			d := diag.New(diag.POL005, diag.Params{idParam: id}, c.at(ref.pointer))

			return &d
		}
	}

	return nil
}

// selectorKeysProblem rejects a selector that resolveSelector cannot resolve to CALM IDs:
// an unknown key, an implicit composition, and a dimension or operator (these are for obligation.applies).
func (c *compiler) selectorKeysProblem(req selectorRequest) *diag.Diagnostic {
	class, problem := classifySelector(req.sel)
	if problem != "" {
		return c.selectorProblem(selectorIssue{detail: problem, pointer: req.pointer})
	}

	if class != classLegacy {
		return c.selectorProblem(selectorIssue{
			detail:  "dimensions and the operators allOf, anyOf and not are only valid in obligation.applies; here use " + strings.Join(selectorKeys, ", "),
			pointer: req.pointer,
		})
	}

	return nil
}

func (c *compiler) selectorAt(sel rawSelector, pointer string) ([]string, *diag.Diagnostic) {
	return c.resolveSelector(selectorRequest{sel: sel, pointer: pointer})
}

func (c *compiler) resolveSelector(req selectorRequest) ([]string, *diag.Diagnostic) {
	if d := c.selectorKeysProblem(req); d != nil {
		return nil, d
	}

	out, d := c.calmNodeIDs(req)
	if d != nil {
		return nil, d
	}

	out = append(out, c.nodeIDsByAttribute(req.sel)...)

	refIDs, d := c.refIDs(req)
	if d != nil {
		return nil, d
	}

	return uniqSorted(append(out, refIDs...)), nil
}

// calmNodeIDs gives the IDs that the `calmNodes` key lists. The IDs must be in the model.
func (c *compiler) calmNodeIDs(req selectorRequest) ([]string, *diag.Diagnostic) {
	nodes, ok := req.sel["calmNodes"]
	if !ok {
		return nil, nil
	}

	ids := stringsOf(nodes)

	return ids, c.knownIDs(selectorNodes{pointer: req.pointer + "/calmNodes", ids: ids})
}

// nodeIDsByAttribute gives the IDs of the nodes that the `nodeTypes` and `tags` keys choose.
func (c *compiler) nodeIDsByAttribute(sel rawSelector) []string {
	var out []string

	if types, ok := sel["nodeTypes"]; ok {
		out = append(out, nodesOfTypes(c.index.nodes, nodeFilter(stringsOf(types)))...)
	}

	if tags, ok := sel["tags"]; ok {
		out = append(out, nodesWithTags(c.index.nodes, nodeFilter(stringsOf(tags)))...)
	}

	return out
}

// refIDs gives the IDs that the named selector of the `ref` key resolves to.
func (c *compiler) refIDs(req selectorRequest) ([]string, *diag.Diagnostic) {
	ref, ok := req.sel["ref"].(string)
	if !ok {
		return nil, nil
	}

	return c.resolveRef(refLookup{name: ref, pointer: req.pointer, stack: req.stack})
}

// nodesOfTypes gives the IDs of the nodes whose node type is one of want, in node order.
func nodesOfTypes(nodes []intent.NodeDeclaration, want nodeFilter) []string {
	var out []string

	for i := range nodes {
		if slices.Contains(want, nodes[i].NodeType) {
			out = append(out, nodes[i].ID)
		}
	}

	return out
}

// nodesWithTags gives the IDs of the nodes that have one of the tags in want, in node order.
func nodesWithTags(nodes []intent.NodeDeclaration, want nodeFilter) []string {
	var out []string

	for i := range nodes {
		if slices.ContainsFunc(nodes[i].Tags, func(t string) bool { return slices.Contains(want, t) }) {
			out = append(out, nodes[i].ID)
		}
	}

	return out
}

// ResolveNodeSelector gives the IDs of the nodes that the selector keys `calmNodes`, `nodeTypes` and `tags` of a
// policy selector choose, with the same semantics: the union of the three. The result is sorted without duplicates
// and never nil. A CALM node ID that the model does not declare matches nothing.
func ResolveNodeSelector(model *intent.ArchitectureModel, calmNodes, nodeTypes, tags []string) []string {
	if model == nil {
		return []string{}
	}

	var out []string

	for i := range model.Nodes {
		if slices.Contains(calmNodes, model.Nodes[i].ID) {
			out = append(out, model.Nodes[i].ID)
		}
	}

	out = append(out, nodesOfTypes(model.Nodes, nodeFilter(nodeTypes))...)
	out = append(out, nodesWithTags(model.Nodes, nodeFilter(tags))...)

	return uniqSorted(out)
}

func (c *compiler) resolveRef(lookup refLookup) ([]string, *diag.Diagnostic) {
	target, d := c.refTarget(lookup)
	if d != nil {
		return nil, d
	}

	next := selectorRequest{
		sel:     target,
		pointer: "/selectors/" + lookup.name,
		stack:   append(slices.Clone(lookup.stack), lookup.name),
	}

	return c.resolveSelector(next)
}

// refTarget gives the named selector that ref points at. An unknown name and a reference cycle give CO-POL-002.
func (c *compiler) refTarget(lookup refLookup) (rawSelector, *diag.Diagnostic) {
	target, ok := c.named[lookup.name]
	if !ok {
		d := diag.New(diag.POL002, diag.Detail("unknown selector reference '"+lookup.name+"'"), c.at(lookup.pointer+"/ref"))

		return nil, &d
	}

	if slices.Contains(lookup.stack, lookup.name) {
		chain := strings.Join(append(slices.Clone(lookup.stack), lookup.name), " -> ")
		d := diag.New(diag.POL002, diag.Detail("selector reference cycle: "+chain), c.at(lookup.pointer+"/ref"))

		return nil, &d
	}

	return target, nil
}

func (c *compiler) resolveEdges(tokens []string, pointer string) ([]observation.CanonicalEdgeKind, *diag.Diagnostic) {
	kinds := make([]observation.CanonicalEdgeKind, 0, len(tokens))

	for _, token := range tokens {
		resolved, ok := edgekind.Resolve(token)
		if !ok {
			return nil, c.edgeKindProblem(edgeKindRef{token: token, pointer: pointer})
		}

		kinds = append(kinds, resolved...)
	}

	return uniqSorted(kinds), nil
}

// edgeKindProblem is the CO-POL-004 diagnostic of an edge kind token that the rule cannot use.
func (c *compiler) edgeKindProblem(ref edgeKindRef) *diag.Diagnostic {
	d := diag.New(diag.POL004, diag.Params{"kind": ref.token}, c.at(ref.pointer))

	return &d
}
