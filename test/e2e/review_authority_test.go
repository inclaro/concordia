package e2e_test

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// The documented steps of docs/how-to/review-and-approve-assessments.md on a temporary git repository (a copy of
// test/fixtures/infra with the "trace" deployment workspace), for each mechanism. The gate is the rule REV-APR-001
// of the `review-currency` pack: it passes only after the documented approval step.

const (
	reviewProjectPrefix = "e2e-review-"
	reviewRule          = "REV-APR-001"
	reviewRecord        = "assessments/approvals/ASM-EDGE-v1-1.yaml"
	reviewAssessment    = "assessments/ASM-EDGE/v1.yaml"
	reviewBase          = "main"

	// reviewEdgeDocument assesses the runtime identity of the api-service workloads in production.
	reviewEdgeDocument = `apiVersion: concordia.io/v1alpha1
kind: Assessment
id: ASM-EDGE
version: 1
type: security
title: Runtime identity of the API service
scope:
  calmNodes: [api-service]
environment: production
subject:
  summary: The identity that the API service runs under in production
  dependencies:
    - kind: runtime-identity
      selector:
        calmNodes: [api-service]
assumptions: []
evidence: []
outcome: satisfactory
state: ready-for-review
`

	reviewProtectedAuthority = `assessments:
  paths: [assessments]
  trustAnchor: { ref: main }
  authorities:
    - id: security-review
      role: reviewer
      mechanism: protected-review
      reviewers: [alice@example.com]
      paths: [assessments/approvals/**, assessments/revocations/**]
  required:
    - { id: edge, assessment: ASM-EDGE, type: security, scope: { calmNodes: [api-service] }, environment: production, authority: security-review }
`

	reviewSignedAuthority = `assessments:
  paths: [assessments]
  trustAnchor: { ref: main }
  authorities:
    - id: platform-signers
      role: reviewer
      mechanism: signed
      signers:
        - { identity: alice@example.com, issuer: "https://accounts.example.com" }
  required:
    - { id: edge, assessment: ASM-EDGE, type: security, scope: { calmNodes: [api-service] }, environment: production, authority: platform-signers }
`
)

var reviewDigestRe = regexp.MustCompile(`Subject digest: (sha256:[0-9a-f]{64})`)

type reviewRepoConfig struct {
	name      string
	authority string
	env       []string
}

type reviewAuthRepo struct {
	*repo
	env []string
}

// newReviewRepo makes the infra repository with the review workspace on the base branch, and commits the assessment
// version (the state before any approval). It then switches to a candidate branch.
func newReviewRepo(t *testing.T, cfg reviewRepoConfig) *reviewAuthRepo {
	t.Helper()

	project := reviewProjectPrefix + cfg.name
	c := deploymentCases()[0]
	files := c.files(project)

	text := strings.Replace(files["concordia.yaml"], "    - use: builtin:infrastructure\n",
		"    - use: builtin:infrastructure\n    - use: builtin:review-currency\n", 1)
	if text == files["concordia.yaml"] {
		t.Fatal("the deployment workspace has no policy pack list to extend")
	}

	files["concordia.yaml"] = text + cfg.authority
	files[reviewAssessment] = reviewEdgeDocument

	r := &reviewAuthRepo{
		repo: newDeploymentRepo(t, deploymentRepoSpec{project: project, dirName: cfg.name, files: files}),
		env:  cfg.env,
	}

	// The base branch is the trust anchor; the candidate branch is where the work happens.
	r.git("switch", "-q", "-c", "candidate")
	r.mustIndex()

	return r
}

func (r *reviewAuthRepo) mustIndex() {
	r.t.Helper()

	if res := r.gu("index"); res.code != 0 {
		r.t.Fatalf("index (%d): %s", res.code, res.stderr)
	}
}

func (r *reviewAuthRepo) fullEnv() []string {
	return append(append([]string{}, reviewCI...), r.env...)
}

// reviewCI makes sure that the CI variable of the host does not reach the commands: approve refuses to run in CI.
var reviewCI = []string{"CI="}

// gate gives the verdict of the review rule and the diagnostic codes of a check run.
func (r *reviewAuthRepo) gate() (verdict string, codes []string) {
	r.t.Helper()

	doc, res := r.checkJSON(r.fullEnv())

	rule := doc.rule(reviewRule)
	if rule == nil {
		r.t.Fatalf("check has no %s result (exit %d): %s", reviewRule, res.code, res.stderr)
	}

	for _, d := range doc.Diagnostics {
		codes = append(codes, d.Code)
	}

	return rule.Verdict, codes
}

// examine runs the first documented approve step and gives the subject digest that it prints.
func (r *reviewAuthRepo) examine() string {
	r.t.Helper()

	args := []string{"assessment", "approve", "ASM-EDGE", "--reviewer", "alice@example.com"}

	res := r.cli(r.fullEnv(), args...)
	if res.code != 2 || !strings.Contains(res.stderr, "CO-ASM-005") {
		r.t.Fatalf("approve without --confirm-subject: exit %d, want 2 with CO-ASM-005: %s", res.code, res.output())
	}

	if _, err := os.Stat(r.path(reviewRecord)); err == nil {
		r.t.Fatal("approve without --confirm-subject wrote a record")
	}

	m := reviewDigestRe.FindStringSubmatch(res.stdout)
	if m == nil {
		r.t.Fatalf("approve printed no subject digest:\n%s", res.stdout)
	}

	return m[1]
}

func (r *reviewAuthRepo) requireGateViolation() {
	r.t.Helper()

	if verdict, _ := r.gate(); verdict != "violation" {
		r.t.Fatalf("%s verdict = %q, want violation", reviewRule, verdict)
	}
}

func (r *reviewAuthRepo) requireGatePass() {
	r.t.Helper()

	if verdict, codes := r.gate(); verdict != "pass" {
		r.t.Fatalf("%s verdict = %q (diagnostics %v), want pass", reviewRule, verdict, codes)
	}
}

func (r *reviewAuthRepo) requireGateUnapplied() {
	r.t.Helper()

	verdict, codes := r.gate()
	if verdict != "violation" || !slices.Contains(codes, "CO-ASM-006") {
		r.t.Fatalf("verdict %q, diagnostics %v; want violation with CO-ASM-006", verdict, codes)
	}
}

func (r *reviewAuthRepo) approveProtectedReview() string {
	r.t.Helper()

	digest := r.examine()

	res := r.cli(reviewCI, "assessment", "approve", "ASM-EDGE", "--reviewer", "alice@example.com", "--confirm-subject", digest)
	if res.code != 0 || !strings.Contains(res.stdout, "approval written: "+reviewRecord) {
		r.t.Fatalf("approve (%d): %s", res.code, res.output())
	}

	return digest
}

func (r *reviewAuthRepo) promoteReviewRecordToBase() {
	r.t.Helper()

	record := r.read(reviewRecord)
	if err := os.Remove(r.path(reviewRecord)); err != nil {
		r.t.Fatal(err)
	}

	r.git("switch", "-q", reviewBase)
	r.write(reviewRecord, record)
	r.commitAll("docs: approve ASM-EDGE v1")

	r.git("switch", "-q", "candidate")
	r.git("merge", "-q", "--no-edit", reviewBase)
	r.mustIndex()
}

func (r *reviewAuthRepo) mutateAssessedServiceAccount() {
	r.t.Helper()

	r.write("k8s/prod/deployment.yaml", strings.Replace(r.read("k8s/prod/deployment.yaml"), "serviceAccountName: api-sa", "serviceAccountName: api-sa-v2", 1))
	r.commitAll("feat: change the API service account")
	r.mustIndex()
}

func TestReviewAuthorityProtectedReview(t *testing.T) {
	requireE2E(t)

	r := newReviewRepo(t, reviewRepoConfig{name: "protected", authority: reviewProtectedAuthority})

	// Before the approval: the gate is not satisfied. The assessment exists on the anchor, so no anchor problem.
	r.requireGateViolation()

	// Step 1 and 2: examine the subject, then write the record with the digest.
	digest := r.approveProtectedReview()

	// The record is only in the candidate: it is not applied and the gate is still not satisfied.
	r.requireGateUnapplied()

	// Step 3 and 4: the record goes to the anchor, then the candidate is rebuilt on the anchor.
	r.promoteReviewRecordToBase()
	r.requireGatePass()

	// A change to the assessed subject makes the approval stale again.
	r.mutateAssessedServiceAccount()
	r.requireGateViolation()

	// CI refuses to record a decision.
	if res := r.cli([]string{"CI=true"}, "assessment", "approve", "ASM-EDGE", "--reviewer", "alice@example.com", "--confirm-subject", digest); res.code != 2 ||
		!strings.Contains(res.stderr, "CO-ASM-005") {
		t.Errorf("approve in CI: exit %d: %s", res.code, res.output())
	}
}

// fakeReviewCosign writes a cosign that signs by writing a bundle and verifies only the identity alice@example.com.
func fakeReviewCosign(t *testing.T) string {
	t.Helper()

	if runtime.GOOS == "windows" {
		t.Skip("the fake cosign is a shell script")
	}

	script := filepath.Join(t.TempDir(), "cosign")
	text := `#!/bin/sh
cmd="$1"
id=""
while [ $# -gt 0 ]; do
  case "$1" in
    --bundle=*) if [ "$cmd" = "sign-blob" ]; then echo '{}' > "${1#*=}"; fi;;
    --certificate-identity=*) id="${1#*=}";;
  esac
  shift
done
if [ "$cmd" = "verify-blob" ] && [ "$id" != "alice@example.com" ]; then exit 1; fi
exit 0
`

	if err := os.WriteFile(script, []byte(text), 0o700); err != nil {
		t.Fatal(err)
	}

	return script
}

func TestReviewAuthoritySigned(t *testing.T) {
	requireE2E(t)

	r := newReviewRepo(t, reviewRepoConfig{
		name:      "signed",
		authority: reviewSignedAuthority,
		env:       []string{"COSIGN=" + fakeReviewCosign(t)},
	})

	r.requireGateViolation()

	digest := r.examine()

	// The record is signed. It stays in the candidate: the signature, not the location, proves the authority.
	res := r.cli(r.fullEnv(), "assessment", "approve", "ASM-EDGE", "--reviewer", "alice@example.com",
		"--confirm-subject", digest, "--sign", "--sign-key", "review.key")
	if res.code != 0 || !strings.Contains(res.stdout, "signature written: "+reviewRecord+".sigstore.json") {
		t.Fatalf("approve --sign (%d): %s", res.code, res.output())
	}

	r.requireGatePass()

	// Without the bundle the record is not applied.
	bundle := reviewRecord + ".sigstore.json"
	saved := r.read(bundle)

	if err := os.Remove(r.path(bundle)); err != nil {
		t.Fatal(err)
	}

	r.requireGateUnapplied()
	r.write(bundle, saved)
}
