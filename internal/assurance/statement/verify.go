package statement

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/cosign"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/workspace"
)

// Signature is how far the signature of a statement is verified.
type Signature string

// Signature states.
const (
	// SignatureNone: the statement carries no signature that cosign can verify (a bare statement or a DSSE envelope
	// without a Sigstore bundle).
	SignatureNone Signature = "none"
	// SignatureNoProducer: the statement is signed, but the workspace declares no producer to verify it with.
	SignatureNoProducer Signature = "no-producer"
	// SignatureUnavailable: verification could not run because of --offline without a trusted root file. cosign was
	// not started.
	SignatureUnavailable Signature = "unavailable"
	// SignatureFailed: cosign ran and no declared producer verified the signature (also: the statement was changed
	// after signing).
	SignatureFailed Signature = "failed"
	// SignatureVerified: a declared producer verified the signature.
	SignatureVerified Signature = "verified"
)

// SubjectCheck says whether the subject digest was compared with the digest of the artifact or file it names.
type SubjectCheck string

// Subject check states.
const (
	// SubjectUnchecked: no digest was given to compare. Provenance statements are like this: they name an image
	// digest, and the lineage evaluator links them to an occurrence by that digest.
	SubjectUnchecked SubjectCheck = "unchecked"
	SubjectMatches   SubjectCheck = "matches"
	SubjectDiffers   SubjectCheck = "differs"
)

// Verification is the outcome of verifying one statement: the checks that were made and what they found.
type Verification struct {
	Signature Signature
	// ProducerID is the id of the declared producer whose signature verified, when Signature is SignatureVerified.
	ProducerID string
	Subject    SubjectCheck
	// Failure is the reason of a failed signature, for the diagnostic. It is empty otherwise.
	Failure string
}

// Diagnostics gives the CO-PRV-009 warnings of the verification of the file at path: one for a failed signature and
// one for a subject digest that differs.
func (v Verification) Diagnostics(path string) []diag.Diagnostic {
	var out []diag.Diagnostic

	source := diag.WithSource(diag.Source{URI: path})

	if v.Signature == SignatureFailed {
		out = append(out, diag.New(diag.PRV009, diag.Detail(path+": "+v.Failure), source))
	}

	if v.Subject == SubjectDiffers {
		out = append(out, diag.New(diag.PRV009, diag.Detail(path+": the subject digest does not match the digest of the artifact it names"), source))
	}

	return out
}

// Verifier verifies statements with cosign. It finds cosign once, and only when a verification needs it. A Verifier
// is safe for concurrent use.
type Verifier struct {
	Getenv func(string) string
	exe    string
	mu     sync.Mutex
}

// VerifyInput is what one verification needs.
type VerifyInput struct {
	Expected    *Digest
	Path        string
	Root        string
	TrustedRoot string
	Loaded      Loaded
	Producers   []workspace.Producer
	Offline     bool
}

// Verify checks the subject digest and the signature of a statement against the declared producers.
//
// --offline is decided before cosign is looked for (design D24): without a trusted root file the signature stays
// unverified (SignatureUnavailable) whether cosign exists or not. Only a verification that has to run and cannot
// find cosign gives an error, the CO-WRK-014 error with exit code 5.
//
// The producers are tried one by one; those trusted for the claim kind of the statement come first, then the others
// by id, so that a statement from a producer that may not attest this kind is still verified (and reported as
// not trusted for the claim). When none verifies, the signature failed: cosign cannot tell a changed statement from
// the signature of an undeclared identity, so the two look the same.
func (v *Verifier) Verify(ctx context.Context, input *VerifyInput) (Verification, error) {
	out := Verification{Signature: SignatureNone, Subject: SubjectUnchecked}

	if input.Expected != nil {
		out.Subject = SubjectDiffers
		if input.Loaded.Statement.Names(*input.Expected) {
			out.Subject = SubjectMatches
		}
	}

	if input.Loaded.Form != FormBundle {
		return out, nil
	}

	switch {
	case len(input.Producers) == 0:
		out.Signature = SignatureNoProducer

		return out, nil
	case offlineUnavailable(input):
		out.Signature = SignatureUnavailable

		return out, nil
	}

	exe, err := v.path()
	if err != nil {
		return Verification{}, err
	}

	if err := out.verifyProducers(ctx, exe, input); err != nil {
		return Verification{}, err
	}

	return out, nil
}

func (out *Verification) verifyProducers(ctx context.Context, exe string, input *VerifyInput) error {
	predicateType := input.Loaded.Statement.PredicateType
	kind := ClaimKind(predicateType)

	var failure string

	ordered := orderProducers(input.Producers, kind)

	for i := range ordered {
		if input.Offline && isRemoteKey(&ordered[i]) {
			continue
		}

		err := verifyProducer(ctx, exe, &ordered[i], input)

		if err != nil && ctx.Err() != nil {
			return ctx.Err()
		}

		if err == nil {
			out.Signature = SignatureVerified
			out.ProducerID = ordered[i].ID

			return nil
		}

		if failure == "" {
			failure = err.Error()
		}
	}

	out.Signature = SignatureFailed
	out.Failure = failure

	return nil
}

func verifyProducer(ctx context.Context, exe string, producer *workspace.Producer, input *VerifyInput) error {
	opts, err := signer(producer, input)
	if err != nil {
		return err
	}

	return cosign.VerifyBlobAttestation(ctx, &cosign.VerifyAttestationRequest{
		Cosign: exe, Bundle: input.Path, PredicateType: input.Loaded.Statement.PredicateType, Options: opts,
	})
}

// path gives the cosign executable, looked up once.
func (v *Verifier) path() (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.exe != "" {
		return v.exe, nil
	}

	getenv := v.Getenv
	if getenv == nil {
		getenv = func(string) string { return "" }
	}

	exe, err := cosign.Path(getenv)
	if err != nil {
		var failure *diag.Error
		if errors.As(err, &failure) {
			return "", failure
		}

		return "", err
	}

	v.exe = exe

	return exe, nil
}

// orderProducers puts the producers trusted for the claim kind first, then the others, each group by id.
func orderProducers(producers []workspace.Producer, kind string) []workspace.Producer {
	sorted := slices.Clone(producers)
	slices.SortStableFunc(sorted, func(a, b workspace.Producer) int {
		aTrusted, bTrusted := slices.Contains(a.Claims, kind), slices.Contains(b.Claims, kind)

		switch {
		case aTrusted && !bTrusted:
			return -1
		case !aTrusted && bTrusted:
			return 1
		}

		return canonjson.CompareUTF16(a.ID, b.ID)
	})

	return sorted
}

func isRemoteKey(producer *workspace.Producer) bool {
	auth := producer.Authentication

	return auth.Method == workspace.AuthCosignKey && strings.Contains(auth.Key, "://") && !strings.HasPrefix(auth.Key, "env://")
}

func hasOfflineProducer(producers []workspace.Producer) bool {
	for i := range producers {
		if !isRemoteKey(&producers[i]) {
			return true
		}
	}

	return false
}

func offlineUnavailable(input *VerifyInput) bool {
	if !input.Offline {
		return false
	}

	return input.TrustedRoot == "" || !hasOfflineProducer(input.Producers)
}

// signer turns the authentication of a producer into cosign verification options.
func signer(producer *workspace.Producer, input *VerifyInput) (cosign.VerifyOptions, error) {
	opts := cosign.VerifyOptions{TrustedRoot: input.TrustedRoot}

	switch producer.Authentication.Method {
	case workspace.AuthCosignKey:
		key, err := signerKey(input.Root, producer.Authentication.Key)
		if err != nil {
			return opts, fmt.Errorf("producer %s key: %w", producer.ID, err)
		}

		opts.Key = key
	case workspace.AuthCosignKeyless:
		opts.Identity = producer.Authentication.Identity
		opts.Issuer = producer.Authentication.Issuer
	}

	return opts, nil
}

// signerKey confines file keys while leaving KMS and environment references unchanged.
func signerKey(root, key string) (string, error) {
	if strings.Contains(key, "://") {
		return key, nil
	}

	if filepath.IsAbs(key) {
		rel, err := filepath.Rel(root, key)
		if err != nil {
			return "", err
		}

		key = rel
	}

	return fsutil.Confine(root, filepath.ToSlash(key))
}
