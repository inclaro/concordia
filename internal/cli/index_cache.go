package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/workspace"
)

const indexCacheFile = "build/concordia/index-cache.json"

type indexCacheEntry struct {
	Project              string                  `json:"project"`
	IndexMode            string                  `json:"indexMode"`
	CBMVersion           string                  `json:"cbmVersion"`
	SourceRevision       string                  `json:"sourceRevision"`
	GitTreeHash          string                  `json:"gitTreeHash"`
	GraphHeadSHA         string                  `json:"graphHeadSha,omitempty"`
	GraphStructureDigest string                  `json:"graphStructureDigest"`
	CrossIndexTargets    []string                `json:"crossIndexTargets,omitempty"`
	Result               observation.IndexResult `json:"result"`
}

type reusedProject struct {
	crossTargets []string
	tree         gitTreeSnapshot
	result       observation.IndexResult
	crossSynced  bool
}

type projectIndexState struct {
	preTree      *gitTreeSnapshot
	crossTargets []string
	repo         string
	reusedRev    string
	result       observation.IndexResult
	reused       bool
	crossSynced  bool
}

type gitTreeSnapshot struct {
	git      workspace.IndexTreeGit
	root     string
	revision string
	treeHash string
}

type reuseCheck struct {
	proj  *workspace.Project
	entry *indexCacheEntry
	tree  *gitTreeSnapshot
	ref   *observation.GraphSnapshotRef
}

// indexCacheFileFor gives the workspace-relative index cache path of a project:
// indexCacheFile for the primary project, else build/concordia/index-cache-<name>.json.
func indexCacheFileFor(atRoot bool, project string) string {
	if atRoot {
		return indexCacheFile
	}

	return "build/concordia/index-cache-" + project + ".json"
}

func (r *indexRun) effectiveMode() string {
	return cmp.Or(r.opts.mode, string(r.wsp.Observation.IndexMode))
}

func (r *indexRun) cacheWriteEligible() bool {
	return !r.opts.persist && r.repoPath == ""
}

func (r *indexRun) cacheReadEligible() bool {
	return !r.opts.force && r.cacheWriteEligible()
}

func (r *indexRun) tryReuseProjectIndex(ctx context.Context, proj *workspace.Project) (reusedProject, bool) {
	if !r.cacheReadEligible() {
		return reusedProject{}, false
	}

	entry, ok := r.loadMatchingCache(ctx, proj)
	if !ok {
		return reusedProject{}, false
	}

	tree, ok := r.verifyEquivalentTree(ctx, proj, &entry)
	if !ok {
		return reusedProject{}, false
	}

	return r.buildReusedProject(proj, &entry, tree), true
}

func (r *indexRun) verifyEquivalentTree(ctx context.Context, proj *workspace.Project, entry *indexCacheEntry) (gitTreeSnapshot, bool) {
	tree, ok := r.cleanGitTree(ctx, r.repoOf(proj))
	if !ok {
		return gitTreeSnapshot{}, false
	}

	ref, err := r.conn.Provider.Freeze(ctx, observation.FreezeRequest{Project: proj.Name})
	if err != nil {
		return gitTreeSnapshot{}, false
	}

	if !matchesStructureDigest(ref, entry.GraphStructureDigest) || !matchesGraphHead(ref, entry) {
		return gitTreeSnapshot{}, false
	}

	check := reuseCheck{proj: proj, entry: entry, tree: &tree, ref: ref}
	if !r.treesEquivalent(ctx, &check) {
		return gitTreeSnapshot{}, false
	}

	return tree, true
}

func (r *indexRun) buildReusedProject(proj *workspace.Project, entry *indexCacheEntry, tree gitTreeSnapshot) reusedProject {
	expectedCross := r.crossTargetsFor(proj)
	crossSynced := len(expectedCross) == 0 || slices.Equal(entry.CrossIndexTargets, expectedCross)

	var crossTargets []string
	if crossSynced && len(expectedCross) > 0 {
		crossTargets = expectedCross
	}

	return reusedProject{
		result:       entry.Result,
		tree:         tree,
		crossTargets: crossTargets,
		crossSynced:  crossSynced,
	}
}

func matchesStructureDigest(ref *observation.GraphSnapshotRef, want string) bool {
	if ref == nil || want == "" {
		return false
	}

	return ref.StructureDigest == want
}

func matchesGraphHead(ref *observation.GraphSnapshotRef, entry *indexCacheEntry) bool {
	if ref == nil || ref.HeadSHA == "" {
		return true
	}

	want := cmp.Or(entry.GraphHeadSHA, entry.SourceRevision)

	return want == "" || ref.HeadSHA == want
}

func (r *indexRun) crossTargetsFor(proj *workspace.Project) []string {
	if len(r.wsp.Observation.Projects) < 2 {
		return nil
	}

	targets := make([]string, 0, len(r.wsp.Observation.Projects)-1)

	for _, other := range r.wsp.Observation.Projects {
		if other.Name != proj.Name {
			targets = append(targets, other.Name)
		}
	}

	slices.Sort(targets)

	return targets
}

func (r *indexRun) loadMatchingCache(ctx context.Context, proj *workspace.Project) (indexCacheEntry, bool) {
	cachePath := indexCacheFileFor(r.wsp.PathPrefix(proj) == "", proj.Name)

	raw, err := os.ReadFile(r.wsp.ResolveInRoot(cachePath))
	if err != nil {
		return indexCacheEntry{}, false
	}

	var entry indexCacheEntry
	if err := json.Unmarshal(raw, &entry); err != nil {
		return indexCacheEntry{}, false
	}

	cbmVersion := r.conn.Provider.Capabilities(ctx).ExecutableVersion
	if !entry.matches(proj.Name, r.effectiveMode(), cbmVersion) {
		return indexCacheEntry{}, false
	}

	return entry, true
}

func (e *indexCacheEntry) matches(project, mode, cbmVersion string) bool {
	if e.Project != project || e.IndexMode != mode {
		return false
	}

	if e.CBMVersion == "" || e.CBMVersion != cbmVersion {
		return false
	}

	return e.GraphStructureDigest != ""
}

func (r *indexRun) cleanGitTree(ctx context.Context, root string) (gitTreeSnapshot, bool) {
	git := r.app.Git(root)

	treeGit, ok := git.(workspace.IndexTreeGit)
	if !ok {
		return gitTreeSnapshot{}, false
	}

	revision, err := git.Revision(ctx)
	if err != nil || revision == "" {
		return gitTreeSnapshot{}, false
	}

	dirty, err := git.DirtyFiles(ctx)
	if err != nil || len(dirty) > 0 {
		return gitTreeSnapshot{}, false
	}

	treeHash, err := treeGit.TreeHash(ctx)
	if err != nil || treeHash == "" {
		return gitTreeSnapshot{}, false
	}

	return gitTreeSnapshot{git: treeGit, root: root, revision: revision, treeHash: treeHash}, true
}

func (r *indexRun) treesEquivalent(ctx context.Context, check *reuseCheck) bool {
	if check.tree.treeHash == check.entry.GitTreeHash {
		return true
	}

	if check.entry.SourceRevision == "" {
		return false
	}

	allowed := allowedControlFiles(r.wsp, check.proj, check.tree.root)
	if len(allowed) == 0 {
		return false
	}

	changed, err := check.tree.git.DiffFilesBetween(ctx, check.entry.SourceRevision, check.tree.revision)
	if err != nil || len(changed) == 0 {
		return false
	}

	if !allPathsAllowed(changed, allowed) {
		return false
	}

	cbmFiles, err := r.conn.Provider.ListFiles(ctx, check.ref)
	if err != nil {
		return false
	}

	return !anyPathIn(changed, cbmFiles)
}

func allowedControlFiles(wsp *workspace.Workspace, proj *workspace.Project, repoRoot string) map[string]struct{} {
	if wsp.PathPrefix(proj) != "" || filepath.Clean(repoRoot) != filepath.Clean(wsp.Root) {
		return nil
	}

	allowed := make(map[string]struct{}, 2)

	for _, candidate := range []string{wsp.Exceptions.Baseline, workspace.LockFileName} {
		if norm, ok := normalizeControlPath(candidate); ok {
			allowed[norm] = struct{}{}
		}
	}

	return allowed
}

func normalizeControlPath(p string) (string, bool) {
	if p == "" || filepath.IsAbs(p) {
		return "", false
	}

	cleaned := strings.TrimPrefix(path.Clean(strings.ReplaceAll(p, `\`, "/")), "./")
	if !isRelativeSubpath(cleaned) {
		return "", false
	}

	return cleaned, true
}

func isRelativeSubpath(cleaned string) bool {
	switch cleaned {
	case "", ".", "..":
		return false
	default:
		return !strings.HasPrefix(cleaned, "../") && !strings.HasPrefix(cleaned, "/")
	}
}

func allPathsAllowed(paths []string, allowed map[string]struct{}) bool {
	for _, p := range paths {
		norm, ok := normalizeControlPath(p)
		if !ok {
			return false
		}

		if _, found := allowed[norm]; !found {
			return false
		}
	}

	return true
}

func anyPathIn(paths, haystack []string) bool {
	for _, p := range paths {
		norm, ok := normalizeControlPath(p)
		if !ok || slices.Contains(haystack, norm) {
			return true
		}
	}

	return false
}

func (r *indexRun) canSaveCache(state *projectIndexState, measured *indexedCoverage) bool {
	if !r.cacheWriteEligible() || state.preTree == nil {
		return false
	}

	if !hasMeasuredCacheInputs(measured) {
		return false
	}

	return measured.revision == state.preTree.revision && measured.treeHash == state.preTree.treeHash
}

func hasMeasuredCacheInputs(measured *indexedCoverage) bool {
	if measured.revision == "" || len(measured.dirty) > 0 {
		return false
	}

	return measured.structureDigest != "" && measured.treeHash != ""
}

func (r *indexRun) saveIndexCache(
	ctx context.Context,
	proj *workspace.Project,
	state *projectIndexState,
	measured *indexedCoverage,
) {
	if !r.canSaveCache(state, measured) {
		return
	}

	cbmVersion := r.conn.Provider.Capabilities(ctx).ExecutableVersion
	if cbmVersion == "" {
		return
	}

	entry := indexCacheEntry{
		Project:              proj.Name,
		IndexMode:            r.effectiveMode(),
		CBMVersion:           cbmVersion,
		SourceRevision:       measured.revision,
		GitTreeHash:          measured.treeHash,
		GraphHeadSHA:         measured.headSHA,
		GraphStructureDigest: measured.structureDigest,
		CrossIndexTargets:    state.crossTargets,
		Result:               state.result,
	}

	data, err := canonjson.Marshal(entry)
	if err != nil {
		return
	}

	cachePath := indexCacheFileFor(r.wsp.PathPrefix(proj) == "", proj.Name)
	_ = fsutil.WriteFileAtomic(r.wsp.ResolveInRoot(cachePath), data)
}

func allProjectsReused(states []projectIndexState) bool {
	if len(states) == 0 {
		return false
	}

	for i := range states {
		if !states[i].reused {
			return false
		}
	}

	return true
}

func shouldCrossIndexProject(state *projectIndexState, allReused bool) bool {
	return !allReused || !state.crossSynced
}
