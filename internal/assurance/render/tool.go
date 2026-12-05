package render

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/inclaro/concordia/internal/assurance/renderer"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/digest"
	"github.com/inclaro/concordia/internal/procexec"
)

// defaultLocator finds a renderer as `lock update` does, and any other program (bubblewrap) on PATH.
func defaultLocator(name string) (string, error) { return renderer.LocatorWith(os.Getenv)(name) }

// NormalizeVersion gives a version for comparison: the semantic version without a leading `v` and without build
// metadata (`v4.3.0+gbec5b06` is `4.3.0`).
func NormalizeVersion(version string) string {
	version, _, _ = strings.Cut(strings.TrimSpace(version), "+")

	return strings.TrimPrefix(version, "v")
}

// normalizeDigest gives a digest for comparison: lower case, without the `sha256:` prefix.
func normalizeDigest(sum string) string {
	return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(sum)), digest.Prefix)
}

// ResolveRenderer finds the renderer, reads its identity, and compares it with the lockfile pin. A renderer that is
// missing, not pinned, or different from the pin gives a CO-PRV-003 error (exit 5) that names the expected and the
// found identity: an unpinned render would break the determinism of the output. The result is the path of the
// executable (symbolic links resolved, so the digest is the digest of the file that runs) and its identity. A pin
// may be written with or without the `v` of the version and the `sha256:` of the digest.
func ResolveRenderer(ctx context.Context, run renderer.Runner, locate renderer.Locator, tool string, pins Pins) (string, renderer.Identity, error) {
	if locate == nil {
		locate = defaultLocator
	}

	found, err := locate(tool)
	if err != nil {
		return "", renderer.Identity{}, diag.Fail(diag.PRV003, diag.Detail(tool+" was not found on PATH"))
	}

	if resolved, rerr := filepath.EvalSymlinks(found); rerr == nil {
		found = resolved
	}

	sum, err := digest.OfFile(found)
	if err != nil {
		return "", renderer.Identity{}, rendererError(ctx, tool, fmt.Errorf("read %s: %w", tool, err))
	}

	// The version is unknown until the digest authorizes executing the binary.
	ident := renderer.Identity{Name: tool, Version: "unknown", SHA256: sum}

	pin, ok := pins[tool]
	if !ok || pin.SHA256 == "" {
		return "", renderer.Identity{}, diag.Fail(diag.PRV003, diag.Detail(fmt.Sprintf(
			"%s %s (%s) is not pinned in the lockfile; run `concordia lock update`", tool, ident.Version, ident.SHA256)))
	}

	if normalizeDigest(pin.SHA256) != normalizeDigest(sum) {
		return "", renderer.Identity{}, rendererMismatch(tool, pin, ident)
	}

	ident, err = renderer.IdentifyWithDigest(ctx, run, renderer.Executable{Tool: tool, Path: found, SHA256: sum})
	if err != nil {
		return "", renderer.Identity{}, rendererError(ctx, tool, err)
	}

	if NormalizeVersion(pin.Version) != NormalizeVersion(ident.Version) {
		return "", renderer.Identity{}, rendererMismatch(tool, pin, ident)
	}

	return found, ident, nil
}

func rendererMismatch(tool string, pin Pin, ident renderer.Identity) error {
	return diag.Fail(diag.PRV003, diag.Detail(fmt.Sprintf(
		"expected %s %s (%s), found %s %s (%s)", tool, pin.Version, pin.SHA256, tool, ident.Version, ident.SHA256)))
}

func rendererError(ctx context.Context, tool string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}

	var spawn *procexec.SpawnError
	if errors.As(err, &spawn) || errors.Is(err, os.ErrNotExist) {
		return diag.Fail(diag.PRV003, diag.Detail(tool+" cannot be started: "+err.Error()))
	}

	return diag.Fail(diag.PRV003, diag.Detail(err.Error()))
}
