package telemetry_test

import (
	"testing"

	"github.com/inclaro/concordia/internal/assurance/telemetry"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/workspace"
)

func TestIngestTelemetryEmitsRuntimeEdgesAndFlagsPlaintextHTTP(t *testing.T) {
	t.Parallel()

	raw := []byte(`{
  "edges": [
    {"source": "checkout", "target": "payments", "protocol": "https", "port": 443, "callCount": 120},
    {"source": "checkout", "target": "legacy-tax", "protocol": "http", "port": 8080, "callCount": 5},
    {"source": "payments", "target": "ledger", "protocol": "grpcs", "port": 9090, "callCount": 88},
    {"source": "payments", "target": "orders-db", "kind": "writes", "protocol": "postgresql", "tls": true}
  ]
}`)

	cfg := &workspace.AssuranceTelemetry{
		ID:          "prod-otel",
		Format:      "otel-service-graph",
		File:        "telemetry/service-graph.json",
		Environment: "production",
	}

	ev, err := telemetry.IngestBytes(raw, cfg)
	if err != nil {
		t.Fatalf("IngestBytes: %v", err)
	}

	if len(ev.Edges) != 4 {
		t.Fatalf("got %d edges, want 4", len(ev.Edges))
	}

	for _, edge := range ev.Edges {
		if edge.Role != observation.RoleRuntimeObservation {
			t.Errorf("edge %s role = %s, want runtime-observation", edge.ID, edge.Role)
		}
	}

	insecure := telemetry.InsecurePlaintextEdges(ev)
	if len(insecure) != 1 || insecure[0].To != "otel:production:legacy-tax" {
		t.Fatalf("insecure edges = %+v, want only legacy-tax", insecure)
	}
}
