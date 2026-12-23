package core_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/inclaro/concordia/internal/conformance/core"
	"github.com/inclaro/concordia/internal/testutil"
)

type vector struct {
	Fn     string          `json:"fn"`
	Result string          `json:"result"`
	Input  json.RawMessage `json:"input"`
}

func fingerprintGolden() string {
	return filepath.Join("..", "..", "..", "test", "golden", "fingerprints.json")
}

// TestFingerprintVectors checks that every stored input gives its stored fingerprint.
// `CONCORDIA_UPDATE_GOLDEN=1` rewrites the stored results; do that only together with a
// deliberate change of the fingerprint definition.
func TestFingerprintVectors(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile(fingerprintGolden())
	if err != nil {
		t.Fatal(err)
	}

	var vectors []vector
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatal(err)
	}

	if len(vectors) < 6 {
		t.Fatalf("expected at least 6 vectors, got %d", len(vectors))
	}

	if os.Getenv(testutil.UpdateGoldenEnv) != "" {
		updateFingerprintVectors(t, vectors)

		return
	}

	for i, v := range vectors {
		got := runVector(t, v)
		if got != v.Result {
			t.Errorf("vector %d (%s %s): got %s, want %s", i, v.Fn, v.Input, got, v.Result)
		}
	}
}

func updateFingerprintVectors(t *testing.T, vectors []vector) {
	t.Helper()

	stored := make([]map[string]any, len(vectors))

	for i := range vectors {
		vectors[i].Result = runVector(t, vectors[i])
		// A map encodes its keys sorted: fn, input, result.
		stored[i] = map[string]any{"fn": vectors[i].Fn, "input": vectors[i].Input, "result": vectors[i].Result}
	}

	var out bytes.Buffer

	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")

	if err := enc.Encode(stored); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(fingerprintGolden(), out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

type fingerprintInput struct {
	RuleID                   string `json:"ruleId"`
	SourceArchitectureID     string `json:"sourceArchitectureId"`
	TargetArchitectureID     string `json:"targetArchitectureId"`
	CanonicalEdgeKind        string `json:"canonicalEdgeKind"`
	SourceQualifiedName      string `json:"sourceQualifiedName"`
	TargetQualifiedName      string `json:"targetQualifiedName"`
	NormalizedRepositoryPath string `json:"normalizedRepositoryPath"`
}

func (in *fingerprintInput) parts() core.Parts { return core.Parts(*in) }

func runVector(t *testing.T, v vector) string {
	t.Helper()

	switch v.Fn {
	case "fingerprint":
		var in fingerprintInput
		testutil.DecodeJSON(t, v.Input, &in)

		return core.Fingerprint(in.parts())
	case "typedFingerprint":
		var in struct {
			fingerprintInput
			Environment string `json:"environment"`
			Occurrence  string `json:"occurrence"`
		}
		testutil.DecodeJSON(t, v.Input, &in)

		return core.TypedFingerprint(&core.TypedParts{
			Parts: in.parts(), Environment: in.Environment, Occurrence: in.Occurrence,
		})
	case "cycleFingerprint":
		var in struct {
			RuleID   string   `json:"ruleId"`
			CycleIDs []string `json:"cycleIds"`
		}
		testutil.DecodeJSON(t, v.Input, &in)

		return core.CycleFingerprint(in.RuleID, in.CycleIDs)
	case "unobservedFingerprint":
		var in struct {
			RuleID         string   `json:"ruleId"`
			SourceID       string   `json:"sourceId"`
			RelationshipID string   `json:"relationshipId"`
			TargetIDs      []string `json:"targetIds"`
		}
		testutil.DecodeJSON(t, v.Input, &in)

		return core.UnobservedFingerprint(in.RuleID, in.SourceID, in.TargetIDs, in.RelationshipID)
	default:
		t.Fatalf("unknown vector function %q", v.Fn)

		return ""
	}
}

func typedParts(env, occurrence string) *core.TypedParts {
	return &core.TypedParts{
		Parts: core.Parts{
			RuleID: "CO-POL-020", SourceArchitectureID: "a", TargetArchitectureID: "b", CanonicalEdgeKind: "routes-to",
			SourceQualifiedName: "q1", TargetQualifiedName: "q2", NormalizedRepositoryPath: "k8s/ingress.yaml",
		},
		Environment: env, Occurrence: occurrence,
	}
}

func TestTypedFingerprintSeparatesEnvironments(t *testing.T) {
	t.Parallel()

	staging := core.TypedFingerprint(typedParts("staging", ""))
	production := core.TypedFingerprint(typedParts("production", ""))

	if staging == production {
		t.Fatalf("one fingerprint %s for two environments", staging)
	}

	if again := core.TypedFingerprint(typedParts("staging", "")); again != staging {
		t.Fatalf("fingerprint is not stable: %s vs %s", again, staging)
	}
}

func TestTypedFingerprintSeparatesOccurrences(t *testing.T) {
	t.Parallel()

	api := core.TypedFingerprint(typedParts("production", "container=api"))
	worker := core.TypedFingerprint(typedParts("production", "container=worker"))

	if api == worker {
		t.Fatalf("one fingerprint %s for two occurrences", api)
	}
}

func TestFingerprintsCarryAVersionTagAndDiffer(t *testing.T) {
	t.Parallel()

	parts := typedParts("", "")
	plain := core.Fingerprint(parts.Parts)
	typed := core.TypedFingerprint(parts)

	if plain == typed {
		t.Fatal("a typed finding with no environment and no occurrence has the fingerprint of an untyped finding")
	}
}

func TestFingerprintUsesSemanticKind(t *testing.T) {
	t.Parallel()

	parts := typedParts("", "").Parts
	other := parts
	other.CanonicalEdgeKind = "uses-image"

	if core.Fingerprint(parts) == core.Fingerprint(other) {
		t.Fatal("two semantic kinds give one fingerprint")
	}
}

func TestPartialFingerprintSurvivesQualificationPrefixShift(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		srcBefore string
		dstBefore string
		srcAfter  string
		dstAfter  string
	}{
		{
			name:      "dot-separated",
			srcBefore: "billing.Invoice",
			dstBefore: "store.Save",
			srcAfter:  "repo.services.billing.Invoice",
			dstAfter:  "repo.services.store.Save",
		},
		{
			name:      "rust-colons",
			srcBefore: "billing::Invoice",
			dstBefore: "nu_engine::Value",
			srcAfter:  "crates::billing::Invoice",
			dstAfter:  "ws::nu_engine::Value",
		},
		{
			name:      "slash-separated",
			srcBefore: "apps/Deployment/prod/api",
			dstBefore: "registry.example.com/shop/image",
			srcAfter:  "k8s::apps/Deployment/cluster-a/api",
			dstAfter:  "mirror.internal/team/image",
		},
		{
			name:      "single-colon",
			srcBefore: "svc:Handle",
			dstBefore: "db:Query",
			srcAfter:  "http:Handle",
			dstAfter:  "pg:Query",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			before := core.Parts{
				RuleID:                   "CO-BND-001",
				SourceArchitectureID:     "billing",
				TargetArchitectureID:     "fulfillment",
				CanonicalEdgeKind:        "imports",
				SourceQualifiedName:      tc.srcBefore,
				TargetQualifiedName:      tc.dstBefore,
				NormalizedRepositoryPath: "services/billing/src/invoice.rs",
			}
			after := before
			after.SourceQualifiedName = tc.srcAfter
			after.TargetQualifiedName = tc.dstAfter

			fpBefore := core.PartialFingerprint(before, "prod", "ob-1")
			fpAfter := core.PartialFingerprint(after, "prod", "ob-1")

			if fpBefore != fpAfter {
				t.Fatalf("expected qualification-prefix shift to preserve partial fingerprint: %s vs %s", fpBefore, fpAfter)
			}
		})
	}
}

func TestPartialFingerprintSeparatesDifferentLeafSymbolsInSameFile(t *testing.T) {
	t.Parallel()

	base := core.Parts{
		RuleID:                   "CO-BND-001",
		SourceArchitectureID:     "billing",
		TargetArchitectureID:     "fulfillment",
		CanonicalEdgeKind:        "imports",
		SourceQualifiedName:      "billing.Invoice",
		TargetQualifiedName:      "store.Save",
		NormalizedRepositoryPath: "services/billing/src/invoice.ts",
	}

	diffSource := base
	diffSource.SourceQualifiedName = "billing.Refund"

	diffTarget := base
	diffTarget.TargetQualifiedName = "store.Delete"

	fpBase := core.PartialFingerprint(base, "", "")
	if fpSrc := core.PartialFingerprint(diffSource, "", ""); fpSrc == fpBase {
		t.Fatalf("different source symbols in same file collided: %s", fpBase)
	}

	if fpDst := core.PartialFingerprint(diffTarget, "", ""); fpDst == fpBase {
		t.Fatalf("different target symbols in same file collided: %s", fpBase)
	}
}

func TestTypedPartialFingerprintSeparatesOccurrences(t *testing.T) {
	t.Parallel()

	parts := core.Parts{
		RuleID:                   "CO-POL-020",
		SourceArchitectureID:     "api",
		TargetArchitectureID:     "image",
		CanonicalEdgeKind:        "uses-image",
		SourceQualifiedName:      "k8s::apps/Deployment/prod/api",
		TargetQualifiedName:      "registry.example.com/shop/api",
		NormalizedRepositoryPath: "k8s/prod/deployment.yaml",
	}

	untyped := core.PartialFingerprint(parts, "prod", "ob-1")

	emptyOcc := core.TypedPartialFingerprint(parts, "prod", "ob-1", "")
	if emptyOcc != untyped {
		t.Fatalf("empty occurrence must match PartialFingerprint: %s vs %s", emptyOcc, untyped)
	}

	occAPI := core.TypedPartialFingerprint(parts, "prod", "ob-1", "container=api")

	occSidecar := core.TypedPartialFingerprint(parts, "prod", "ob-1", "container=sidecar")
	if occAPI == occSidecar {
		t.Fatalf("different occurrences collided: %s", occAPI)
	}

	if occAPI == untyped {
		t.Fatalf("non-empty occurrence collided with empty occurrence: %s", occAPI)
	}

	shifted := parts
	shifted.SourceQualifiedName = "cluster.k8s.Deployment.api"
	shifted.TargetQualifiedName = "mirror.example.com/api"

	if got := core.TypedPartialFingerprint(shifted, "prod", "ob-1", "container=api"); got != occAPI {
		t.Fatalf("qualification-prefix shift changed typed partial fingerprint: %s vs %s", got, occAPI)
	}
}
