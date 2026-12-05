package fsutil

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

func filePath(rel string) (string, error) {
	unified := strings.ReplaceAll(rel, `\`, "/")
	if rel == "" || strings.ContainsRune(rel, 0) {
		return "", fmt.Errorf("%w: %q is not a file path", ErrOutsideRoot, rel)
	}

	if path.Clean(unified) == "." {
		return "", fmt.Errorf("%w: %q is not a file path", ErrOutsideRoot, rel)
	}

	if isAbsoluteRel(rel, unified) {
		return "", fmt.Errorf("%w: %q is an absolute path", ErrOutsideRoot, rel)
	}

	if hasDotDotElement(unified) {
		return "", fmt.Errorf("%w: %q has a '..' element", ErrOutsideRoot, rel)
	}

	return unified, nil
}

// isAbsoluteRel reports whether rel names an absolute path on any platform. The argument unified
// is rel with backslashes turned into slashes.
func isAbsoluteRel(rel, unified string) bool {
	if hasDrivePrefix(unified) {
		return true
	}

	return strings.HasPrefix(unified, "/") || filepath.IsAbs(filepath.FromSlash(rel)) || filepath.VolumeName(rel) != ""
}

func hasDrivePrefix(unified string) bool {
	if len(unified) < 2 || unified[1] != ':' {
		return false
	}

	return strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz", rune(unified[0]))
}
