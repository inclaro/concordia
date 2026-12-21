package observation

import "strings"

const (
	// PropertyPruned marks a code edge whose confidence was downgraded by
	// deterministic manifest/header verification (D2 Rust / D4 Java homonyms / D6 Go suffix_match).
	PropertyPruned = "concordia.pruned"
	// PropertyResolutionDetail annotates low-confidence provider resolution methods (D6 Go suffix_match).
	PropertyResolutionDetail = "concordia.resolutionDetail"
	goSuffixMatchReason      = "go-suffix-match"
)

// EdgeVerifyInput supplies workspace file access for deterministic code-edge verification.
type EdgeVerifyInput struct {
	Read  func(path string) ([]byte, error)
	Files []string
}

// VerifyCodeEdges checks cross-file Rust and Java import edges against source
// headers and workspace crate/package declarations, retargets Java imports to
// deterministic workspace files, and prunes Go suffix_match call edges. Edges
// that CBM bound by bare symbol name to an unrelated workspace symbol when the
// source file only imports an external crate or package (D2 Rust, D4 Java), or
// resolved via Go suffix_match (D6), are downgraded to ConfidenceHeuristic with
// PropertyPruned set so they remain visible in evidence without producing
// false-positive violations or false dependency cycles.
func VerifyCodeEdges(result *EvidenceQueryResult, in *EdgeVerifyInput) int {
	if !canVerifyCodeEdges(result, in) {
		return 0
	}

	verifier := newEdgeVerifier(in)
	pruned := 0

	for _, edge := range result.Edges {
		if verifier.verifyEdge(result.Nodes, edge) {
			pruned++
		}
	}

	return pruned
}

func canVerifyCodeEdges(result *EvidenceQueryResult, in *EdgeVerifyInput) bool {
	if result == nil || in == nil {
		return false
	}

	return in.Read != nil && len(result.Edges) > 0
}

type edgeVerifier struct {
	read                func(string) ([]byte, error)
	fileTextCache       map[string]string
	rustCrates          map[string]string // dir prefix -> normalized crate name (snake_case)
	rustCrateRawNames   map[string]string // dir prefix -> raw Cargo.toml package name
	rustCrateManifests  map[string]string // dir prefix -> Cargo.toml text
	rustWorkspaceDeps   map[string]map[string]rustWorkspaceDep
	javaPkgCache        map[string]string
	javaImpCache        map[string][]string
	javaFilesByPkgClass map[string][]string
	javaFilesByPkg      map[string][]string
	rustUseCache        map[string][]string
	files               []string
	rustLoaded          bool
	javaLoaded          bool
}

type edgeEndpoints struct {
	nodes   map[string]ObservedNode
	edge    *EvidenceEdge
	srcPath string
	dstPath string
}

type edgeProperty struct {
	key   string
	value string
}

func (v *edgeVerifier) verifyEdge(nodes map[string]ObservedNode, edge *EvidenceEdge) bool {
	endpoints, ok := resolveCrossFileEndpoints(nodes, edge)
	if !ok {
		return false
	}

	if isGoSuffixMatchCall(endpoints) {
		downgradeEdge(edge, &edgeProperty{key: PropertyPruned, value: goSuffixMatchReason})
		edge.Properties[PropertyResolutionDetail] = goSuffixMatchReason

		return true
	}

	if edge.Kind != KindImports {
		return false
	}

	return v.verifyImportEdge(endpoints)
}

func resolveCrossFileEndpoints(nodes map[string]ObservedNode, edge *EvidenceEdge) (*edgeEndpoints, bool) {
	if edge.Confidence == ConfidenceHeuristic || edge.Confidence == ConfidenceUnknown {
		return nil, false
	}

	src, okSrc := nodes[edge.From]
	dst, okDst := nodes[edge.To]

	if !okSrc || !okDst {
		return nil, false
	}

	if !hasDistinctFilePaths(&src, &dst) {
		return nil, false
	}

	return &edgeEndpoints{
		nodes:   nodes,
		edge:    edge,
		srcPath: src.FilePath,
		dstPath: dst.FilePath,
	}, true
}

func hasDistinctFilePaths(src, dst *ObservedNode) bool {
	if src.FilePath == "" || dst.FilePath == "" {
		return false
	}

	return src.FilePath != dst.FilePath
}

func isGoSuffixMatchCall(ep *edgeEndpoints) bool {
	if ep.edge.Kind != KindCalls {
		return false
	}

	return strings.HasSuffix(ep.srcPath, ".go") && isSuffixMatchEdge(ep.edge)
}

func (v *edgeVerifier) verifyImportEdge(endpoints *edgeEndpoints) bool {
	if isJavaFilePair(endpoints) {
		v.retargetJavaImport(endpoints)
		endpoints.dstPath = endpoints.nodes[endpoints.edge.To].FilePath

		if endpoints.srcPath == endpoints.dstPath {
			return false
		}
	}

	if reason := v.pruneReason(endpoints); reason != "" {
		downgradeEdge(endpoints.edge, &edgeProperty{key: PropertyPruned, value: reason})

		return true
	}

	return false
}

func isJavaFilePair(ep *edgeEndpoints) bool {
	return strings.HasSuffix(ep.srcPath, javaFileSuffix) && strings.HasSuffix(ep.dstPath, javaFileSuffix)
}

func isRustFilePair(ep *edgeEndpoints) bool {
	return strings.HasSuffix(ep.srcPath, ".rs") && strings.HasSuffix(ep.dstPath, ".rs")
}

func downgradeEdge(edge *EvidenceEdge, prop *edgeProperty) {
	edge.Confidence = ConfidenceHeuristic
	if edge.Properties == nil {
		edge.Properties = map[string]string{}
	}

	edge.Properties[prop.key] = prop.value
}

func isSuffixMatchEdge(edge *EvidenceEdge) bool {
	return edge.ResolutionMethod == "suffix_match" || edge.Properties["resolution_method"] == "suffix_match"
}

func newEdgeVerifier(in *EdgeVerifyInput) *edgeVerifier {
	return &edgeVerifier{
		read:                in.Read,
		files:               in.Files,
		fileTextCache:       map[string]string{},
		rustCrates:          map[string]string{},
		rustCrateRawNames:   map[string]string{},
		rustCrateManifests:  map[string]string{},
		rustWorkspaceDeps:   map[string]map[string]rustWorkspaceDep{},
		javaPkgCache:        map[string]string{},
		javaImpCache:        map[string][]string{},
		javaFilesByPkgClass: map[string][]string{},
		javaFilesByPkg:      map[string][]string{},
		rustUseCache:        map[string][]string{},
	}
}

func (v *edgeVerifier) readText(file *javaFilePath) (string, bool) {
	if cached, ok := v.fileTextCache[file.path]; ok {
		return cached, cached != ""
	}

	data, err := v.read(file.path)
	if err != nil {
		v.fileTextCache[file.path] = ""

		return "", false
	}

	text := string(data)
	v.fileTextCache[file.path] = text

	return text, true
}

func (v *edgeVerifier) pruneReason(ep *edgeEndpoints) string {
	switch {
	case isRustFilePair(ep):
		return v.verifyRustImport(ep)
	case isJavaFilePair(ep):
		return v.verifyJavaImport(ep)
	default:
		return ""
	}
}
