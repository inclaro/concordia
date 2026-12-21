package intent_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/inclaro/concordia/internal/intent"
)

func TestLoadArchitectureParsesProvenance(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	calmPath := filepath.Join(dir, "arch.calm.json")

	doc := `{
  "$schema": "https://calm.finos.org/release/1.3/meta/calm.json",
  "nodes": [
    {
      "unique-id": "api",
      "node-type": "service",
      "name": "API",
      "description": "Public API",
      "concordia": {
        "provenance": {
          "origin": "human-ratified",
          "ratifiedBy": "alice@example.com",
          "attestationRef": "ATT-2026-001"
        }
      }
    },
    {
      "unique-id": "worker",
      "node-type": "service",
      "name": "Worker",
      "description": "Inferred worker",
      "concordia": {
        "provenance": {
          "origin": "agent-inferred"
        }
      }
    }
  ],
  "relationships": [
    {
      "unique-id": "api-to-worker",
      "relationship-type": {
        "connects": {
          "source": { "node": "api" },
          "destination": { "node": "worker" }
        }
      },
      "concordia": {
        "provenance": {
          "origin": "human-ratified",
          "ratifiedBy": "alice@example.com",
          "attestationRef": "ATT-2026-001"
        }
      }
    }
  ]
}`

	if err := os.WriteFile(calmPath, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}

	res := intent.LoadArchitecture(calmPath, intent.LoadContext{Root: dir})
	if res.Model == nil || len(res.Diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", res.Diagnostics)
	}

	ratified := intent.IntentProvenance{
		Origin:         intent.OriginHumanRatified,
		RatifiedBy:     "alice@example.com",
		AttestationRef: "ATT-2026-001",
	}

	assertProvenance(t, "node api", res.Model.Nodes[0].Provenance, ratified)
	assertProvenance(t, "node worker", res.Model.Nodes[1].Provenance, intent.IntentProvenance{Origin: intent.OriginAgentInferred})
	assertProvenance(t, "relationship", res.Model.Relationships[0].Provenance, ratified)
}

func assertProvenance(t *testing.T, label string, got *intent.IntentProvenance, want intent.IntentProvenance) {
	t.Helper()

	if got == nil || got.Origin != want.Origin {
		t.Fatalf("%s provenance = %+v", label, got)
	}

	if *got != want {
		t.Fatalf("%s provenance metadata mismatch: %+v", label, got)
	}
}
