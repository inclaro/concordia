package observation_test

import (
	"testing"

	"github.com/inclaro/concordia/internal/observation"
)

type edgeVerifyScenario struct {
	files      map[string]string
	nodes      map[string]observation.ObservedNode
	inputFiles []string
	edges      []*observation.EvidenceEdge
}

func (s *edgeVerifyScenario) run() int {
	res := &observation.EvidenceQueryResult{
		Nodes: s.nodes,
		Edges: s.edges,
	}

	return observation.VerifyCodeEdges(res, &observation.EdgeVerifyInput{
		Files: s.inputFiles,
		Read:  func(p string) ([]byte, error) { return []byte(s.files[p]), nil },
	})
}

func makeImportEdge(id, from, to string) *observation.EvidenceEdge {
	return &observation.EvidenceEdge{
		ID:         id,
		Kind:       observation.KindImports,
		From:       from,
		To:         to,
		Confidence: observation.ConfidenceSyntactic,
	}
}

func makeLocalImportEdge(id, from, to, localName string) *observation.EvidenceEdge {
	edge := makeImportEdge(id, from, to)
	edge.Properties = map[string]string{"local_name": localName}

	return edge
}

func makePathNodes(paths map[string]string) map[string]observation.ObservedNode {
	nodes := make(map[string]observation.ObservedNode, len(paths))
	for id, filePath := range paths {
		nodes[id] = observation.ObservedNode{ObservedID: id, FilePath: filePath}
	}

	return nodes
}

func makeFileNodes(paths map[string]string) map[string]observation.ObservedNode {
	nodes := make(map[string]observation.ObservedNode, len(paths))
	for id, filePath := range paths {
		nodes[id] = observation.ObservedNode{ObservedID: id, Label: "File", FilePath: filePath}
	}

	return nodes
}

func assertPrunedCount(t *testing.T, got, want int) {
	t.Helper()

	if got != want {
		t.Fatalf("pruned = %d, want %d", got, want)
	}
}

func assertEdgeConfidence(t *testing.T, edge *observation.EvidenceEdge, want observation.Confidence) {
	t.Helper()

	if edge.Confidence != want {
		t.Fatalf("edge %s confidence = %s, want %s", edge.ID, edge.Confidence, want)
	}
}

func assertEdgeProperty(t *testing.T, edge *observation.EvidenceEdge, key, want string) {
	t.Helper()

	if got := edge.Properties[key]; got != want {
		t.Fatalf("edge %s property %q = %q, want %q", edge.ID, key, got, want)
	}
}

func assertRetargetedEdge(t *testing.T, edge *observation.EvidenceEdge, wantTo string) {
	t.Helper()

	if edge.To != wantTo {
		t.Fatalf("edge %s target = %q, want %q", edge.ID, edge.To, wantTo)
	}

	assertEdgeConfidence(t, edge, observation.ConfidenceSyntactic)
}

func assertSinglePrunedHomonym(t *testing.T, scenario *edgeVerifyScenario, wantReason string) {
	t.Helper()

	pruned := scenario.run()
	assertPrunedCount(t, pruned, 1)
	assertEdgeConfidence(t, scenario.edges[0], observation.ConfidenceHeuristic)
	assertEdgeProperty(t, scenario.edges[0], observation.PropertyPruned, wantReason)
}

func assertTwoRetainedOnePruned(t *testing.T, scenario *edgeVerifyScenario) {
	t.Helper()

	pruned := scenario.run()
	assertPrunedCount(t, pruned, 1)
	assertEdgeConfidence(t, scenario.edges[0], observation.ConfidenceSyntactic)
	assertEdgeConfidence(t, scenario.edges[1], observation.ConfidenceSyntactic)
	assertEdgeConfidence(t, scenario.edges[2], observation.ConfidenceHeuristic)
}

func assertJavaRetargetPair(t *testing.T, scenario *edgeVerifyScenario, wantFirstTo, wantSecondTo string) {
	t.Helper()

	pruned := scenario.run()
	assertPrunedCount(t, pruned, 0)
	assertRetargetedEdge(t, scenario.edges[0], wantFirstTo)
	assertRetargetedEdge(t, scenario.edges[1], wantSecondTo)
}

func TestVerifyCodeEdgesPrunesRustExternalCrateHomonym(t *testing.T) {
	t.Parallel()

	scenario := &edgeVerifyScenario{
		files: map[string]string{
			"crates/nu-protocol/Cargo.toml": "[package]\nname = \"nu-protocol\"\n",
			"crates/nu-engine/Cargo.toml":   "[package]\nname = \"nu-engine\"\n",
			"crates/nu-protocol/src/lib.rs": "use serde_json::Value;\npub fn parse() {}\n",
			"crates/nu-engine/src/val.rs":   "pub struct Value;\n",
		},
		nodes: makePathNodes(map[string]string{
			"n1": "crates/nu-protocol/src/lib.rs",
			"n2": "crates/nu-engine/src/val.rs",
		}),
		edges:      []*observation.EvidenceEdge{makeImportEdge("e1", "n1", "n2")},
		inputFiles: []string{"crates/nu-protocol/Cargo.toml", "crates/nu-engine/Cargo.toml"},
	}

	assertSinglePrunedHomonym(t, scenario, "external-rust-crate-homonym")
}

func TestVerifyCodeEdgesPrunesJavaExternalPackageHomonym(t *testing.T) {
	t.Parallel()

	scenario := &edgeVerifyScenario{
		files: map[string]string{
			"api/src/Foo.java":      "package io.strimzi.api;\nimport com.fasterxml.jackson.annotation.JsonProperty;\nclass Foo {}\n",
			"operator/src/Bar.java": "package io.strimzi.operator;\nclass Bar { void annotation() {} }\n",
		},
		nodes: makePathNodes(map[string]string{
			"n1": "api/src/Foo.java",
			"n2": "operator/src/Bar.java",
		}),
		edges:      []*observation.EvidenceEdge{makeImportEdge("e2", "n1", "n2")},
		inputFiles: []string{"api/src/Foo.java", "operator/src/Bar.java"},
	}

	assertSinglePrunedHomonym(t, scenario, "external-java-package-homonym")
}

func TestVerifyCodeEdgesKeepsRealRustAndJavaWorkspaceImports(t *testing.T) {
	t.Parallel()

	rustEdge := makeImportEdge("e1", "r1", "r2")
	javaEdge := makeImportEdge("e2", "j1", "j2")

	scenario := &edgeVerifyScenario{
		files: map[string]string{
			"crates/app/Cargo.toml":  "[package]\nname = \"app\"\n",
			"crates/core/Cargo.toml": "[package]\nname = \"core-lib\"\n",
			"crates/app/src/main.rs": "use core_lib::Engine;\n",
			"crates/core/src/lib.rs": "pub struct Engine;\n",
			"a/src/A.java":           "package com.example.a;\nimport com.example.b.B;\nclass A {}\n",
			"b/src/B.java":           "package com.example.b;\npublic class B {}\n",
		},
		nodes: makePathNodes(map[string]string{
			"r1": "crates/app/src/main.rs",
			"r2": "crates/core/src/lib.rs",
			"j1": "a/src/A.java",
			"j2": "b/src/B.java",
		}),
		edges:      []*observation.EvidenceEdge{rustEdge, javaEdge},
		inputFiles: []string{"crates/app/Cargo.toml", "crates/core/Cargo.toml", "a/src/A.java", "b/src/B.java"},
	}

	assertPrunedCount(t, scenario.run(), 0)
	assertEdgeConfidence(t, rustEdge, observation.ConfidenceSyntactic)
	assertEdgeConfidence(t, javaEdge, observation.ConfidenceSyntactic)
}

func TestVerifyCodeEdgesKeepsJavaQualifiedNameReferenceWithoutImport(t *testing.T) {
	t.Parallel()

	edge := makeImportEdge("e-fqn", "n1", "n2")

	scenario := &edgeVerifyScenario{
		files: map[string]string{
			"op/src/Op.java":     "package io.strimzi.operator;\nimport java.util.List;\nclass Op { List<io.strimzi.api.Kafka> ks; }\n",
			"api/src/Kafka.java": "package io.strimzi.api;\npublic class Kafka {}\n",
		},
		nodes: makePathNodes(map[string]string{
			"n1": "op/src/Op.java",
			"n2": "api/src/Kafka.java",
		}),
		edges:      []*observation.EvidenceEdge{edge},
		inputFiles: []string{"op/src/Op.java", "api/src/Kafka.java"},
	}

	assertPrunedCount(t, scenario.run(), 0)
	assertEdgeConfidence(t, edge, observation.ConfidenceSyntactic)
}

func TestVerifyCodeEdgesTagsGoSuffixMatchCallsAsHeuristic(t *testing.T) {
	t.Parallel()

	edge := &observation.EvidenceEdge{
		ID:               "e-go-suffix",
		Kind:             observation.KindCalls,
		From:             "n1",
		To:               "n2",
		Confidence:       observation.ConfidenceSyntactic,
		ResolutionMethod: "suffix_match",
	}

	scenario := &edgeVerifyScenario{
		files: map[string]string{
			"services/mailer/mail_workflow_run.go": "package p\n",
			"routers/web/repo/actions/view.go":     "package p\n",
		},
		nodes: makePathNodes(map[string]string{
			"n1": "services/mailer/mail_workflow_run.go",
			"n2": "routers/web/repo/actions/view.go",
		}),
		edges:      []*observation.EvidenceEdge{edge},
		inputFiles: []string{"services/mailer/mail_workflow_run.go", "routers/web/repo/actions/view.go"},
	}

	assertSinglePrunedHomonym(t, scenario, "go-suffix-match")
	assertEdgeProperty(t, edge, observation.PropertyResolutionDetail, "go-suffix-match")
}

func TestVerifyCodeEdgesRustQuotedAttrsAndExactCratePathMatch(t *testing.T) {
	t.Parallel()

	quotedEdge := makeImportEdge("e-quoted", "app", "nu")
	homonymEdge := makeImportEdge("e-homonym", "app", "eng")

	scenario := &edgeVerifyScenario{
		files: map[string]string{
			"crates/app/Cargo.toml":       "[package]\nname = \"app\"\n[dependencies]\nfoo = { \"package\" = \"nu-engine\", \"path\" = \"../nu-engine\" }\nv = { path = \"../vendor/engine\" }\n",
			"crates/nu-engine/Cargo.toml": "[package]\nname = \"nu-engine\"\n",
			"crates/engine/Cargo.toml":    "[package]\nname = \"other-engine\"\n",
			"crates/app/src/lib.rs":       "use foo::Value;\nuse ext::Item;\n",
			"crates/nu-engine/src/lib.rs": "pub struct Value;\n",
			"crates/engine/src/lib.rs":    "pub struct Item;\n",
		},
		nodes: makePathNodes(map[string]string{
			"app": "crates/app/src/lib.rs",
			"nu":  "crates/nu-engine/src/lib.rs",
			"eng": "crates/engine/src/lib.rs",
		}),
		edges:      []*observation.EvidenceEdge{quotedEdge, homonymEdge},
		inputFiles: []string{"crates/app/Cargo.toml", "crates/nu-engine/Cargo.toml", "crates/engine/Cargo.toml"},
	}

	assertPrunedCount(t, scenario.run(), 1)
	assertEdgeConfidence(t, quotedEdge, observation.ConfidenceSyntactic)
	assertEdgeConfidence(t, homonymEdge, observation.ConfidenceHeuristic)
}

func TestVerifyCodeEdgesJavaQualifiedTokenMatchingAndTextExclusion(t *testing.T) {
	t.Parallel()

	spacedEdge := makeImportEdge("e-spaced", "spaced", "kafka")
	commentEdge := makeImportEdge("e-comment", "comment", "kafka")

	scenario := &edgeVerifyScenario{
		files: map[string]string{
			"op/src/Spaced.java":  "package io.strimzi.operator;\nimport java.util.List;\nclass Spaced { io /* comment */ . strimzi . api . Kafka k; }\n",
			"op/src/Comment.java": "package io.strimzi.operator;\nimport external.Kafka;\nclass Comment { String s = \"io.strimzi.api.Kafka\"; // io.strimzi.api.Kafka\n Kafka k; }\n",
			"api/src/Kafka.java":  "package io.strimzi.api;\npublic class Kafka {}\n",
		},
		nodes: makePathNodes(map[string]string{
			"spaced":  "op/src/Spaced.java",
			"comment": "op/src/Comment.java",
			"kafka":   "api/src/Kafka.java",
		}),
		edges:      []*observation.EvidenceEdge{spacedEdge, commentEdge},
		inputFiles: []string{"op/src/Spaced.java", "op/src/Comment.java", "api/src/Kafka.java"},
	}

	assertPrunedCount(t, scenario.run(), 1)
	assertEdgeConfidence(t, spacedEdge, observation.ConfidenceSyntactic)
	assertEdgeConfidence(t, commentEdge, observation.ConfidenceHeuristic)
}

func TestVerifyCodeEdgesRustWorkspaceDependencyInheritance(t *testing.T) {
	t.Parallel()

	scenario := &edgeVerifyScenario{
		files: map[string]string{
			"Cargo.toml":                    "[workspace]\nmembers = [\"crates/*\"]\n\n[workspace.dependencies]\nengine = { package = \"nu-engine\", path = \"crates/nu-engine\" }\nserde_json = \"1.0\"\n",
			"crates/nu-protocol/Cargo.toml": "[package]\nname = \"nu-protocol\"\nversion.workspace = true\n\n[dependencies]\nengine.workspace = true\n",
			"crates/nu-cli/Cargo.toml":      "[package]\nname = \"nu-cli\"\n\n[dependencies]\nengine = { workspace = true }\n",
			"crates/nu-ext/Cargo.toml":      "[package]\nname = \"nu-ext\"\n\n[dependencies]\nserde_json.workspace = true\n",
			"crates/nu-engine/Cargo.toml":   "[package]\nname = \"nu-engine\"\n",
			"crates/nu-protocol/src/lib.rs": "use engine::Value;\n",
			"crates/nu-cli/src/lib.rs":      "use engine::Value;\n",
			"crates/nu-ext/src/lib.rs":      "use serde_json::Value;\n",
			"crates/nu-engine/src/val.rs":   "pub struct Value;\n",
		},
		nodes: makePathNodes(map[string]string{
			"proto": "crates/nu-protocol/src/lib.rs",
			"cli":   "crates/nu-cli/src/lib.rs",
			"ext":   "crates/nu-ext/src/lib.rs",
			"eng":   "crates/nu-engine/src/val.rs",
		}),
		edges: []*observation.EvidenceEdge{
			makeImportEdge("e-dotted", "proto", "eng"),
			makeImportEdge("e-inline", "cli", "eng"),
			makeImportEdge("e-ext", "ext", "eng"),
		},
		inputFiles: []string{
			"Cargo.toml",
			"crates/nu-protocol/Cargo.toml",
			"crates/nu-cli/Cargo.toml",
			"crates/nu-ext/Cargo.toml",
			"crates/nu-engine/Cargo.toml",
		},
	}

	assertTwoRetainedOnePruned(t, scenario)
}

func TestVerifyCodeEdgesRustUnresolvedWorkspaceInheritanceRetainsEdge(t *testing.T) {
	t.Parallel()

	edge := makeImportEdge("e-ws-missing", "proto", "eng")

	scenario := &edgeVerifyScenario{
		files: map[string]string{
			"crates/nu-protocol/Cargo.toml": "[package]\nname = \"nu-protocol\"\n\n[dependencies]\nengine.workspace = true\n",
			"crates/nu-engine/Cargo.toml":   "[package]\nname = \"nu-engine\"\n",
			"crates/nu-protocol/src/lib.rs": "use engine::Value;\n",
			"crates/nu-engine/src/val.rs":   "pub struct Value;\n",
		},
		nodes: makePathNodes(map[string]string{
			"proto": "crates/nu-protocol/src/lib.rs",
			"eng":   "crates/nu-engine/src/val.rs",
		}),
		edges:      []*observation.EvidenceEdge{edge},
		inputFiles: []string{"crates/nu-protocol/Cargo.toml", "crates/nu-engine/Cargo.toml"},
	}

	assertPrunedCount(t, scenario.run(), 0)
	assertEdgeConfidence(t, edge, observation.ConfidenceSyntactic)
}

func newRustDottedDepScenario(extraFiles map[string]string, edges []*observation.EvidenceEdge, extraInputs ...string) *edgeVerifyScenario {
	files := map[string]string{
		"crates/nu-engine/Cargo.toml": "[package]\nname = \"nu-engine\"\n",
		"crates/nu-cli/Cargo.toml":    "[package]\nname = \"nu-cli\"\n",
		"crates/other/Cargo.toml":     "[package]\nname = \"other-crate\"\n",
		"crates/nu-engine/src/lib.rs": "pub struct Value;\n",
		"crates/nu-cli/src/lib.rs":    "pub struct Cmd;\n",
		"crates/other/src/lib.rs":     "pub struct Item;\n",
	}

	for path, content := range extraFiles {
		files[path] = content
	}

	inputs := append([]string{
		"crates/app/Cargo.toml",
		"crates/nu-engine/Cargo.toml",
		"crates/nu-cli/Cargo.toml",
		"crates/other/Cargo.toml",
	}, extraInputs...)

	return &edgeVerifyScenario{
		files: files,
		nodes: makePathNodes(map[string]string{
			"app":   "crates/app/src/lib.rs",
			"nu":    "crates/nu-engine/src/lib.rs",
			"cli":   "crates/nu-cli/src/lib.rs",
			"other": "crates/other/src/lib.rs",
		}),
		edges:      edges,
		inputFiles: inputs,
	}
}

func newJavaRetargetScenario(extraFiles, nodePaths map[string]string, edges []*observation.EvidenceEdge) *edgeVerifyScenario {
	files := map[string]string{
		"operator-common/src/test/java/io/strimzi/operator/common/MockHelper.java": "package io.strimzi.operator.common;\npublic class MockHelper {}\n",
	}

	for path, content := range extraFiles {
		files[path] = content
	}

	inputs := make([]string, 0, len(files))
	for path := range files {
		inputs = append(inputs, path)
	}

	return &edgeVerifyScenario{
		files:      files,
		nodes:      makeFileNodes(nodePaths),
		edges:      edges,
		inputFiles: inputs,
	}
}

func TestVerifyCodeEdgesRustDottedDependencyKeys(t *testing.T) {
	t.Parallel()

	scenario := newRustDottedDepScenario(
		map[string]string{
			"crates/app/Cargo.toml": "[package]\nname = \"app\"\n[dependencies]\n" +
				"foo.package = \"nu-engine\"\nfoo.path = \"../nu-engine\"\n" +
				"bar.\"package\" = \"nu-cli\"\nbar.'path' = \"../nu-cli\"\n",
			"crates/app/src/lib.rs": "use foo::Value;\nuse bar::Cmd;\nuse ext::Item;\n",
		},
		[]*observation.EvidenceEdge{
			makeImportEdge("e-dotted", "app", "nu"),
			makeImportEdge("e-quoted-dotted", "app", "cli"),
			makeImportEdge("e-homonym", "app", "other"),
		},
	)

	assertTwoRetainedOnePruned(t, scenario)
}

func TestVerifyCodeEdgesRustWorkspaceDottedDependencyKeys(t *testing.T) {
	t.Parallel()

	scenario := newRustDottedDepScenario(
		map[string]string{
			"Cargo.toml": "[workspace]\nmembers = [\"crates/*\"]\n" +
				"dependencies.baz.\"package\" = \"nu-cli\"\ndependencies.baz.path = \"crates/nu-cli\"\n\n" +
				"[workspace.dependencies]\n" +
				"foo.\"package\" = \"nu-engine\"\nfoo.path = \"crates/nu-engine\"\n",
			"crates/app/Cargo.toml": "[package]\nname = \"app\"\n\n[dependencies]\n" +
				"foo.workspace = true\nbaz.\"workspace\" = true\n",
			"crates/app/src/lib.rs": "use foo::Value;\nuse baz::Cmd;\nuse ext::Item;\n",
		},
		[]*observation.EvidenceEdge{
			makeImportEdge("e-ws-dotted", "app", "nu"),
			makeImportEdge("e-ws-table-dotted", "app", "cli"),
			makeImportEdge("e-homonym", "app", "other"),
		},
		"Cargo.toml",
	)

	assertTwoRetainedOnePruned(t, scenario)
}

func TestVerifyCodeEdgesRetargetsJavaExplicitImportFromTestAndSibling(t *testing.T) {
	t.Parallel()

	scenario := newJavaRetargetScenario(
		map[string]string{
			"topic-operator/src/main/java/io/strimzi/operator/topic/TopicOp.java":       "package io.strimzi.operator.topic;\nimport io.strimzi.operator.common.Util;\nclass TopicOp {}\n",
			"cluster-operator/src/main/java/io/strimzi/operator/cluster/ClusterOp.java": "package io.strimzi.operator.cluster;\nimport io.strimzi.operator.common.Util;\nclass ClusterOp {}\n",
			"operator-common/src/main/java/io/strimzi/operator/common/Other.java":       "package io.strimzi.operator.common;\npublic class Other {}\n",
			"operator-common/src/main/java/io/strimzi/operator/common/Util.java":        "package io.strimzi.operator.common;\npublic class Util {}\n",
		},
		map[string]string{
			"topic":   "topic-operator/src/main/java/io/strimzi/operator/topic/TopicOp.java",
			"cluster": "cluster-operator/src/main/java/io/strimzi/operator/cluster/ClusterOp.java",
			"mock":    "operator-common/src/test/java/io/strimzi/operator/common/MockHelper.java",
			"other":   "operator-common/src/main/java/io/strimzi/operator/common/Other.java",
			"util":    "operator-common/src/main/java/io/strimzi/operator/common/Util.java",
		},
		[]*observation.EvidenceEdge{
			makeLocalImportEdge("e-from-test", "topic", "mock", "Util"),
			makeLocalImportEdge("e-from-sibling", "cluster", "other", "Util"),
		},
	)

	assertJavaRetargetPair(t, scenario, "util", "util")
}

func TestVerifyCodeEdgesRetargetsJavaWildcardAndStaticMemberImports(t *testing.T) {
	t.Parallel()

	scenario := newJavaRetargetScenario(
		map[string]string{
			"topic-operator/src/main/java/io/strimzi/operator/topic/WildcardCaller.java": "package io.strimzi.operator.topic;\nimport io.strimzi.operator.common.*;\nclass WildcardCaller {}\n",
			"topic-operator/src/main/java/io/strimzi/operator/topic/StaticCaller.java":   "package io.strimzi.operator.topic;\nimport static io.strimzi.operator.common.Util.helper;\nclass StaticCaller {}\n",
			"operator-common/src/main/java/io/strimzi/operator/common/Alpha.java":        "package io.strimzi.operator.common;\npublic class Alpha {}\n",
			"operator-common/src/main/java/io/strimzi/operator/common/Util.java":         "package io.strimzi.operator.common;\npublic class Util { public static void helper() {} }\n",
		},
		map[string]string{
			"wildcardCaller": "topic-operator/src/main/java/io/strimzi/operator/topic/WildcardCaller.java",
			"staticCaller":   "topic-operator/src/main/java/io/strimzi/operator/topic/StaticCaller.java",
			"mock":           "operator-common/src/test/java/io/strimzi/operator/common/MockHelper.java",
			"alpha":          "operator-common/src/main/java/io/strimzi/operator/common/Alpha.java",
			"util":           "operator-common/src/main/java/io/strimzi/operator/common/Util.java",
		},
		[]*observation.EvidenceEdge{
			makeLocalImportEdge("e-wildcard", "wildcardCaller", "mock", "Alpha"),
			makeLocalImportEdge("e-static", "staticCaller", "mock", "helper"),
		},
	)

	assertJavaRetargetPair(t, scenario, "alpha", "util")
}

func TestVerifyCodeEdgesDoesNotRetargetExternalJavaPackageHomonym(t *testing.T) {
	t.Parallel()

	edge := makeLocalImportEdge("e-ext-homonym", "foo", "bar", "JsonProperty")

	scenario := &edgeVerifyScenario{
		files: map[string]string{
			"api/src/main/java/io/strimzi/api/Foo.java":           "package io.strimzi.api;\nimport com.fasterxml.jackson.annotation.JsonProperty;\nclass Foo {}\n",
			"operator/src/main/java/io/strimzi/operator/Bar.java": "package io.strimzi.operator;\nclass Bar { void annotation() {} }\n",
			"operator/src/main/java/io/strimzi/operator/Baz.java": "package io.strimzi.operator;\nclass Baz {}\n",
		},
		nodes: makeFileNodes(map[string]string{
			"foo": "api/src/main/java/io/strimzi/api/Foo.java",
			"bar": "operator/src/main/java/io/strimzi/operator/Bar.java",
			"baz": "operator/src/main/java/io/strimzi/operator/Baz.java",
		}),
		edges: []*observation.EvidenceEdge{edge},
		inputFiles: []string{
			"api/src/main/java/io/strimzi/api/Foo.java",
			"operator/src/main/java/io/strimzi/operator/Bar.java",
			"operator/src/main/java/io/strimzi/operator/Baz.java",
		},
	}

	assertSinglePrunedHomonym(t, scenario, "external-java-package-homonym")

	if edge.To != "bar" {
		t.Fatalf("external homonym edge was unexpectedly retargeted to %q", edge.To)
	}
}
