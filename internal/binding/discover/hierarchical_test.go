package discover_test

import (
	"testing"

	"github.com/inclaro/concordia/internal/binding/discover"
)

func TestHierarchicalCollapsesUniquePrefixAndDrillsSplitDirectories(t *testing.T) {
	t.Parallel()

	input := []discover.Candidate{
		// Single owner (billing) under services/billing -> should collapse to 1 candidate.
		{ArchitectureRef: "calm:node:billing", Match: discover.CandidateMatch{SourceRoot: "services/billing/api/**"}},
		{ArchitectureRef: "calm:node:billing", Match: discover.CandidateMatch{SourceRoot: "services/billing/store/**"}},
		// Two owners under services/shared -> must keep both drilldown candidates.
		{ArchitectureRef: "calm:node:auth", Match: discover.CandidateMatch{SourceRoot: "services/shared/auth/**"}},
		{ArchitectureRef: "calm:node:ledger", Match: discover.CandidateMatch{SourceRoot: "services/shared/ledger/**"}},
		// Non-sourceRoot candidate preserved untouched.
		{ArchitectureRef: "calm:node:billing", Match: discover.CandidateMatch{Kind: "workload", Name: "billing-api"}},
	}

	got := discover.Hierarchical(input)
	if len(got) != 4 {
		t.Fatalf("got %d candidates, want 4: %+v", len(got), got)
	}

	if got[0].Match.SourceRoot != "services/billing/**" {
		t.Errorf("collapsed sourceRoot = %q, want services/billing/**", got[0].Match.SourceRoot)
	}

	if got[1].Match.SourceRoot != "services/shared/auth/**" || got[2].Match.SourceRoot != "services/shared/ledger/**" {
		t.Errorf("split directory candidates altered: %+v", got[1:3])
	}
}
