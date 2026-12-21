package skills_test

import (
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/inclaro/concordia/skills"
)

func TestEmbeddedSkillsExistAndHaveFrontmatter(t *testing.T) {
	t.Parallel()

	names, err := skills.Names()
	if err != nil {
		t.Fatalf("skills.Names: %v", err)
	}

	wantNames := []string{"concordia-calibrate", "concordia-connect-evidence", "concordia-dev", "concordia-pr-auditor", "concordia-review-brief", "concordia-setup"}
	if !slices.Equal(names, wantNames) {
		t.Fatalf("names = %v, want %v", names, wantNames)
	}

	checks := map[string][]string{
		"concordia-setup":            {"name: concordia-setup", "concordia cbm align", "concordia check --auto-index", "<objective>", "<process>"},
		"concordia-dev":              {"name: concordia-dev", "get_architecture_card", "PERM-PATH-001", "check_changed", "<objective>", "<process>"},
		"concordia-calibrate":        {"name: concordia-calibrate", "concordia summarize", "concordia calibrate", "concordia policy prove", "<objective>", "<process>"},
		"concordia-connect-evidence": {"name: concordia-connect-evidence", "assurance.scanners", "assurance.telemetry", "otel-service-graph", "<objective>", "<process>"},
		"concordia-pr-auditor":       {"name: concordia-pr-auditor", "concordia diff --from", "--witnesses", "concordia ratify", "<objective>", "<process>"},
		"concordia-review-brief":     {"name: concordia-review-brief", "concordia stats", "digestMode: tiered", "effectiveFpRate", "<objective>", "<process>"},
	}

	for skillName, tokens := range checks {
		assertEmbeddedSkillContains(t, skillName, tokens)
	}
}

func assertEmbeddedSkillContains(t *testing.T, skillName string, tokens []string) {
	t.Helper()

	data, err := fs.ReadFile(skills.FS, skillName+"/SKILL.md")
	if err != nil {
		t.Fatalf("read embedded %s skill: %v", skillName, err)
	}

	text := string(data)
	for _, want := range tokens {
		if !strings.Contains(text, want) {
			t.Errorf("%s/SKILL.md missing %q", skillName, want)
		}
	}
}
