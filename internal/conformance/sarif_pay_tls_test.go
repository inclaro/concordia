package conformance_test

import (
	"slices"
	"testing"

	"github.com/inclaro/concordia/internal/conformance"
)

const payTLSPolicyYAML = `apiVersion: concordia.io/v1alpha1
kind: PolicyPack
metadata: {id: demo-pack, version: 1.0.0}
rules:
  - id: PAY-TLS-001
    name: Billing calls other services over HTTPS in production
    severity: error
    enforcement: mandatory
    subject:
      calmNodes: [billing-service]
    obligation:
      type: forbidden
      relation: {kind: calls-service, direction: from-subject}
      applies:
        allOf:
          - environment: production
          - not: {protocol: https}
  - id: PAY-SARIF-001
    name: Encrypted in transit SARIF claim
    severity: error
    require:
      claim:
        id: encrypted-in-transit
        environment: production
`

var sarifWorkspaceYAML = wsText(`policies:
  files: [policies/demo.policy.yaml, policies/tls.policy.yaml]
environments:
  - {id: production, sources: ["deploy/**"]}
assurance:
  scanners:
    - id: semgrep-tls
      tool: semgrep
      format: sarif
      file: build/scans/semgrep.sarif
      mapsToClaim: encrypted-in-transit
      environment: production
`)

func TestSARIFEncryptedInTransitTriggersMandatoryPayTLSFailure(t *testing.T) {
	t.Parallel()

	sarifJSON := `{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"semgrep"}},"results":[{"ruleId":"http-plaintext-fetch","level":"error","message":{"text":"Plaintext HTTP request detected"},"locations":[{"physicalLocation":{"artifactLocation":{"uri":"services/billing/src/client.ts"},"region":{"startLine":14}}}]}]}]}`

	setupEnv := newSetup(t, map[string]string{
		"services/billing/src/client.ts": "fetch('http://ledger.internal/transfer');\n",
		"build/scans/semgrep.sarif":      sarifJSON,
		"policies/tls.policy.yaml":       payTLSPolicyYAML,
	}, &setupOpts{ws: sarifWorkspaceYAML})

	run, err := setupEnv.check(t, nil)
	if err != nil {
		t.Fatalf("check: %v", err)
	}

	if run.Summary.ExitCode != 1 {
		t.Fatalf("ExitCode = %d, want 1 (mandatory PAY-TLS-001 violation); rules=%+v findings=%+v", run.Summary.ExitCode, run.Rules, run.Findings)
	}

	verdicts := map[string]conformance.RuleVerdict{}
	for i := range run.Rules {
		verdicts[run.Rules[i].RuleID] = run.Rules[i].Verdict
	}

	if verdicts["PAY-TLS-001"] != conformance.VerdictViolation {
		t.Errorf("PAY-TLS-001 verdict = %q, want violation", verdicts["PAY-TLS-001"])
	}

	if verdicts["PAY-SARIF-001"] != conformance.VerdictViolation {
		t.Errorf("PAY-SARIF-001 verdict = %q, want violation", verdicts["PAY-SARIF-001"])
	}
}

func TestSARIFEncryptedInTransitCleanScanPasses(t *testing.T) {
	t.Parallel()

	cleanSARIF := `{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"semgrep"}},"results":[]}]}`

	setupEnv := newSetup(t, map[string]string{
		"services/billing/src/client.ts": "fetch('https://ledger.internal/transfer');\n",
		"build/scans/semgrep.sarif":      cleanSARIF,
		"policies/tls.policy.yaml":       payTLSPolicyYAML,
	}, &setupOpts{ws: sarifWorkspaceYAML})

	run, err := setupEnv.check(t, nil)
	if err != nil {
		t.Fatalf("check: %v", err)
	}

	verdicts := map[string]conformance.RuleVerdict{}
	for i := range run.Rules {
		verdicts[run.Rules[i].RuleID] = run.Rules[i].Verdict
	}

	if verdicts["PAY-SARIF-001"] != conformance.VerdictPass {
		t.Errorf("PAY-SARIF-001 verdict = %q, want pass; rules=%+v", verdicts["PAY-SARIF-001"], run.Rules)
	}
}

func TestSARIFEncryptedInTransitFailedScannerNotMaskedByCleanSecondScanner(t *testing.T) {
	t.Parallel()

	multiScannerWS := wsText(`policies:
  files: [policies/demo.policy.yaml, policies/tls.policy.yaml]
environments:
  - {id: production, sources: ["deploy/**"]}
assurance:
  scanners:
    - id: semgrep-broken
      tool: semgrep
      format: sarif
      file: build/scans/broken.sarif
      mapsToClaim: encrypted-in-transit
      environment: production
    - id: trivy-clean
      tool: trivy
      format: sarif
      file: build/scans/trivy.sarif
      mapsToClaim: encrypted-in-transit
      environment: production
`)

	cases := []struct {
		name      string
		brokenDoc string
	}{
		{name: "malformed empty object", brokenDoc: `{}`},
		{name: "missing runs array", brokenDoc: `{"version":"2.1.0"}`},
		{name: "missing file"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertFailedSARIFScannerUnknown(t, multiScannerWS, tc.brokenDoc)
		})
	}
}

func assertFailedSARIFScannerUnknown(t *testing.T, multiScannerWS, brokenDoc string) {
	t.Helper()

	const cleanTrivySARIF = `{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"trivy"}},"results":[]}]}`

	files := map[string]string{
		"services/billing/src/client.ts": "fetch('https://ledger.internal/transfer');\n",
		"build/scans/trivy.sarif":        cleanTrivySARIF,
		"policies/tls.policy.yaml":       payTLSPolicyYAML,
	}
	if brokenDoc != "" {
		files["build/scans/broken.sarif"] = brokenDoc
	}

	setupEnv := newSetup(t, files, &setupOpts{ws: multiScannerWS})

	run, err := setupEnv.check(t, nil)
	if err != nil {
		t.Fatalf("check: %v", err)
	}

	sarifRule := requireRuleResult(t, run.Rules, "PAY-SARIF-001")
	if sarifRule.Verdict != conformance.VerdictUnknown {
		t.Fatalf("PAY-SARIF-001 verdict = %q, want %q; reasons=%+v", sarifRule.Verdict, conformance.VerdictUnknown, sarifRule.Reasons)
	}

	if !hasUnknownObligation(sarifRule.Obligations, conformance.ReasonCoverageIncomplete) {
		t.Errorf("PAY-SARIF-001 obligations = %+v, want unknown with reason %q", sarifRule.Obligations, conformance.ReasonCoverageIncomplete)
	}
}

func requireRuleResult(t *testing.T, rules []conformance.RuleResult, ruleID string) *conformance.RuleResult {
	t.Helper()

	for i := range rules {
		if rules[i].RuleID == ruleID {
			return &rules[i]
		}
	}

	t.Fatalf("%s rule missing from %+v", ruleID, rules)

	return nil
}

func hasUnknownObligation(obligations []conformance.ObligationResult, reason conformance.UnknownReason) bool {
	return slices.ContainsFunc(obligations, func(obl conformance.ObligationResult) bool {
		return obl.Verdict == conformance.VerdictUnknown && obl.Reason == reason
	})
}
