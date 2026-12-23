package yamlparse_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/inclaro/concordia/internal/yamlparse"
)

func TestDuplicateMappingKeys(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		line       int
	}{
		{"scalar", "a: 1\na: 2\n", 2},
		{"nested", "x: {y: 1}\nx: {y: 2}\n", 2},
		{"alias", "base: &b {a: 1, a: 2}\nx: *b\ny: *b\n", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			value, problems := yamlparse.Parse([]byte(tc.text))
			checkOneProblem(t, value, problems)

			if problems[0].Line != tc.line {
				t.Fatalf("Parse = %v, %v", value, problems)
			}

			node, nodeProblems := yamlparse.ParseNode([]byte(tc.text))
			if node != nil || !reflect.DeepEqual(problems, nodeProblems) {
				t.Fatalf("ParseNode = %v, %v; want %v", node, nodeProblems, problems)
			}

			checkDuplicateMessage(t, tc.name, problems[0].Message)
		})
	}
}

func checkDuplicateMessage(t *testing.T, name, message string) {
	t.Helper()

	if name == "scalar" && message != `mapping key "a" already defined at line 1` {
		t.Fatal(message)
	}
}

func TestNormalizedKeyCollisions(t *testing.T) {
	for _, text := range []string{"1: a\n1.0: b\n", "x: [{1: a, 1.0: b}]\n"} {
		value, problems := yamlparse.Parse([]byte(text))
		checkOneProblem(t, value, problems)

		if !strings.Contains(problems[0].Message, "collides") {
			t.Fatalf("Parse = %v, %v", value, problems)
		}
	}
}

func TestParseValidMappingsAndAliases(t *testing.T) {
	value, problems := yamlparse.Parse([]byte("a: 1\nb: 2\n"))
	if len(problems) != 0 || !reflect.DeepEqual(value, map[string]any{"a": 1, "b": 2}) {
		t.Fatalf("Parse = %v, %v", value, problems)
	}

	_, problems = yamlparse.Parse([]byte("base: &b {a: 1}\nx: {<<: *b, a: 2}\ny: *b\n"))
	if len(problems) != 0 {
		t.Fatal(problems)
	}
}

func TestAliasCycleIsBounded(t *testing.T) {
	text := []byte("a: &a {b: *a}\n")
	if _, problems := yamlparse.ParseNode(text); len(problems) != 0 {
		t.Fatal(problems)
	}

	if _, problems := yamlparse.Parse(text); len(problems) != 1 {
		t.Fatal(problems)
	}
}

func checkOneProblem(t *testing.T, value any, problems []yamlparse.Problem) {
	t.Helper()

	if value != nil || len(problems) != 1 {
		t.Fatalf("Parse = %v, %v", value, problems)
	}
}

func TestAliasExpansionIsBounded(t *testing.T) {
	var text strings.Builder
	text.WriteString("a0: &a0 [0, 1, 2, 3, 4, 5, 6, 7, 8, 9]\n")

	const levels = 9
	for level := 1; level <= levels; level++ {
		references := strings.Repeat(fmt.Sprintf("*a%d, ", level-1), 10)
		fmt.Fprintf(&text, "a%d: &a%d [%s]\n", level, level, strings.TrimSuffix(references, ", "))
	}

	started := time.Now()

	value, problems := yamlparse.Parse([]byte(text.String()))
	if value != nil || len(problems) == 0 {
		t.Fatalf("Parse = %v, %v", value, problems)
	}

	const maxDuration = 5 * time.Second
	if elapsed := time.Since(started); elapsed >= maxDuration {
		t.Fatalf("alias expansion took %s; want less than %s", elapsed, maxDuration)
	}
}
