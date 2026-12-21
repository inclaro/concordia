package render

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/assurance"
	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/digest"
)

// Gap kinds of the confinement layers.
const (
	GapPathEscape    = "path-escape"
	GapSymlink       = "symlink"
	GapMissingSource = "missing-source"
	GapSpecialFile   = "special-file"
)

const (
	// dirMode and fileMode are the modes of the confined copy: only the user of Concordia can read it.
	dirMode  = 0o700
	fileMode = 0o600
)

// workdir is the confined directory of one render (design D4 layer 4): the declared inputs are copied into in, the
// renderer runs there, and home is its HOME and cache. Nothing outside it is read by the renderer.
type workdir struct {
	dir  string
	in   string
	home string
}

func newWorkdir() (*workdir, error) {
	dir, err := os.MkdirTemp("", "concordia-render-")
	if err != nil {
		return nil, fmt.Errorf("create render directory: %w", err)
	}

	work := &workdir{dir: dir, in: filepath.Join(dir, "in"), home: filepath.Join(dir, "home")}

	for _, d := range []string{
		work.in, work.home, filepath.Join(work.home, "tmp"), filepath.Join(work.home, "cache"),
		filepath.Join(work.home, "config"), filepath.Join(work.home, "data"),
	} {
		if err := os.MkdirAll(d, dirMode); err != nil {
			_ = os.RemoveAll(dir)

			return nil, fmt.Errorf("create render directory: %w", err)
		}
	}

	return work, nil
}

func (w *workdir) close() { _ = os.RemoveAll(w.dir) }

// scrub removes the temporary directory from a text, so that no temporary path reaches a diagnostic or a result.
func (w *workdir) scrub(text string) string {
	text = strings.ReplaceAll(text, w.in, ".")

	return strings.ReplaceAll(text, w.dir, "<render>")
}

// copier copies declared paths from the workspace root into a workdir.
type copier struct {
	// files are the workspace-relative files with the digest of their content, the input of the input digest.
	files map[string]string
	root  string
	in    string
	// copied are the workspace-relative paths that were copied whole.
	copied []copyTarget
}

// copyTarget pairs a confined filesystem path with its workspace-relative path.
type copyTarget struct {
	src string
	rel string
}

func (target copyTarget) child(entry os.DirEntry) copyTarget {
	return copyTarget{
		src: filepath.Join(target.src, entry.Name()),
		rel: path.Join(target.rel, entry.Name()),
	}
}

func (target copyTarget) isCoveredBy(other copyTarget) bool {
	if other.rel == "." || target.rel == other.rel {
		return true
	}

	return strings.HasPrefix(target.rel, other.rel+"/")
}

func newCopier(root string, w *workdir) *copier {
	return &copier{root: root, in: w.in, files: map[string]string{}}
}

// covered says that target is inside a path that was copied already.
func (c *copier) covered(target copyTarget) bool {
	for _, prior := range c.copied {
		if target.isCoveredBy(prior) {
			return true
		}
	}

	return false
}

// clean checks a declared path: relative, no `..` that leaves the root, "/" separators.
func clean(rel string) (string, *assurance.Gap) {
	cleaned := path.Clean(strings.ReplaceAll(rel, `\`, "/"))

	if path.IsAbs(cleaned) || leavesRoot(cleaned) {
		return "", &assurance.Gap{Kind: GapPathEscape, Detail: "the path " + rel + " leaves the workspace root", Path: rel}
	}

	return cleaned, nil
}

// leavesRoot says whether a cleaned relative path climbs above the directory it is relative to.
func leavesRoot(cleaned string) bool {
	const parent = ".."

	return cleaned == parent || strings.HasPrefix(cleaned, parent+"/")
}

// copy copies the file or directory rel into the workdir at the same relative place. It fails with a gap, and
// copies nothing more, when the path leaves the root, does not exist, or holds a symbolic link anywhere (also on
// the way from the root). A symbolic link is never followed and its target is never read.
func (c *copier) copy(rel string) *assurance.Gap {
	cleaned, gap := clean(rel)
	if gap != nil {
		return gap
	}

	target := copyTarget{src: c.root, rel: cleaned}
	if c.covered(target) {
		return nil
	}

	// Walk the components from the root with Lstat: a link in any component is a link out of the declared paths.
	target, gap = c.resolveTarget(target)
	if gap != nil {
		return gap
	}

	if err := c.copyTree(target); err != nil {
		return err
	}

	c.copied = append(c.copied, target)

	return nil
}

func (c *copier) resolveTarget(target copyTarget) (copyTarget, *assurance.Gap) {
	if target.rel == "." {
		return target, nil
	}

	for _, part := range strings.Split(target.rel, "/") {
		target.src = filepath.Join(target.src, part)

		info, err := os.Lstat(target.src)

		switch {
		case err != nil:
			return copyTarget{}, &assurance.Gap{Kind: GapMissingSource, Detail: "the declared path " + target.rel + " does not exist", Path: target.rel}
		case info.Mode()&fs.ModeSymlink != 0:
			return copyTarget{}, &assurance.Gap{Kind: GapSymlink, Detail: "the path " + target.rel + " is or contains a symbolic link, which is not followed", Path: target.rel}
		}
	}

	return target, nil
}

func (c *copier) copyTree(target copyTarget) *assurance.Gap {
	info, err := os.Lstat(target.src)
	if err != nil {
		return &assurance.Gap{Kind: GapMissingSource, Detail: "the declared path " + target.rel + " does not exist", Path: target.rel}
	}

	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		return &assurance.Gap{Kind: GapSymlink, Detail: "the path " + target.rel + " is a symbolic link, which is not followed", Path: target.rel}
	case info.IsDir():
		return c.copyDir(target)
	case info.Mode().IsRegular():
		return c.copyFile(target)
	default:
		return &assurance.Gap{Kind: GapSpecialFile, Detail: "the path " + target.rel + " is not a regular file or directory", Path: target.rel}
	}
}

func (c *copier) copyDir(target copyTarget) *assurance.Gap {
	entries, err := os.ReadDir(target.src)
	if err != nil {
		return &assurance.Gap{Kind: GapMissingSource, Detail: "the directory " + target.rel + " cannot be read: " + err.Error(), Path: target.rel}
	}

	if err := os.MkdirAll(filepath.Join(c.in, filepath.FromSlash(target.rel)), dirMode); err != nil {
		return &assurance.Gap{Kind: GapMissingSource, Detail: err.Error(), Path: target.rel}
	}

	for _, entry := range entries {
		if entry.Name() == ".git" {
			continue
		}

		if gap := c.copyTree(target.child(entry)); gap != nil {
			return gap
		}
	}

	return nil
}

// copyFile copies one regular file and records the digest of its content. target.src is below the declared path and was
// checked with Lstat on every component, so no link is followed.
func (c *copier) copyFile(target copyTarget) *assurance.Gap {
	input, err := os.OpenInRoot(filepath.Dir(target.src), filepath.Base(target.src))
	if err != nil {
		return &assurance.Gap{Kind: GapMissingSource, Detail: "the file " + target.rel + " cannot be read: " + err.Error(), Path: target.rel}
	}
	defer func() { _ = input.Close() }()

	return c.writeConfinedFile(target, input)
}

func (c *copier) writeConfinedFile(target copyTarget, input *os.File) *assurance.Gap {
	dest := filepath.Join(c.in, filepath.FromSlash(target.rel))
	if err := os.MkdirAll(filepath.Dir(dest), dirMode); err != nil {
		return &assurance.Gap{Kind: GapMissingSource, Detail: err.Error(), Path: target.rel}
	}

	root, err := os.OpenRoot(c.in)
	if err != nil {
		return &assurance.Gap{Kind: GapMissingSource, Detail: err.Error(), Path: target.rel}
	}
	defer func() { _ = root.Close() }()

	out, err := root.OpenFile(filepath.FromSlash(target.rel), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, fileMode)
	if err != nil {
		return &assurance.Gap{Kind: GapMissingSource, Detail: err.Error(), Path: target.rel}
	}

	hash := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(out, hash), input)
	closeErr := out.Close()

	if copyErr != nil {
		return &assurance.Gap{Kind: GapMissingSource, Detail: copyErr.Error(), Path: target.rel}
	}

	if closeErr != nil {
		return &assurance.Gap{Kind: GapMissingSource, Detail: closeErr.Error(), Path: target.rel}
	}

	c.files[target.rel] = digest.Prefix + hex.EncodeToString(hash.Sum(nil))

	return nil
}

// inputDigest is the digest of the copied files that include accepts (path and content digest, sorted; nil accepts
// all) and of the settings that change the output: tool, release, namespace, and the values files in order.
func (c *copier) inputDigest(include func(string) bool, settings ...string) string {
	paths := make([]string, 0, len(c.files))

	for p := range c.files {
		if include == nil || include(p) {
			paths = append(paths, p)
		}
	}

	slices.SortFunc(paths, canonjson.CompareUTF16)

	h := sha256.New()

	for _, s := range settings {
		_, _ = fmt.Fprintf(h, "setting\x00%s\n", s)
	}

	for _, p := range paths {
		_, _ = fmt.Fprintf(h, "file\x00%s\x00%s\n", p, c.files[p])
	}

	return digest.Prefix + hex.EncodeToString(h.Sum(nil))
}
