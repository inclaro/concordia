package conformance

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/inclaro/concordia/internal/assessment"
	"github.com/inclaro/concordia/internal/assurance"
	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/clock"
	"github.com/inclaro/concordia/internal/deployment"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/exceptions"
	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/workspace"
)

func (c *checker) loadAnchorPhase(ctx context.Context, wspace *workspace.Workspace) *assessment.Anchor {
	c.anchorOut = readRunAnchor(ctx, &c.runEnv, anchorIn{workspace: wspace, cached: c.anchor})

	return c.anchor
}

func (c *checker) runScopedWaiverPhase(ctx context.Context, wspace *workspace.Workspace, inp *inputs) error {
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

// runDecisionPhase loads governance before rule evaluation. Its diagnostics are
// merged after views, where they have always appeared in the run.
func (c *checker) runDecisionPhase(ctx context.Context, state *runState, files *runFiles) error {
	out, err := runDecisions(ctx, &c.runEnv, decisionsIn{
		workspace: state.wspace, model: state.inp.model, policies: &state.inp.compiled,
		state: state.frozen, plans: state.inp.selected.Plans,
		files: &decisionFiles{
			evidence: state.evidence, workspaceFiles: files.workspaceFiles,
			sizes: files.sizes, include: files.include, exclude: files.exclude,
		},
	})
	if err != nil {
		return err
	}

	c.decisionsOut = out

	return nil
}

func (c *checker) mergeDecisionPhase(state *runState, evaluated *evaluatedRun) {
	diagnostics := mergeDecisions(&decisionsMergeIn{
		decisions: c.decisions, evaluated: &evaluated.out, input: state.followUpInput(evaluated),
		plans: state.inp.selected.Plans, enforcement: c.enforcement,
	})
	c.diags = append(c.diags, diagnostics...)
}

func (c *checker) mergeReviewPhase(state *runState, evaluated *evaluatedRun) {
	mergeReview(&reviewMergeIn{
		review: c.review, evaluated: &evaluated.out, evaluation: state.followUpInput(evaluated),
		enforcement: &c.enforcement, plans: state.inp.selected.Plans,
	})
}

func (c *checker) runReviewPhase(ctx context.Context, input *reviewIn) error {
	out, diagnostics, err := runReview(ctx, &c.runEnv, input)
	c.reviewOut = out
	c.diags = append(c.diags, diagnostics...)

	if c.review != nil && c.review.anchor != nil {
		c.anchor = c.review.anchor
	}

	return err
}

func (c *checker) runViewValidation(ctx context.Context, input viewsValidationIn) error {
	diagnostics, err := checkViewDiagnostics(ctx, &c.runEnv, input)
	c.diags = append(c.diags, diagnostics...)

	return err
}

func (c *checker) runViewsPhase(ctx context.Context, state *runState, evaluated *evaluatedRun) error {
	out, err := evaluateViews(ctx, &c.runEnv, &viewsEvalIn{
		workspace: state.wspace, viewInput: c.viewInput, evaluated: &evaluated.out,
		evaluation: state.followUpInput(evaluated), currency: currencyEvaluation(c.review),
		enforcement: &c.enforcement,
	})
	if err != nil {
		return err
	}

	c.viewsOut = out

	return nil
}

func (c *checker) runAssurancePhase(ctx context.Context, wspace *workspace.Workspace, state *frozen, inp *inputs) error {
	lead := state.lead()

	return c.runAssuranceLoad(ctx, &assuranceLoadIn{
		workspace: wspace, lockPath: inp.lockPath, bindings: inp.bindings.Bindings,
		loadContext: assurance.Context{Now: c.startedAt, Revision: lead.revision, Offline: c.opts.Env.Offline, DirtyTree: len(lead.dirty) > 0},
	})
}

func (c *checker) runAssuranceLoad(ctx context.Context, input *assuranceLoadIn) error {
	out, diagnostics, err := loadAssuranceEvidence(ctx, &c.runEnv, input)
	c.diags = append(c.diags, diagnostics...)

	if err != nil {
		return err
	}

	c.assuranceOut = out
	if run := out.assurance; run != nil {
		c.knownCheckIDs = run.ev.CheckIDs
		c.external = &ExternalEvaluation{
			Claims: loadedContracts(run.cfg), Rule: c.runExternalRule,
			Checks: externalChecks(run.ev, c.environments.Excluded), Locate: run.locate,
		}
	}

	return nil
}

func (c *checker) runExternalRule(plan *policy.RulePlan) ([]ExternalOutcome, bool) {
	outcomes, available, diagnostics := externalRule(&assuranceIn{assurance: c.assurance, environments: c.environments}, plan)
	c.diags = append(c.diags, diagnostics...)

	return outcomes, available
}

func (c *checker) runQualityPhase(input *qualityIn) error {
	diagnostics, err := evaluateQuality(input)
	c.diags = append(c.diags, diagnostics...)

	return err
}

func (c *checker) runScopePhase(input *coverageInput) (ScopeContext, RunCoverage) {
	input.selected = c.environments.Selected
	out, diagnostics := buildScope(input)
	c.indexInputs = append(c.indexInputs, out.indexInputs...)
	c.diags = append(c.diags, diagnostics...)

	return out.scope, out.runCov
}

// buildRun applies the dispositions and assembles the result.
func (c *checker) buildRun(
	wspace *workspace.Workspace, inp *inputs, state *frozen, result *observation.EvidenceQueryResult, bindingSet *binding.Set, evaluated *EvaluateOutput, startedAt time.Time,
) (*Run, error) {
	opts := c.opts

	exc, diagnostics, err := applyDispositions(&dispositionsIn{
		baseline: inp.baseline, scoped: inp.scoped, evaluated: evaluated, root: wspace.Root,
		waiversPath: inp.waiversPath, waivers: inp.waivers, when: startedAt,
	})
	c.diags = append(c.diags, diagnostics...)

	if err != nil {
		return nil, err
	}

	ruleResults, findings, diagnostics := reduceToChangedFiles(state, evaluated.RuleResults, evaluated.Findings)
	c.diags = append(c.diags, diagnostics...)
	controls, summary := controlsAndSummary(&controlsSummaryIn{
		external: c.external, enforcement: &c.enforcement, controls: inp.selected.Controls, rules: ruleResults, findings: findings,
		failOn: c.effectiveFailOn(wspace), unknownPolicy: c.effectiveUnknown(wspace), unknownOverride: c.opts.Unknown,
	})

	runInputs, err := c.runInputs(wspace, inp, result.QueryPlanDigest)
	if err != nil {
		return nil, err
	}

	if c.decisions != nil {
		runInputs.Decisions = c.decisions.evaluation.Inputs
	}

	reviewInputs(c.review, wspace, &runInputs)

	lead := state.lead()

	run := &Run{
		SchemaVersion: ResultSchemaVersion,
		Run: RunInfo{
			ID:              opts.Env.RunID,
			StartedAt:       clock.ISO(startedAt),
			FinishedAt:      clock.ISO(c.now()),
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
		Diagnostics:    nonNilDiagnostics(diag.Sort(c.diags)),
		Coverage:       c.runCov,
		Observability:  observabilityOf(result, &c.runCov, c.conflicts+occurrenceConflicts(evaluated.RuleResults), c.cacheHits),
	}

	trace := traceInput(&traceIn{
		workspace: wspace, model: inp.model, evidence: result, bindingSet: bindingSet,
		obligations: &c.obligationsIn, bindings: inp.bindings.Bindings, rules: evaluated.RuleResults,
	})
	if c.assurance != nil {
		trace.Lineage = c.assurance.lineageStatus
		trace.Evaluated = c.assurance.evaluatedEnvironments(bindingSet)
	}

	run.DeploymentTrace = *deployment.BuildTrace(trace)
	run.Areas.DeploymentTrace = areaOfTrace(&run.DeploymentTrace)

	c.attachRunExtras(run, wspace, findings)

	sum, err := ResultDigest(run)
	if err != nil {
		return nil, err
	}

	run.Summary.ResultDigest = sum

	return run, nil
}

// attachRunExtras adds the views, the decisions, the trust, the assurance and the review to the run and settles
// its areas.
func (c *checker) attachRunExtras(run *Run, wspace *workspace.Workspace, findings []Finding) {
	if len(c.views) > 0 {
		run.Views = c.views
		run.Toolchain.Structurizr = c.structurizr
		run.Areas.DiagramCurrency = AreaOfViews(c.views, findings)
	}

	if c.decisions != nil {
		run.DecisionSummary = c.decisions.evaluation.Summary
		run.DecisionRedactions = c.decisions.evaluation.Redactions
	}

	run.Trust = c.trust

	applyAssurance(c.assurance, run)

	applyReview(c.review, run, wspace)

	run.SettleAreas()
}

// optionalRevision gives a pointer to the revision, or nil when there is none.
func optionalRevision(revision string) *string {
	if revision == "" {
		return nil
	}

	return &revision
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

func (c *checker) runInputs(wspace *workspace.Workspace, inp *inputs, queryPlanDigest string) (RunInputs, error) {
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

// prepareFollowUpInputs evaluates the assessment currency and keeps the state that the view checks read. The currency is
// evaluated once per run, over the full evidence: `--changed` reduces the findings of edge rules only and never the
// currency (A44). The views read the evaluation.
func (c *checker) prepareFollowUpInputs(ctx context.Context, state *runState, evaluated *evaluatedRun) error {
	if err := c.runReviewPhase(ctx, &reviewIn{
		workspace: state.wspace, anchor: c.anchor, plans: state.inp.selected.Plans, policyFiles: state.inp.policyFiles,
		facts: &ReviewFactsInput{
			Evidence: &state.evidence.result, BindingSet: &state.evidence.bindingSet, Profile: profileOf(&state.frozen.caps), Model: state.inp.model,
			Root: state.wspace.Root, ProviderVersion: state.frozen.caps.ExecutableVersion, AdapterSchema: state.frozen.caps.AdapterSchema,
			Coverage: c.runCov.Predicates, Bindings: state.inp.bindings.Bindings,
			Environments: environmentsOfWorkspace(state.wspace), Assurance: reviewAssurance(c.assurance),
		},
	}); err != nil {
		return err
	}

	if needsViewInput(&c.runEnv, state.wspace) {
		c.viewsIn = viewsIn{viewInput: &ViewInput{
			Workspace: state.wspace, Reconcile: &evaluated.reconcile, Evidence: &state.evidence.result, Bindings: state.inp.bindings.Bindings,
			Policies: state.inp.selected.Plans, Coverage: c.runCov.Predicates, Reconciliation: evaluated.out.Reconciliation,
		}}
	}

	return nil
}
