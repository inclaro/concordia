package conformance

import (
	"context"
	"slices"

	"github.com/inclaro/concordia/internal/assurance"
	"github.com/inclaro/concordia/internal/assurance/claims"
	"github.com/inclaro/concordia/internal/assurance/evidence"
	"github.com/inclaro/concordia/internal/assurance/quality"
	"github.com/inclaro/concordia/internal/assurance/renderer"
	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/conformance/core"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/workspace"
)

// The assurance evidence is loaded once per run, in two steps, because two inputs depend on each other:
//
//   - The check ids of the check-result statements must be known before the policies compile (`require.checkResult`
//     and the `check-ids` of controls may name only those, CO-POL-005).
//   - The quality scenario files may name rules, and the rules are known only after the policies compiled.
//
// So loadAssuranceEvidence loads everything except the scenario files (evidence.Options.DeferScenarios) before the compile, and
// loadScenarios reads the scenario files right after it, with the compiled rule ids. `concordia assurance validate`
// goes through LoadAssurance, which runs the same two steps, so the command and `check` cannot disagree.

// AssuranceLoad is what LoadAssurance gives: the workspace and the loaded assurance evidence.
type AssuranceLoad struct {
	Workspace *workspace.Workspace
	Evidence  *evidence.Evidence
}

// AssuranceObservedNodes returns the planned and rendered-only ObservedNodes
// produced by assurance evidence, deduplicated against existing observed nodes,
// so `bind validate` resolves the same required bindings as `check`.
func AssuranceObservedNodes(ev *evidence.Evidence, existing []observation.ObservedNode) []observation.ObservedNode {
	if ev == nil {
		return nil
	}

	assured := &assuranceEvidence{
		planNodes:     planNodes(ev.Plans),
		renderedNodes: renderedResourceNodes(ev.Renders),
	}

	missing := assured.missingRenderedNodes(existing)
	out := make([]observation.ObservedNode, 0, len(assured.planNodes)+len(missing))
	out = append(out, assured.planNodes...)
	out = append(out, missing...)

	return out
}

type assuranceLoadIn struct {
	workspace   *workspace.Workspace
	lockPath    string
	bindings    []binding.Binding
	loadContext assurance.Context
	renderTwice bool
}

type scenariosIn struct {
	assurance *assuranceRun
	workspace *workspace.Workspace
	model     *intent.ArchitectureModel
	ruleIDs   []string
}

// LoadAssurance loads the assurance inputs of the workspace the way `check` does and evaluates nothing. It needs no
// code graph: the revision comes from git. renderTwice renders every source a second time, to find non-deterministic
// output (design D18); a check run never does.
//
// The errors are those of evidence.Load: *evidence.ConfigError (exit 2), a toolchain *diag.Error (exit 5), and the
// context error of an interrupted run. A workspace without an `assurance` key gives an empty Evidence.
func LoadAssurance(ctx context.Context, opts *CheckOptions, renderTwice bool) (*AssuranceLoad, error) {
	chk := &inputLoader{runEnv: newRunEnv(opts)}

	wspace, err := workspace.Load(opts.Env.WorkspacePath, opts.Env.Profile)
	if err != nil {
		return nil, err
	}

	inp := &inputs{lockPath: workspace.LockPathFor(wspace.Root)}

	if _, err := chk.loadModel(ctx, wspace, inp); err != nil {
		return nil, err
	}

	loadCtx, err := buildAssuranceContext(ctx, chk, wspace, opts.Env.Offline)
	if err != nil {
		return nil, err
	}

	if err := chk.runAssuranceLoad(ctx, &assuranceLoadIn{
		workspace: wspace, lockPath: inp.lockPath, bindings: inp.bindings.Bindings, loadContext: loadCtx, renderTwice: renderTwice,
	}); err != nil {
		return nil, err
	}

	// The policies compile against every canonical kind: validate has no provider, and a rule of an unsupported kind
	// is not its concern.
	caps := &policy.ProviderCaps{SupportedCanonicalKinds: observation.CanonicalEdgeKinds()}

	if err := chk.compilePolicies(wspace, inp, caps); err != nil {
		return nil, err
	}

	if err := loadScenarios(&scenariosIn{assurance: chk.assurance, workspace: wspace, model: inp.model, ruleIDs: inp.compiled.RuleIDs}); err != nil {
		return nil, err
	}

	result := &AssuranceLoad{Workspace: wspace, Evidence: &evidence.Evidence{}}
	if chk.assurance != nil {
		result.Evidence = chk.assurance.ev
	}

	return result, nil
}

func buildAssuranceContext(ctx context.Context, chk *inputLoader, wspace *workspace.Workspace, offline bool) (assurance.Context, error) {
	git := chk.newGit(wspace.Root)

	revision, err := git.Revision(ctx)
	if err != nil {
		return assurance.Context{}, err
	}

	dirty, err := git.DirtyFiles(ctx)
	if err != nil {
		return assurance.Context{}, err
	}

	dirty = slices.DeleteFunc(dirty, GeneratedPathFilter(wspace))

	return assurance.Context{Now: chk.startedAt, Revision: revision, Offline: offline, DirtyTree: len(dirty) > 0}, nil
}

func loadAssuranceEvidence(ctx context.Context, env *runEnv, input *assuranceLoadIn) (assuranceOut, []diag.Diagnostic, error) {
	wspace := input.workspace

	cfg := wspace.Assurance
	if cfg == nil {
		return assuranceOut{}, nil, nil
	}

	lock, _, err := workspace.ReadLock(input.lockPath)
	if err != nil {
		return assuranceOut{}, nil, err
	}

	environments := make(map[string]string, len(wspace.Environments))
	for i := range wspace.Environments {
		environments[wspace.Environments[i].ID] = wspace.Environments[i].Cluster
	}

	getenv := env.getenv()

	found, err := evidence.Load(ctx, &evidence.Options{
		Assurance: cfg, Environments: environments, Pins: evidence.PinsFromLock(lock), Root: wspace.Root,
		Bindings: input.bindings, Context: input.loadContext, DeferScenarios: true, RenderTwice: input.renderTwice, Getenv: getenv, Locate: renderer.LocatorWith(getenv),
	})
	if err != nil {
		return assuranceOut{}, nil, err
	}

	run := &assuranceRun{cfg: cfg, ctx: input.loadContext, bindings: input.bindings, ev: found, report: newAssuranceReport()}
	run.report.Rendered = renderedEntries(found)
	run.report.Plans = planEntries(found)
	run.report.Statements = found.Statements
	run.report.CheckResults = checkResultEntries(found)

	return assuranceOut{assurance: run}, found.Diagnostics, nil
}

// loadScenarios reads the quality scenario files with the ids of the model and of the compiled rules.
func loadScenarios(input *scenariosIn) error {
	if input.assurance == nil {
		return nil
	}

	known := quality.Known{Elements: elementIDs(input.model), Rules: make(map[string]struct{}, len(input.ruleIDs))}
	for _, id := range input.ruleIDs {
		known.Rules[id] = struct{}{}
	}

	return input.assurance.ev.LoadScenarios(input.workspace.Assurance, input.workspace.Root, known)
}

// elementIDs gives the ids of the nodes and relationships of the model: what a scenario may name as its scope.
func elementIDs(model *intent.ArchitectureModel) map[string]struct{} {
	ids := make(map[string]struct{}, len(model.Nodes)+len(model.Relationships))

	for i := range model.Nodes {
		ids[model.Nodes[i].ID] = struct{}{}
	}

	for i := range model.Relationships {
		ids[model.Relationships[i].ID] = struct{}{}
	}

	return ids
}

// loadedContracts is the claim registry narrowed to the contracts whose inputs the workspace declares. A claim whose
// contract is not loaded is `claim-not-enabled`, so a workspace that declares no plan cannot pass a plan claim.
func loadedContracts(cfg *workspace.Assurance) *claims.Registry {
	var loaded []claims.Contract

	registered := claims.Default().Contracts()
	for i := range registered {
		contract := &registered[i]
		if contractDeclared(cfg, contract.ID) {
			loaded = append(loaded, *contract)
		}
	}

	registry, err := claims.New(loaded)
	if err != nil {
		// A subset of the compiled-in registry is valid: an error here is a defect that the tests catch.
		panic(err.Error())
	}

	return registry
}

func contractDeclared(cfg *workspace.Assurance, contractID string) bool {
	switch contractID {
	case "rendering":
		// The rendering contract is always loaded with an `assurance` key: an environment with no rendering source is
		// `rendered-evidence-missing`, not a claim that no contract could enable.
		return true
	case "plan":
		return len(cfg.Plans) > 0
	case "provenance":
		return cfg.Provenance != nil || cfg.Records != nil
	case "verification":
		return cfg.Verification != nil
	case "quality":
		return cfg.Quality != nil
	case "sarif":
		return len(cfg.Scanners) > 0
	default:
		// An evaluator contract is loaded when an environment enables the evaluator of that kind.
		return slices.ContainsFunc(cfg.Evaluators, func(e workspace.AssuranceEvaluator) bool { return slices.Contains(e.Kinds, contractID) })
	}
}

func isQualityRule(ruleID string) bool { return core.IsQualityRule(ruleID) }
