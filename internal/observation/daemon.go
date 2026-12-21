package observation

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	cbmBinaryUnix    = "codebase-memory-mcp"
	cbmBinaryWindows = "codebase-memory-mcp.exe"
)

// RunningDaemon describes a live codebase-memory-mcp daemon owned by the current OS user.
type RunningDaemon struct {
	Executable string
	SHA256     string
	Version    string
}

// DiscoverRunningExecutable finds the resolved executable path of an already-running
// codebase-memory-mcp process owned by the current OS user, so Concordia can share
// the active per-user CBM daemon with AI coding agents instead of triggering a build
// fingerprint conflict (CO-OBS-001). Returns ("", false) when none is running or when
// process inspection is unsupported on this OS.
func DiscoverRunningExecutable() (string, bool) {
	return discoverRunningExecutableOS()
}

// CandidateExecutables lists distinct resolved paths of codebase-memory-mcp binaries
// found on pathEnv and in common user/agent installation directories.
func CandidateExecutables(pathEnv, homeDir string) []string {
	binary := cbmBinaryName()
	dirs := candidateSearchDirs(pathEnv, homeDir)
	seen := map[string]struct{}{}
	out := make([]string, 0, len(dirs))

	for _, dir := range dirs {
		resolved, ok := resolveCandidateBinary(dir, binary)
		if !ok {
			continue
		}

		if _, dup := seen[resolved]; dup {
			continue
		}

		seen[resolved] = struct{}{}
		out = append(out, resolved)
	}

	return out
}

func cbmBinaryName() string {
	if runtime.GOOS == "windows" {
		return cbmBinaryWindows
	}

	return cbmBinaryUnix
}

func candidateSearchDirs(pathEnv, homeDir string) []string {
	dirs := filepath.SplitList(pathEnv)
	if homeDir != "" {
		dirs = append(dirs,
			filepath.Join(homeDir, ".local", "bin"),
			filepath.Join(homeDir, ".cargo", "bin"),
		)
	}

	if runtime.GOOS != "windows" {
		dirs = append(dirs, "/usr/local/bin", "/opt/homebrew/bin")
	}

	return dirs
}

func resolveCandidateBinary(dir, binary string) (string, bool) {
	if strings.TrimSpace(dir) == "" {
		return "", false
	}

	candidate := filepath.Join(dir, binary)

	info, err := os.Stat(candidate)
	if err != nil || info.IsDir() {
		return "", false
	}

	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return filepath.Clean(candidate), true
	}

	return resolved, true
}
