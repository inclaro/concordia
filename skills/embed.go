// Package skills embeds the user-facing AI agent skills shipped in the
// repository root `skills/` directory so they are both directly installable
// via skills.sh/marketplace layouts and embedded in the Concordia binary.
package skills

import (
	"embed"
	"io/fs"
	"slices"
)

// FS holds the embedded user-facing skill directories under skills/.
//
//go:embed all:concordia-setup all:concordia-dev all:concordia-calibrate all:concordia-connect-evidence all:concordia-pr-auditor all:concordia-review-brief
var FS embed.FS

// Names returns the sorted names of every embedded skill directory.
func Names() ([]string, error) {
	entries, err := fs.ReadDir(FS, ".")
	if err != nil {
		return nil, err
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}

	slices.Sort(names)

	return names, nil
}
