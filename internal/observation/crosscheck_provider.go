package observation

import (
	"cmp"
	"slices"
)

// providerResource is a `Resource` node of the provider evidence.
type providerResource struct {
	kind      string
	name      string
	namespace string
	env       string
	ids       []string
}

// providerIndex is the provider evidence in the form that the cross-check queries.
type providerIndex struct {
	byFile map[string][]providerResource
	// usesImage gives, by node id, the container names that have a `uses-image` edge.
	usesImage map[string]map[string]bool
	// selecting is the set of node ids that have a selection edge.
	selecting map[string]bool
	all       []providerResource
}

type indexedProviderNode struct {
	node *ObservedNode
	id   string
}

func newProviderIndex(evidence *EvidenceQueryResult) *providerIndex {
	index := &providerIndex{
		byFile: map[string][]providerResource{}, usesImage: map[string]map[string]bool{}, selecting: map[string]bool{},
	}
	if evidence == nil {
		return index
	}

	for nodeID := range evidence.Nodes {
		node := evidence.Nodes[nodeID]
		index.addNode(indexedProviderNode{id: nodeID, node: &node})
	}

	for _, e := range evidence.Edges {
		index.addEdge(e)
	}

	return index
}

// addNode indexes a provider node that has a parseable object key.
func (p *providerIndex) addNode(entry indexedProviderNode) {
	key, ok := ObjKeyOf(entry.node)
	if !ok {
		return
	}

	parsed, err := ParseObjKey(key)
	if err != nil {
		return
	}

	env := entry.node.Environment
	if env == "unresolved" {
		env = ""
	}

	r := providerResource{
		ids: []string{entry.id, entry.node.ObservedID}, kind: parsed.Kind, name: parsed.Name, namespace: parsed.Namespace,
		env: env,
	}
	p.all = append(p.all, r)
	p.byFile[entry.node.FilePath] = append(p.byFile[entry.node.FilePath], r)
}

func (p *providerIndex) addEdge(edge *EvidenceEdge) {
	if edge == nil {
		return
	}

	if edge.Kind == KindUsesImage {
		container := cmp.Or(edge.Properties["container"], edge.Occurrence)
		if p.usesImage[edge.From] == nil {
			p.usesImage[edge.From] = map[string]bool{}
		}

		p.usesImage[edge.From][container] = true
	}

	if isSelectionEdge(edge) {
		p.selecting[edge.From] = true
	}
}

// isSelectionEdge says whether the provider gives the edge for a selector.
func isSelectionEdge(edge *EvidenceEdge) bool {
	ref := edge.Properties[propRef]

	return ref == propPodSelector || ref == propSelector || edge.Properties[propKind] == propSelector
}

// resources gives the provider nodes of one manifest document in an environment.
func (p *providerIndex) resources(doc *manifestDoc, env string) []providerResource {
	var out []providerResource

	for _, r := range p.byFile[doc.path] {
		if r.matchesDoc(doc) && !r.differsFromEnv(env) {
			out = append(out, r)
		}
	}

	return out
}

func (r *providerResource) matchesDoc(doc *manifestDoc) bool {
	return r.kind == doc.kind && r.name == doc.name
}

// differsFromEnv says whether the resource environment and env are both known and not the same.
func (r *providerResource) differsFromEnv(env string) bool {
	return r.env != "" && env != "" && r.env != env
}

// anyID says whether any node id of the nodes satisfies the predicate.
func anyID(nodes []providerResource, pred func(id string) bool) bool {
	for i := range nodes {
		if slices.ContainsFunc(nodes[i].ids, pred) {
			return true
		}
	}

	return false
}

// isSelected says whether the provider gives a selection edge for any of the nodes.
func (p *providerIndex) isSelected(nodes []providerResource) bool {
	return anyID(nodes, func(id string) bool { return p.selecting[id] })
}

// hasOccurrence says whether any of the nodes has a `uses-image` edge for the container.
func (p *providerIndex) hasOccurrence(nodes []providerResource, container string) bool {
	return anyID(nodes, func(id string) bool { return p.usesImage[id][container] })
}
