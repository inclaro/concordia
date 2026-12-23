// Package cosign runs the cosign executable to sign and to verify a blob. It is the one place that knows the
// cosign command line: `concordia export bundle --sign`, `concordia export verify --verify-signature`,
// `concordia assessment approve --sign`, and the verification of signed approval records all use it.
//
// The package starts cosign through internal/procexec and never uses a shell. Verification runs
// `cosign verify-blob --bundle=<bundle> [--key=K | --certificate-identity=I --certificate-oidc-issuer=S]
// [--trusted-root=R] -- <blob>`; the signed in-toto statements of internal/assurance/statement use
// `cosign verify-blob-attestation` (VerifyBlobAttestation) with the same signer options. With cosign 3 (the pinned version), signing writes to the public transparency log and
// verification fetches the Sigstore trusted root, so both need network access unless a trusted root file is given.
package cosign

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"time"

	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/procexec"
)

const (
	// Timeout is the time that one cosign call may take.
	Timeout = 5 * time.Minute

	// stderrTail is the number of trailing characters of the cosign error output that a diagnostic keeps.
	stderrTail = 2000

	// BundleSuffix is appended to the path of a signed blob to give the path of its sigstore bundle.
	BundleSuffix = ".sigstore.json"

	// flagBundle is the flag that gives the sigstore bundle path.
	flagBundle = "--bundle"

	// EnvVar names the environment variable that overrides the cosign executable.
	EnvVar = "COSIGN"
)

// Path gives the cosign executable: $COSIGN, else the one on PATH. getenv reads the environment. It gives a
// CO-WRK-014 error (exit 5) when cosign is not found.
func Path(getenv func(string) string) (string, error) {
	if p := getenv(EnvVar); p != "" {
		return p, nil
	}

	p, err := exec.LookPath("cosign")
	if err != nil {
		return "", diag.Fail(diag.WRK014, diag.Detail("cosign was not found on PATH"))
	}

	return p, nil
}

// BundlePath gives the path of the sigstore bundle of a signed blob.
func BundlePath(blob string) string { return blob + BundleSuffix }

// SignRequest gives the cosign executable, blob path, optional bundle path, and optional signing key reference
// for SignBlob and SignBlobTo. An empty Key means keyless signing.
type SignRequest struct {
	Cosign string
	Blob   string
	Bundle string
	Key    string
}

// SignBlob signs the file req.Blob with `cosign sign-blob --yes --bundle` and gives the path of the bundle,
// which is BundlePath(req.Blob). An empty req.Key means keyless signing. Failures are CO-REP-003 errors (exit 5).
func SignBlob(ctx context.Context, req *SignRequest) (string, error) {
	bundle := BundlePath(req.Blob)
	target := *req
	target.Bundle = bundle

	if err := SignBlobTo(ctx, &target); err != nil {
		return "", err
	}

	return bundle, nil
}

// SignBlobTo is SignBlob with the bundle written to req.Bundle. A signed record uses it: the blob is the
// canonical JSON of the record in a temporary file, and the bundle goes beside the record file.
func SignBlobTo(ctx context.Context, req *SignRequest) error {
	args := []string{"sign-blob", "--yes", flagBundle + "=" + req.Bundle}
	if req.Key != "" {
		args = append(args, "--key="+req.Key)
	}

	args = append(args, "--", req.Blob)

	res, err := procexec.Run(ctx, req.Cosign, args, procexec.Options{Timeout: Timeout})

	var spawn *procexec.SpawnError

	switch {
	case errors.As(err, &spawn):
		return diag.Fail(diag.REP003, diag.Detail(spawn.Error()))
	case err != nil:
		return diag.Fail(diag.REP003, diag.Detail(err.Error()))
	case res.TimedOut:
		return diag.Fail(diag.REP003, diag.Detail("cosign timed out after "+Timeout.String()))
	case res.Code != 0:
		return diag.Fail(diag.REP003, diag.Detail(lastChars(res.Stderr, stderrTail)))
	}

	return nil
}

// VerifyOptions say which signer a signature must come from. Key is a cosign public key reference. Identity and
// Issuer give the certificate identity and the OIDC issuer of a keyless signature. Verification requires either
// a key or both a certificate identity and an issuer, never both signer modes.
type VerifyOptions struct {
	Key      string
	Identity string
	Issuer   string
	// TrustedRoot is a Sigstore trusted root file. cosign 3 checks every signature (keyed or keyless) against the
	// trusted root, which it fetches over the network unless this file is given; with it, verification runs offline.
	TrustedRoot string
}

// Keyless says whether the options verify a keyless signature.
func (o VerifyOptions) Keyless() bool { return o.Key == "" }

func (o VerifyOptions) validate() error {
	hasCertificate := o.Identity != "" || o.Issuer != ""
	if o.Key != "" && hasCertificate {
		return diag.Fail(diag.WRK010, diag.Detail("signer: a key and a certificate identity are both set"))
	}

	missingCertificate := o.Identity == "" || o.Issuer == ""
	if o.Key == "" && missingCertificate {
		return diag.Fail(diag.WRK010, diag.Detail("signer: a key or both a certificate identity and an issuer are required"))
	}

	return nil
}

// ErrorKind classifies a failed verification.
type ErrorKind string

// The kinds of verification failure.
const (
	// KindMissingBundle: the bundle file does not exist.
	KindMissingBundle ErrorKind = "missing-bundle"
	// KindCannotRun: cosign could not start or timed out.
	KindCannotRun ErrorKind = "cannot-run"
	// KindNotVerified: cosign ran and rejected the signature.
	KindNotVerified ErrorKind = "not-verified"
)

// VerifyError is a verification that did not succeed. Detail is the sentence of the CO-REP-004 diagnostic.
type VerifyError struct {
	Kind   ErrorKind
	Detail string
}

// Error gives the detail.
func (f *VerifyError) Error() string { return f.Detail }

// Diagnostic gives the CO-REP-004 error (exit 2) of the failure.
func (f *VerifyError) Diagnostic() *diag.Error { return diag.Fail(diag.REP004, diag.Detail(f.Detail)) }

// VerifyBlobRequest gives the cosign executable, blob path, sigstore bundle path, and signer options for
// VerifyBlob.
type VerifyBlobRequest struct {
	Cosign  string
	Blob    string
	Bundle  string
	Options VerifyOptions
}

// VerifyBlob runs `cosign verify-blob` for the file req.Blob and its sigstore bundle req.Bundle. It gives nil
// when cosign accepts the signature, a CO-WRK-010 error for invalid signer options, and a *VerifyError otherwise.
func VerifyBlob(ctx context.Context, req *VerifyBlobRequest) error {
	if err := req.Options.validate(); err != nil {
		return err
	}

	args := append([]string{"verify-blob", flagBundle + "=" + req.Bundle}, req.Options.signerArgs()...)
	args = append(args, "--", req.Blob)

	return (&verifyCall{cosign: req.Cosign, bundle: req.Bundle, args: args}).run(ctx)
}

// VerifyAttestationRequest gives the cosign executable, sigstore bundle path, expected predicate type, and
// signer options for VerifyBlobAttestation.
type VerifyAttestationRequest struct {
	Cosign        string
	Bundle        string
	PredicateType string
	Options       VerifyOptions
}

// VerifyBlobAttestation runs `cosign verify-blob-attestation --bundle=<bundle> --type=<predicateType>
// --check-claims=false` for the sigstore bundle of an in-toto attestation. It gives nil when cosign accepts the
// signature and the predicate type, a CO-WRK-010 error for invalid signer options, and a *VerifyError otherwise.
//
// cosign checks the signature, the signer, and the predicate type only. It does not compare the subject digest:
// the caller compares it (design D5), because the subject of an attestation is often an image digest or a commit,
// not a file that cosign could hash.
func VerifyBlobAttestation(ctx context.Context, req *VerifyAttestationRequest) error {
	if err := req.Options.validate(); err != nil {
		return err
	}

	args := append([]string{
		"verify-blob-attestation",
		flagBundle + "=" + req.Bundle,
		"--type=" + req.PredicateType,
		"--check-claims=false",
	}, req.Options.signerArgs()...)

	return (&verifyCall{cosign: req.Cosign, bundle: req.Bundle, args: args}).run(ctx)
}

// signerArgs are the flags that say who must have signed and which trusted root to use.
func (o VerifyOptions) signerArgs() []string {
	args := make([]string, 0, 3)

	if o.Key != "" {
		args = append(args, "--key="+o.Key)
	}

	if o.Identity != "" {
		args = append(args, "--certificate-identity="+o.Identity)
	}

	if o.Issuer != "" {
		args = append(args, "--certificate-oidc-issuer="+o.Issuer)
	}

	if o.TrustedRoot != "" {
		args = append(args, "--trusted-root="+o.TrustedRoot)
	}

	return args
}

// verifyCall holds the executable, bundle path, and command-line arguments of one cosign verification run.
type verifyCall struct {
	cosign string
	bundle string
	args   []string
}

// run starts cosign with a verification command line and classifies the outcome.
func (c *verifyCall) run(ctx context.Context) error {
	if _, err := os.Stat(c.bundle); err != nil {
		return &VerifyError{Kind: KindMissingBundle, Detail: "signature file " + c.bundle + " not found"}
	}

	res, err := procexec.Run(ctx, c.cosign, c.args, procexec.Options{Timeout: Timeout})

	switch {
	case err != nil:
		return &VerifyError{Kind: KindCannotRun, Detail: "cosign could not run: " + err.Error()}
	case res.TimedOut:
		return &VerifyError{Kind: KindCannotRun, Detail: "cosign timed out after " + Timeout.String()}
	case res.Code != 0:
		return &VerifyError{Kind: KindNotVerified, Detail: "signature not verified: " + lastChars(res.Stderr, stderrTail)}
	}

	return nil
}
