package summarize_test

import (
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/summarize"
)

func TestBuildDetectsCyclesAPIOutliersAndGitOutliers(t *testing.T) {
	t.Parallel()

	ev := &observation.EvidenceQueryResult{
		Nodes: map[string]observation.ObservedNode{
			"n1": {ObservedID: "n1", FilePath: "services/billing/main.go"},
			"n2": {ObservedID: "n2", FilePath: "services/shipping/api/client.go"},
			"n3": {ObservedID: "n3", FilePath: "services/shipping/internal/repo.go"},
			"n4": {ObservedID: "n4", FilePath: "services/orders/handler.go"},
			"n5": {ObservedID: "n5", FilePath: "services/analytics/job.go"},
		},
		Edges: []*observation.EvidenceEdge{
			// Cycle between billing and shipping.
			{From: "n1", To: "n2", Kind: observation.KindImports},
			{From: "n2", To: "n1", Kind: observation.KindImports},
			// Public API callers (billing, orders) vs internal outlier (analytics).
			{From: "n4", To: "n2", Kind: observation.KindImports},
			{From: "n5", To: "n3", Kind: observation.KindImports},
		},
	}

	// Git history where analytics and shipping never co-changed across 4 commits each.
	gitLog := strings.Join([]string{
		"---CONCORDIA-COMMIT---", "services/analytics/a.go",
		"---CONCORDIA-COMMIT---", "services/analytics/b.go",
		"---CONCORDIA-COMMIT---", "services/analytics/c.go",
		"---CONCORDIA-COMMIT---", "services/shipping/a.go",
		"---CONCORDIA-COMMIT---", "services/shipping/b.go",
		"---CONCORDIA-COMMIT---", "services/shipping/c.go",
	}, "\n")

	matrix := summarize.ParseGitNameOnlyLog(gitLog, summarize.InferModuleFromPath)
	summary := summarize.Build(&summarize.Input{Evidence: ev, CoChanges: matrix})

	if summary.Stats.Cycles != 1 {
		t.Fatalf("cycles = %d, want 1", summary.Stats.Cycles)
	}

	kinds := map[summarize.StratumKind]bool{}
	for _, stratum := range summary.Strata {
		kinds[stratum.Kind] = true
	}

	for _, want := range []summarize.StratumKind{
		summarize.StratumCycle,
		summarize.StratumAPIBoundary,
		summarize.StratumGitOutlier,
		summarize.StratumCrossModule,
	} {
		if !kinds[want] {
			t.Errorf("missing expected stratum kind %s in %+v", want, summary.Strata)
		}
	}

	pretty := summarize.FormatPretty(summary)
	if !strings.Contains(pretty, "Dependency cycle") {
		t.Errorf("pretty output missing cycle headline:\n%s", pretty)
	}
}

func TestInferModuleFromPathProjectPrefix(t *testing.T) {
	t.Parallel()

	cases := []struct {
		raw  string
		want string
	}{
		{"services/payments/a.go", "services/payments"},
		{"main.go", "root"},
		{"@backend/services/payments/a.go", "@backend/services/payments"},
		{"@backend/services/ledger/b.go", "@backend/services/ledger"},
		{"@backend/main.go", "@backend/root"},
	}

	for _, tc := range cases {
		if got := summarize.InferModuleFromPath(tc.raw); got != tc.want {
			t.Errorf("InferModuleFromPath(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestBuildKeepsSecondaryProjectModulesDistinct(t *testing.T) {
	t.Parallel()

	ev := &observation.EvidenceQueryResult{
		Nodes: map[string]observation.ObservedNode{
			"n1": {ObservedID: "n1", FilePath: "@backend/services/payments/a.go"},
			"n2": {ObservedID: "n2", FilePath: "@backend/services/ledger/b.go"},
			"n3": {ObservedID: "n3", FilePath: "@backend/main.go"},
		},
		Edges: []*observation.EvidenceEdge{
			{From: "n1", To: "n2", Kind: observation.KindImports},
			{From: "n2", To: "n1", Kind: observation.KindImports},
		},
	}

	summary := summarize.Build(&summarize.Input{Evidence: ev})
	if summary.Stats.Cycles != 1 {
		t.Fatalf("cycles = %d, want 1 (modules = %+v)", summary.Stats.Cycles, summary.Modules)
	}

	wantRoots := map[string]string{
		"@backend/services/payments": "@backend/services/payments/**",
		"@backend/services/ledger":   "@backend/services/ledger/**",
		"@backend/root":              "@backend/*",
	}

	gotRoots := map[string]string{}
	for _, mod := range summary.Modules {
		gotRoots[mod.ID] = mod.SourceRoot
	}

	for id, want := range wantRoots {
		if gotRoots[id] != want {
			t.Errorf("module %s SourceRoot = %q, want %q (all = %+v)", id, gotRoots[id], want, gotRoots)
		}
	}
}
