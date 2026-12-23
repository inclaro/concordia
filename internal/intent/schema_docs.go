package intent

import (
	"bytes"
	"encoding/json"
	"fmt"
	pathpkg "path"
	"strings"
	"sync"

	"github.com/inclaro/concordia/internal/jsonschema"
	"github.com/inclaro/concordia/internal/workspace"
)

type baseDocument struct {
	tree any
	id   string
}

type baseDocSet struct {
	calm      map[string]any
	documents []baseDocument
}

var baseDocs = sync.OnceValues(func() (*baseDocSet, error) {
	set := &baseDocSet{calm: make(map[string]any)}
	for _, version := range workspace.CalmSchemaVersions {
		if err := set.readDirectory("schemas/calm-" + version); err != nil {
			return nil, fmt.Errorf("load CALM %s schemas: %w", version, err)
		}
	}

	if err := set.readDirectory(standardsDir); err != nil {
		return nil, fmt.Errorf("load decorator standards: %w", err)
	}

	if err := set.readDocument(extFile); err != nil {
		return nil, fmt.Errorf("load extension schema: %w", err)
	}

	return set, nil
})

func (s *baseDocSet) readDirectory(dir string) error {
	entries, err := schemaFS.ReadDir(dir)
	if err != nil {
		return err
	}

	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".json") {
			if err := s.readDocument(dir + "/" + entry.Name()); err != nil {
				return err
			}
		}
	}

	return nil
}

func (s *baseDocSet) readDocument(file string) error {
	data, err := schemaFS.ReadFile(file)
	if err != nil {
		return err
	}

	var tree map[string]any

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()

	if err := decoder.Decode(&tree); err != nil {
		return fmt.Errorf("parse schema %s: %w", file, err)
	}

	schemaID, _ := tree["$id"].(string)
	if schemaID == "" {
		return fmt.Errorf("%s: %w", file, jsonschema.ErrNoID)
	}

	s.documents = append(s.documents, baseDocument{id: schemaID, tree: tree})

	if pathpkg.Base(file) == "calm.json" {
		// Rule evaluation historically receives encoding/json's float64 numbers.
		var ruleTree any
		if err := json.Unmarshal(data, &ruleTree); err != nil {
			return err
		}

		s.calm[schemaID] = ruleTree
	}

	return nil
}
