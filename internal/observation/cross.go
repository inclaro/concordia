package observation

import (
	"slices"
	"strings"
)

// CrossNativePrefix starts the native kind of each cross-project edge.
const CrossNativePrefix = "CROSS_"

// idProject gives the project of an observed ID `cbm:<project>:<native id>`.
func idProject(observedID string) string {
	rest, ok := strings.CutPrefix(observedID, "cbm:")
	if !ok {
		return ""
	}

	project, _, _ := strings.Cut(rest, ":")

	return project
}

// ResolveCrossProject points each cross-project edge (native kind CROSS_*) to a
// node of the project that the target belongs to. projects are the names of
// the selected projects, in workspace order. result holds the merged evidence
// of all projects.
//
// A target whose qualified name starts with `<P>.` for a project P is matched
// with the one node of P with the same qualified name without that prefix.
// Else it is matched with the one File node of P for the same file. An edge
// without a match is removed. A target with no project prefix keeps its edge.
// The result is the number of removed edges.
func ResolveCrossProject(result *EvidenceQueryResult, projects []string) int {
	resolver := newCrossResolver(result.Nodes, projects)

	dropped := 0
	kept := result.Edges[:0]

	for _, edge := range result.Edges {
		if resolver.keepEdge(edge, result.Nodes) {
			kept = append(kept, edge)
		} else {
			dropped++
		}
	}

	clear(result.Edges[len(kept):])
	result.Edges = kept

	return dropped
}

type projectIndex struct {
	byQN  map[string][]string
	files map[string][]string
	name  string
}

type crossResolver struct {
	byProject map[string]*projectIndex
	projects  []string
}

type indexedNode struct {
	node *ObservedNode
	id   string
}

type crossCandidate struct {
	target *ObservedNode
	own    string
	rest   string
}

func newCrossResolver(nodes map[string]ObservedNode, projects []string) *crossResolver {
	byProject := make(map[string]*projectIndex, len(projects))

	for i := range projects {
		byProject[projects[i]] = &projectIndex{name: projects[i], byQN: map[string][]string{}, files: map[string][]string{}}
	}

	for id := range nodes {
		idx := byProject[idProject(id)]
		if idx == nil {
			continue
		}

		node := nodes[id]
		idx.addNode(indexedNode{id: id, node: &node})
	}

	return &crossResolver{projects: projects, byProject: byProject}
}

func (idx *projectIndex) addNode(entry indexedNode) {
	idx.byQN[entry.node.QualifiedName] = append(idx.byQN[entry.node.QualifiedName], entry.id)

	if entry.node.Label == "File" && entry.node.FilePath != "" {
		idx.files[entry.node.FilePath] = append(idx.files[entry.node.FilePath], entry.id)
	}
}

func (r *crossResolver) keepEdge(edge *EvidenceEdge, nodes map[string]ObservedNode) bool {
	if !strings.HasPrefix(edge.NativeKind, CrossNativePrefix) {
		return true
	}

	target, ok := nodes[edge.To]
	if !ok {
		return true
	}

	matched, resolved := r.crossTarget(&target)
	if !matched {
		return true
	}

	if resolved == "" {
		return false
	}

	edge.To = resolved

	return true
}

// crossTarget gives matched=false when no project prefix matches the target,
// else the observed ID of the resolved node ("" when there is none).
func (r *crossResolver) crossTarget(target *ObservedNode) (matched bool, resolved string) {
	own := idProject(target.ObservedID)

	for _, proj := range r.projects {
		if proj == own {
			continue
		}

		rest, ok := strings.CutPrefix(target.QualifiedName, proj+".")
		if !ok {
			continue
		}

		return true, r.byProject[proj].matchTarget(crossCandidate{target: target, own: own, rest: rest})
	}

	return false, ""
}

func (idx *projectIndex) matchTarget(cand crossCandidate) string {
	if ids := idx.byQN[cand.rest]; len(ids) == 1 {
		return ids[0]
	}

	if cand.target.FilePath == "" {
		return ""
	}

	raw := strings.TrimPrefix(cand.target.FilePath, "@"+cand.own+"/")
	ids := slices.Concat(idx.files[raw], idx.files["@"+idx.name+"/"+raw])

	if len(ids) == 1 {
		return ids[0]
	}

	return ""
}
