package claims

import (
	"github.com/inclaro/concordia/internal/assurance"
)

// sarifContract defines the evidence contract for external SARIF 2.1.0 scanner
// outputs (Semgrep, Trivy, Checkov, Kyverno, Kubescape, Gitleaks) declared
// under `assurance.scanners`.
func sarifContract() Contract {
	return Contract{
		ID:           "sarif",
		Kind:         KindAdapter,
		Version:      contractVersion,
		Experimental: false,
		Tools:        []string{"semgrep", "trivy", "checkov", "kyverno", "kubescape", "gitleaks"},
		Inputs:       []string{"SARIF 2.1.0 scan results declared under `assurance.scanners` with `mapsToClaim` and optional SHA-256 pin"},
		Fixtures:     []string{"internal/assurance/sarif/ingest_test.go", "internal/assurance/evidence/scanners_telemetry_test.go"},
		Limits: []string{
			"only findings emitted by the configured external scanner and mapped rule IDs are observed",
			"an unpinned SARIF file without SHA-256 pin is content not verified",
		},
		Assumes: []string{},
		Enabled: []Enablement{
			{Claim: EncryptedInTransit, Requires: requires(LevelNotApplicable, assurance.IntegrityNotVerified)},
		},
		NotEnabled: []string{"absence-of-all-vulnerabilities", "runtime-tls-termination"},
	}
}
