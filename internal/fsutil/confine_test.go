package fsutil_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/inclaro/concordia/internal/fsutil"
)

func TestConfinedAccessPreservesPathPolicy(t *testing.T) {
	t.Parallel()

	root, rootLink := confinedAccessFixture(t)

	for _, tc := range []struct {
		want error
		name string
		path string
	}{
		{nil, "file", "dir/file.txt"},
		{nil, "backslash", `dir\file.txt`},
		{nil, "relative symlink", "relative-link"},
		{nil, "absolute inside symlink", "absolute-link"},
		{fsutil.ErrOutsideRoot, "outside symlink", "escape-link"},
		{fsutil.ErrOutsideRoot, "parent", "../outside.txt"},
		{fsutil.ErrOutsideRoot, "absolute", filepath.Join(filepath.Dir(root), "outside.txt")},
		{fsutil.ErrOutsideRoot, "empty", ""},
		{fs.ErrNotExist, "missing", "missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			for _, dir := range []string{root, rootLink} {
				checkConfinedAccess(t, dir, tc.path, tc.want)
			}
		})
	}
}

func confinedAccessFixture(t *testing.T) (root, rootLink string) {
	t.Helper()

	base := t.TempDir()
	root = filepath.Join(base, "root")
	rootLink = filepath.Join(base, "root-link")
	writeFile(t, filepath.Join(root, "dir", "file.txt"), "inside")
	writeFile(t, filepath.Join(base, "outside.txt"), "secret")

	for _, link := range []struct{ name, target string }{
		{filepath.Join(root, "relative-link"), "dir/file.txt"},
		{filepath.Join(root, "absolute-link"), filepath.Join(root, "dir", "file.txt")},
		{filepath.Join(root, "escape-link"), filepath.Join(base, "outside.txt")},
		{rootLink, root},
	} {
		if err := os.Symlink(link.target, link.name); err != nil {
			t.Skipf("no symbolic links: %v", err)
		}
	}

	return root, rootLink
}

func checkConfinedAccess(t *testing.T, root, path string, want error) {
	t.Helper()

	data, err := fsutil.ReadFileConfined(root, path)
	if !errors.Is(err, want) {
		t.Fatalf("read %q: %v, want %v", root, err, want)
	}

	if err == nil && string(data) != "inside" {
		t.Errorf("read = %q, want inside", data)
	}

	info, err := fsutil.StatConfined(root, path)
	if !errors.Is(err, want) {
		t.Fatalf("stat %q: %v, want %v", root, err, want)
	}

	if err != nil {
		return
	}

	if !info.Mode().IsRegular() {
		t.Errorf("stat = %v, want a regular file", info)
	}

	if info.Size() != int64(len("inside")) {
		t.Errorf("size = %d, want inside file length", info.Size())
	}
}
