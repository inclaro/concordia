//go:build unix

package fsutil_test

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/inclaro/concordia/internal/fsutil"
)

func TestWriteFileAtomicModeOverridesUmask(t *testing.T) {
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)

	p := filepath.Join(t.TempDir(), "file")
	if err := fsutil.WriteFileAtomicMode(p, []byte("content"), 0o644); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}

	if info.Mode().Perm() != 0o644 {
		t.Fatalf("mode = %o", info.Mode().Perm())
	}
}
