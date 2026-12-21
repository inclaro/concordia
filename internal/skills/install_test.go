package skills_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/inclaro/concordia/internal/skills"
)

func TestInstallSkillsMCPAndHooksMergesCleanly(t *testing.T) {
	t.Parallel()

	project := t.TempDir()
	writeExistingMCPConfig(t, project)

	res, err := skills.Install(&skills.Options{
		Agent:        skills.AgentClaude,
		Scope:        skills.ScopeProject,
		ProjectRoot:  project,
		InstallMCP:   true,
		InstallHooks: true,
	})
	if err != nil {
		t.Fatalf("Install: %v", err)
	}

	assertInstalledSkills(t, project, res.Installed)
	assertMCPServersMerged(t, project)

	// Idempotent re-install must not duplicate hooks.
	if _, err := skills.Install(&skills.Options{
		Agent:        skills.AgentClaude,
		Scope:        skills.ScopeProject,
		ProjectRoot:  project,
		InstallHooks: true,
	}); err != nil {
		t.Fatalf("second Install: %v", err)
	}

	assertHooksNotDuplicated(t, project)
}

func writeExistingMCPConfig(t *testing.T, project string) {
	t.Helper()

	existingMCP := `{"mcpServers":{"existing":{"command":"other-tool"}}}` + "\n"
	if err := os.WriteFile(filepath.Join(project, ".mcp.json"), []byte(existingMCP), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertInstalledSkills(t *testing.T, project string, installed []string) {
	t.Helper()

	if !slices.Equal(installed, []string{"concordia-calibrate", "concordia-connect-evidence", "concordia-dev", "concordia-pr-auditor", "concordia-review-brief", "concordia-setup"}) {
		t.Fatalf("installed = %v", installed)
	}

	for _, name := range installed {
		skillFile := filepath.Join(project, ".claude", "skills", name, "SKILL.md")
		if _, err := os.Stat(skillFile); err != nil {
			t.Errorf("missing installed skill %s: %v", skillFile, err)
		}
	}
}

func assertMCPServersMerged(t *testing.T, project string) {
	t.Helper()

	mcpBytes, err := os.ReadFile(filepath.Join(project, ".mcp.json"))
	if err != nil {
		t.Fatalf("read .mcp.json: %v", err)
	}

	var mcpDoc struct {
		MCPServers map[string]map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal(mcpBytes, &mcpDoc); err != nil {
		t.Fatalf("decode .mcp.json: %v", err)
	}

	if _, ok := mcpDoc.MCPServers["existing"]; !ok {
		t.Errorf("existing MCP server was overwritten: %+v", mcpDoc.MCPServers)
	}

	if _, ok := mcpDoc.MCPServers["concordia"]; !ok {
		t.Errorf("concordia MCP server not registered: %+v", mcpDoc.MCPServers)
	}
}

func assertHooksNotDuplicated(t *testing.T, project string) {
	t.Helper()

	hookBytes, err := os.ReadFile(filepath.Join(project, ".claude", "settings.json"))
	if err != nil {
		t.Fatalf("read settings.json: %v", err)
	}

	var hookDoc struct {
		Hooks map[string][]any `json:"hooks"`
	}
	if err := json.Unmarshal(hookBytes, &hookDoc); err != nil {
		t.Fatalf("decode settings.json: %v", err)
	}

	if len(hookDoc.Hooks["PreToolUse"]) != 1 || len(hookDoc.Hooks["PostToolUse"]) != 1 {
		t.Fatalf("hooks duplicated on re-install: %+v", hookDoc.Hooks)
	}
}
