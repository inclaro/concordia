package cli_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/testutil"
)

func readFile(t *testing.T, dir, rel string) string {
	t.Helper()

	return testutil.ReadFile(t, filepath.Join(dir, filepath.FromSlash(rel)))
}

func exists(dir, rel string) bool {
	_, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel)))

	return err == nil
}

// containsEvery reports whether text contains every one of the parts.
func containsEvery(text string, parts ...string) bool {
	return !slices.ContainsFunc(parts, func(part string) bool { return !strings.Contains(text, part) })
}
