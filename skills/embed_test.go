package skills_test

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/inclaro/concordia/skills"
)

func TestEmbeddedSetupSkillExistsAndHasFrontmatter(t *testing.T) {
	t.Parallel()

	data, err := fs.ReadFile(skills.FS, "concordia-setup/SKILL.md")
	if err != nil {
		t.Fatalf("read embedded concordia-setup skill: %v", err)
	}

	text := string(data)
	for _, want := range []string{"name: concordia-setup", "concordia cbm align", "concordia check --auto-index", "<objective>", "<process>"} {
		if !strings.Contains(text, want) {
			t.Errorf("concordia-setup/SKILL.md missing %q", want)
		}
	}
}
