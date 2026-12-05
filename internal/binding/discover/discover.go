package discover

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/observation"
)

const (
	maxDiscoverDepth     = 3
	maxPackageCandidates = 3
	maxSampleIDs         = 5
	exactScore           = 1.0
	slugScore            = 0.8
	packageScore         = 0.6
)

var (
	packageSegmentPattern = regexp.MustCompile(`^[A-Za-z_][\w-]*$`)
	labelSegmentPattern   = regexp.MustCompile(`^[A-Za-z0-9_.+-]+$`)
	serviceSuffixPattern  = regexp.MustCompile(`-(service|svc)$`)
	spacesPattern         = regexp.MustCompile(`\s+`)
)

// CandidateMatch is the match of a Candidate: one of the as-built keys, or a
// deployed-resource kind (`kind` with its identity fields, as in a binding file).
type CandidateMatch struct {
	SourceRoot   string `yaml:"sourceRoot,omitempty"`
	Package      string `yaml:"package,omitempty"`
	BuildTarget  string `yaml:"buildTarget,omitempty"`
	Kind         string `yaml:"kind,omitempty"`
	Environment  string `yaml:"environment,omitempty"`
	Cluster      string `yaml:"cluster,omitempty"`
	APIGroup     string `yaml:"apiGroup,omitempty"`
	ResourceKind string `yaml:"resourceKind,omitempty"`
	Namespace    string `yaml:"namespace,omitempty"`
	Name         string `yaml:"name,omitempty"`
	Repository   string `yaml:"repository,omitempty"`
	Digest       string `yaml:"digest,omitempty"`
	Address      string `yaml:"address,omitempty"`
	File         string `yaml:"file,omitempty"`
	Service      string `yaml:"service,omitempty"`
}

func (m *CandidateMatch) key() string {
	switch {
	case m.SourceRoot != "":
		return m.SourceRoot
	case m.BuildTarget != "":
		return m.BuildTarget
	case m.Kind != "":
		return strings.Join([]string{
			m.Kind, m.Environment, m.Cluster, m.APIGroup, m.ResourceKind, m.Namespace, m.Name,
			m.Repository, m.Digest, m.Address, m.File, m.Service,
		}, "\x00")
	}

	return m.Package
}

type Candidate struct {
	Match           CandidateMatch `yaml:"match"`
	ArchitectureRef string         `yaml:"architectureRef"`
	ReviewStatus    string         `yaml:"reviewStatus"`
	// Status is `proposed` for a deployment Candidate (never `active`): a person
	// moves the match to a binding file and sets the status there. Empty for the other strategies.
	Status               string   `yaml:"status,omitempty"`
	Reasons              []string `yaml:"reasons"`
	SampleObservedIDs    []string `yaml:"sampleObservedIds"`
	ConflictsWith        []string `yaml:"conflictsWith"`
	Score                float64  `yaml:"score"`
	MatchedObservedCount int      `yaml:"matchedObservedCount"`
}

// nodeSlugs are the slugs of a CALM node: ids are the ID slugs (the ID, and the ID
// without -service/-svc), all are the ID slugs plus the name with dashes.
type nodeSlugs struct {
	nodeID string
	ids    []string
	all    []string
}

// unreviewedCandidate gives a Candidate for a CALM node that no person has read.
func (slugs *nodeSlugs) unreviewedCandidate(match *CandidateMatch, score float64, reason string) Candidate {
	return Candidate{
		ArchitectureRef: slugs.nodeID, Match: *match, Score: score,
		Reasons:      []string{reason},
		ReviewStatus: reviewUnreviewed,
	}
}

// slugsOf gives the slugs of a CALM node.
func slugsOf(node *intent.NodeDeclaration) nodeSlugs {
	base := strings.ToLower(node.ID)
	idSlugs := []string{base}

	if stripped := serviceSuffixPattern.ReplaceAllString(base, ""); stripped != base {
		idSlugs = append(idSlugs, stripped)
	}

	nameSlug := spacesPattern.ReplaceAllString(strings.ToLower(strings.TrimSpace(node.Name)), "-")

	var all []string

	for _, s := range append(slices.Clone(idSlugs), nameSlug) {
		if s != "" && !slices.Contains(all, s) {
			all = append(all, s)
		}
	}

	return nodeSlugs{nodeID: node.ID, ids: idSlugs, all: all}
}

// Input holds the architecture and frozen project evidence for candidate discovery.
type Input struct {
	Model      *intent.ArchitectureModel
	Strategies map[string]bool
	Files      []string
	Nodes      []observation.ObservedNode
	Links      []FileLink
	Include    []string
}

func (input *Input) includeRoots() []string {
	if len(input.Include) == 0 {
		return []string{""}
	}

	var roots []string

	for _, g := range input.Include {
		prefix := g[:binding.LiteralPrefixLength(g)]
		prefix = prefix[:strings.LastIndex(prefix, "/")+1]
		prefix = strings.TrimSuffix(prefix, "/")

		if !slices.Contains(roots, prefix) {
			roots = append(roots, prefix)
		}
	}

	return roots
}

func (input *Input) candidateDirs() []string {
	roots := input.includeRoots()
	seen := map[string]struct{}{}

	for _, f := range input.Files {
		parts := strings.Split(f, "/")
		parts = parts[:len(parts)-1]

		for _, root := range roots {
			for _, dir := range dirsBelowRoot(parts, root) {
				seen[dir] = struct{}{}
			}
		}
	}

	return canonjson.SortedKeys(seen)
}

// dirsBelowRoot gives the directories of a file, at most maxDiscoverDepth levels below the include root.
func dirsBelowRoot(parts []string, root string) []string {
	var rootParts []string
	if root != "" {
		rootParts = strings.Split(root, "/")
	}

	if len(rootParts) > len(parts) || !slices.Equal(rootParts, parts[:len(rootParts)]) {
		return nil
	}

	var dirs []string

	for depth := 1; depth <= maxDiscoverDepth && len(rootParts)+depth <= len(parts); depth++ {
		dirs = append(dirs, strings.Join(parts[:len(rootParts)+depth], "/"))
	}

	return dirs
}

func (slugs *nodeSlugs) packageCandidates(nodes []observation.ObservedNode) []Candidate {
	keys := topPackages(slugs.packageFrequencies(nodes))
	out := make([]Candidate, 0, len(keys))

	for _, pkg := range keys {
		out = append(out, slugs.unreviewedCandidate(&CandidateMatch{Package: pkg}, packageScore,
			fmt.Sprintf("qualified-name segment equals a slug of '%s'", slugs.nodeID)))
	}

	return out
}

// packageFrequencies counts the observed nodes under each package prefix that ends at a slug.
func (slugs *nodeSlugs) packageFrequencies(nodes []observation.ObservedNode) map[string]int {
	freq := map[string]int{}

	for i := range nodes {
		if pkg, ok := slugs.slugPackage(nodes[i].QualifiedName); ok {
			freq[pkg]++
		}
	}

	return freq
}

// slugPackage gives the package pattern `<segments up to a slug>..` of a qualified name.
func (slugs *nodeSlugs) slugPackage(qualifiedName string) (string, bool) {
	if qualifiedName == "" {
		return "", false
	}

	segs := strings.Split(qualifiedName, ".")

	at := slices.IndexFunc(segs, func(s string) bool { return slices.Contains(slugs.all, strings.ToLower(s)) })
	if at < 0 {
		return "", false
	}

	prefix := segs[:at+1]
	if slices.ContainsFunc(prefix, func(s string) bool { return !packageSegmentPattern.MatchString(s) }) {
		return "", false
	}

	return strings.Join(prefix, ".") + "..", true
}

// topPackages gives the most frequent packages, the most frequent first.
func topPackages(freq map[string]int) []string {
	keys := canonjson.SortedKeys(freq)

	slices.SortStableFunc(keys, func(a, b string) int { return freq[b] - freq[a] })

	return keys[:min(len(keys), maxPackageCandidates)]
}

// candidateSources are the directories and prefixes that the path, build and cluster strategies match against.
type candidateSources struct {
	dirs      []string
	buildDirs []string
	clusters  []string
}

// nodeCandidates proposes the bindings of one CALM node from the strategies.
func nodeCandidates(node *intent.NodeDeclaration, nodes []observation.ObservedNode, sources *candidateSources, strategies map[string]bool) []Candidate {
	slugs := slugsOf(node)

	out := slugs.dirCandidates(sources.dirs, pathMatch)
	out = append(out, slugs.dirCandidates(sources.buildDirs, buildMatch)...)

	if strategies[StrategyPackage] {
		out = append(out, slugs.packageCandidates(nodes)...)
	}

	if strategies[StrategyRoute] {
		out = append(out, slugs.routeCandidates(nodes)...)
	}

	if strategies[StrategyDeployment] {
		out = append(out, deploymentCandidates(node.ID, &slugs, nodes)...)
	}

	return append(out, slugs.clusterCandidates(sources.clusters)...)
}

// clusterCandidates proposes a sourceRoot for each import cluster whose prefix has a slug of the CALM node.
func (slugs *nodeSlugs) clusterCandidates(clusters []string) []Candidate {
	var out []Candidate

	for _, prefix := range clusters {
		if slug := slugs.slugInPath(prefix); slug != "" {
			out = append(out, slugs.unreviewedCandidate(&CandidateMatch{SourceRoot: prefix + "/**"}, packageScore,
				fmt.Sprintf("import cluster under '%s' matches the slug '%s'", prefix, slug)))
		}
	}

	return out
}

// directoryMatch describes why a source directory matches a CALM node.
type directoryMatch struct {
	dir, leaf, what, nodeID string
}

// dirMatcher builds the match and the reason of a Candidate for a directory whose leaf equals a slug.
type dirMatcher func(*directoryMatch) (CandidateMatch, string)

func pathMatch(match *directoryMatch) (candidate CandidateMatch, reason string) {
	return CandidateMatch{SourceRoot: match.dir + "/**"}, fmt.Sprintf("directory name '%s' equals %s of '%s'", match.leaf, match.what, match.nodeID)
}

func buildMatch(match *directoryMatch) (candidate CandidateMatch, reason string) {
	return CandidateMatch{BuildTarget: "//" + match.dir + "/..."}, fmt.Sprintf("build package '%s' name equals %s of '%s'", match.dir, match.what, match.nodeID)
}

// dirCandidates proposes a Candidate for each directory whose leaf name is a slug of the node.
func (slugs *nodeSlugs) dirCandidates(dirs []string, matcher dirMatcher) []Candidate {
	var out []Candidate

	for _, dir := range dirs {
		leaf := strings.ToLower(dir[strings.LastIndex(dir, "/")+1:])
		if !slices.Contains(slugs.all, leaf) {
			continue
		}

		score, what := slugScore, whatNameSlug
		if slugs.ids[0] == leaf {
			score, what = exactScore, whatUniqueID
		}

		match, reason := matcher(&directoryMatch{dir: dir, leaf: leaf, what: what, nodeID: slugs.nodeID})
		out = append(out, slugs.unreviewedCandidate(&match, score, reason))
	}

	return out
}

// buildPackageDirs gives the sorted directories that hold a build file, without the root and
// without directories that no buildTarget label can name.
func buildPackageDirs(files []string) []string {
	var dirs []string

	for _, f := range binding.BuildFiles(files) {
		if d := path.Dir(f); isNewBuildDir(d, dirs) {
			dirs = append(dirs, d)
		}
	}

	slices.SortFunc(dirs, canonjson.CompareUTF16)

	return dirs
}

// isNewBuildDir says whether dir is not the root, is not listed yet, and can be in a buildTarget label.
func isNewBuildDir(dir string, listed []string) bool {
	if dir == "." || slices.Contains(listed, dir) {
		return false
	}

	return isBuildLabelDir(dir)
}

// isBuildLabelDir says whether every segment of dir can be in a buildTarget label.
func isBuildLabelDir(dir string) bool {
	return !slices.ContainsFunc(strings.Split(dir, "/"), func(s string) bool { return !labelSegmentPattern.MatchString(s) })
}

// slugInPath gives the first segment of dir that is one of the slugs, else "".
func (slugs *nodeSlugs) slugInPath(dir string) string {
	for _, seg := range strings.Split(dir, "/") {
		if l := strings.ToLower(seg); slices.Contains(slugs.all, l) {
			return l
		}
	}

	return ""
}

// routeCandidates proposes a sourceRoot for each Route node whose name has a slug of the CALM node.
func (slugs *nodeSlugs) routeCandidates(nodes []observation.ObservedNode) []Candidate {
	seen := map[string]struct{}{}

	var out []Candidate

	for i := range nodes {
		root, reason, ok := slugs.routeSourceRoot(&nodes[i])
		if !ok {
			continue
		}

		if _, dup := seen[root]; dup {
			continue
		}

		seen[root] = struct{}{}

		out = append(out, slugs.unreviewedCandidate(&CandidateMatch{SourceRoot: root}, packageScore, reason))
	}

	return out
}

// routeSourceRoot gives the sourceRoot and the reason for a Route node in a directory whose name has a slug.
func (slugs *nodeSlugs) routeSourceRoot(node *observation.ObservedNode) (root, reason string, ok bool) {
	if node.Label != NodeLabelRoute || !strings.Contains(node.FilePath, "/") {
		return "", "", false
	}

	parts := strings.FieldsFunc(strings.ToLower(node.QualifiedName), func(r rune) bool { return r == '/' || r == ':' || r == '.' })

	matchAt := slices.IndexFunc(parts, func(s string) bool { return slices.Contains(slugs.all, s) })
	if matchAt < 0 {
		return "", "", false
	}

	return path.Dir(node.FilePath) + "/**", fmt.Sprintf("route '%s' has the segment '%s'", node.QualifiedName, parts[matchAt]), true
}

// candidateBindingMatch gives the binding match that resolves the Candidate.
func candidateBindingMatch(cand *Candidate) binding.Match {
	if deployed, ok := cand.Match.toMatch(); ok {
		return deployed
	}

	switch {
	case cand.Match.Package != "":
		return binding.Match{Kind: binding.MatchPackage, Value: cand.Match.Package}
	case cand.Match.BuildTarget != "":
		return binding.Match{Kind: binding.MatchBuildTarget, Value: cand.Match.BuildTarget}
	}

	return binding.Match{Kind: binding.MatchSourceRoot, Value: cand.Match.SourceRoot}
}

// matchedObserved gives the sorted observed IDs that each Candidate binds.
func matchedObserved(raw []Candidate, nodes []observation.ObservedNode, files []string) [][]string {
	matched := make([][]string, len(raw))
	buildFiles := binding.BuildFiles(files)

	for i := range raw {
		set := binding.Resolve([]binding.Binding{{
			ID: fmt.Sprintf("cand-%d", i), ArchitectureRef: raw[i].ArchitectureRef,
			Match: []binding.Match{candidateBindingMatch(&raw[i])},
		}}, nodes, buildFiles)

		matched[i] = canonjson.SortedKeys(set.ByObserved)
	}

	return matched
}

// conflictsOf gives the CALM refs of the other nodes whose candidates bind one of the same observed nodes.
func conflictsOf(index int, raw []Candidate, matched [][]string) []string {
	mine := make(map[string]struct{}, len(matched[index]))
	for _, id := range matched[index] {
		mine[id] = struct{}{}
	}

	bindsMine := func(id string) bool { _, ok := mine[id]; return ok }
	refs := map[string]struct{}{}

	for j := range raw {
		if raw[j].ArchitectureRef != raw[index].ArchitectureRef && slices.ContainsFunc(matched[j], bindsMine) {
			refs[raw[j].ArchitectureRef] = struct{}{}
		}
	}

	conflicts := canonjson.SortedKeys(refs)
	for k := range conflicts {
		conflicts[k] = calmNodePrefix + conflicts[k]
	}

	return conflicts
}

// finishCandidates adds the match counts, the samples and the conflicts, and sorts.
func finishCandidates(raw []Candidate, nodes []observation.ObservedNode, files []string) []Candidate {
	matched := matchedObserved(raw, nodes, files)
	out := make([]Candidate, len(raw))

	for i := range raw {
		out[i] = raw[i]
		out[i].MatchedObservedCount = len(matched[i])
		out[i].SampleObservedIDs = slices.Clone(matched[i][:min(len(matched[i]), maxSampleIDs)])
		out[i].ConflictsWith = conflictsOf(i, raw, matched)
		out[i].ArchitectureRef = calmNodePrefix + raw[i].ArchitectureRef
	}

	sort.SliceStable(out, func(a, b int) bool { return compareCandidates(&out[a], &out[b]) < 0 })

	return out
}

// compareCandidates orders by CALM ref, then by the highest score, then by match key.
func compareCandidates(left, right *Candidate) int {
	if c := canonjson.CompareUTF16(left.ArchitectureRef, right.ArchitectureRef); c != 0 {
		return c
	}

	switch {
	case left.Score > right.Score:
		return -1
	case left.Score < right.Score:
		return 1
	}

	return canonjson.CompareUTF16(left.Match.key(), right.Match.key())
}

const (
	calmNodePrefix = "calm:node:"
	// NodeLabelRoute is the label of a route node.
	NodeLabelRoute  = "Route"
	StrategyPath    = "path"
	StrategyPackage = "package"
	StrategyBuild   = "build"
	StrategyRoute   = "route"
	StrategyCluster = "cluster"
	// StrategyDeployment proposes deployed-resource bindings with status proposed.
	StrategyDeployment = "deployment"
)

// Candidates proposes bindings using the selected strategies and frozen evidence.
func Candidates(input *Input) []Candidate {
	var sources candidateSources
	if input.Strategies[StrategyPath] {
		sources.dirs = input.candidateDirs()
	}

	if input.Strategies[StrategyBuild] {
		sources.buildDirs = buildPackageDirs(input.Files)
	}

	if input.Strategies[StrategyCluster] {
		sources.clusters = clusterPrefixes(input.Links)
	}

	raw := make([]Candidate, 0, len(input.Model.Nodes))

	for i := range input.Model.Nodes {
		raw = append(raw, nodeCandidates(&input.Model.Nodes[i], input.Nodes, &sources, input.Strategies)...)
	}

	return finishCandidates(raw, input.Nodes, input.Files)
}
