package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSkillsListAndInstallCommands(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	listed := runIn(t, dir, "skills", "list")
	if listed.Code != 0 {
		t.Fatalf("skills list exit = %d, stderr = %q", listed.Code, listed.Stderr)
	}

	for _, want := range []string{"concordia-dev", "concordia-setup"} {
		if !strings.Contains(listed.Stdout, want) {
			t.Errorf("skills list missing %q:\n%s", want, listed.Stdout)
		}
	}

	installed := runIn(t, dir, "skills", "install", "--agent", "antigravity", "--mcp")
	if installed.Code != 0 {
		t.Fatalf("skills install exit = %d, stderr = %q", installed.Code, installed.Stderr)
	}

	if _, err := os.Stat(filepath.Join(dir, ".agents", "skills", "concordia-dev", "SKILL.md")); err != nil {
		t.Errorf("missing concordia-dev skill: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dir, ".gemini", "mcp.json")); err != nil {
		t.Errorf("missing antigravity mcp.json: %v", err)
	}
}
