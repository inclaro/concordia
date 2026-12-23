package discover

import (
	"slices"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/observation"
)

func strategyModel() *intent.ArchitectureModel {
	return &intent.ArchitectureModel{Nodes: []intent.NodeDeclaration{{ID: "billing", Name: "Billing"}}}
}

func strategySet(names ...string) map[string]bool {
	m := map[string]bool{}
	for _, n := range names {
		m[n] = true
	}

	return m
}

func findMatch(cands []Candidate, want *CandidateMatch) *Candidate {
	for i := range cands {
		if cands[i].Match == *want {
			return &cands[i]
		}
	}

	return nil
}

func TestDiscoverBuildStrategy(t *testing.T) {
	files := []string{"svc/billing/BUILD.bazel", "svc/billing/a.go", "other/BUILD", "BUILD"}
	nodes := []observation.ObservedNode{{ObservedID: "cbm:p:1", Label: "File", FilePath: "svc/billing/a.go"}}

	cands := Candidates(&Input{Model: strategyModel(), Files: files, Nodes: nodes, Strategies: strategySet(StrategyBuild)})

	c := findMatch(cands, &CandidateMatch{BuildTarget: "//svc/billing/..."})
	if c == nil {
		t.Fatalf("no build Candidate: %+v", cands)
	}

	if c.MatchedObservedCount != 1 || !strings.Contains(c.Reasons[0], "build package 'svc/billing' name equals the unique-id of 'billing'") {
		t.Fatalf("Candidate = %+v", c)
	}

	if len(cands) != 1 {
		t.Fatalf("candidates = %+v", cands)
	}
}

func TestDiscoverRouteStrategy(t *testing.T) {
	nodes := []observation.ObservedNode{
		{ObservedID: "cbm:p:1", Label: "Route", QualifiedName: "GET:/api/billing/invoices", FilePath: "src/web/routes.go"},
		{ObservedID: "cbm:p:2", Label: "Route", QualifiedName: "GET:/api/other", FilePath: "src/other/routes.go"},
		{ObservedID: "cbm:p:3", Label: "File", FilePath: "src/web/routes.go"},
	}

	cands := Candidates(&Input{
		Model: strategyModel(), Files: []string{"src/web/routes.go"}, Nodes: nodes, Strategies: strategySet(StrategyRoute),
	})

	c := findMatch(cands, &CandidateMatch{SourceRoot: "src/web/**"})
	if c == nil || len(cands) != 1 {
		t.Fatalf("candidates = %+v", cands)
	}

	if c.Score != packageScore || c.Reasons[0] != "route 'GET:/api/billing/invoices' has the segment 'billing'" {
		t.Fatalf("Candidate = %+v", c)
	}
}

func TestDiscoverClusterStrategy(t *testing.T) {
	links := []FileLink{
		{From: "src/billing/api/a.go", To: "src/billing/core/b.go"},
		{From: "src/billing/core/b.go", To: "src/billing/db/c.go"},
		{From: "src/ui/x.go", To: "src/lib/y.go"},
	}
	files := []string{"src/billing/api/a.go", "src/billing/core/b.go", "src/billing/db/c.go"}

	cands := Candidates(&Input{Model: strategyModel(), Files: files, Links: links, Strategies: strategySet(StrategyCluster)})

	c := findMatch(cands, &CandidateMatch{SourceRoot: "src/billing/**"})
	if c == nil || len(cands) != 1 {
		t.Fatalf("candidates = %+v", cands)
	}

	if c.Reasons[0] != "import cluster under 'src/billing' matches the slug 'billing'" {
		t.Fatalf("reason = %q", c.Reasons[0])
	}

	if got := clusterPrefixes(links); !slices.Equal(got, []string{"src", "src/billing"}) && !slices.Equal(got, []string{"src/billing", "src"}) {
		t.Fatalf("prefixes = %v", got)
	}
}
