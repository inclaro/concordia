// Package summarize compresses observed code/infrastructure graph facts and Git
// co-change history into risk-ranked architectural strata for architect review
// and active oracle calibration (Stage 3 P1).
package summarize

import (
	"cmp"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/observation"
)

// SchemaVersion is the JSON schema version of Summary.
const SchemaVersion = "1.0"

// StratumKind categorizes a risk-ranked architectural observation stratum.
type StratumKind string

const (
	StratumCycle       StratumKind = "dependency-cycle"
	StratumAPIBoundary StratumKind = "api-boundary-outlier"
	StratumDataAccess  StratumKind = "data-access"
	StratumGitOutlier  StratumKind = "git-cochange-outlier"
	StratumCrossModule StratumKind = "cross-module-edge"

	riskCycle       = 100
	riskAPIBoundary = 85
	riskDataAccess  = 80
	riskGitOutlier  = 75
	riskCrossModule = 60

	defaultMaxStrata = 25
	maxExamples      = 3
)

// SummaryStats summarizes the size of the summarized graph.
type SummaryStats struct {
	Modules        int `json:"modules"`
	CrossModuleCnt int `json:"crossModuleEdges"`
	Cycles         int `json:"cycles"`
	StrataCount    int `json:"strataCount"`
}

// ModuleSummary describes one inferred module or bound CALM node.
type ModuleSummary struct {
	ID         string   `json:"id"`
	SourceRoot string   `json:"sourceRoot,omitempty"`
	Outbound   []string `json:"outbound,omitempty"`
	Inbound    []string `json:"inbound,omitempty"`
	FileCount  int      `json:"fileCount"`
	Bound      bool     `json:"bound"`
}

// ExampleEdge is one concrete repository edge illustrating a stratum.
type ExampleEdge struct {
	FromPath          string `json:"fromPath"`
	ToPath            string `json:"toPath"`
	Kind              string `json:"kind"`
	FromQualifiedName string `json:"fromQualifiedName,omitempty"`
	ToQualifiedName   string `json:"toQualifiedName,omitempty"`
	Line              int    `json:"line,omitempty"`
}

// Stratum is one risk-ranked architectural claim or anomaly candidate.
type Stratum struct {
	ID          string        `json:"id"`
	Kind        StratumKind   `json:"kind"`
	Title       string        `json:"title"`
	Detail      string        `json:"detail"`
	From        string        `json:"from,omitempty"`
	To          string        `json:"to,omitempty"`
	Modules     []string      `json:"modules,omitempty"`
	Examples    []ExampleEdge `json:"examples,omitempty"`
	EdgeCount   int           `json:"edgeCount"`
	RiskScore   int           `json:"riskScore"`
	CoChangePct float64       `json:"coChangePct,omitempty"`
}

// Summary is the deterministic output of Build.
type Summary struct {
	SchemaVersion string          `json:"schemaVersion"`
	Modules       []ModuleSummary `json:"modules"`
	Strata        []Stratum       `json:"strata"`
	Stats         SummaryStats    `json:"stats"`
}

// Input holds the evidence and optional Git history co-change stats for Build.
type Input struct {
	Evidence   *observation.EvidenceQueryResult
	BindingSet *binding.Set
	CoChanges  *CoChangeMatrix
	MaxStrata  int
}

type edgePairKey struct {
	from string
	to   string
}

type moduleEdgeBucket struct {
	examples []ExampleEdge
	count    int
}

// Build produces a deterministic, risk-ranked Summary from observed graph facts
// and optional Git co-change statistics.
func Build(input *Input) *Summary {
	maxStrata := defaultMaxStrata
	if input != nil && input.MaxStrata > 0 {
		maxStrata = input.MaxStrata
	}

	out := &Summary{
		SchemaVersion: SchemaVersion,
		Modules:       []ModuleSummary{},
		Strata:        []Stratum{},
	}

	if input == nil || input.Evidence == nil {
		return out
	}

	nodeModule, modInfo := classifyModules(input.Evidence, input.BindingSet)
	buckets, dataAccess, apiStats := aggregateEdges(input.Evidence, nodeModule, modInfo)

	out.Modules = buildModuleList(modInfo)

	var strata []Stratum

	cycles := findCycles(modInfo)
	strata = append(strata, cycleStrata(cycles, buckets)...)
	strata = append(strata, apiBoundaryStrata(apiStats)...)
	strata = append(strata, dataAccessStrata(dataAccess)...)
	strata = append(strata, gitOutlierStrata(buckets, input.CoChanges)...)
	strata = append(strata, crossModuleStrata(buckets)...)

	slices.SortFunc(strata, func(left, right Stratum) int {
		return cmp.Or(
			cmp.Compare(right.RiskScore, left.RiskScore),
			cmp.Compare(right.EdgeCount, left.EdgeCount),
			canonjson.CompareUTF16(string(left.Kind), string(right.Kind)),
			canonjson.CompareUTF16(left.ID, right.ID),
		)
	})

	if len(strata) > maxStrata {
		strata = strata[:maxStrata]
	}

	out.Strata = strata
	out.Stats = SummaryStats{
		Modules:        len(out.Modules),
		CrossModuleCnt: len(buckets),
		Cycles:         len(cycles),
		StrataCount:    len(out.Strata),
	}

	return out
}

type modState struct {
	files      map[string]struct{}
	outbound   map[string]struct{}
	inbound    map[string]struct{}
	id         string
	sourceRoot string
	bound      bool
}

func classifyModules(
	evidence *observation.EvidenceQueryResult, bset *binding.Set,
) (nodeModule map[string]string, mods map[string]*modState) {
	nodeModule = make(map[string]string, len(evidence.Nodes))
	mods = map[string]*modState{}

	ensureMod := func(modID, sourceRoot string, bound bool) *modState {
		state := mods[modID]
		if state == nil {
			state = &modState{
				id:         modID,
				sourceRoot: sourceRoot,
				files:      map[string]struct{}{},
				outbound:   map[string]struct{}{},
				inbound:    map[string]struct{}{},
				bound:      bound,
			}
			mods[modID] = state
		}

		return state
	}

	for nodeID := range evidence.Nodes {
		node := evidence.Nodes[nodeID]
		modID, sourceRoot, bound := moduleOfNode(&node, bset)

		if modID == "" {
			continue
		}

		nodeModule[nodeID] = modID
		state := ensureMod(modID, sourceRoot, bound)

		if node.FilePath != "" {
			state.files[fsutil.ToPosix(node.FilePath)] = struct{}{}
		}
	}

	return nodeModule, mods
}

func moduleOfNode(node *observation.ObservedNode, bset *binding.Set) (modID, sourceRoot string, bound bool) {
	if bset != nil {
		if calmIDs := bset.ByObserved[node.ObservedID]; len(calmIDs) > 0 {
			return calmIDs[0], "", true
		}
	}

	if node.FilePath == "" {
		return "", "", false
	}

	return InferModuleFromPath(node.FilePath), inferRootGlob(node.FilePath), false
}

func splitProjectPrefix(clean string) (prefix, rest string) {
	if !strings.HasPrefix(clean, "@") {
		return "", clean
	}

	head, tail, ok := strings.Cut(clean, "/")
	if !ok {
		return "", clean
	}

	if len(head) <= 1 || tail == "" {
		return "", clean
	}

	return head + "/", tail
}

// InferModuleFromPath derives a stable logical module identifier from a POSIX file path.
func InferModuleFromPath(rawPath string) string {
	clean := strings.TrimPrefix(path.Clean(fsutil.ToPosix(rawPath)), "./")
	prefix, rest := splitProjectPrefix(clean)
	parts := strings.Split(rest, "/")

	if len(parts) == 1 {
		return prefix + "root"
	}

	containers := map[string]bool{
		"internal": true, "pkg": true, "cmd": true, "services": true,
		"apps": true, "packages": true, "crates": true, "modules": true, "src": true,
	}

	if containers[parts[0]] && len(parts) >= 3 {
		return prefix + parts[0] + "/" + parts[1]
	}

	return prefix + parts[0]
}

func inferRootGlob(rawPath string) string {
	mod := InferModuleFromPath(rawPath)
	if mod == "root" {
		return "*"
	}

	if prefix, isRoot := strings.CutSuffix(mod, "/root"); isRoot {
		return prefix + "/*"
	}

	return mod + "/**"
}

type apiTargetStats struct {
	publicCallers   map[string]struct{}
	internalCallers map[string]struct{}
	internalEdges   []ExampleEdge
}

type crossModuleEdge struct {
	key     edgePairKey
	example ExampleEdge
}

func aggregateEdges(
	ev *observation.EvidenceQueryResult,
	nodeModule map[string]string,
	mods map[string]*modState,
) (buckets, dataAccess map[edgePairKey]*moduleEdgeBucket, apiStats map[string]*apiTargetStats) {
	buckets = map[edgePairKey]*moduleEdgeBucket{}
	dataAccess = map[edgePairKey]*moduleEdgeBucket{}
	apiStats = map[string]*apiTargetStats{}

	for _, edge := range ev.Edges {
		resolved, ok := resolveCrossModuleEdge(ev, nodeModule, edge)
		if !ok {
			continue
		}

		if isDataAccessEdge(edge.Kind) {
			recordBucket(dataAccess, resolved.key, &resolved.example)

			continue
		}

		if !isStructuralCodeEdge(edge.Kind) {
			continue
		}

		mods[resolved.key.from].outbound[resolved.key.to] = struct{}{}
		mods[resolved.key.to].inbound[resolved.key.from] = struct{}{}

		recordBucket(buckets, resolved.key, &resolved.example)
		recordAPIStats(apiStats, resolved.key, &resolved.example)
	}

	return buckets, dataAccess, apiStats
}

func resolveCrossModuleEdge(
	ev *observation.EvidenceQueryResult,
	nodeModule map[string]string,
	edge *observation.EvidenceEdge,
) (crossModuleEdge, bool) {
	srcNode, okSrc := ev.Nodes[edge.From]
	dstNode, okDst := ev.Nodes[edge.To]

	if !okSrc || !okDst {
		return crossModuleEdge{}, false
	}

	key := edgePairKey{from: nodeModule[edge.From], to: nodeModule[edge.To]}
	if !isDistinctModulePair(key) {
		return crossModuleEdge{}, false
	}

	return crossModuleEdge{
		key: key,
		example: ExampleEdge{
			FromPath:          fsutil.ToPosix(srcNode.FilePath),
			ToPath:            fsutil.ToPosix(dstNode.FilePath),
			Kind:              string(edge.Kind),
			FromQualifiedName: srcNode.QualifiedName,
			ToQualifiedName:   dstNode.QualifiedName,
			Line:              srcNode.StartLine,
		},
	}, true
}

func isDistinctModulePair(key edgePairKey) bool {
	if key.from == "" || key.to == "" {
		return false
	}

	return key.from != key.to
}

func recordBucket(dst map[edgePairKey]*moduleEdgeBucket, key edgePairKey, example *ExampleEdge) {
	bucket := dst[key]
	if bucket == nil {
		bucket = &moduleEdgeBucket{}
		dst[key] = bucket
	}

	bucket.count++
	if len(bucket.examples) < maxExamples {
		bucket.examples = append(bucket.examples, *example)
	}
}

func recordAPIStats(stats map[string]*apiTargetStats, key edgePairKey, example *ExampleEdge) {
	entry := stats[key.to]
	if entry == nil {
		entry = &apiTargetStats{
			publicCallers:   map[string]struct{}{},
			internalCallers: map[string]struct{}{},
		}
		stats[key.to] = entry
	}

	lower := strings.ToLower(example.ToPath)
	switch {
	case strings.Contains(lower, "/api/") || strings.Contains(lower, "/public/"):
		entry.publicCallers[key.from] = struct{}{}
	case strings.Contains(lower, "/internal/") || strings.Contains(lower, "/private/") || strings.Contains(lower, "/impl/"):
		entry.internalCallers[key.from] = struct{}{}
		if len(entry.internalEdges) < maxExamples {
			entry.internalEdges = append(entry.internalEdges, *example)
		}
	}
}

func isDataAccessEdge(kind observation.CanonicalEdgeKind) bool {
	return kind == observation.KindReferencesSecret ||
		kind == observation.KindReferencesStorage ||
		kind == observation.KindReferencesConfiguration
}

func isStructuralCodeEdge(kind observation.CanonicalEdgeKind) bool {
	return kind == observation.KindImports ||
		kind == observation.KindCalls ||
		kind == observation.KindInherits ||
		kind == observation.KindImplements ||
		kind == observation.KindCallsService
}

func buildModuleList(mods map[string]*modState) []ModuleSummary {
	out := make([]ModuleSummary, 0, len(mods))
	for _, state := range mods {
		out = append(out, ModuleSummary{
			ID:         state.id,
			SourceRoot: state.sourceRoot,
			Outbound:   sortedKeys(state.outbound),
			Inbound:    sortedKeys(state.inbound),
			FileCount:  len(state.files),
			Bound:      state.bound,
		})
	}

	slices.SortFunc(out, func(left, right ModuleSummary) int {
		return canonjson.CompareUTF16(left.ID, right.ID)
	})

	return out
}

func sortedKeys(set map[string]struct{}) []string {
	if len(set) == 0 {
		return nil
	}

	out := make([]string, 0, len(set))
	for key := range set {
		out = append(out, key)
	}

	slices.SortFunc(out, canonjson.CompareUTF16)

	return out
}

type tarjanFinder struct {
	mods    map[string]*modState
	onStack map[string]bool
	indices map[string]int
	lowlink map[string]int
	visited map[string]bool
	stack   []string
	cycles  [][]string
	index   int
}

func newTarjanFinder(mods map[string]*modState) *tarjanFinder {
	return &tarjanFinder{
		mods:    mods,
		onStack: map[string]bool{},
		indices: map[string]int{},
		lowlink: map[string]int{},
		visited: map[string]bool{},
	}
}

// findCycles finds strongly connected components of size >= 2 using Tarjan's algorithm.
func findCycles(mods map[string]*modState) [][]string {
	modIDs := make([]string, 0, len(mods))
	for id := range mods {
		modIDs = append(modIDs, id)
	}

	slices.SortFunc(modIDs, canonjson.CompareUTF16)

	finder := newTarjanFinder(mods)
	for _, id := range modIDs {
		if !finder.visited[id] {
			finder.visit(id)
		}
	}

	return finder.cycles
}

func (f *tarjanFinder) visit(node string) {
	f.indices[node] = f.index
	f.lowlink[node] = f.index
	f.visited[node] = true
	f.index++

	f.stack = append(f.stack, node)
	f.onStack[node] = true

	for _, next := range sortedKeys(f.mods[node].outbound) {
		f.relaxEdge(edgePairKey{from: node, to: next})
	}

	if f.lowlink[node] == f.indices[node] {
		f.popCycle(node)
	}
}

func (f *tarjanFinder) relaxEdge(edge edgePairKey) {
	if !f.visited[edge.to] {
		f.visit(edge.to)
		f.lowlink[edge.from] = min(f.lowlink[edge.from], f.lowlink[edge.to])

		return
	}

	if f.onStack[edge.to] {
		f.lowlink[edge.from] = min(f.lowlink[edge.from], f.indices[edge.to])
	}
}

func (f *tarjanFinder) popCycle(root string) {
	var scc []string

	for {
		top := f.stack[len(f.stack)-1]
		f.stack = f.stack[:len(f.stack)-1]
		f.onStack[top] = false
		scc = append(scc, top)

		if top == root {
			break
		}
	}

	if len(scc) >= 2 {
		slices.SortFunc(scc, canonjson.CompareUTF16)
		f.cycles = append(f.cycles, scc)
	}
}

func cycleStrata(cycles [][]string, buckets map[edgePairKey]*moduleEdgeBucket) []Stratum {
	out := make([]Stratum, 0, len(cycles))
	for idx, cycle := range cycles {
		edgeCount, examples := collectCycleEdges(cycle, buckets)
		out = append(out, Stratum{
			ID:        fmt.Sprintf("cycle:%d:%s", idx+1, strings.Join(cycle, ",")),
			Kind:      StratumCycle,
			Title:     "Dependency cycle across " + strings.Join(cycle, " <-> "),
			Detail:    fmt.Sprintf("%d modules form a strongly connected dependency cycle (%d cross-module edges).", len(cycle), edgeCount),
			Modules:   cycle,
			Examples:  examples,
			EdgeCount: edgeCount,
			RiskScore: riskCycle,
		})
	}

	return out
}

func collectCycleEdges(cycle []string, buckets map[edgePairKey]*moduleEdgeBucket) (int, []ExampleEdge) {
	inCycle := make(map[string]bool, len(cycle))
	for _, mod := range cycle {
		inCycle[mod] = true
	}

	var (
		edgeCount int
		examples  []ExampleEdge
	)

	for pair, bucket := range buckets {
		if !inCycle[pair.from] || !inCycle[pair.to] {
			continue
		}

		edgeCount += bucket.count
		examples = appendFirstExample(examples, bucket.examples)
	}

	return edgeCount, examples
}

func appendFirstExample(examples, candidates []ExampleEdge) []ExampleEdge {
	if len(examples) >= maxExamples || len(candidates) == 0 {
		return examples
	}

	return append(examples, candidates[0])
}

func apiBoundaryStrata(apiStats map[string]*apiTargetStats) []Stratum {
	var out []Stratum

	for target, entry := range apiStats {
		if len(entry.publicCallers) == 0 || len(entry.internalCallers) == 0 {
			continue
		}

		if len(entry.internalCallers) > len(entry.publicCallers) {
			continue
		}

		outliers := sortedKeys(entry.internalCallers)
		out = append(out, Stratum{
			ID:        "api-outlier:" + target,
			Kind:      StratumAPIBoundary,
			Title:     fmt.Sprintf("API boundary bypass into %s by %s", target, strings.Join(outliers, ", ")),
			Detail:    fmt.Sprintf("%d module(s) use %s's public API while %d reach into internal paths.", len(entry.publicCallers), target, len(outliers)),
			From:      outliers[0],
			To:        target,
			Modules:   outliers,
			Examples:  entry.internalEdges,
			EdgeCount: len(entry.internalEdges),
			RiskScore: riskAPIBoundary,
		})
	}

	return out
}

func dataAccessStrata(dataAccess map[edgePairKey]*moduleEdgeBucket) []Stratum {
	out := make([]Stratum, 0, len(dataAccess))
	for pair, bucket := range dataAccess {
		out = append(out, Stratum{
			ID:        "data:" + pair.from + "->" + pair.to,
			Kind:      StratumDataAccess,
			Title:     fmt.Sprintf("%s accesses secret/storage %s", pair.from, pair.to),
			Detail:    fmt.Sprintf("%d observed secret/storage/config reference(s) from %s to %s.", bucket.count, pair.from, pair.to),
			From:      pair.from,
			To:        pair.to,
			Examples:  bucket.examples,
			EdgeCount: bucket.count,
			RiskScore: riskDataAccess,
		})
	}

	return out
}

func gitOutlierStrata(buckets map[edgePairKey]*moduleEdgeBucket, matrix *CoChangeMatrix) []Stratum {
	if matrix == nil {
		return nil
	}

	var out []Stratum

	for pair, bucket := range buckets {
		ratio, eligible := matrix.CoChangeRatio(pair.from, pair.to)
		if !eligible || ratio >= outlierRatioThreshold {
			continue
		}

		out = append(out, Stratum{
			ID:          "git-outlier:" + pair.from + "->" + pair.to,
			Kind:        StratumGitOutlier,
			Title:       fmt.Sprintf("Low co-change dependency %s -> %s", pair.from, pair.to),
			Detail:      fmt.Sprintf("%d edge(s) connect modules that co-changed in only %.1f%% of recent commits (ArchLint outlier).", bucket.count, ratio*percentScale),
			From:        pair.from,
			To:          pair.to,
			Examples:    bucket.examples,
			EdgeCount:   bucket.count,
			RiskScore:   riskGitOutlier,
			CoChangePct: ratio * percentScale,
		})
	}

	return out
}

func crossModuleStrata(buckets map[edgePairKey]*moduleEdgeBucket) []Stratum {
	out := make([]Stratum, 0, len(buckets))
	for pair, bucket := range buckets {
		out = append(out, Stratum{
			ID:        "edge:" + pair.from + "->" + pair.to,
			Kind:      StratumCrossModule,
			Title:     fmt.Sprintf("%s depends on %s", pair.from, pair.to),
			Detail:    fmt.Sprintf("%d observed code edge(s) from %s to %s.", bucket.count, pair.from, pair.to),
			From:      pair.from,
			To:        pair.to,
			Examples:  bucket.examples,
			EdgeCount: bucket.count,
			RiskScore: riskCrossModule,
		})
	}

	return out
}

// FormatPretty renders a concise human-readable summary of modules and risk-ranked strata.
func FormatPretty(summary *Summary) string {
	var buf strings.Builder

	fmt.Fprintf(&buf, "Concordia Summary (v%s): %d module(s), %d cross-module link(s), %d cycle(s)\n",
		summary.SchemaVersion, summary.Stats.Modules, summary.Stats.CrossModuleCnt, summary.Stats.Cycles)

	if len(summary.Strata) == 0 {
		buf.WriteString("No risk-ranked strata found.\n")

		return buf.String()
	}

	buf.WriteString("\nRisk-ranked strata:\n")

	for i := range summary.Strata {
		item := &summary.Strata[i]
		fmt.Fprintf(&buf, "  %2d. [risk=%d %s] %s — %s\n", i+1, item.RiskScore, item.Kind, item.Title, item.Detail)
	}

	return buf.String()
}

// ModuleResolver builds a repository-path -> module-ID mapping matching the
// exact CALM-bound (or inferred) module identities used by Build, so Git
// co-change history and graph edges share one canonical module key space.
func ModuleResolver(ev *observation.EvidenceQueryResult, bset *binding.Set) func(string) string {
	byFile := map[string]string{}

	if ev != nil {
		for id := range ev.Nodes {
			node := ev.Nodes[id]
			if node.FilePath == "" {
				continue
			}

			mod, _, _ := moduleOfNode(&node, bset)
			if mod != "" {
				byFile[fsutil.ToPosix(node.FilePath)] = mod
			}
		}
	}

	return func(filePath string) string {
		clean := fsutil.ToPosix(filePath)
		if mod, ok := byFile[clean]; ok {
			return mod
		}

		return InferModuleFromPath(clean)
	}
}
