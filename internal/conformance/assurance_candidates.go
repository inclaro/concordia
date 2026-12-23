package conformance

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/observation"
)

// candidateName names an endpoint of an edge: a file node by its path, any other node by its qualified name. An
// endpoint that is not among the nodes keeps its observed id.
func candidateName(nodes map[string]observation.ObservedNode, observedID string) string {
	node, ok := nodes[observedID]
	switch {
	case !ok:
		return observedID
	case node.Label == "File" && node.FilePath != "":
		return node.FilePath
	case node.QualifiedName != "":
		return node.QualifiedName
	case node.FilePath != "":
		return node.FilePath
	}

	return observedID
}

// TestCandidatesOf lists the `tests` and `tests-file` facts of the evidence as candidates, sorted by kind, test, and
// tested node, without duplicates. The nodes come from the binding set (an unbound tested node has none).
func TestCandidatesOf(result *observation.EvidenceQueryResult, set *binding.Set) []TestCandidate {
	candidates := []TestCandidate{}

	if result == nil {
		return candidates
	}

	for _, edge := range result.Edges {
		if !isTestCandidateEdge(edge.Kind) {
			continue
		}

		candidates = append(candidates, TestCandidate{
			Kind:   string(edge.Kind),
			Test:   candidateName(result.Nodes, edge.From),
			Tested: candidateName(result.Nodes, edge.To),
			Nodes:  candidateNodesOf(set, edge.To),
		})
	}

	slices.SortFunc(candidates, compareTestCandidates)

	return slices.CompactFunc(candidates, equalTestCandidates)
}

func isTestCandidateEdge(kind observation.CanonicalEdgeKind) bool {
	return kind == observation.KindTests || kind == observation.KindTestsFile
}

func candidateNodesOf(set *binding.Set, observedID string) []string {
	if set == nil {
		return nil
	}

	nodes := slices.Clone(set.ByObserved[observedID])
	slices.SortFunc(nodes, canonjson.CompareUTF16)

	return nodes
}

func compareTestCandidates(a, b TestCandidate) int {
	return cmp.Or(
		canonjson.CompareUTF16(a.Kind, b.Kind), canonjson.CompareUTF16(a.Test, b.Test), canonjson.CompareUTF16(a.Tested, b.Tested),
		slices.Compare(a.Nodes, b.Nodes),
	)
}

func equalTestCandidates(a, b TestCandidate) bool {
	return a.Kind == b.Kind && a.Test == b.Test && a.Tested == b.Tested && slices.Equal(a.Nodes, b.Nodes)
}

// recordCandidates keeps the candidates of the evidence for the rules of the run and for the report. It runs after the
// bindings resolved and before the rules are evaluated.
func (r *assuranceRun) recordCandidates(result *observation.EvidenceQueryResult, set *binding.Set) {
	r.candidates = TestCandidatesOf(result, set)

	if r.report != nil {
		r.report.Candidates = slices.Clone(r.candidates)
	}
}

// candidateDetail names the candidates that suggest a mapping to the subject (every candidate when subject is empty),
// for the detail of an `unknown` check: the user sees that the code graph knows a test association, and that it was not
// used.
func (r *assuranceRun) candidateDetail(subject string) string {
	var lines []string

	for i := range r.candidates {
		candidate := &r.candidates[i]
		if subject == "" || slices.Contains(candidate.Nodes, subject) {
			lines = append(lines, candidate.Text())
		}
	}

	const limit = 3

	if len(lines) == 0 {
		return ""
	}

	shown := lines
	if len(shown) > limit {
		shown = shown[:limit]
	}

	text := "candidate test associations that are not evidence: " + strings.Join(shown, "; ")
	if rest := len(lines) - len(shown); rest > 0 {
		text += fmt.Sprintf("; and %d more", rest)
	}

	return text
}
