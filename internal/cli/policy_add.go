package cli

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/digest"
	"github.com/inclaro/concordia/internal/fetch"
	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/policy/packs"
	"github.com/inclaro/concordia/internal/views"
	"github.com/inclaro/concordia/internal/workspace"
)

// updateLockedPack sets the pack in the lockfile when the workspace has one. A
// new lockfile is not made here: the next `check` makes it.
func updateLockedPack(app *Context, pack *workspace.LockPack) error {
	lockPath := workspace.LockPathFor(filepath.Dir(app.WorkspacePath))

	lock, found, err := workspace.ReadLock(lockPath)
	if err != nil || !found {
		return err
	}

	lock.SetPack(*pack)

	return workspace.WriteLock(lockPath, lock)
}

func policyAdd(ctx context.Context, app *Context, source string, opts *policyAddOptions) error {
	// The workspace must be valid before anything is written.
	wsp, err := app.LoadWorkspace()
	if err != nil {
		return err
	}

	doc, err := openWorkspaceDoc(app)
	if err != nil {
		return err
	}

	adder := &packAdder{app: app, wsp: wsp, doc: doc, opts: opts, source: source}

	pack, err := adder.resolve(ctx)
	if err != nil {
		return err
	}

	return adder.finish(pack)
}

// packAdder adds a pack to the workspace file of `policy add`.
type packAdder struct {
	app    *Context
	wsp    *workspace.Workspace
	doc    *workspaceDoc
	opts   *policyAddOptions
	source string
}

type resolvedPack struct {
	use  string
	text []byte
}

type vendoredTarget struct {
	use  string
	path string
	text []byte
}

type packAddOutcome struct {
	use      string
	previous string
	sha      string
	replaced bool
}

// fetchPack downloads a pack. Only `policy add` calls it.
func (a *packAdder) fetchPack(ctx context.Context) ([]byte, error) {
	shown := workspace.SanitizeURI(a.source)

	if a.app.Opts.Offline {
		return nil, diag.Fail(diag.POL016, diag.Detail("--offline is set: "+shown+" is not fetched"))
	}

	client := a.app.Deps.HTTPClient
	if client == nil {
		client = fetch.NewClient()
	}

	body, err := fetch.Get(ctx, client, a.source)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("fetch %s: %w", shown, ctx.Err())
		}

		return nil, diag.Fail(diag.POL016, diag.Detail(shown+": "+err.Error()))
	}

	if len(body) > maxPackBytes {
		return nil, diag.Fail(diag.POL016, diag.Detail(shown+": the pack is larger than 1 MiB"))
	}

	return body, nil
}

// readPackSource gives the text of the source of `policy add`: a file, or an https URL.
func (a *packAdder) readPackSource(ctx context.Context) ([]byte, error) {
	switch {
	case strings.HasPrefix(strings.ToLower(a.source), httpsPrefix):
		return a.fetchPack(ctx)
	case strings.Contains(a.source, "://"):
		return nil, usageError("the source " + workspace.SanitizeURI(a.source) + " is not supported: use builtin:<name>, a file, or an https:// URL")
	default:
		text, err := os.ReadFile(a.app.Abs(a.source))
		if err != nil {
			return nil, diag.Fail(diag.POL011, diag.Params{keyPath: fsutil.ToPosix(a.source)})
		}

		return text, nil
	}
}

// resolve gives the `use` value and the text of the pack of the source: a built-in pack,
// or a file or an https URL that it vendors.
func (a *packAdder) resolve(ctx context.Context) (*resolvedPack, error) {
	if pack, isBuiltin, err := a.builtin(); isBuiltin {
		return pack, err
	}

	text, err := a.readPackSource(ctx)
	if err != nil {
		return nil, err
	}

	use, err := a.vendor(text)
	if err != nil {
		return nil, err
	}

	return &resolvedPack{use: use, text: text}, nil
}

// builtin gives the `use` value and the text of a built-in pack when a.source names one.
func (a *packAdder) builtin() (*resolvedPack, bool, error) {
	name, isBuiltin := strings.CutPrefix(a.source, packs.Prefix)
	if !isBuiltin {
		return nil, false, nil
	}

	if name == views.PackID {
		return nil, true, diag.Fail(diag.POL001, diag.Detail(a.source+" is not added to policies.packs: "+viewsPackNote))
	}

	if a.opts.id != "" {
		return nil, true, usageError("--id does not apply to a built-in pack")
	}

	text, ok := packs.Source(name)
	if !ok {
		return nil, true, diag.Fail(diag.POL012, diag.Params{keyName: name})
	}

	return &resolvedPack{use: a.source, text: text}, true, nil
}

// vendor validates a pack text and writes it into the vendor directory.
// It gives the `use` value: the workspace-relative path of the vendored file.
func (a *packAdder) vendor(text []byte) (string, error) {
	info, problems := policy.DescribePack(policy.PolicyFile{Path: workspace.SanitizeURI(a.source), Text: string(text)})
	if err := policy.ThrowOnErrors(problems); err != nil {
		return "", err
	}

	use, err := a.vendoredUse(&info)
	if err != nil {
		return "", err
	}

	target := a.wsp.ResolveInRoot(use)

	if a.doc.find(use) != nil && !a.opts.force {
		return "", usageError(use + " is already in policies.packs: use --force to replace it")
	}

	unchanged, err := a.vendoredTargetUnchanged(&vendoredTarget{use: use, path: target, text: text})
	if err != nil {
		return "", err
	}

	if unchanged {
		return use, nil
	}

	if err := fsutil.WriteFileAtomic(target, text); err != nil {
		return "", fmt.Errorf("write %s: %w", use, err)
	}

	return use, nil
}

// vendoredUse gives the workspace-relative path of the vendored file of a pack: its id (or --id) and version.
func (a *packAdder) vendoredUse(info *policy.PackInfo) (string, error) {
	name := cmp.Or(a.opts.id, info.ID)
	if !fileNamePart.MatchString(name) || !fileNamePart.MatchString(info.Version) {
		return "", usageError(fmt.Sprintf("pack %q version %q cannot be used in a file name: pass --id with letters, digits, '.', '_', '+' or '-'", name, info.Version))
	}

	return path.Join(vendorDir, name+"@"+info.Version+vendorSuffix), nil
}

// vendoredTargetUnchanged says whether the vendored file already holds the text. A file with
// other content is an error without --force.
func (a *packAdder) vendoredTargetUnchanged(target *vendoredTarget) (bool, error) {
	if existing, readErr := os.ReadFile(target.path); readErr == nil {
		if bytes.Equal(existing, target.text) {
			return true, nil
		}

		if !a.opts.force {
			return false, usageError(target.use + " exists with other content: use --force to replace it")
		}
	}

	return false, nil
}

// finish puts the entry in the workspace file and the lockfile, and reports it.
func (a *packAdder) finish(pack *resolvedPack) error {
	replaced := a.doc.find(pack.use) != nil
	if replaced && !a.opts.force {
		return usageError(pack.use + " is already in policies.packs: use --force to replace it")
	}

	sha := digest.OfBytes(pack.text)

	entrySHA := sha
	if strings.HasPrefix(pack.use, packs.Prefix) {
		entrySHA = ""
	}

	previous := a.doc.set(packDocEntry{use: pack.use, sha: entrySHA})
	if err := a.doc.save(); err != nil {
		return err
	}

	info, _ := policy.DescribePack(policy.PolicyFile{Path: pack.use, Text: string(pack.text)})

	lockPack := workspace.LockPack{ID: info.ID, Version: info.Version, Source: pack.use, SHA256: sha}
	if err := updateLockedPack(a.app, &lockPack); err != nil {
		return err
	}

	a.app.Out(addedPackMessage(&packAddOutcome{use: pack.use, previous: previous, sha: sha, replaced: replaced}))

	return nil
}

// addedPackMessage says that the pack was added or updated, with the digests of an update.
func addedPackMessage(outcome *packAddOutcome) string {
	switch {
	case outcome.replaced && outcome.previous != "" && outcome.previous != outcome.sha:
		return "updated " + outcome.use + " (sha256 " + outcome.previous + " -> " + outcome.sha + ")\n"
	case outcome.replaced:
		return "updated " + outcome.use + "\n"
	}

	return "added " + outcome.use + "\n"
}
