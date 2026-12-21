// Package skills embeds the user-facing AI agent skills shipped in the
// repository root `skills/` directory so they are both directly installable
// via skills.sh/marketplace layouts and embedded in the Concordia binary.
package skills

import "embed"

// FS holds the embedded user-facing skill directories under skills/.
//
//go:embed all:concordia-setup
var FS embed.FS
