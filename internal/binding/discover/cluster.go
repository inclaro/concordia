package discover

import (
	"path"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/canonjson"
)

// FileLink is an IMPORTS edge between two files.
type FileLink struct{ From, To string }

// crossDirs gives the directories of the two files of a link, when both files are named and in different directories.
func (l FileLink) crossDirs() (from, to string, ok bool) {
	from, to = path.Dir(l.From), path.Dir(l.To)

	return from, to, l.From != "" && l.To != "" && from != to
}

// dirGraph is an undirected graph of directories.
type dirGraph map[string]map[string]struct{}

// connect adds the undirected directory edge of a file link, if both directories are known and distinct.
func (g dirGraph) connect(link FileLink) {
	a, b, ok := link.crossDirs()
	if !ok {
		return
	}

	for _, pair := range [][2]string{{a, b}, {b, a}} {
		if g[pair[0]] == nil {
			g[pair[0]] = map[string]struct{}{}
		}

		g[pair[0]][pair[1]] = struct{}{}
	}
}

// sortedDirs gives the directories of the graph in order.
func (g dirGraph) sortedDirs() []string {
	dirs := make([]string, 0, len(g))
	for d := range g {
		dirs = append(dirs, d)
	}

	slices.SortFunc(dirs, canonjson.CompareUTF16)

	return dirs
}

// clusterPrefixes gives the longest common directory prefix of each connected component of the
// directory import graph, ordered by the smallest directory of the component.
func clusterPrefixes(links []FileLink) []string {
	adj := dirAdjacency(links)
	visited := map[string]bool{}

	var out []string

	for _, start := range adj.sortedDirs() {
		if visited[start] {
			continue
		}

		prefix := dirComponent(start, adj, visited).commonPrefix()
		if prefix == "" || prefix == "." {
			continue
		}

		if !slices.Contains(out, prefix) {
			out = append(out, prefix)
		}
	}

	return out
}

// dirAdjacency gives the undirected directory graph of the links between files of different directories.
func dirAdjacency(links []FileLink) dirGraph {
	adj := dirGraph{}

	for _, l := range links {
		adj.connect(l)
	}

	return adj
}

// directoryComponent contains the directories reachable from one import-graph vertex.
type directoryComponent []string

// dirComponent gives the directories connected to start in adj and marks them visited.
func dirComponent(start string, adj dirGraph, visited map[string]bool) directoryComponent {
	comp, stack := []string{}, []string{start}
	visited[start] = true

	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]

		comp = append(comp, cur)

		for next := range adj[cur] {
			if !visited[next] {
				visited[next] = true

				stack = append(stack, next)
			}
		}
	}

	return comp
}

func (dirs directoryComponent) commonPrefix() string {
	common := pathSegments(strings.Split(dirs[0], "/"))

	for _, d := range dirs[1:] {
		common = common[:common.commonLength(strings.Split(d, "/"))]
	}

	return strings.Join(common, "/")
}

// pathSegments preserves segment boundaries when comparing directory prefixes.
type pathSegments []string

// commonLength gives the length of the common leading segments of two paths.
func (a pathSegments) commonLength(b pathSegments) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}

	return n
}
