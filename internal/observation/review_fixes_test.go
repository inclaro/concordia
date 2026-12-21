package observation_test

import (
	"os"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/observation"
)

func TestPodRefsRespectNamespaceAndAPIGroupWithoutDuplicatingEntities(t *testing.T) {
	t.Parallel()

	manifest := `apiVersion: batch/v1
kind: Job
metadata:
  name: worker
  namespace: ns-b
spec:
  template:
    spec:
      containers:
        - name: run
          envFrom:
            - secretRef:
                name: creds
---
apiVersion: v1
kind: Secret
metadata:
  name: creds
  namespace: ns-b
`
	existingSrc := observation.ObservedNode{
		ObservedID:  "cbm:job-a",
		Label:       "Resource",
		Environment: "prod",
		Properties:  map[string]string{"obj_key": "batch/Job/ns-a/worker"},
	}
	existingDst := observation.ObservedNode{
		ObservedID:  "cbm:sec-a",
		Label:       "Resource",
		Environment: "prod",
		Properties:  map[string]string{"obj_key": "core/Secret/ns-a/creds"},
	}

	result := &observation.EvidenceQueryResult{
		Nodes: map[string]observation.ObservedNode{
			existingSrc.ObservedID: existingSrc,
			existingDst.ObservedID: existingDst,
		},
		Edges: []*observation.EvidenceEdge{
			{
				ID:          "edge-a",
				Kind:        observation.KindReferencesSecret,
				From:        existingSrc.ObservedID,
				To:          existingDst.ObservedID,
				Environment: "prod",
			},
		},
	}

	added := observation.DerivePodTemplateRefs(result, &observation.PodRefInput{
		Files:     []string{"k8s/ns-b.yaml"},
		Attribute: func(string) []string { return []string{"prod"} },
		Read:      func(string) ([]byte, error) { return []byte(manifest), nil },
	})

	if added != 1 {
		t.Fatalf("added = %d, want 1 (namespace ns-b must not be suppressed by ns-a)", added)
	}

	if len(result.Entities) != 0 {
		t.Fatalf("result.Entities = %d, want 0 (synthesized nodes must live in Nodes only)", len(result.Entities))
	}

	foundBatchJob := false

	for _, node := range result.Nodes {
		if strings.HasPrefix(node.Properties["obj_key"], "batch/Job/ns-b/worker") {
			foundBatchJob = true
		}
	}

	if !foundBatchJob {
		t.Fatalf("expected synthesized batch/Job/ns-b/worker node, got %+v", result.Nodes)
	}
}

func TestVerifyCodeEdgesKeepsRenamedRustCargoDependency(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"crates/app/Cargo.toml":       "[package]\nname = \"app\"\n[dependencies]\nfoo = { package = \"nu-engine\", path = \"../nu-engine\" }\n",
		"crates/app/src/lib.rs":       "use foo::Value;\n",
		"crates/nu-engine/Cargo.toml": "[package]\nname = \"nu-engine\"\n",
		"crates/nu-engine/src/lib.rs": "pub struct Value;\n",
	}

	edge := &observation.EvidenceEdge{
		ID:         "e1",
		Kind:       observation.KindImports,
		From:       "n1",
		To:         "n2",
		Confidence: observation.ConfidenceResolved,
	}
	res := &observation.EvidenceQueryResult{
		Nodes: map[string]observation.ObservedNode{
			"n1": {ObservedID: "n1", FilePath: "crates/app/src/lib.rs"},
			"n2": {ObservedID: "n2", FilePath: "crates/nu-engine/src/lib.rs"},
		},
		Edges: []*observation.EvidenceEdge{edge},
	}

	pruned := observation.VerifyCodeEdges(res, &observation.EdgeVerifyInput{
		Files: []string{"crates/app/Cargo.toml", "crates/app/src/lib.rs", "crates/nu-engine/Cargo.toml", "crates/nu-engine/src/lib.rs"},
		Read: func(path string) ([]byte, error) {
			text, ok := files[path]
			if !ok {
				return nil, os.ErrNotExist
			}

			return []byte(text), nil
		},
	})

	if pruned != 0 || edge.Confidence != observation.ConfidenceResolved {
		t.Fatalf("renamed Rust dep was wrongly pruned: pruned=%d conf=%s", pruned, edge.Confidence)
	}
}

func TestFindCompatibleProfileHandlesPrereleaseSafely(t *testing.T) {
	t.Parallel()

	profiles := []*observation.CapabilityProfile{
		{ID: "cbm-0.12.1", Build: observation.ProfileBuild{Version: "0.12.1", AdapterSchema: observation.AdapterSchema}},
		{ID: "cbm-0.12.2-rc.1", Build: observation.ProfileBuild{Version: "0.12.2-rc.1", AdapterSchema: observation.AdapterSchema}},
		{ID: "cbm-0.12.2", Build: observation.ProfileBuild{Version: "0.12.2", AdapterSchema: observation.AdapterSchema}},
	}

	// Prerelease 0.12.2-rc.0 must NOT pick 0.12.2-rc.1 or 0.12.2; it falls back to 0.12.1.
	got, ok := observation.FindCompatibleProfile(profiles, "0.12.2-rc.0", observation.AdapterSchema)
	if !ok || got.ID != "cbm-0.12.1" {
		t.Fatalf("0.12.2-rc.0 -> (%v, %v), want cbm-0.12.1", got, ok)
	}

	// Final 0.12.3 must prefer final 0.12.2 over prerelease 0.12.2-rc.1.
	gotFinal, okFinal := observation.FindCompatibleProfile(profiles, "0.12.3", observation.AdapterSchema)
	if !okFinal || gotFinal.ID != "cbm-0.12.2" {
		t.Fatalf("0.12.3 -> (%v, %v), want cbm-0.12.2", gotFinal, okFinal)
	}
}

func TestVerifyCodeEdgesIgnoresCargoPackageDescriptionText(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"crates/app/Cargo.toml":       "[package]\nname = \"app\"\ndescription = \"Integrates with nu-engine\"\n[dependencies]\nserde_json = \"1.0\"\n",
		"crates/app/src/lib.rs":       "use serde_json::Value;\n",
		"crates/nu-engine/Cargo.toml": "[package]\nname = \"nu-engine\"\n",
		"crates/nu-engine/src/lib.rs": "pub struct Value;\n",
	}

	edge := &observation.EvidenceEdge{
		ID:         "e1",
		Kind:       observation.KindImports,
		From:       "n1",
		To:         "n2",
		Confidence: observation.ConfidenceResolved,
	}
	res := &observation.EvidenceQueryResult{
		Nodes: map[string]observation.ObservedNode{
			"n1": {ObservedID: "n1", FilePath: "crates/app/src/lib.rs"},
			"n2": {ObservedID: "n2", FilePath: "crates/nu-engine/src/lib.rs"},
		},
		Edges: []*observation.EvidenceEdge{edge},
	}

	pruned := observation.VerifyCodeEdges(res, &observation.EdgeVerifyInput{
		Files: []string{"crates/app/Cargo.toml", "crates/app/src/lib.rs", "crates/nu-engine/Cargo.toml", "crates/nu-engine/src/lib.rs"},
		Read: func(path string) ([]byte, error) {
			text, ok := files[path]
			if !ok {
				return nil, os.ErrNotExist
			}

			return []byte(text), nil
		},
	})

	if pruned != 1 || edge.Confidence != observation.ConfidenceHeuristic {
		t.Fatalf("expected homonym pruning when nu-engine only appears in [package].description; pruned=%d conf=%s", pruned, edge.Confidence)
	}
}

func TestPodRefsSameNamedWorkloadInTwoNamespacesSameFile(t *testing.T) {
	t.Parallel()

	manifest := `apiVersion: apps/v1
kind: Deployment
metadata:
  name: api
  namespace: ns-a
spec:
  template:
    spec:
      serviceAccountName: sa-a
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: api
  namespace: ns-b
spec:
  template:
    spec:
      serviceAccountName: sa-b
---
apiVersion: v1
kind: ServiceAccount
metadata:
  name: sa-a
  namespace: ns-a
---
apiVersion: v1
kind: ServiceAccount
metadata:
  name: sa-b
  namespace: ns-b
`
	providerDepA := observation.ObservedNode{
		ObservedID:    "cbm:dep-a",
		Label:         "Resource",
		QualifiedName: "apps/Deployment/ns-a/api",
		FilePath:      "k8s/multi.yaml",
		Environment:   "prod",
		Properties:    map[string]string{"obj_key": "apps/Deployment/ns-a/api", "kind": "Deployment"},
	}

	result := &observation.EvidenceQueryResult{
		Nodes: map[string]observation.ObservedNode{
			providerDepA.ObservedID: providerDepA,
		},
	}

	added := observation.DerivePodTemplateRefs(result, &observation.PodRefInput{
		Files:     []string{"k8s/multi.yaml"},
		Attribute: func(string) []string { return []string{"prod"} },
		Read:      func(string) ([]byte, error) { return []byte(manifest), nil },
	})

	if added != 2 {
		t.Fatalf("added = %d, want 2", added)
	}

	for _, edge := range result.Edges {
		dst := result.Nodes[edge.To]
		src := result.Nodes[edge.From]

		if strings.Contains(dst.Properties["obj_key"], "/ns-b/sa-b") && edge.From == providerDepA.ObservedID {
			t.Fatalf("ns-b edge wrongly attached to ns-a provider node: src=%+v dst=%+v", src, dst)
		}
	}
}
