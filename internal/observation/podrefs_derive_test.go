package observation_test

import (
	"testing"

	"github.com/inclaro/concordia/internal/observation"
)

func TestDerivePodTemplateRefsAddsMissingServiceAccountAndSecretEdges(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"deploy/prod/sa.yaml": `apiVersion: v1
kind: ServiceAccount
metadata:
  name: controller
  namespace: knative-serving
`,
		"deploy/prod/secret.yaml": `apiVersion: v1
kind: Secret
metadata:
  name: webhook-certs
  namespace: knative-serving
`,
		"deploy/prod/controller.yaml": `apiVersion: apps/v1
kind: Deployment
metadata:
  name: controller
  namespace: knative-serving
spec:
  template:
    spec:
      serviceAccountName: controller
      volumes:
        - name: certs
          secret:
            secretName: webhook-certs
`,
	}

	result := &observation.EvidenceQueryResult{
		Nodes: map[string]observation.ObservedNode{
			"cbm:proj:1": {
				ObservedID:    "cbm:proj:1",
				Label:         "Resource",
				QualifiedName: "apps/Deployment/knative-serving/controller",
				FilePath:      "deploy/prod/controller.yaml",
				Environment:   "prod",
				Properties:    map[string]string{"obj_key": "apps/Deployment/knative-serving/controller", "kind": "Deployment"},
			},
		},
	}

	added := observation.DerivePodTemplateRefs(result, &observation.PodRefInput{
		Files:     []string{"deploy/prod/sa.yaml", "deploy/prod/secret.yaml", "deploy/prod/controller.yaml"},
		Attribute: func(string) []string { return []string{"prod"} },
		Read:      func(path string) ([]byte, error) { return []byte(files[path]), nil },
		ClusterOf: func(string) string { return "" },
	})

	if added != 2 {
		t.Fatalf("added = %d, want 2 (serviceAccountName + secret volume)", added)
	}

	kinds := map[observation.CanonicalEdgeKind]bool{}
	for _, edge := range result.Edges {
		kinds[edge.Kind] = true
		if edge.Derivation == nil || edge.Derivation.Rule != observation.PodTemplateRefRule {
			t.Errorf("edge %s missing derivation %q: %+v", edge.Kind, observation.PodTemplateRefRule, edge.Derivation)
		}
	}

	if !kinds[observation.KindUsesRuntimeIdentity] || !kinds[observation.KindReferencesSecret] {
		t.Fatalf("derived kinds = %+v, want uses-runtime-identity and references-secret", kinds)
	}
}
