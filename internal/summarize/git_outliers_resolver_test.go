package summarize_test

import (
	"testing"

	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/summarize"
)

func TestModuleResolverAlignsGitHistoryWithBoundCALMNodeIDs(t *testing.T) {
	t.Parallel()

	ev := &observation.EvidenceQueryResult{
		Nodes: map[string]observation.ObservedNode{
			"n-bill": {ObservedID: "n-bill", FilePath: "services/billing/charge.go"},
			"n-web":  {ObservedID: "n-web", FilePath: "apps/web/page.go"},
		},
	}
	bset := &binding.Set{
		ByObserved: map[string][]string{
			"n-bill": {"billing"},
			"n-web":  {"web"},
		},
	}

	resolver := summarize.ModuleResolver(ev, bset)

	gitLog := `---CONCORDIA-COMMIT---
services/billing/charge.go
---CONCORDIA-COMMIT---
services/billing/charge.go
---CONCORDIA-COMMIT---
services/billing/charge.go
---CONCORDIA-COMMIT---
apps/web/page.go
---CONCORDIA-COMMIT---
apps/web/page.go
---CONCORDIA-COMMIT---
apps/web/page.go
`
	matrix := summarize.ParseGitNameOnlyLog(gitLog, resolver)
	ratio, eligible := matrix.CoChangeRatio("web", "billing")

	if !eligible || ratio != 0 {
		t.Fatalf("CoChangeRatio(web, billing) = (%.3f, %v), want (0.0, true)", ratio, eligible)
	}
}
