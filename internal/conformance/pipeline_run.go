package conformance

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/inclaro/concordia/internal/assessment"
	"github.com/inclaro/concordia/internal/assurance"
	"github.com/inclaro/concordia/internal/clock"
	"github.com/inclaro/concordia/internal/deployment"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/exceptions"
	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/workspace"
)

func (c *inputLoader) loadAnchorPhase(ctx context.Context, wspace *workspace.Workspace) *assessment.Anchor {
	c.anchorOut = readRunAnchor(ctx, c.runEnv, anchorIn{workspace: wspace, cached: c.anchor})

	return c.anchor
}

func (c *inputLoader) runScopedWaiverPhase(ctx context.Context, wspace *workspace.Workspace, inp *inputs) error {
	options := &WaiverVerifyOptions{
		Workspace: wspace, Git: c.newGit(wspace.Root), Getenv: c.getenv(), Offline: c.opts.Env.Offline,
	}
	if slices.ContainsFunc(inp.waivers, func(w exceptions.Waiver) bool { return w.IsScoped() }) {
		options.Anchor = c.loadAnchorPhase(ctx, wspace)
	}

	out, diagnostics, err := verifyScopedWaivers(ctx, scopedWaiversIn{
		options: options, register: inp.waiversPath, waivers: inp.waivers,
	})
	c.diags = append(c.diags, diagnostics...)

	if err != nil {
		return err
	}

	inp.scoped = out.scoped

	return nil
}

func (c *inputLoader) runAssurancePhase(ctx context.Context, wspace *workspace.Workspace, state *frozen, inp *inputs) error {
	lead := state.lead()

	return c.runAssuranceLoad(ctx, &assuranceLoadIn{
		workspace: wspace, lockPath: inp.lockPath, bindings: inp.bindings.Bindings,
		loadContext: assurance.Context{Now: c.startedAt, Revision: lead.revision, Offline: c.opts.Env.Offline, DirtyTree: len(lead.dirty) > 0},
	})
}

func (c *inputLoader) runAssuranceLoad(ctx context.Context, input *assuranceLoadIn) error {
	out, diagnostics, err := loadAssuranceEvidence(ctx, c.runEnv, input)
	c.diags = append(c.diags, diagnostics...)

	if err != nil {
		return err
	}

	c.assuranceOut = out
	if run := out.assurance; run != nil {
		c.knownCheckIDs = run.ev.CheckIDs
	}

	return nil
}

// reportIn is a terminal assembly input, not shared mutable phase state.
type reportIn struct {
	env         *runEnv
	state       *runState
	evaluated   *evaluatedRun
	obligations *obligationsIn
	viewInput   *ViewInput
	metrics     obligationsOut
	extras      reportExtras
	diagnostics []diag.Diagnostic
}

type reportExtras struct {
	decisionsOut
	reviewOut
	assuranceOut
	trustOut
	viewsOut
}

func completeRun(ctx context.Context, input *reportIn) (*Run, error) {
	run, err := buildRun(input)
	if err != nil {
		return nil, err
	}

	env, state := input.env, input.state
	env.logFresh(run, state.frozen.conn.Diagnostics)
	run.ViewInput = input.viewInput

	if err := env.finishRun(ctx, state.wspace, run, &state.evidence.result); err != nil {
		return nil, err
	}

	env.phase("done")

	return run, nil
}

// buildRun applies the dispositions and assembles the result.
func buildRun(input *reportIn) (*Run, error) {
	env, rs := input.env, input.state
	wspace, inp, state := rs.wspace, rs.inp, rs.frozen
	result, bindingSet, evaluated := &rs.evidence.result, &rs.evidence.bindingSet, &input.evaluated.out
	opts, startedAt := env.opts, env.startedAt

	exc, diagnostics, err := applyDispositions(&dispositionsIn{
		baseline: inp.baseline, scoped: inp.scoped, evaluated: evaluated, root: wspace.Root,
		waiversPath: inp.waiversPath, waivers: inp.waivers, when: startedAt,
	})
	allDiagnostics := input.diagnostics
	allDiagnostics = append(allDiagnostics, diagnostics...)

	if err != nil {
		return nil, err
	}

	ruleResults, findings, diagnostics := reduceToChangedFiles(state, evaluated.RuleResults, evaluated.Findings)
	allDiagnostics = append(allDiagnostics, diagnostics...)
	controls, summary := controlsAndSummary(&controlsSummaryIn{
		external: input.metrics.external, enforcement: &input.obligations.enforcement, controls: inp.selected.Controls, rules: ruleResults, findings: findings,
		failOn: env.effectiveFailOn(wspace), unknownPolicy: env.effectiveUnknown(wspace), unknownOverride: opts.Unknown,
	})

	runInputs, err := runInputRecords(input.obligations, wspace, inp, result.QueryPlanDigest)
	if err != nil {
		return nil, err
	}

	if input.extras.decisions != nil {
		runInputs.Decisions = input.extras.decisions.evaluation.Inputs
	}

	reviewInputs(input.extras.review, wspace, &runInputs)

	lead := state.lead()

	run := &Run{
		SchemaVersion: ResultSchemaVersion,
		Run: RunInfo{
			ID:              opts.Env.RunID,
			StartedAt:       clock.ISO(startedAt),
			FinishedAt:      clock.ISO(env.now()),
			SourceRevision:  optionalRevision(lead.revision),
			DirtyTreeDigest: lead.dirtyDigest,
			GraphGeneration: state.generation,
			Project:         lead.ref.Project,
			Projects:        runProjectsOf(state),
			Changed:         state.changed,
			Host:            RunHost{Platform: runtime.GOOS, Arch: runtime.GOARCH, Go: runtime.Version()},
		},
		Toolchain: RunToolchain{
			Concordia:  opts.Env.ToolVersion,
			CalmSchema: inp.model.SchemaVersion,
			Cbm: CbmToolchain{
				ExecutableVersion: state.caps.ExecutableVersion, SHA256: state.conn.SHA256,
				ProfileMode:   cbmProfileMode(state.conn),
				AdapterSchema: state.caps.AdapterSchema, Profile: NewCbmProfile(state.caps.Profile),
			},
		},
		Inputs:         runInputs,
		Summary:        summary,
		Rules:          ruleResults,
		Findings:       findings,
		Reconciliation: evaluated.Reconciliation,
		Controls:       controls,
		Exceptions:     exc.runExceptions(),
		Diagnostics:    nonNilDiagnostics(diag.Sort(allDiagnostics)),
		Coverage:       input.obligations.runCov,
		IntentCoverage: ComputeIntentCoverage(inp.model),
		Observability:  observabilityOf(result, &input.obligations.runCov, input.metrics.conflicts+occurrenceConflicts(evaluated.RuleResults), input.metrics.cacheHits),
	}

	attachDeploymentTrace(run, &traceIn{
		workspace: wspace, model: inp.model, evidence: result, bindingSet: bindingSet,
		obligations: input.obligations, bindings: inp.bindings.Bindings, rules: evaluated.RuleResults,
	}, input.extras.assurance)

	attachRunExtras(&input.extras, run, wspace, findings)

	sum, err := ResultDigest(run)
	if err != nil {
		return nil, err
	}

	run.Summary.ResultDigest = sum

	return run, nil
}

func attachDeploymentTrace(run *Run, input *traceIn, assured *assuranceRun) {
	trace := traceInput(input)
	if assured != nil {
		trace.Lineage = assured.lineageStatus
		trace.Evaluated = assured.evaluatedEnvironments(input.bindingSet)
	}

	run.DeploymentTrace = *deployment.BuildTrace(trace)
	run.Areas.DeploymentTrace = areaOfTrace(&run.DeploymentTrace)
}

// attachRunExtras adds the views, the decisions, the trust, the assurance and the review to the run and settles
// its areas.
func attachRunExtras(extras *reportExtras, run *Run, wspace *workspace.Workspace, findings []Finding) {
	if len(extras.views) > 0 {
		run.Views = extras.views
		run.Toolchain.Structurizr = extras.structurizr
		run.Areas.DiagramCurrency = AreaOfViews(extras.views, findings)
	}

	if extras.decisions != nil {
		run.DecisionSummary = extras.decisions.evaluation.Summary
		run.DecisionRedactions = extras.decisions.evaluation.Redactions
	}

	run.Trust = extras.trust

	applyAssurance(extras.assurance, run)

	applyReview(extras.review, run, wspace)

	run.SettleAreas()
}

// optionalRevision gives a pointer to the revision, or nil when there is none.
func optionalRevision(revision string) *string {
	if revision == "" {
		return nil
	}

	return &revision
}

func cbmProfileMode(conn *observation.Connection) string {
	if conn == nil {
		return ""
	}

	if conn.Assessment.Probed {
		return "probed"
	}

	if conn.Assessment.Profile == nil {
		return ""
	}

	if conn.Executable != "" || conn.SHA256 != "" {
		return "pinned"
	}

	return ""
}

// ComputeIntentCoverage tallies human-ratified, agent-inferred, and unmarked CALM
// nodes and relationships. Returns nil when no provenance metadata is declared so
// runs without provenance stay byte-identical to prior releases.
func ComputeIntentCoverage(model *intent.ArchitectureModel) *IntentCoverage {
	if model == nil {
		return nil
	}

	var nodes, rels IntentProvenanceCounts

	for i := range model.Nodes {
		tallyProvenance(&nodes, model.Nodes[i].Provenance)
	}

	for i := range model.Relationships {
		tallyProvenance(&rels, model.Relationships[i].Provenance)
	}

	if nodes.Ratified+nodes.Inferred+rels.Ratified+rels.Inferred == 0 {
		return nil
	}

	return &IntentCoverage{Nodes: nodes, Relationships: rels}
}

func tallyProvenance(counts *IntentProvenanceCounts, prov *intent.IntentProvenance) {
	counts.Total++
	if prov == nil {
		counts.Unmarked++

		return
	}

	switch prov.Origin {
	case intent.OriginHumanRatified:
		counts.Ratified++
	case intent.OriginAgentInferred:
		counts.Inferred++
	default:
		counts.Unmarked++
	}
}

// runProjectsOf gives the project records of a multi-project run, or nil for a single project.
func runProjectsOf(state *frozen) []RunProject {
	if !state.multi() {
		return nil
	}

	projects := make([]RunProject, len(state.projects))

	for i := range state.projects {
		proj := &state.projects[i]
		projects[i] = RunProject{
			Name: proj.project.Name, Root: proj.project.Root, SourceRevision: optionalRevision(proj.revision),
			DirtyTreeDigest: proj.dirtyDigest, GraphGeneration: proj.ref.GraphGeneration,
			ChangedBase: proj.changedBase,
		}
	}

	return projects
}

func nonNilDiagnostics(list []diag.Diagnostic) []diag.Diagnostic {
	if list == nil {
		return []diag.Diagnostic{}
	}

	return list
}

func runInputRecords(c *obligationsIn, wspace *workspace.Workspace, inp *inputs, queryPlanDigest string) (RunInputs, error) {
	out := RunInputs{
		QueryPlanDigest: queryPlanDigest,
		Environments:    c.environments,
		IndexResults:    slices.Clone(c.indexInputs),
		Workspace:       InputRef{Path: relOrBase(wspace.Root, wspace.Path), Digest: wspace.Digest},
		Architecture:    InputRef{Path: inp.model.SourceURI, Digest: inp.model.Digest},
		Policies:        policyInputRefs(inp),
	}

	if out.IndexResults == nil {
		out.IndexResults = []InputRef{}
	}

	err := runFileInputs(wspace.Root, inp, &out)

	return out, err
}

// runFileInputs resolves the inputs that are files of the workspace: the lock, the pattern, decorator,
// binding and trace files, the baseline and the waiver file.
func runFileInputs(root string, inp *inputs, out *RunInputs) error {
	var err error

	if out.Patterns, err = inputRefs(root, inp.patternPaths); err != nil {
		return err
	}

	if out.Decorators, err = inputRefs(root, inp.decoratorPaths); err != nil {
		return err
	}

	if len(inp.flowPaths) > 0 {
		if out.Flows, err = inputRefs(root, inp.flowPaths); err != nil {
			return err
		}
	}

	if out.Bindings, err = inputRefs(root, runWorkspacePaths(root, inp.bindings.Files)); err != nil {
		return err
	}

	if out.Traces, err = inputRefs(root, runWorkspacePaths(root, inp.traceFiles)); err != nil {
		return err
	}

	return runSingleFileInputs(root, inp, out)
}

// runSingleFileInputs resolves the lock, the baseline and the waiver file, each of which is absent when its path
// is empty (or, for the lock, when the file does not exist).
func runSingleFileInputs(root string, inp *inputs, out *RunInputs) error {
	if fileExists(inp.lockPath) {
		if err := setRunInputRef(&out.Lock, root, inp.lockPath); err != nil {
			return err
		}
	}

	if err := setRunInputRef(&out.Baseline, root, inp.baselinePath); err != nil {
		return err
	}

	return setRunInputRef(&out.Waivers, root, inp.waiversPath)
}

// policyInputRefs gives the policy packs as input references, sorted by path.
func policyInputRefs(inp *inputs) []InputRef {
	refs := make([]InputRef, 0, len(inp.compiled.Packs))
	for _, p := range inp.compiled.Packs {
		refs = append(refs, InputRef{Path: p.Path, Digest: p.Digest})
	}

	slices.SortStableFunc(refs, func(a, b InputRef) int { return compareStrings(a.Path, b.Path) })

	return refs
}

// runWorkspacePaths turns slash-separated workspace paths into absolute paths.
func runWorkspacePaths(root string, rels []string) []string {
	paths := make([]string, 0, len(rels))
	for _, f := range rels {
		paths = append(paths, filepath.Join(root, filepath.FromSlash(f)))
	}

	return paths
}

// setRunInputRef sets dst to the reference of the file. An empty path leaves dst nil.
func setRunInputRef(dst **InputRef, root, abs string) error {
	if abs == "" {
		return nil
	}

	ref, err := inputRef(root, abs)
	if err != nil {
		return err
	}

	*dst = &ref

	return nil
}

func relOrBase(root, p string) string {
	rel, err := fsutil.ToPosixRelative(root, p)
	if err != nil {
		return filepath.Base(p)
	}

	return rel
}

// workspaceFilesOf gives the git files of the selected projects (workspace paths, with the
// project prefix) and their sizes.
func workspaceFilesOf(ctx context.Context, state *frozen) (files []string, sizes map[string]int64, err error) {
	sizes = map[string]int64{}

	for i := range state.projects {
		proj := &state.projects[i]

		raw, listErr := proj.git.ListFiles(ctx)
		if listErr != nil {
			return nil, nil, fmt.Errorf("git ls-files: %w", listErr)
		}

		for f, size := range observation.FileSizes(proj.root, raw) {
			sizes[proj.prefix+f] = size
		}

		files = append(files, proj.prefixed(raw)...)
	}

	return files, sizes, nil
}

// dirtyFilesOf gives the dirty files of the selected projects, with the project prefix.
func dirtyFilesOf(state *frozen) []string {
	var out []string

	for i := range state.projects {
		out = append(out, state.projects[i].dirty...)
	}

	return out
}

// coverageGlobs gives the union of the include and exclude globs of the selected projects,
// each with its project prefix. A project without include globs covers all its files when
// another project has include globs.
func coverageGlobs(state *frozen) (include, exclude []string) {
	anyInclude := slices.ContainsFunc(state.projects, func(p frozenProject) bool { return len(p.project.Include) > 0 })

	for i := range state.projects {
		proj := &state.projects[i]

		switch {
		case len(proj.project.Include) > 0:
			include = append(include, proj.prefixed(proj.project.Include)...)
		case anyInclude:
			include = append(include, proj.prefix+"**")
		}

		exclude = append(exclude, proj.prefixed(proj.project.Exclude)...)
	}

	return include, exclude
}
