package conformance

import (
	"context"

	"github.com/inclaro/concordia/internal/assessment"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/policy"
)

type evaluationIn struct {
	state       *runState
	obligations *obligationsIn
	assurance   *assuranceRun
	anchor      *assessment.Anchor
}

type evaluationOut struct {
	external  *ExternalEvaluation
	evaluated *evaluatedRun
	decisionsOut
	followUpOut
}

type followUpOut struct {
	reviewOut
	viewsIn
	viewsOut
}

type followUpIn struct {
	state       *runState
	evaluated   *evaluatedRun
	assurance   *assuranceRun
	anchor      *assessment.Anchor
	decisions   *decisionRun
	obligations *obligationsIn
}

// evaluateRun owns only evaluation-local outputs. Diagnostics are appended in the
// original phase order, including warnings emitted by external rule callbacks.
func evaluateRun(ctx context.Context, env *runEnv, input *evaluationIn) (evaluationOut, []diag.Diagnostic, error) {
	state := input.state

	files, err := filesOfRun(ctx, state.frozen)
	if err != nil {
		return evaluationOut{}, nil, err
	}

	decisions, err := decisionPhase(ctx, env, state, files)
	if err != nil {
		return evaluationOut{}, nil, err
	}

	scope, diagnostics := buildScope(&coverageInput{
		wspace: state.wspace, state: state.frozen, evidence: state.evidence, bindings: &state.inp.bindings,
		workspaceFiles: files.workspaceFiles, selected: input.obligations.environments.Selected,
	})
	input.obligations.indexInputs = append(input.obligations.indexInputs, scope.indexInputs...)
	external := externalEvaluation(input.assurance, input.obligations.environments, &diagnostics)
	out, next, err := evaluateObligations(env, &obligationsEvalIn{
		state: state, files: files, obligations: input.obligations, external: external,
		scope: scope.scope, runCov: scope.runCov,
	})
	diagnostics = append(diagnostics, next...)

	if err != nil {
		return evaluationOut{}, diagnostics, err
	}

	input.obligations.runCov = out.runCov
	followUps, next, err := evaluateFollowUps(ctx, env, &followUpIn{
		state: state, evaluated: out.evaluated, assurance: input.assurance, anchor: input.anchor,
		decisions: decisions.decisions, obligations: input.obligations,
	})
	diagnostics = append(diagnostics, next...)

	return evaluationOut{evaluated: out.evaluated, external: external, decisionsOut: decisions, followUpOut: followUps}, diagnostics, err
}

func decisionPhase(ctx context.Context, env *runEnv, state *runState, files *runFiles) (decisionsOut, error) {
	return runDecisions(ctx, env, decisionsIn{
		workspace: state.wspace, model: state.inp.model, policies: &state.inp.compiled,
		state: state.frozen, plans: state.inp.selected.Plans,
		files: &decisionFiles{
			evidence: state.evidence, workspaceFiles: files.workspaceFiles,
			sizes: files.sizes, include: files.include, exclude: files.exclude,
		},
	})
}

func externalEvaluation(run *assuranceRun, environments RunEnvironments, diagnostics *[]diag.Diagnostic) *ExternalEvaluation {
	if run == nil {
		return nil
	}

	return &ExternalEvaluation{
		Claims: loadedContracts(run.cfg), Checks: externalChecks(run.ev, environments.Excluded), Locate: run.locate,
		Rule: func(plan *policy.RulePlan) ([]ExternalOutcome, bool) {
			outcomes, available, warnings := externalRule(&assuranceIn{assurance: run, environments: environments}, plan)
			*diagnostics = append(*diagnostics, warnings...)

			return outcomes, available
		},
	}
}

func evaluateFollowUps(ctx context.Context, env *runEnv, input *followUpIn) (followUpOut, []diag.Diagnostic, error) {
	state, evaluated := input.state, input.evaluated

	review, diagnostics, err := runReview(ctx, env, reviewInput(input))
	if err != nil {
		return followUpOut{}, diagnostics, err
	}

	out := followUpOut{reviewOut: review}
	if needsViewInput(env, state.wspace) {
		out.viewInput = &ViewInput{
			Workspace: state.wspace, Reconcile: &evaluated.reconcile, Evidence: &state.evidence.result, Bindings: state.inp.bindings.Bindings,
			Policies: state.inp.selected.Plans, Coverage: input.obligations.runCov.Predicates, Reconciliation: evaluated.out.Reconciliation,
		}
	}

	out.viewsOut, err = evaluateViews(ctx, env, &viewsEvalIn{
		workspace: state.wspace, viewInput: out.viewInput, evaluated: &evaluated.out,
		evaluation: state.followUpInput(evaluated), currency: currencyEvaluation(review.review),
		enforcement: &input.obligations.enforcement,
	})
	if err != nil {
		return out, diagnostics, err
	}

	diagnostics = append(diagnostics, mergeDecisions(&decisionsMergeIn{
		decisions: input.decisions, evaluated: &evaluated.out, input: state.followUpInput(evaluated),
		plans: state.inp.selected.Plans, enforcement: input.obligations.enforcement,
	})...)
	mergeReview(&reviewMergeIn{
		review: review.review, evaluated: &evaluated.out, evaluation: state.followUpInput(evaluated),
		enforcement: &input.obligations.enforcement, plans: state.inp.selected.Plans,
	})

	quality := state.followUpInput(evaluated)
	quality.Enforcement = input.obligations.enforcement
	next, err := evaluateQuality(&qualityIn{
		assurance: input.assurance, currency: currencyEvaluation(review.review), decisions: decisionSummary(input.decisions),
		model: state.inp.model, evaluated: &evaluated.out, evaluation: quality,
	})

	return out, append(diagnostics, next...), err
}

func reviewInput(input *followUpIn) *reviewIn {
	state := input.state

	return &reviewIn{
		workspace: state.wspace, anchor: input.anchor, plans: state.inp.selected.Plans, policyFiles: state.inp.policyFiles,
		facts: &ReviewFactsInput{
			Evidence: &state.evidence.result, BindingSet: &state.evidence.bindingSet, Profile: profileOf(&state.frozen.caps), Model: state.inp.model,
			Root: state.wspace.Root, ProviderVersion: state.frozen.caps.ExecutableVersion, AdapterSchema: state.frozen.caps.AdapterSchema,
			Coverage: input.obligations.runCov.Predicates, Bindings: state.inp.bindings.Bindings,
			Environments: environmentsOfWorkspace(state.wspace), Assurance: reviewAssurance(input.assurance),
		},
	}
}
