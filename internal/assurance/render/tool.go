package render

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/inclaro/concordia/internal/assurance/renderer"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/digest"
	"github.com/inclaro/concordia/internal/procexec"
	"github.com/inclaro/concordia/internal/workspace"
)

// defaultLocator finds a renderer as `lock update` does, and any other program (bubblewrap) on PATH.
func defaultLocator(name string) (string, error) { return renderer.LocatorWith(os.Getenv)(name) }

// ResolveRequest holds the inputs for ResolveRenderer.
type ResolveRequest struct {
	Run    renderer.Runner
	Locate renderer.Locator
	Pins   Pins
	Tool   string
}

// ResolveRenderer finds the renderer, reads its identity, and compares it with the lockfile pin. A renderer that is
// missing, not pinned, or different from the pin gives a CO-PRV-003 error (exit 5) that names the expected and the
// found identity: an unpinned render would break the determinism of the output. The result is the path of the
// executable (symbolic links resolved, so the digest is the digest of the file that runs) and its identity. A pin
// may be written with or without the `v` of the version and the `sha256:` of the digest.
func ResolveRenderer(ctx context.Context, req *ResolveRequest) (string, renderer.Identity, error) {
	found, err := req.locateExecutable()
	if err != nil {
		return "", renderer.Identity{}, err
	}

	sum, err := digest.OfFile(found)
	if err != nil {
		return "", renderer.Identity{}, req.renderError(ctx, fmt.Errorf("read %s: %w", req.Tool, err))
	}

	pin, err := req.verifyPinDigest(sum)
	if err != nil {
		return "", renderer.Identity{}, err
	}

	ident, err := renderer.IdentifyWithDigest(ctx, req.Run, renderer.Executable{Tool: req.Tool, Path: found, SHA256: sum})
	if err != nil {
		return "", renderer.Identity{}, req.renderError(ctx, err)
	}

	if workspace.NormalizeRendererVersion(pin.Version) != workspace.NormalizeRendererVersion(ident.Version) {
		return "", renderer.Identity{}, req.mismatch(pin, ident)
	}

	return found, ident, nil
}

func (req *ResolveRequest) locateExecutable() (string, error) {
	locate := req.Locate
	if locate == nil {
		locate = defaultLocator
	}

	found, err := locate(req.Tool)
	if err != nil {
		return "", diag.Fail(diag.PRV003, diag.Detail(req.Tool+" was not found on PATH"))
	}

	if resolved, rerr := filepath.EvalSymlinks(found); rerr == nil {
		found = resolved
	}

	return found, nil
}

func (req *ResolveRequest) verifyPinDigest(sum string) (Pin, error) {
	// The version is unknown until the digest authorizes executing the binary.
	ident := renderer.Identity{Name: req.Tool, Version: "unknown", SHA256: sum}

	pin, ok := req.Pins[req.Tool]
	if !ok || pin.SHA256 == "" {
		return Pin{}, diag.Fail(diag.PRV003, diag.Detail(fmt.Sprintf(
			"%s %s (%s) is not pinned in the lockfile; run `concordia lock update`", req.Tool, ident.Version, ident.SHA256)))
	}

	// Compare only the digest until it authorizes the version probe.
	if !workspace.LockRenderer(pin).SameBuild(workspace.LockRenderer{Version: pin.Version, SHA256: sum}) {
		return Pin{}, req.mismatch(pin, ident)
	}

	return pin, nil
}

func (req *ResolveRequest) mismatch(pin Pin, ident renderer.Identity) error {
	return diag.Fail(diag.PRV003, diag.Detail(fmt.Sprintf(
		"expected %s %s (%s), found %s %s (%s)", req.Tool, pin.Version, pin.SHA256, req.Tool, ident.Version, ident.SHA256)))
}

func (req *ResolveRequest) renderError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}

	var spawn *procexec.SpawnError
	if errors.As(err, &spawn) || errors.Is(err, os.ErrNotExist) {
		return diag.Fail(diag.PRV003, diag.Detail(req.Tool+" cannot be started: "+err.Error()))
	}

	return diag.Fail(diag.PRV003, diag.Detail(err.Error()))
}
