package conformance_test

import (
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/logger"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/workspace"
)

func node(id string) intent.NodeDeclaration {
	return intent.NodeDeclaration{
		ID: id, NodeType: "service", Name: id, Description: id,
		Tags: []string{}, Bindings: []intent.ExtBinding{}, Pointer: "/nodes/" + id,
	}
}

func connects(id, source, target string, obs *intent.RelationshipObservation) intent.RelationshipDeclaration {
	return intent.RelationshipDeclaration{
		ID: id, Kind: intent.RelConnects, Source: source, Targets: []string{target},
		Pointer: "/relationships/" + id, Observation: obs,
	}
}

func obs(qn, filePath string) *observation.ObservedNode {
	return &observation.ObservedNode{ObservedID: "cbm:p:" + qn, Label: "Module", QualifiedName: qn, FilePath: filePath, StartLine: 1}
}

var edgeSeq atomic.Int64

type edgeSpec struct {
	kind       observation.CanonicalEdgeKind
	confidence observation.Confidence
	line       int
}

func edge(from, to *observation.ObservedNode) *observation.EvidenceEdge {
	return edgeOf(from, to, edgeSpec{kind: observation.KindImports, confidence: observation.ConfidenceSyntactic, line: 3})
}

func edgeOf(from, to *observation.ObservedNode, spec edgeSpec) *observation.EvidenceEdge {
	native := "CALLS"
	if spec.kind == observation.KindImports {
		native = "IMPORTS"
	}

	return &observation.EvidenceEdge{
		ID:               "e" + strconv.FormatInt(edgeSeq.Add(1), 10),
		From:             from.ObservedID,
		To:               to.ObservedID,
		Kind:             spec.kind,
		NativeKind:       native,
		Confidence:       spec.confidence,
		ResolutionMethod: "cbm:" + string(spec.kind),
		SourceSpan:       &observation.SourceSpan{Path: from.FilePath, Line: spec.line},
		Analyzer:         observation.AnalyzerDescriptor{Name: "t", Version: "0", AdapterSchema: "concordia-cbm/v2"},
		GraphGeneration:  "g",
		Properties:       map[string]string{},
	}
}

var roots = map[string][]string{
	"billing":     {"services/billing/**"},
	"fulfillment": {"services/fulfillment/**", "packages/fulfillment-contract/**"},
	"ledger":      {"services/ledger/**"},
}

var fileToNode = [][2]string{
	{"services/billing/", "billing"},
	{"services/fulfillment/", "fulfillment"},
	{"packages/fulfillment-contract/", "fulfillment"},
	{"services/ledger/", "ledger"},
}

type scenario struct {
	sizes         map[string]int64
	nodes         []intent.NodeDeclaration
	relationships []intent.RelationshipDeclaration
	observed      []*observation.ObservedNode
	edges         []*observation.EvidenceEdge
	plans         []policy.RulePlan
	extraFiles    []string
	cbmFiles      []string
	dirty         []string
	exclude       []string
}

type observedIndex struct {
	nodes         map[string]observation.ObservedNode
	byObserved    map[string][]string
	files         map[string]struct{}
	observedFiles []string
}

func scenarioModel(s *scenario) *intent.ArchitectureModel {
	nodes := s.nodes
	if nodes == nil {
		billing := node("billing")
		billing.Owner = "team-billing"
		nodes = []intent.NodeDeclaration{billing, node("fulfillment"), node("ledger")}
	}

	return &intent.ArchitectureModel{
		SourceURI: "architecture/a.calm.json", Digest: "sha256:0", SchemaVersion: "1.2",
		Nodes: nodes, Relationships: s.relationships, Controls: []intent.ControlAttachment{}, Metadata: map[string]any{},
	}
}

func bindObservedNode(idx *observedIndex, o *observation.ObservedNode) {
	for _, h := range fileToNode {
		if strings.HasPrefix(o.FilePath, h[0]) {
			idx.byObserved[o.ObservedID] = []string{h[1]}

			return
		}
	}
}

func indexScenarioObserved(observed []*observation.ObservedNode) *observedIndex {
	idx := &observedIndex{
		nodes:         map[string]observation.ObservedNode{},
		byObserved:    map[string][]string{},
		files:         map[string]struct{}{},
		observedFiles: make([]string, 0, len(observed)),
	}

	for _, o := range observed {
		idx.nodes[o.ObservedID] = *o
		idx.files[o.FilePath] = struct{}{}
		idx.observedFiles = append(idx.observedFiles, o.FilePath)
		bindObservedNode(idx, o)
	}

	return idx
}

func scenarioWorkspaceFiles(s *scenario, idx *observedIndex) []string {
	workspaceFiles := make([]string, 0, len(idx.files)+len(s.extraFiles))
	for f := range idx.files {
		workspaceFiles = append(workspaceFiles, f)
	}

	return append(workspaceFiles, s.extraFiles...)
}

func scenarioCoverageInputs(s *scenario, idx *observedIndex) conformance.CoverageInputs {
	cbmFiles := s.cbmFiles
	if cbmFiles == nil {
		cbmFiles = idx.observedFiles
	}

	return conformance.CoverageInputs{
		WorkspaceFiles:  scenarioWorkspaceFiles(s, idx),
		Include:         []string{"services/**", "packages/**"},
		Exclude:         s.exclude,
		CbmFiles:        cbmFiles,
		DirtyFiles:      s.dirty,
		Sizes:           s.sizes,
		MinimumCoverage: 0.9,
	}
}

func build(s *scenario) *conformance.EvaluateInput {
	idx := indexScenarioObserved(s.observed)

	return &conformance.EvaluateInput{
		Plans:    s.plans,
		Snapshot: conformance.Snapshot{Project: "p", GraphGeneration: "cbm:p:0"},
		ReconcileInput: conformance.ReconcileInput{
			Model:              scenarioModel(s),
			BindingSet:         binding.Set{ByObserved: idx.byObserved, MatchCounts: map[string]int{}},
			Evidence:           conformance.EvidenceSet{Nodes: idx.nodes, Edges: s.edges},
			CoverageInputs:     scenarioCoverageInputs(s, idx),
			BindingRootsByNode: roots,
			SupportedCanonicalKinds: []observation.CanonicalEdgeKind{
				observation.KindImports, observation.KindCalls, observation.KindInherits, observation.KindContains, observation.KindDefines,
			},
		},
	}
}

type (
	diagCode   = diag.Diagnostic
	workspaceT = workspace.Workspace
	loggerT    = logger.Logger
)

func policyUnknown(s string) policy.UnknownDisposition { return policy.UnknownDisposition(s) }
