package conformance

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/workspace"
)

// NewRunCoverage gives a coverage section with no content and no nil collection.
func NewRunCoverage() RunCoverage {
	return RunCoverage{
		Predicates: []observation.PredicateCoverage{}, ScopeFailures: []observation.ScopeFailure{}, IndexResults: []IndexResultState{},
		SkipReasons: map[string]string{}, Limits: RunLimits{Breaches: []LimitBreach{}},
		CrossCheck: CrossCheckSummary{Environments: []string{}, FilesSkipped: []string{}},
	}
}

// scopeFailureOf gives the scope failure of a query-level error in one project: a CBM error (CO-OBS-001)
// or a query whose row count does not agree (CO-OBS-010). Any other error (the executable is missing or
// crashed, the version is not supported, the graph changed) is a connection-level failure and aborts the run.
func scopeFailureOf(project string, err error) (observation.ScopeFailure, bool) {
	var failure *diag.Error
	if !errors.As(err, &failure) {
		return observation.ScopeFailure{}, false
	}

	switch failure.Diagnostic.Code {
	case diag.OBS001, diag.OBS010:
		return observation.ScopeFailure{Project: project, Reason: failure.Diagnostic.Code + ": " + failure.Diagnostic.Message}, true
	default:
		return observation.ScopeFailure{}, false
	}
}

// primaryProject gives the name of the project whose paths have no prefix.
func primaryProject(wspace *workspace.Workspace) string {
	if len(wspace.Observation.Projects) == 0 {
		return ""
	}

	return wspace.Observation.Projects[0].Name
}

// projectOfPath gives the project of a workspace path: `@<name>/` names a project, any other path belongs to the primary one.
func projectOfPath(wspace *workspace.Workspace, p string) string {
	if rest, ok := strings.CutPrefix(p, "@"); ok {
		if name, _, found := strings.Cut(rest, "/"); found {
			if _, known := wspace.ProjectByName(name); known {
				return name
			}
		}
	}

	return primaryProject(wspace)
}

// bindingProjects gives the projects that the evidence of a binding can come from. A source root names one project by
// its prefix; any other match kind can match in every project.
func bindingProjects(b *binding.Binding, wspace *workspace.Workspace, all []string) []string {
	set := map[string]struct{}{}

	for i := range b.Match {
		if b.Match[i].Kind != binding.MatchSourceRoot {
			return all
		}

		set[projectOfPath(wspace, b.Match[i].Value)] = struct{}{}
	}

	if len(set) == 0 {
		return all
	}

	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}

	slices.SortFunc(out, canonjson.CompareUTF16)

	return out
}

// nodeProjects gives, for each CALM node with bindings, the projects that the evidence of the node can come from.
func nodeProjects(loaded *binding.Loaded, wspace *workspace.Workspace, all []string) map[string][]string {
	sets := map[string]map[string]struct{}{}

	for i := range loaded.Bindings {
		b := &loaded.Bindings[i]
		addProjectNames(sets, b.ArchitectureRef, bindingProjects(b, wspace, all))
	}

	out := make(map[string][]string, len(sets))
	for id, set := range sets {
		out[id] = sortedProjectNames(set)
	}

	return out
}

func addProjectNames(sets map[string]map[string]struct{}, id string, projects []string) {
	if sets[id] == nil {
		sets[id] = map[string]struct{}{}
	}

	for _, p := range projects {
		sets[id][p] = struct{}{}
	}
}

func sortedProjectNames(set map[string]struct{}) []string {
	list := make([]string, 0, len(set))
	for p := range set {
		list = append(list, p)
	}

	slices.SortFunc(list, canonjson.CompareUTF16)

	return list
}

// withoutFailedDependents gives the bindings without the required ones whose evidence can come from a failed project:
// such a binding that matched nothing says that the scope is unknown, not that the workspace is wrong.
func withoutFailedDependents(loaded *binding.Loaded, wspace *workspace.Workspace, all []string, failures []observation.ScopeFailure) binding.Loaded {
	if len(failures) == 0 {
		return *loaded
	}

	failed := map[string]bool{}
	for _, f := range failures {
		failed[f.Project] = true
	}

	out := *loaded
	out.Bindings = slices.DeleteFunc(slices.Clone(loaded.Bindings), func(b binding.Binding) bool {
		return b.Required && slices.ContainsFunc(bindingProjects(&b, wspace, all), func(p string) bool { return failed[p] })
	})

	return out
}

// sourcesOfProject gives the sources of an environment that lie in a project, without the project prefix.
func sourcesOfProject(wspace *workspace.Workspace, env *workspace.Environment, project string) []string {
	var out []string

	prefix := wspace.PathPrefix(&workspace.Project{Name: project})

	for _, s := range env.Sources {
		if prefix == "" {
			if !strings.HasPrefix(s, "@") {
				out = append(out, s)
			}
		} else if rest, ok := strings.CutPrefix(s, prefix); ok {
			out = append(out, rest)
		}
	}

	return out
}

// hostProjects gives the selected projects whose files the sources of an environment select.
func hostProjects(wspace *workspace.Workspace, env *workspace.Environment, projects []string) []string {
	var out []string

	for _, p := range projects {
		if len(sourcesOfProject(wspace, env, p)) > 0 {
			out = append(out, p)
		}
	}

	return out
}

// attributeSelected gives the selected environments of a workspace path.
func attributeSelected(wspace *workspace.Workspace, selected []string, p string) []string {
	var out []string

	for _, id := range wspace.Attribute(p) {
		if slices.Contains(selected, id) {
			out = append(out, id)
		}
	}

	return out
}

// readWorkspaceFile reads a workspace path of a selected project, confined to the project root.
func readWorkspaceFile(state *frozen, path string) ([]byte, error) {
	if root, rel, ok := matchPrefixedProject(state.projects, path); ok {
		return readConfined(root, rel)
	}

	if root, ok := primaryProjectRoot(state.projects); ok {
		return readConfined(root, path)
	}

	return nil, fmt.Errorf("%w: %s", os.ErrNotExist, path)
}

func matchPrefixedProject(projects []frozenProject, path string) (root, rel string, ok bool) {
	for i := range projects {
		fp := &projects[i]
		if fp.prefix != "" && strings.HasPrefix(path, fp.prefix) {
			return fp.root, strings.TrimPrefix(path, fp.prefix), true
		}
	}

	return "", "", false
}

func primaryProjectRoot(projects []frozenProject) (string, bool) {
	for i := range projects {
		if projects[i].prefix == "" {
			return projects[i].root, true
		}
	}

	return "", false
}

func readConfined(root, rel string) ([]byte, error) {
	abs, err := fsutil.Confine(root, rel)
	if err != nil {
		return nil, fmt.Errorf("confine %s: %w", rel, err)
	}

	data, err := os.ReadFile(abs) //nolint:gosec // confined to the project root by fsutil.Confine.
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", rel, err)
	}

	return data, nil
}

// coverageInput is what the coverage section is built from.
type coverageInput struct {
	wspace         *workspace.Workspace
	state          *frozen
	evidence       *fetched
	bindings       *binding.Loaded
	workspaceFiles []string
	selected       []string
}

type scopeOut struct {
	indexInputs []InputRef
	scope       ScopeContext
	runCov      RunCoverage
}

// readIndexResults reads the index result record of each project. The records are kept by project, and the
// coverage section and the inputs of the run show them (or the reason that they are not available).
func readIndexResults(wspace *workspace.Workspace, state *frozen, runCov *RunCoverage) (scopes []observation.ProjectScope, records map[string]*observation.IndexRecord, refs []InputRef) {
	scopes = make([]observation.ProjectScope, len(state.projects))
	records = map[string]*observation.IndexRecord{}

	for i := range state.projects {
		fp := &state.projects[i]
		file := IndexRecordFileFor(fp.prefix == "", fp.project.Name)
		rec, reason := ReadIndexRecord(wspace.Root, file, fp.project.Name, fp.ref.GraphGeneration)
		scopes[i] = observation.ProjectScope{Name: fp.project.Name, Index: rec}
		records[fp.project.Name] = rec

		runCov.IndexResults = append(runCov.IndexResults, IndexResultState{Project: fp.project.Name, Available: rec != nil, Reason: reason, Record: rec})

		if rec == nil {
			continue
		}

		if ref, err := inputRef(wspace.Root, filepath.Join(wspace.Root, filepath.FromSlash(file))); err == nil {
			refs = append(refs, ref)
		}
	}

	slices.SortFunc(runCov.IndexResults, func(a, b IndexResultState) int { return canonjson.CompareUTF16(a.Project, b.Project) })

	return scopes, records, refs
}

// indexGaps gives the gaps of the index results: default-excluded directories under the sources of the selected
// environments (with the CO-OBS-020 diagnostic and the `.cbmignore` hint), raster images, and partly parsed files.
func indexGaps(wspace *workspace.Workspace, selected, names []string, records map[string]*observation.IndexRecord) ([]observation.CoverageGap, []diag.Diagnostic) {
	gaps, diagnostics := excludedDirectoryGaps(wspace, selected, names, records)
	gaps = append(gaps, unattributedIndexGaps(wspace, selected, names, records)...)

	return gaps, diagnostics
}

func excludedDirectoryGaps(wspace *workspace.Workspace, selected, names []string, records map[string]*observation.IndexRecord) ([]observation.CoverageGap, []diag.Diagnostic) {
	var gaps []observation.CoverageGap

	var diagnostics []diag.Diagnostic

	for _, envID := range selected {
		env := environmentByID(wspace, envID)
		if env == nil {
			continue
		}

		envGaps, envDiags := envExcludedDirGaps(wspace, env, names, records)
		gaps = append(gaps, envGaps...)
		diagnostics = append(diagnostics, envDiags...)
	}

	return gaps, diagnostics
}

func envExcludedDirGaps(wspace *workspace.Workspace, env *workspace.Environment, names []string, records map[string]*observation.IndexRecord) ([]observation.CoverageGap, []diag.Diagnostic) {
	var gaps []observation.CoverageGap

	var diagnostics []diag.Diagnostic

	for _, p := range names {
		sources := sourcesOfProject(wspace, env, p)
		found := observation.IndexGaps(records[p], []observation.EnvironmentSources{{ID: env.ID, Sources: sources}})
		pGaps, pDiags := defaultExcludedGaps(env.ID, found)
		gaps = append(gaps, pGaps...)
		diagnostics = append(diagnostics, pDiags...)
	}

	return gaps, diagnostics
}

func defaultExcludedGaps(envID string, found []observation.CoverageGap) ([]observation.CoverageGap, []diag.Diagnostic) {
	var gaps []observation.CoverageGap

	var diagnostics []diag.Diagnostic

	for i := range found {
		gap := &found[i]
		if gap.Reason != observation.LossDefaultExcludedDirectory {
			continue
		}

		gaps = append(gaps, *gap)
		diagnostics = append(diagnostics, diag.New(diag.OBS020, diag.Params{"environment": envID, "source": gap.Source, "directory": strings.TrimSuffix(gap.Path, "/"), "hint": gap.Hint}))
	}

	return gaps, diagnostics
}

func unattributedIndexGaps(wspace *workspace.Workspace, selected, names []string, records map[string]*observation.IndexRecord) []observation.CoverageGap {
	var gaps []observation.CoverageGap

	for _, p := range names {
		found := observation.IndexGaps(records[p], nil)
		for i := range found {
			gaps = append(gaps, attributedGaps(wspace, selected, p, &found[i])...)
		}
	}

	return gaps
}

// manifestGaps runs the manifest cross-check and gives its gaps, with the facts that show a loss by themselves.
func manifestGaps(input *coverageInput) ([]observation.CoverageGap, observation.CrossCheckResult) {
	wspace, state := input.wspace, input.state

	checked := observation.CrossCheck(&observation.CrossCheckInput{
		Files:     input.workspaceFiles,
		Attribute: func(p string) []string { return attributeSelected(wspace, input.selected, p) },
		Read:      func(p string) ([]byte, error) { return readWorkspaceFile(state, p) },
		Evidence:  &input.evidence.result,
	})

	gaps := make([]observation.CoverageGap, 0, len(checked.Gaps))

	for i := range checked.Gaps {
		gap := checked.Gaps[i]
		gap.Project = projectOfPath(wspace, gap.Path)
		gaps = append(gaps, gap)
	}

	factGaps := observation.FactGaps(&input.evidence.result)

	for i := range factGaps {
		gaps = append(gaps, attributedGaps(wspace, input.selected, projectOfPath(wspace, factGaps[i].Path), &factGaps[i])...)
	}

	return gaps, checked
}

// buildScope reads the index results, runs the manifest cross-check, and computes the predicate coverage
// of the run: the gaps (index result, cross-check, templates, facts), the scope failures, and the limits.
// It adds the diagnostics of the gaps and of the limits to the run.
func buildScope(input *coverageInput) (scopeOut, []diag.Diagnostic) {
	wspace, state := input.wspace, input.state
	names := state.projectNames()
	runCov := NewRunCoverage()

	projectScopes, records, refs := readIndexResults(wspace, state, &runCov)

	gaps, diagnostics := indexGaps(wspace, input.selected, names, records)
	manifest, checked := manifestGaps(input)
	gaps = append(gaps, manifest...)
	runCov.CrossCheck = CrossCheckSummary{Environments: checked.Environments, FilesChecked: checked.FilesChecked, FilesSkipped: checked.FilesSkipped}

	// The Dockerfile set of a project: the gaps belong to the project and to no environment, so that they never
	// limit the workload set of an environment whose sources contain the Dockerfile.
	for i := range projectScopes {
		dockerfiles, unindexed := dockerfilesOf(wspace, &projectScopes[i], input.workspaceFiles, input.evidence.cbmFiles)
		projectScopes[i].UnindexedDockerfiles = unindexed
		gaps = append(gaps, observation.DockerfileGaps(records[projectScopes[i].Name], dockerfiles)...)
	}

	environments := make([]observation.EnvironmentScope, 0, len(input.selected))

	for _, id := range input.selected {
		if env := environmentByID(wspace, id); env != nil {
			scope := observation.EnvironmentScope{ID: id, Projects: hostProjects(wspace, env, names), CrossChecked: true}
			scope.UnsupportedSources, scope.Workloads = crossCheckedOf(&checked, id)
			environments = append(environments, scope)
		}
	}

	failures := slices.Clone(input.evidence.failures)
	slices.SortFunc(failures, func(a, b observation.ScopeFailure) int { return canonjson.CompareUTF16(a.Project, b.Project) })

	var rendered []observation.RenderedRecord
	if input.evidence.assurance != nil {
		rendered = input.evidence.assurance.rendered
	}

	runCov.Predicates = observation.ComputePredicateCoverage(&observation.PredicateInput{
		Families: state.caps.Families, Projects: projectScopes, Environments: environments, Failures: failures, Gaps: gaps,
		Rendered: rendered,
	})

	if failures != nil {
		runCov.ScopeFailures = failures
	}

	// Limits: graph and evidence size. The evidence is read, never cut.
	breaches := CheckGraphLimits(wspace.Limits, &input.evidence.result)
	runCov.Limits = RunLimits{Configured: wspace.Limits, Breaches: breaches}

	if breaches == nil {
		runCov.Limits.Breaches = []LimitBreach{}
	}

	for _, b := range breaches {
		diagnostics = append(diagnostics, b.Diagnostic())
	}

	scope := ScopeContext{
		Predicates: runCov.Predicates, Failures: failures, Projects: names,
		NodeProjects: nodeProjects(input.bindings, wspace, names), Limits: wspace.Limits, Breaches: breaches,
		UnsupportedFacts: len(input.evidence.result.Unsupported),
	}

	return scopeOut{scope: scope, runCov: runCov, indexInputs: refs}, diagnostics
}

// crossCheckedOf gives the unsupported sources and the workload documents that the manifest cross-check found in an environment.
func crossCheckedOf(checked *observation.CrossCheckResult, environment string) (unsupported []string, workloads []observation.WorkloadDocument) {
	return crossCheckedUnsupported(checked, environment), crossCheckedWorkloads(checked, environment)
}

func crossCheckedUnsupported(checked *observation.CrossCheckResult, environment string) []string {
	var unsupported []string

	for _, source := range checked.UnsupportedSources {
		if source.Environment == environment {
			unsupported = append(unsupported, source.Path)
		}
	}

	return unsupported
}

func crossCheckedWorkloads(checked *observation.CrossCheckResult, environment string) []observation.WorkloadDocument {
	var workloads []observation.WorkloadDocument

	for i := range checked.Workloads {
		if checked.Workloads[i].Environment == environment {
			workloads = append(workloads, checked.Workloads[i])
		}
	}

	return workloads
}

// dockerfilesOf gives the Dockerfiles of a project in the workspace files: their project-relative paths, and the
// workspace paths of those that the graph has no file for and that no default-excluded directory explains.
func dockerfilesOf(wspace *workspace.Workspace, scope *observation.ProjectScope, workspaceFiles, graphFiles []string) (relative, unindexed []string) {
	indexed := make(map[string]struct{}, len(graphFiles))
	for _, f := range graphFiles {
		indexed[f] = struct{}{}
	}

	for _, file := range workspaceFiles {
		if !observation.IsDockerfile(file) || projectOfPath(wspace, file) != scope.Name {
			continue
		}

		rel := file
		if rest, ok := strings.CutPrefix(file, "@"+scope.Name+"/"); ok {
			rel = rest
		}

		relative = append(relative, rel)

		if _, ok := indexed[file]; !ok && !underExcludedDir(scope.Index, rel) {
			unindexed = append(unindexed, file)
		}
	}

	return relative, unindexed
}

// underExcludedDir says whether a project-relative file is below a directory that the provider skipped.
func underExcludedDir(rec *observation.IndexRecord, file string) bool {
	if rec == nil {
		return false
	}

	return slices.ContainsFunc(rec.ExcludedDirs, func(dir string) bool { return strings.HasPrefix(file, dir+"/") })
}

// attributedGaps gives a gap with its project and, for a gap in a file of declared environments, one gap for each
// selected environment of the file. A gap that already has an environment keeps it.
func attributedGaps(wspace *workspace.Workspace, selected []string, project string, gap *observation.CoverageGap) []observation.CoverageGap {
	attributed := *gap
	attributed.Project = project

	if attributed.Environment != "" || attributed.Path == "" {
		return []observation.CoverageGap{attributed}
	}

	envs := attributeSelected(wspace, selected, attributed.Path)
	if len(envs) == 0 {
		return []observation.CoverageGap{attributed}
	}

	out := make([]observation.CoverageGap, len(envs))

	for i, id := range envs {
		out[i] = attributed
		out[i].Environment = id
	}

	return out
}

func environmentByID(wspace *workspace.Workspace, id string) *workspace.Environment {
	for i := range wspace.Environments {
		if wspace.Environments[i].ID == id {
			return &wspace.Environments[i]
		}
	}

	return nil
}

// finishCoverage adds the results of the evaluation to the coverage section and the diagnostics of the run:
// the skip counts (CO-CON-033 for edges with a missing endpoint) and the warnings of the evaluation.
func finishCoverage(runCov *RunCoverage, evaluated *EvaluateOutput) []diag.Diagnostic {
	runCov.Skipped = evaluated.Skipped
	runCov.SkipReasons = evaluated.Skipped.Reasons()

	var diagnostics []diag.Diagnostic

	if evaluated.Skipped.EndpointMissing > 0 {
		diagnostics = append(diagnostics, diag.New(diag.CON033, diag.Params{paramCount: evaluated.Skipped.EndpointMissing, "reason": "endpoint missing"}))
	}

	return append(diagnostics, evaluated.Diagnostics...)
}

type projectFetch struct {
	provider    observation.Provider
	project     *frozenProject
	nativeKinds []string
	opts        observation.FetchOptions
}

// fetchProject reads the edges and the files of one project and verifies that its graph did not change.
func fetchProject(ctx context.Context, req *projectFetch) (observation.EvidenceQueryResult, []string, error) {
	part, err := req.provider.FetchEdgesWithOptions(ctx, req.project.ref, req.nativeKinds, req.opts)
	if err != nil {
		return part, nil, err
	}

	files, err := req.provider.ListFiles(ctx, req.project.ref)
	if err != nil {
		return part, nil, err
	}

	if err := req.provider.VerifyFrozen(ctx, req.project.ref); err != nil {
		return part, nil, err
	}

	return part, files, nil
}
