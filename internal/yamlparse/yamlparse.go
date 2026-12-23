// Package yamlparse reads one YAML document into plain Go values (maps with
// string keys, slices, scalars) and says where a problem is.
package yamlparse

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Problem is one syntax error or duplicate key.
type Problem struct {
	Message string
	// Line is 1-based. 0 means unknown.
	Line int
}

var lineText = regexp.MustCompile(`^(?:yaml: )?line (\d+): (.*)$`)

// Parse decodes the first YAML document of text. A syntax error or a
// duplicate mapping key gives problems and no value. Empty text gives nil.
func Parse(text []byte) (any, []Problem) {
	node, found := ParseNode(text)
	if len(found) > 0 || node == nil {
		return nil, found
	}

	var raw any
	if err := node.Decode(&raw); err != nil {
		return nil, problems(err)
	}

	value, found := normalize(raw)
	if len(found) > 0 {
		return nil, found
	}

	return value, nil
}

// ParseNode decodes the first YAML document of text into its node tree, which keeps the
// 1-based line and column of every node. It gives the root node of the document. Problems are
// the same as for Parse. Empty text gives a nil node.
func ParseNode(text []byte) (*yaml.Node, []Problem) {
	var doc yaml.Node
	if err := yaml.Unmarshal(text, &doc); err != nil {
		return nil, problems(err)
	}

	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil, nil
	}

	if found := duplicateKeys(doc.Content[0]); len(found) > 0 {
		return nil, found
	}

	return doc.Content[0], nil
}

// duplicateKeys walks syntax nodes, not alias targets: every anchor definition
// is already in Content. This reports each duplicate once and bounds cycles.
func duplicateKeys(node *yaml.Node) []Problem {
	var found []Problem
	if node.Kind == yaml.MappingNode {
		found = mappingDuplicates(node)
	}

	for _, child := range node.Content {
		found = append(found, duplicateKeys(child)...)
	}

	return found
}

func mappingDuplicates(node *yaml.Node) []Problem {
	type keyIdentity struct {
		tag, value string
		kind       yaml.Kind
	}

	seen := make(map[keyIdentity]int, len(node.Content)/2)

	var found []Problem

	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i]

		identity := keyIdentity{kind: key.Kind, tag: key.Tag, value: key.Value}
		if line, exists := seen[identity]; exists {
			found = append(found, Problem{
				Line:    key.Line,
				Message: fmt.Sprintf("mapping key %q already defined at line %d", key.Value, line),
			})
		} else {
			seen[identity] = key.Line
		}
	}

	return found
}

func problems(err error) []Problem {
	var typeErr *yaml.TypeError

	texts := []string{err.Error()}
	if errors.As(err, &typeErr) {
		texts = typeErr.Errors
	}

	out := make([]Problem, 0, len(texts))

	for _, text := range texts {
		first, _, _ := strings.Cut(text, "\n")

		if m := lineText.FindStringSubmatch(first); m != nil {
			line, _ := strconv.Atoi(m[1])
			out = append(out, Problem{Line: line, Message: m[2]})

			continue
		}

		out = append(out, Problem{Message: strings.TrimPrefix(first, "yaml: ")})
	}

	return out
}

// normalize changes the maps that the decoder makes with non-string keys into
// maps with string keys, as JSON needs them.
func normalize(node any) (any, []Problem) {
	var found []Problem

	switch val := node.(type) {
	case map[string]any:
		for key, item := range val {
			value, problems := normalize(item)
			val[key] = value

			found = append(found, problems...)
		}

		return val, found
	case map[any]any:
		return normalizeMap(val)
	case []any:
		for i, item := range val {
			value, problems := normalize(item)
			val[i] = value

			found = append(found, problems...)
		}

		return val, found
	default:
		return node, nil
	}
}

func normalizeMap(val map[any]any) (map[string]any, []Problem) {
	out := make(map[string]any, len(val))

	var found []Problem

	for key, item := range val {
		name := fmt.Sprint(key)
		if _, exists := out[name]; exists {
			found = append(found, Problem{Message: fmt.Sprintf("mapping key %q collides with an earlier key", name)})
		}

		value, problems := normalize(item)
		out[name] = value

		found = append(found, problems...)
	}

	return out, found
}
