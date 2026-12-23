package conformance

import (
	"cmp"
	"context"
	"slices"

	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/workspace"
)

// decisionRun is what the ADR governance hook gave: it is merged into the evaluation after Evaluate, and the
// summary and the inputs go to the run.
type decisionRun struct {
	evaluation *DecisionEvaluation
}

// decisionsIn contains only the loaded inputs used by ADR governance.
type decisionsIn struct {
	workspace *workspace.Workspace
	model     *intent.ArchitectureModel
	policies  *policy.CompileResult
	state     *frozen
	files     *decisionFiles
	plans     []policy.RulePlan
}

type decisionsOut struct {
	decisions *decisionRun
}

// decisionsMergeIn supplies the evaluation context available after the view checks.
type decisionsMergeIn struct {
	decisions   *decisionRun
	evaluated   *EvaluateOutput
	input       *EvaluateInput
	plans       []policy.RulePlan
	enforcement EnforcementConfig
}

// governanceActive says whether the run evaluates ADR governance: the workspace has a decision register
// (`adr.files`), or a selected rule is a decision-governance rule (the `adr-governance` pack with no register
// gives `not-applicable` rules). A run with neither never calls the hook, so its result is the one of before.
func governanceActive(wspace *workspace.Workspace, plans []policy.RulePlan) bool {
	if wspace.ADR != nil && len(wspace.ADR.Files) > 0 {
		return true
	}

	return slices.ContainsFunc(plans, func(plan policy.RulePlan) bool {
		return plan.Predicate.Family == policy.FamilyDecisionGovernance
	})
}

// decisionEvidenceKinds gives the canonical edge kinds that ADR governance reads: the supersession edges, the
// mentions, and the file references. A fetch that asks for `supersedes` also returns every ADR node of the graph
// (see the observation adapter). Without active governance the result is empty.
func decisionEvidenceKinds(wspace *workspace.Workspace, plans []policy.RulePlan) []observation.CanonicalEdgeKind {
	if !governanceActive(wspace, plans) {
		return nil
	}

	return []observation.CanonicalEdgeKind{observation.KindSupersedes, observation.KindMentions, observation.KindReferencesFile}
}

// effectiveFailOn gives `check.failOn` of the run: the flag or environment, else the workspace.
func (env *runEnv) effectiveFailOn(wspace *workspace.Workspace) diag.Severity {
	if env.opts.Env.FailOn != "" {
		return env.opts.Env.FailOn
	}

	return wspace.Check.FailOn
}

// effectiveUnknown gives `check.unknown` of the run after `--unknown`.
func (env *runEnv) effectiveUnknown(wspace *workspace.Workspace) policy.UnknownDisposition {
	if env.opts.Unknown != "" {
		return env.opts.Unknown
	}

	return policy.UnknownDisposition(wspace.Check.Unknown)
}

// decisionFiles are the file inputs of the coverage of the decision hook.
type decisionFiles struct {
	evidence       *fetched
	sizes          map[string]int64
	workspaceFiles []string
	include        []string
	exclude        []string
}

// decisionCoverage gives the file coverage of each selected project, parallel to the projects: the stale files
// and the extraction completeness that ADR governance reads.
func decisionCoverage(wspace *workspace.Workspace, state *frozen, files *decisionFiles) []observation.FileCoverage {
	out := make([]observation.FileCoverage, len(state.projects))
	dirty := dirtyFilesOf(state)

	for i := range state.projects {
		name := state.projects[i].project.Name
		own := func(p string) bool { return projectOfPath(wspace, p) == name }

		out[i] = observation.ComputeFileCoverage(&observation.FileCoverageInput{
			WorkspaceFiles: slices.DeleteFunc(slices.Clone(files.workspaceFiles), func(p string) bool { return !own(p) }),
			Include:        files.include, Exclude: files.exclude,
			CbmFiles:   slices.DeleteFunc(slices.Clone(files.evidence.cbmFiles), func(p string) bool { return !own(p) }),
			DirtyFiles: dirty, Sizes: files.sizes,
		})
	}

	return out
}

// runDecisions runs Deps.EvaluateDecisions when the hook is set and the run evaluates ADR governance. It runs
// after the policy compilation and the evidence fetch, which it needs, and before any rule is evaluated: an
// invalid register, link, lifecycle profile or trigger is a *diag.Error (exit 2) that stops the run before any
// area is produced. With no hook, or with no register and no governance rule, it does nothing.
func runDecisions(ctx context.Context, env *runEnv, input decisionsIn) (decisionsOut, error) {
	hook := env.opts.Deps.EvaluateDecisions
	if hook == nil || !governanceActive(input.workspace, input.plans) {
		return decisionsOut{}, nil
	}

	state := input.state
	projects := make([]DecisionProject, len(state.projects))

	for i := range state.projects {
		proj := &state.projects[i]
		projects[i] = DecisionProject{
			Git: proj.git, Name: proj.project.Name, Prefix: proj.prefix, Root: proj.root,
			Revision: proj.revision, ChangedBase: proj.changedBase,
		}
	}

	out, err := hook(ctx, &DecisionEvalInput{
		Workspace: input.workspace, Model: input.model, Evidence: &input.files.evidence.result, Capabilities: state.caps,
		Policies: input.policies, Projects: projects, Changed: state.changed,
		Coverage: decisionCoverage(input.workspace, state, input.files),
		FailOn:   env.effectiveFailOn(input.workspace), OnUnknown: env.effectiveUnknown(input.workspace),
	})
	if err != nil {
		return decisionsOut{}, err
	}

	if out == nil {
		return decisionsOut{}, nil
	}

	return decisionsOut{decisions: &decisionRun{evaluation: out}}, nil
}

// mergeDecisions appends the rule results and findings of the governance hook to the output of the evaluation, so
// that dispositions, `check.failOn`, `check.unknown` and the exit code treat them as normal findings. The
// diagnostics join the run.
func mergeDecisions(input *decisionsMergeIn) []diag.Diagnostic {
	if input.decisions == nil {
		return nil
	}

	out := input.decisions.evaluation
	evaluated := input.evaluated

	enrichDecisionRules(out.Rules, input.plans, &input.enforcement)
	applyDecisionEnforcement(out.Findings, out.Rules)
	completeFindings(out.Findings, out.Rules, input.input, evaluated.Reconciliation)

	evaluated.RuleResults = append(evaluated.RuleResults, out.Rules...)
	slices.SortStableFunc(evaluated.RuleResults, func(a, b RuleResult) int { return compareStrings(a.RuleID, b.RuleID) })

	evaluated.Findings = append(evaluated.Findings, out.Findings...)
	slices.SortStableFunc(evaluated.Findings, func(a, b Finding) int {
		return cmp.Or(compareStrings(a.RuleID, b.RuleID), compareStrings(a.Fingerprint, b.Fingerprint))
	})

	return out.Diagnostics
}

func enrichDecisionRules(rules []RuleResult, plans []policy.RulePlan, enforcement *EnforcementConfig) {
	for i := range rules {
		enrichDecisionRule(&rules[i], plans, enforcement)
	}
}

func enrichDecisionRule(rule *RuleResult, plans []policy.RulePlan, enforcement *EnforcementConfig) {
	if rule.Family == "" {
		rule.Family = policy.FamilyDecisionGovernance
	}

	if rule.Plan.RuleID == "" {
		if at := slices.IndexFunc(plans, func(p policy.RulePlan) bool { return p.RuleID == rule.RuleID }); at >= 0 {
			rule.Plan = plans[at]
		}
	}

	rule.Enforcement = enforcement.Resolve(&rule.Plan, "").Mode
}

func applyDecisionEnforcement(findings []Finding, rules []RuleResult) {
	for i := range findings {
		finding := &findings[i]

		if at := slices.IndexFunc(rules, func(r RuleResult) bool { return r.RuleID == finding.RuleID }); at >= 0 {
			finding.Enforcement = rules[at].Enforcement
		}
	}
}
