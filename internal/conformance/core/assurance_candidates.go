package core

import (
	"fmt"
	"strings"
)

// TestCandidate is a `TESTS` or `TESTS_FILE` association of the code graph: a test (or test file) that the graph links
// to a tested node (or file). It is a candidate verification artifact and never evidence: it creates no `pass`, does
// not say that a test ran or passed, and does not satisfy a check (spec verification-results, "Test associations are
// candidates only"). CBM 0.12.1 gives these edges no properties (O12), so a candidate holds the two nodes and nothing
// else: no framework, no test name, no confidence.
type TestCandidate struct {
	// Kind is `tests` or `tests-file`.
	Kind string `json:"kind"`
	// Test is the test node (the qualified name, or the file path of a file node) and Tested the node that it tests.
	Test   string `json:"test"`
	Tested string `json:"tested"`
	// Nodes are the CALM nodes that the tested node is bound to, sorted. They are the suggested mapping of a check
	// result to a node: a suggestion for a human to confirm in the `covers` list of a result, never used for a verdict.
	Nodes []string `json:"nodes,omitempty"`
}

// Text is the candidate as one line for `assurance validate` and `explain`. It says that the association is not
// evidence.
func (c *TestCandidate) Text() string {
	text := fmt.Sprintf("%s %s -> %s (candidate, not evidence)", c.Kind, c.Test, c.Tested)
	if len(c.Nodes) > 0 {
		text += "; suggested mapping to " + strings.Join(c.Nodes, ", ")
	}

	return text
}
