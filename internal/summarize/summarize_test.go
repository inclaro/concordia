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
