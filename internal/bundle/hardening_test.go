package bundle_test

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/bundle"
)

func TestBundleSafePath(t *testing.T) {
	for _, name := range []string{"", ".", "./foo", "a//b", "a/", "C:foo", "../x", "/x", `a\b`} {
		t.Run(name, func(t *testing.T) {
			if bundle.SafePath(name) {
				t.Errorf("unsafe path accepted: %q", name)
			}
		})
	}

	if !bundle.SafePath("a/b.txt") {
		t.Fatal("valid relative path rejected")
	}
}

func TestBundleWriteRejectsReservedAndDuplicateEntries(t *testing.T) {
	for _, entries := range [][]bundle.Entry{
		{{Path: bundle.ManifestPath}},
		{{Path: "a.txt"}, {Path: "a.txt"}},
	} {
		t.Run(entries[0].Path, func(t *testing.T) {
			manifest, _ := sample()

			var out bytes.Buffer

			wantREP004(t, bundle.Write(&out, &manifest, entries))

			if out.Len() != 0 {
				t.Fatal("rejected entries wrote an archive")
			}
		})
	}
}

func TestBundleOpenChecksManifest(t *testing.T) {
	cases := []struct {
		mutate func(*bundle.Manifest)
		name   string
	}{
		{func(m *bundle.Manifest) { m.Integrity.ManifestDigest = strings.Repeat("0", 64) }, "digest"},
		{func(m *bundle.Manifest) { m.Kind = "other" }, "kind"},
		{func(m *bundle.Manifest) { m.Integrity.Algorithm = "other" }, "algorithm"},
		{func(m *bundle.Manifest) { m.Integrity.Files["a/one.txt"] = "other" }, "file digest"},
		{func(m *bundle.Manifest) { m.Integrity.Files["extra"] = "other" }, "extra integrity file"},
		{func(m *bundle.Manifest) { m.Views = []bundle.View{{ID: "v", State: "invalid"}} }, "view"},
		{func(m *bundle.Manifest) { m.Files = append(m.Files, bundle.ManifestFile{Path: bundle.ManifestPath}) }, "reserved file"},
		{func(m *bundle.Manifest) { m.Files = append(m.Files, m.Files[0]) }, "duplicate file"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			archive := rebuild(t, func(name string, data []byte) (string, []byte) {
				if name != bundle.ManifestPath {
					return name, data
				}

				var manifest bundle.Manifest
				if err := json.Unmarshal(data, &manifest); err != nil {
					t.Fatal(err)
				}

				tc.mutate(&manifest)

				changed, err := json.Marshal(manifest)
				if err != nil {
					t.Fatal(err)
				}

				return name, changed
			})
			dir := t.TempDir()
			_, err := bundle.Open(archive, dir)
			wantREP004(t, err)
			wantNoExtractedFiles(t, dir)
		})
	}
}

func TestBundleOpenCleansFilesOnLateFailure(t *testing.T) {
	for _, name := range []string{"changed content", "noncanonical path"} {
		t.Run(name, func(t *testing.T) {
			archive := rebuild(t, func(path string, data []byte) (string, []byte) {
				if path == "b/two.txt" {
					if name == "noncanonical path" {
						return "./a/one.txt", data
					}

					return path, []byte("TWO")
				}

				return path, data
			})
			dir := t.TempDir()
			_, err := bundle.Open(archive, dir)
			wantREP004(t, err)
			wantNoExtractedFiles(t, dir)
		})
	}
}

func TestBundleOpenCleanupPreservesUnrelatedFiles(t *testing.T) {
	dir := t.TempDir()

	keep := filepath.Join(dir, "keep")
	if err := os.WriteFile(keep, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	archive := rebuild(t, func(name string, data []byte) (string, []byte) {
		if name == "b/two.txt" {
			return name, []byte("TWO")
		}

		return name, data
	})
	_, err := bundle.Open(archive, dir)
	wantREP004(t, err)

	data, err := os.ReadFile(keep)
	if err != nil || string(data) != "keep" {
		t.Fatalf("unrelated file changed: %q, %v", data, err)
	}
}

func wantNoExtractedFiles(t *testing.T, dir string) {
	t.Helper()

	if err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if !entry.IsDir() {
			t.Errorf("file remains after failed extraction: %s", path)
		}

		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
