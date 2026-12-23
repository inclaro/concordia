package parity

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNearestURLMappingTerminatesAtRoot(t *testing.T) {
	t.Parallel()

	if got := nearestURLMapping(t.TempDir(), "/src/architecture.json"); got != "" {
		t.Fatalf("nearestURLMapping = %q, want no mapping", got)
	}
}

func TestNearestURLMappingKeepsRootMapping(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, urlMappingFile), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := nearestURLMapping(dir, "src/architecture.json"); got != urlMappingFile {
		t.Fatalf("nearestURLMapping = %q, want %q", got, urlMappingFile)
	}
}
