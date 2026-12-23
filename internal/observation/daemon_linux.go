//go:build linux

package observation

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// discoverRunningExecutableOS inspects /proc for an active codebase-memory-mcp
// process owned by the current user and returns its resolved executable path.
func discoverRunningExecutableOS() (string, bool) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return "", false
	}

	selfUID := os.Getuid()
	selfPID := os.Getpid()

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid == selfPID {
			continue
		}

		if exe, ok := inspectProcCbm(entry.Name(), selfUID); ok {
			return exe, true
		}
	}

	return "", false
}

func inspectProcCbm(pidName string, wantUID int) (string, bool) {
	procDir := "/proc/" + pidName
	if !isProcOwnedBy(procDir, wantUID) {
		return "", false
	}

	cmdline, err := os.ReadFile(filepath.Join(procDir, "cmdline")) //nolint:gosec // reading local /proc/<pid>/cmdline for current UID only.
	if err != nil || !isCbmCmdline(cmdline) {
		return "", false
	}

	return resolveProcExecutable(procDir)
}

func isProcOwnedBy(procDir string, wantUID int) bool {
	info, err := os.Stat(procDir)
	if err != nil {
		return false
	}

	stat, ok := info.Sys().(*syscall.Stat_t)

	return ok && int(stat.Uid) == wantUID
}

func resolveProcExecutable(procDir string) (string, bool) {
	exe, err := os.Readlink(filepath.Join(procDir, "exe"))
	if err != nil || strings.HasSuffix(exe, " (deleted)") {
		return "", false
	}

	resolved, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return filepath.Clean(exe), true
	}

	return resolved, true
}

func isCbmCmdline(raw []byte) bool {
	if len(raw) == 0 {
		return false
	}

	parts := bytes.Split(raw, []byte{0})
	if len(parts) == 0 || len(parts[0]) == 0 {
		return false
	}

	base := filepath.Base(string(parts[0]))
	if base != cbmBinaryUnix {
		return false
	}

	// Prefer the long-lived daemon process, or any active CBM MCP session sharing it.
	const cbmSubcmdVersion = "version"

	for _, arg := range parts[1:] {
		if string(arg) == versionFlag || string(arg) == cbmSubcmdVersion {
			return false
		}
	}

	return true
}
