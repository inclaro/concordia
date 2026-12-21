package workspace_test

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

var (
	docKeyRow  = regexp.MustCompile("^\\| `([A-Za-z][A-Za-z0-9]*)` \\|")
	docHeading = regexp.MustCompile("^## `?([A-Za-z][A-Za-z0-9]*)`?\\s*$")
)

// schemaProps gives the `properties` of an object schema node.
func schemaProps(node map[string]any) map[string]any {
	props, _ := node["properties"].(map[string]any)

	return props
}

type docSchemaChecker struct {
	t          *testing.T
	root       map[string]any
	documented map[string]bool
	section    string
}

func loadWorkspaceSchemaRoot(t *testing.T) map[string]any {
	t.Helper()

	raw, err := os.ReadFile("schemas/workspace.schema.json")
	if err != nil {
		t.Fatal(err)
	}

	var schema map[string]any
	if err = json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}

	return schemaProps(schema)
}

func (c *docSchemaChecker) parseHeading(line string) {
	c.section = ""

	if line == "## Top-level keys" {
		c.section = "<top>"

		return
	}

	if match := docHeading.FindStringSubmatch(line); match != nil {
		c.section = match[1]
	}
}

func (c *docSchemaChecker) visitLine(line string) {
	if strings.HasPrefix(line, "#") {
		c.parseHeading(line)

		return
	}

	match := docKeyRow.FindStringSubmatch(line)
	if match == nil || c.section == "" {
		return
	}

	c.checkKey(match[1])
}

func (c *docSchemaChecker) checkKey(key string) {
	if c.section == "<top>" {
		c.documented[key] = true

		if _, ok := c.root[key]; !ok {
			c.t.Errorf("workspace.md documents top-level key %q, which the schema lacks", key)
		}

		return
	}

	parent, ok := c.root[c.section].(map[string]any)
	if !ok {
		return
	}

	props := schemaProps(parent)
	if props == nil {
		return
	}

	if _, found := props[key]; !found {
		c.t.Errorf("workspace.md documents %s.%s, which the schema lacks", c.section, key)
	}
}

func (c *docSchemaChecker) checkAllRootKeysDocumented() {
	for key := range c.root {
		if !c.documented[key] {
			c.t.Errorf("schema key %q is not in the workspace.md top-level table", key)
		}
	}
}

// TestDocumentedWorkspaceKeysExistInTheSchema checks the keys of docs/reference/workspace.md against the embedded
// schema: each key of the top-level table is a root property, and each key of a table directly under the
// `## <key>` heading of an object key is a property of it, and every root property is documented.
func TestDocumentedWorkspaceKeysExistInTheSchema(t *testing.T) {
	t.Parallel()

	doc, err := os.ReadFile("../../docs/reference/workspace.md")
	if err != nil {
		t.Fatal(err)
	}

	checker := &docSchemaChecker{
		t:          t,
		root:       loadWorkspaceSchemaRoot(t),
		documented: map[string]bool{},
	}

	for _, line := range strings.Split(string(doc), "\n") {
		checker.visitLine(line)
	}

	checker.checkAllRootKeysDocumented()
}
