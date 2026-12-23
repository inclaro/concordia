package assessment_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/assessment"
	"github.com/inclaro/concordia/internal/diag"
	ws "github.com/inclaro/concordia/internal/workspace"
)

func TestSignedPropagatesCancellationAndCleansTemporaryFiles(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	c := newSignedCase(t, signedCaseSpec{
		signers:    "        - { publicKey: keys/review.pub }\n",
		withBundle: true,
		extra:      map[string]string{"keys/review.pub": "trusted-key"},
	})
	v := c.verifier(t, signedRun{cosign: fakeCosign(t, cosignMock{keyContent: "wrong-key"})})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := v.Verify(ctx, c.rec)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Verify error = %v, want context.Canceled", err)
	}

	files, err := filepath.Glob(filepath.Join(tmp, "concordia-*"))
	if err != nil || len(files) != 0 {
		t.Fatalf("temporary signing files remain: %v (%v)", files, err)
	}
}

type canceledKeyGit struct {
	ws.GitPort
}

func (g canceledKeyGit) ShowFile(ctx context.Context, _, _ string) (content []byte, found bool, err error) {
	return nil, false, ctx.Err()
}

func TestSignedPropagatesAnchorKeyCancellation(t *testing.T) {
	t.Parallel()

	c := newSignedCase(t, signedCaseSpec{
		signers:    "        - { publicKey: keys/review.pub }\n",
		withBundle: true,
	})
	v := c.verifier(t, signedRun{cosign: fakeCosign(t, cosignMock{})})
	v.Git = canceledKeyGit{GitPort: v.Git}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := v.Verify(ctx, c.rec)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Verify error = %v, want context.Canceled", err)
	}
}

// signedCheckCosignArguments checks the arguments that the fake cosign recorded for a keyless verification.
func signedCheckCosignArguments(t *testing.T, cosign string, c *signedCase) {
	t.Helper()

	args, err := os.ReadFile(filepath.Join(filepath.Dir(cosign), "args.txt"))
	if err != nil {
		t.Fatal(err)
	}

	// The confined bundle path may resolve a symlink in the temp directory's ancestors.
	bundle, err := filepath.EvalSymlinks(c.bundlePath())
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{
		"verify-blob --bundle=" + bundle,
		"--certificate-identity=alice@example.com", "--certificate-oidc-issuer=https://accounts.example.com",
	} {
		if !strings.Contains(string(args), want) {
			t.Errorf("cosign arguments %q lack %q", args, want)
		}
	}
}

// Scenario: Verified signed approval.
func TestSignedVerifiesAMatchingSigner(t *testing.T) {
	t.Parallel()

	c := newSignedCase(t, signedCaseSpec{signers: keylessSigner, withBundle: true})
	cosign := fakeCosign(t, cosignMock{identity: "alice@example.com"})

	res := c.verify(t, signedRun{cosign: cosign})
	if !verifyIsApplied(&res, appliedCheck{mechanism: assessment.MechanismSigned, authority: "security-review"}) || res.Signer != "alice@example.com" {
		t.Fatalf("result = %+v, want applied with signed", res)
	}

	signedCheckCosignArguments(t, cosign, c)
}

// Scenario: Signer not in the configured authority.
func TestSignedDoesNotApplyAWrongSigner(t *testing.T) {
	t.Parallel()

	c := newSignedCase(t, signedCaseSpec{signers: keylessSigner, withBundle: true})

	res := c.verify(t, signedRun{cosign: fakeCosign(t, cosignMock{identity: "someone-else@example.com"})})
	wantNotApplied(t, &res, assessment.SignerNotListed)

	if !strings.Contains(res.Detail, "alice@example.com") {
		t.Errorf("detail = %q, want it to name the signer", res.Detail)
	}
}

func TestSignedNeedsTheBundle(t *testing.T) {
	t.Parallel()

	c := newSignedCase(t, signedCaseSpec{signers: keylessSigner})

	res := c.verify(t, signedRun{cosign: fakeCosign(t, cosignMock{identity: "alice@example.com"})})
	wantNotApplied(t, &res, assessment.NotSigned)

	if !strings.Contains(res.Detail, "no signature bundle ") || !strings.Contains(res.Detail, "concordia assessment approve --sign") {
		t.Errorf("detail = %q, want missing bundle signing instructions", res.Detail)
	}
}

func TestSignedReviewerMustBeTheKeylessSigner(t *testing.T) {
	t.Parallel()

	signer := "        - { identity: bot@example.com, issuer: \"https://accounts.example.com\" }\n"
	c := newSignedCase(t, signedCaseSpec{signers: signer, withBundle: true})

	res := c.verify(t, signedRun{cosign: fakeCosign(t, cosignMock{identity: "bot@example.com"})})
	wantNotApplied(t, &res, assessment.SignerNotListed)
}

func TestSignedReviewerMustMatchPublicKeySignerIdentity(t *testing.T) {
	t.Parallel()

	signers := "        - { publicKey: keys/review.pub }\n"
	c := newSignedCase(t, signedCaseSpec{
		signers:    signers,
		withBundle: true,
		extra:      map[string]string{"keys/review.pub": "trusted-key"},
	})
	v := c.verifier(t, signedRun{cosign: fakeCosign(t, cosignMock{keyContent: "trusted-key"})})
	v.Anchor.Config.Authorities[0].Signers[0].Identity = "bot@example.com"

	res := verifyOne(t, v, c.rec)
	wantNotApplied(t, &res, assessment.SignerNotListed)
}

func TestSignedRefusesBundleSymlinkOutsideWorkspace(t *testing.T) {
	t.Parallel()

	c := newSignedCase(t, signedCaseSpec{signers: keylessSigner})
	outside := filepath.Join(t.TempDir(), "bundle.json")
	verifyWriteFile(t, fileWrite{path: outside, text: "{}"})

	bundle := c.bundlePath()

	if err := os.MkdirAll(filepath.Dir(bundle), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(outside, bundle); err != nil {
		t.Fatal(err)
	}

	res := c.verify(t, signedRun{cosign: fakeCosign(t, cosignMock{identity: "alice@example.com"})})
	wantNotApplied(t, &res, assessment.NotSigned)
}

// Scenario: cosign missing.
func TestSignedWithoutCosignStopsWithExit5(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	c := newSignedCase(t, signedCaseSpec{signers: keylessSigner, withBundle: true})

	_, err := c.verifier(t, signedRun{}).Verify(context.Background(), c.rec)
	if !verifyIsToolchainFailure(err) {
		t.Fatalf("err = %v, want CO-WRK-014 with exit 5", err)
	}
}

// Scenario: Keyless verification offline.
// cosign 3 verifies every signature, keyed or keyless, against the Sigstore trusted root, which it fetches over the
// network. With --offline no signer can be verified: the result is unknown (verification-unavailable), never a pass
// and never a network attempt.
func TestSignedVerificationOfflineIsUnknown(t *testing.T) {
	t.Parallel()

	for name, signers := range map[string]string{
		"keyless": keylessSigner,
		"key":     "        - { publicKey: keys/review.pub }\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			c := newSignedCase(t, signedCaseSpec{
				signers:    signers,
				withBundle: true,
				extra:      map[string]string{"keys/review.pub": "trusted-key"},
			})

			// cosign is not even needed: the answer does not depend on it.
			res, err := c.verifier(t, signedRun{cosign: "/nonexistent/cosign", offline: true}).Verify(context.Background(), c.rec)
			if err != nil {
				t.Fatal(err)
			}

			if !verifyIsUnknownFor(&res, assessment.ReasonVerificationUnavailable) {
				t.Fatalf("result = %+v, want unknown with verification-unavailable", res)
			}

			if !verifyIsWarning(res.Diagnostic, diag.ASM011) {
				t.Errorf("diagnostic = %+v, want a CO-ASM-011 warning", res.Diagnostic)
			}
		})
	}
}

func TestSignedKeyIsReadFromTheAnchorNotTheWorkingTree(t *testing.T) {
	t.Parallel()

	signers := "        - { publicKey: keys/review.pub }\n"
	c := newSignedCase(t, signedCaseSpec{
		signers:    signers,
		withBundle: true,
		extra:      map[string]string{"keys/review.pub": "trusted-key"},
	})
	cosign := fakeCosign(t, cosignMock{keyContent: "trusted-key"})

	// The working tree has another key under the same name: it is not used.
	verifyWriteFile(t, fileWrite{path: filepath.Join(c.root, "keys", "review.pub"), text: "attacker-key"})

	res := c.verify(t, signedRun{cosign: cosign})
	if !res.Applied || res.Signer != "keys/review.pub" {
		t.Fatalf("result = %+v, want applied by the anchor key", res)
	}

	// A key that the anchor does not have gives no verified signer.
	c = newSignedCase(t, signedCaseSpec{signers: signers, withBundle: true})

	res = c.verify(t, signedRun{cosign: cosign})
	wantNotApplied(t, &res, assessment.SignerNotListed)
}

// verifyMixedAuthorities is a workspace with a protected-review authority by default and a signed authority.
const verifyMixedAuthorities = "observation:\n  projects:\n    - name: a\n" + `assessments:
  trustAnchor: { ref: origin/main }
  authorities:
    - id: security-review
      role: reviewer
      reviewers: [alice@example.com]
      paths: [assessments/approvals/security/**, assessments/revocations/**]
    - id: signers
      role: reviewer
      mechanism: signed
      signers:
` + keylessSigner

func TestAuthoritiesPicksTheMechanismFromTheAnchor(t *testing.T) {
	t.Parallel()

	git := anchorRepo(map[string]string{"concordia.yaml": verifyMixedAuthorities, approvalAt: approvalYAML})
	anchor := readAnchor(t, git, "origin/main")

	root := t.TempDir()
	verifyWriteFile(t, fileWrite{path: filepath.Join(root, filepath.FromSlash(approvalAt)+".sigstore.json"), text: "{}"})

	auth := assessment.NewAuthorities(&assessment.AuthorityOptions{Git: git, Anchor: anchor, Root: root, Offline: true})

	// The default mechanism is protected-review.
	approval := parseApprovalText(t, approvalAt, approvalYAML)

	res := verifyOne(t, auth, assessment.ApprovalRecord(approval))
	if !verifyIsApplied(&res, appliedCheck{mechanism: assessment.MechanismProtectedReview}) {
		t.Errorf("protected-review result = %+v", res)
	}

	// The record names a signed authority: keyless offline is unknown.
	signedApproval := parseApprovalText(t, approvalAt, strings.Replace(approvalYAML, "authority: security-review", "authority: signers", 1))

	res = verifyOne(t, auth, assessment.ApprovalRecord(signedApproval))
	if !verifyIsUnknown(&res) || res.Mechanism != assessment.MechanismSigned {
		t.Errorf("signed result = %+v", res)
	}

	// A role other than the one the record needs is not applied.
	rec := assessment.ApprovalRecord(approval)
	rec.Role = ws.RoleException

	res = verifyOne(t, auth, rec)
	wantNotApplied(t, &res, assessment.AuthorityMismatch)
}
