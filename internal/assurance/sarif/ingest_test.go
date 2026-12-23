package sarif_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/inclaro/concordia/internal/assurance"
	"github.com/inclaro/concordia/internal/assurance/sarif"
	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/digest"
	"github.com/inclaro/concordia/internal/workspace"
)

const sampleSemgrepSARIF = `{
  "version": "2.1.0",
  "runs": [
    {
      "tool": { "driver": { "name": "semgrep" } },
      "results": [
        {
          "ruleId": "http-plaintext-fetch",
          "level": "error",
          "message": { "text": "Plaintext HTTP call detected" },
          "locations": [
            {
              "physicalLocation": {
                "artifactLocation": { "uri": "services/billing/src/client.ts" },
                "region": { "startLine": 42 }
              }
            }
          ]
        },
        {
          "ruleId": "unrelated-lint",
          "level": "note",
          "message": { "text": "Ignored by ruleIds filter" },
          "locations": [
            {
              "physicalLocation": {
                "artifactLocation": { "uri": "services/billing/src/client.ts" },
                "region": { "startLine": 10 }
              }
            }
          ]
        }
      ]
    }
  ]
}`

func TestIngestSARIFBindsResultsToCalmNodesAndVerifiesDigest(t *testing.T) {
	t.Parallel()

	raw := []byte(sampleSemgrepSARIF)
	scanner := &workspace.AssuranceScanner{
		ID:          "semgrep-tls",
		Tool:        "semgrep",
		Format:      "sarif",
		File:        "build/scans/semgrep.sarif",
		MapsToClaim: "encrypted-in-transit",
		Environment: "production",
		RuleIDs:     []string{"http-plaintext-fetch"},
		SHA256:      digest.OfBytes(raw),
	}

	bindings := []binding.Binding{
		{
			ID:              "b-billing",
			ArchitectureRef: "billing-service",
			Match:           []binding.Match{{Kind: binding.MatchSourceRoot, Value: "services/billing/**"}},
		},
	}

	report, err := sarif.IngestBytes(raw, scanner, bindings)
	if err != nil {
		t.Fatalf("IngestBytes: %v", err)
	}

	if report.Status != sarif.StatusViolation {
		t.Fatalf("status = %s, want violation", report.Status)
	}

	if report.Integrity != assurance.IntegrityDigest {
		t.Fatalf("integrity = %v, want IntegrityDigest", report.Integrity)
	}

	if len(report.Findings) != 1 {
		t.Fatalf("findings = %+v, want 1", report.Findings)
	}

	assertBillingFinding(t, &report.Findings[0])

	// Digest mismatch must fail cleanly.
	badScanner := *scanner
	badScanner.SHA256 = "sha256:0000000000000000000000000000000000000000000000000000000000000000"

	if _, err := sarif.IngestBytes(raw, &badScanner, bindings); !errors.Is(err, sarif.ErrDigestMismatch) {
		t.Fatalf("expected ErrDigestMismatch, got %v", err)
	}
}

func assertBillingFinding(t *testing.T, finding *sarif.Finding) {
	t.Helper()

	const wantStartLine = 42

	if finding.RuleID != "http-plaintext-fetch" {
		t.Fatalf("finding = %+v", *finding)
	}

	if finding.StartLine != wantStartLine {
		t.Fatalf("finding = %+v", *finding)
	}

	if !slices.Equal(finding.CalmNodes, []string{"billing-service"}) {
		t.Fatalf("finding = %+v", *finding)
	}
}

func TestIngestSARIFRejectsMalformedOrIncompleteDocuments(t *testing.T) {
	t.Parallel()

	scanner := &workspace.AssuranceScanner{
		ID:          "semgrep-tls",
		Tool:        "semgrep",
		Format:      "sarif",
		File:        "build/scans/semgrep.sarif",
		MapsToClaim: "encrypted-in-transit",
		Environment: "production",
	}

	cases := []struct {
		wantErr error
		name    string
		payload string
	}{
		{name: "json null", payload: `null`, wantErr: sarif.ErrUnsupportedVersion},
		{name: "empty object", payload: `{}`, wantErr: sarif.ErrUnsupportedVersion},
		{name: "missing version", payload: `{"runs":[]}`, wantErr: sarif.ErrUnsupportedVersion},
		{name: "unsupported version", payload: `{"version":"2.0.0","runs":[]}`, wantErr: sarif.ErrUnsupportedVersion},
		{name: "missing runs", payload: `{"version":"2.1.0"}`, wantErr: sarif.ErrInvalidSARIF},
		{name: "null runs", payload: `{"version":"2.1.0","runs":null}`, wantErr: sarif.ErrInvalidSARIF},
		{name: "invalid json", payload: `{`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			report, err := sarif.IngestBytes([]byte(tc.payload), scanner, nil)
			if err == nil {
				t.Fatalf("IngestBytes(%s) succeeded with %+v, want error", tc.payload, report)
			}

			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("IngestBytes(%s) error = %v, want errors.Is(_, %v)", tc.payload, err, tc.wantErr)
			}
		})
	}

	// Valid empty runs array passes cleanly.
	report, err := sarif.IngestBytes([]byte(`{"version":"2.1.0","runs":[]}`), scanner, nil)
	if err != nil {
		t.Fatalf("IngestBytes empty runs: %v", err)
	}

	if report.Status != sarif.StatusPass {
		t.Fatalf("status = %s, want pass", report.Status)
	}
}
