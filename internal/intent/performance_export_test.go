package intent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/inclaro/concordia/internal/workspace"
)

// PerformanceInputs builds 2,000-node inputs and returns the operations under measurement.
func PerformanceInputs() []func() {
	nodes := make([]any, 2000)
	rels := make([]any, 2000)
	declarations := make([]any, 2000)
	patternRels := make([]any, 2000)

	for i := range nodes {
		id := fmt.Sprintf("n%d", i)
		iface := fmt.Sprintf("i%d", i)
		nodes[i] = obj{"unique-id": id, "interfaces": []any{obj{"unique-id": iface}}}
		end := obj{"node": id, "interfaces": []any{iface}}
		rels[i] = obj{"relationship-type": obj{"connects": obj{"source": end}}}
		declarations[i] = obj{"properties": obj{"unique-id": obj{"const": id}, "interfaces": obj{"prefixItems": []any{obj{"properties": obj{"unique-id": obj{"const": iface}}}}}}}
		patternRels[i] = obj{"properties": obj{"relationship-type": obj{"const": obj{"connects": obj{"source": end}}}}}
	}

	root := match{value: obj{"nodes": nodes, "relationships": rels}}
	pattern := obj{"properties": obj{"nodes": obj{"prefixItems": declarations}, "relationships": obj{"prefixItems": patternRels}}}

	return []func(){func() {
		reg, err := newRegistry()
		if err != nil {
			panic(err)
		}

		schema, err := reg.Compile(CalmSchemaID("1.2"))
		if err != nil {
			panic(err)
		}

		_ = schema.Validate(root.value)
	}, func() { _ = patternRules(pattern) }, func() { checkInterfaces(newFindings(root.value), root) }, func() { _ = descendants(root) }}
}

// CheckPerformanceEquivalence protects ordering, loose matching and shared document ownership.
func CheckPerformanceEquivalence(t *testing.T) {
	t.Helper()
	t.Run("node lookup", checkNodeLookupEquivalence)
	t.Run("preorder", checkDescendantsEquivalence)
	t.Run("declarations", checkDeclarationEquivalence)
	t.Run("schema ownership", checkSchemaOwnership)
}

func checkNodeLookupEquivalence(t *testing.T) {
	t.Helper()

	for _, ids := range [][]any{{"a", "a", "1"}, {float64(1), "1", true, nil, []any{}, obj{}}} {
		nodes := make([]match, len(ids))
		for i, id := range ids {
			nodes[i] = match{value: obj{"unique-id": id}}
		}

		index := indexInterfaceNodes(nodes)
		for _, id := range []any{"a", "1", "true", "missing", float64(1), true, nil} {
			if !reflect.DeepEqual(findNodeByUniqueID(nodes, jsString(id)), index.find(id)) {
				t.Fatalf("lookup changed for %v", id)
			}
		}
	}
}

func checkDescendantsEquivalence(t *testing.T) {
	t.Helper()

	root := match{value: obj{"z": []any{obj{"a": float64(1)}, nil}, "a": obj{"b": true}}}

	var legacy func(match) []match

	legacy = func(m match) []match {
		kids := children(m)

		out := make([]match, 0, len(kids))
		for _, child := range kids {
			out = append(out, child)
			out = append(out, legacy(child)...)
		}

		return out
	}
	if !reflect.DeepEqual(legacy(root), descendants(root)) || !reflect.DeepEqual(legacy(match{value: nil}), descendants(match{value: nil})) {
		t.Fatal("descendant preorder changed")
	}
}

func checkDeclarationEquivalence(t *testing.T) {
	t.Helper()

	first := obj{"properties": obj{"unique-id": obj{"const": "a"}, "name": obj{"const": "first"}}}
	second := obj{"properties": obj{"unique-id": obj{"const": "a"}, "name": obj{"const": "second"}}}
	root := match{value: obj{"properties": obj{"nodes": obj{"prefixItems": []any{first, second}}}}}

	found, ok := patternFindNodeDeclaration(patternNodeDeclarations(root), "a")
	if !ok || !reflect.DeepEqual(first, found.value) {
		t.Fatal("duplicate declaration did not keep the first")
	}
}

func checkSchemaOwnership(t *testing.T) {
	t.Helper()

	docs, err := baseDocs()
	if err != nil {
		t.Fatal(err)
	}

	trees := make([]any, 0, len(docs.documents))
	for _, doc := range docs.documents {
		trees = append(trees, doc.tree)
	}

	before, err := json.Marshal(trees)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		after, marshalErr := json.Marshal(trees)
		if marshalErr != nil || !bytes.Equal(before, after) {
			t.Fatal("compilation mutated shared schema documents", marshalErr)
		}
	})

	for i := range 4 {
		t.Run(fmt.Sprintf("compiler-%d", i), checkIndependentCompiler)
	}
}

func checkIndependentCompiler(t *testing.T) {
	t.Parallel()

	reg, err := newRegistry()
	if err != nil {
		t.Fatal(err)
	}

	for _, version := range workspace.CalmSchemaVersions {
		schema, compileErr := reg.Compile(CalmSchemaID(version))
		if compileErr != nil {
			t.Fatal(compileErr)
		}

		if len(schema.Validate(obj{"nodes": "invalid"})) == 0 {
			t.Fatal("invalid nodes accepted")
		}

		checkOriginalRuleSchema(t, version)
	}
}

func checkOriginalRuleSchema(t *testing.T, version string) {
	t.Helper()

	data, err := schemaFS.ReadFile("schemas/calm-" + version + "/calm.json")
	if err != nil {
		t.Fatal(err)
	}

	var original any
	if err := json.Unmarshal(data, &original); err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(original, calmReleaseSchema(version)) {
		t.Fatal("cached rule schema differs from original")
	}
}
