package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWritableUsesFilesystemAccess(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	if !writable(file) || !writable(dir) {
		t.Fatal("writable file or directory refused")
	}

	data, err := os.ReadFile(file)
	if err != nil || string(data) != "keep" {
		t.Fatalf("file altered: %q, %v", data, err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary probe left behind: %v, %v", entries, err)
	}
}

func TestWritableRefusesReadOnlyDirectory(t *testing.T) {
	t.Parallel()

	if os.Geteuid() == 0 {
		t.Skip("root bypasses permission checks")
	}

	dir := t.TempDir()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Error(err)
		}
	})

	if writable(dir) {
		t.Fatal("read-only directory accepted")
	}
}
