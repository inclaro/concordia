package conformance_test

import (
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/assessment"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/digest"
	"github.com/inclaro/concordia/internal/impact"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/workspace"
)

type tieredGovernanceFixture struct {
	implPath       string
	implAssessment string
	approvalPath   string
	record         string
}

func TestCandidateCannotRelaxDigestModeOrEnvelopesAgainstTrustAnchor(t *testing.T) {
	t.Parallel()

	anchorKeys := reviewKeys(true) + enforcementEntry("mandatory")
	fixture := newTieredGovernanceFixture(t, anchorKeys)

	fixture.verifyCandidateRelaxationRejected(t, anchorKeys)
	fixture.verifyTieredAnchorAllowsImplDrift(t)
}

func newTieredGovernanceFixture(t *testing.T, anchorKeys string) *tieredGovernanceFixture {
	t.Helper()

	const (
		implPath     = "services/billing/charge.go"
		approvalPath = "assessments/ASM-BILL/approvals/1.yaml"
	)

	implAssessment := strings.Replace(
		reviewAssessment,
		"    - kind: protocol\n      selector:\n        calmNodes: [billing-service]\n",
		"    - kind: implementation\n      selector:\n        path: ["+implPath+"]\n",
		1,
	)

	base := reviewSetup(t, anchorKeys, map[string]string{
		"assessments/ASM-BILL/v1.yaml": implAssessment,
		implPath:                       "package billing\n",
	})

	record := buildImplApprovalRecord(t, base, implPath)

	return &tieredGovernanceFixture{
		implPath:       implPath,
		implAssessment: implAssessment,
		approvalPath:   approvalPath,
		record:         record,
	}
}

func buildImplApprovalRecord(t *testing.T, base *setup, implPath string) string {
	t.Helper()

	wsp, err := workspace.Load(base.env.WorkspacePath, "")
	if err != nil {
		t.Fatal(err)
	}

	policyFiles, _, err := policy.LoadWorkspaceFiles(wsp)
	if err != nil {
		t.Fatal(err)
	}

	dep := sealImplDependency(t, implPath)

	set, err := assessment.Load(base.dir, []string{"assessments"})
	if err != nil {
		t.Fatal(err)
	}

	return `apiVersion: concordia.io/v1alpha1
kind: AssessmentApproval
id: ASM-BILL-v1-1
decision: approved
assessment:
  id: ASM-BILL
  version: 1
  digest: ` + set.Assessments[0].Digest + `
subject:
  digest: ` + assessment.SubjectDigest([]assessment.Item{dep}) + `
  dependencies:
    - kind: implementation
      identity: file:` + implPath + `
      digest: ` + dep.Digest + `
scope:
  calmNodes: [billing-service]
environment: prod
assumptions: []
evidence: []
contractVersion: review-digest/1
capabilityProfile: cbm-0.12.1
reviewer:
  identity: alice@example.com
  authority: sec
decidedAt: 2026-05-01T10:00:00Z
producedUnder:
  normalizationVersion: "` + observation.NormalizationVersion + `"
  evaluatorVersions: {}
  policyDigest: ` + assessment.PolicyDigest(policyFiles) + `
  authorityDigest: ` + assessment.AuthorityDigest(wsp.Assessments.Authorities) + `
`
}

func sealImplDependency(t *testing.T, implPath string) assessment.Item {
	t.Helper()

	item := impact.V1().NewItem(&impact.ItemInput{
		Kind:               impact.KindImplementation,
		Identity:           "file:" + implPath,
		Facets:             impact.Facets{"subject": {implPath}},
		ImplementationRefs: []string{implPath},
	})

	sealed, err := impact.V1().Seal(item, func(p string) (string, bool, error) {
		if p != implPath {
			return "", false, nil
		}

		return digest.OfBytes([]byte("package billing\n")), true, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	return assessment.Item{
		Kind:     assessment.DependencyKind(sealed.Item.Kind),
		Identity: sealed.Item.Identity,
		Digest:   sealed.Digest,
	}
}

func (f *tieredGovernanceFixture) verifyCandidateRelaxationRejected(t *testing.T, anchorKeys string) {
	t.Helper()

	candKeys := reviewKeys(true) +
		"  digestMode: tiered\n" +
		"  preAuthorizedEnvelopes:\n" +
		"    - id: ENV-BILLING\n" +
		"      maxTier: tier-2-recommended\n" +
		"      allowedPaths: [services/billing/**]\n" +
		"      allowedKinds: [implementation]\n" +
		enforcementEntry("mandatory")

	// Candidate modifies the implementation file AND tries to silently relax digestMode + envelopes.
	rig := reviewSetup(t, candKeys, map[string]string{
		"assessments/ASM-BILL/v1.yaml": f.implAssessment,
		f.approvalPath:                 f.record,
		f.implPath:                     "package billing\nfunc Charge() int { return 1 }\n",
	})
	rig.gitWithAnchorFiles(map[string]string{
		"concordia.yaml": reviewWorkspace(anchorKeys),
		f.approvalPath:   f.record,
	})

	run := rig.mustCheck(t, onlyReview)

	// Because the trust anchor uses strict mode, the modified implementation item still violates REV-APR-001.
	if apr := reviewRuleOf(t, run, "REV-APR-001"); apr.Verdict != conformance.VerdictViolation {
		t.Fatalf("REV-APR-001 = %s (%+v), want violation under anchor strict digestMode", apr.Verdict, apr.Reasons)
	}

	// REV-GOV-001 flags both the digestMode relaxation and the added envelope.
	if gov := reviewRuleOf(t, run, "REV-GOV-001"); gov.Verdict != conformance.VerdictViolation {
		t.Fatalf("REV-GOV-001 = %s (%+v), want violation for digestMode/envelope relaxation", gov.Verdict, gov.Reasons)
	}

	assertRelaxationKinds(t, run)
	requireResultsSchemaValid(t, run)
}

func assertRelaxationKinds(t *testing.T, run *conformance.Run) {
	t.Helper()

	if run.Governance == nil || len(run.Governance.Relaxations) < 2 {
		t.Fatalf("expected governance relaxations for digestMode and envelope, got %+v", run.Governance)
	}

	seenKinds := map[string]bool{}

	for _, rel := range run.Governance.Relaxations {
		if rel.Relaxation {
			seenKinds[rel.Kind] = true
		}
	}

	if !seenKinds[string(impact.SettingDigestMode)] || !seenKinds[string(impact.SettingEnvelope)] {
		t.Fatalf("expected digest-mode and envelope relaxations, got %+v", run.Governance.Relaxations)
	}
}

func (f *tieredGovernanceFixture) verifyTieredAnchorAllowsImplDrift(t *testing.T) {
	t.Helper()

	// When the trust anchor itself authorizes tiered mode (without an envelope), Tier 2 implementation drift is non-blocking.
	tieredAnchor := reviewKeys(true) + "  digestMode: tiered\n" + enforcementEntry("mandatory")
	tieredSetup := reviewSetup(t, tieredAnchor, map[string]string{
		"assessments/ASM-BILL/v1.yaml": f.implAssessment,
		f.approvalPath:                 f.record,
		f.implPath:                     "package billing\nfunc Charge() int { return 2 }\n",
	})
	// Refresh policyDigest? Policy didn't change, only digestMode in concordia.yaml.
	tieredSetup.gitWithAnchorFiles(map[string]string{
		"concordia.yaml": reviewWorkspace(tieredAnchor),
		f.approvalPath:   f.record,
	})

	tieredRun := tieredSetup.mustCheck(t, onlyReview)
	if apr := reviewRuleOf(t, tieredRun, "REV-APR-001"); apr.Verdict != conformance.VerdictPass {
		t.Fatalf("REV-APR-001 under anchor tiered mode = %s (%+v), want pass (non-blocking Tier 2)", apr.Verdict, apr.Reasons)
	}

	if got := tieredRun.AssessmentCurrency.Assessments[0].Currency; got != "current" {
		t.Fatalf("AssessmentCurrency currency = %q, want current", got)
	}

	if gov := reviewRuleOf(t, tieredRun, "REV-GOV-001"); gov.Verdict != conformance.VerdictPass {
		t.Fatalf("REV-GOV-001 = %s (%+v), want pass when matching anchor", gov.Verdict, gov.Reasons)
	}

	requireResultsSchemaValid(t, tieredRun)
}
