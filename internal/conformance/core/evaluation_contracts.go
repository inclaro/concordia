package core

import (
	"slices"

	"github.com/inclaro/concordia/internal/assurance/claims"
	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/workspace"
)

// ScopeContext is what Evaluate knows about the scopes of a run: the predicate
// coverage records, the projects that failed, which projects each CALM node
// depends on, the limits, and the facts that no rule can read.
type ScopeContext struct {
	// NodeProjects gives, for a CALM node ID, the projects that the observed evidence of the node can come from.
	// A node that is not listed depends on every project.
	NodeProjects map[string][]string
	// Predicates are the coverage records of the run.
	Predicates []observation.PredicateCoverage
	// Failures are the projects whose query failed (coverage `failed`).
	Failures []observation.ScopeFailure
	// Projects are all selected projects.
	Projects []string
	// Breaches are the graph and evidence limits that the run went above. Every rule depends on them.
	Breaches []LimitBreach
	// Limits are the resolved workspace limits; a zero value means none.
	Limits workspace.Limits
	// UnsupportedFacts counts the provider facts that the adapter kept as unsupported evidence.
	UnsupportedFacts int
}

// ProjectsOfNodes gives the projects that the evidence of the CALM nodes comes from, sorted.
// A node without an entry depends on every project.
func (c *ScopeContext) ProjectsOfNodes(ids []string) []string {
	set := map[string]struct{}{}

	for _, id := range ids {
		addProjects(set, c.projectsOfNode(id))
	}

	if len(ids) == 0 {
		addProjects(set, c.Projects)
	}

	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}

	slices.SortFunc(out, canonjson.CompareUTF16)

	return out
}

func addProjects(set map[string]struct{}, projects []string) {
	for _, project := range projects {
		set[project] = struct{}{}
	}
}

func (c *ScopeContext) projectsOfNode(id string) []string {
	if projects := c.NodeProjects[id]; len(projects) > 0 {
		return projects
	}

	return c.Projects
}

// FailedScopesOf gives the scope failures of the projects that a claim depends on, sorted by project.
// Obligations use it: a claim that depends on a failed scope is `unknown` with the reason `coverage-incomplete`;
// a claim that depends on other scopes only keeps its result.
func (c *ScopeContext) FailedScopesOf(projects []string) []observation.ScopeFailure {
	var out []observation.ScopeFailure

	for _, f := range c.Failures {
		if slices.Contains(projects, f.Project) {
			out = append(out, f)
		}
	}

	slices.SortFunc(out, func(a, b observation.ScopeFailure) int { return canonjson.CompareUTF16(a.Project, b.Project) })

	return out
}

// FailedScopesOfNodes gives the scope failures of the projects that the CALM nodes depend on.
func (c *ScopeContext) FailedScopesOfNodes(ids []string) []observation.ScopeFailure {
	if len(c.Failures) == 0 {
		return nil
	}

	return c.FailedScopesOf(c.ProjectsOfNodes(ids))
}

// Snapshot names the frozen graph of a run.
type Snapshot struct {
	Project         string
	GraphGeneration string
}

// EvaluateInput is the input of Evaluate.
type EvaluateInput struct {
	// Profile is the capability profile of the build. Findings name it in their provider limits. nil: no profile applies.
	Profile *observation.ProfileRef
	// External gives the results of the rules of the families `effective-access`, `check-result`, and `assurance-claim`
	// (see external.go). nil: no assurance evidence exists, and every such rule is `unknown`.
	External *ExternalEvaluation
	Snapshot Snapshot
	// Typed is what the obligations of the typed rules need besides the evidence (environments, bindings, capability state, precedence).
	Typed TypedContext
	// Enforcement resolves the enforcement mode of each rule and environment (`check.enforcement`, `check.rollback`).
	// The zero value sets nothing: the rule's own mode, then the defaults.
	Enforcement EnforcementConfig
	Plans       []policy.RulePlan
	ReconcileInput
	// Scope is what the run knows about predicate coverage, failed scopes and limits. The zero value blocks nothing.
	Scope ScopeContext
}

// EvaluateOutput is the result of Evaluate.
type EvaluateOutput struct {
	// RuleResults are sorted by rule ID.
	RuleResults []RuleResult
	// Findings are sorted by (ruleId, fingerprint).
	Findings       []Finding
	Reconciliation []ReconciliationEntry
	// Diagnostics are the warnings of the evaluation: a traversal that stopped at its limit (CO-CON-030).
	Diagnostics []diag.Diagnostic
	// Skipped counts, over all fact kinds, the edges that no evaluation can read. Facts are never removed.
	Skipped SkipCounts
}

// ExternalOutcome is the result of one subject of an external rule: a pair of workloads for effective access, a
// check (and optionally a CALM element) for a check result, an environment or a container occurrence for a claim.
type ExternalOutcome struct {
	// Location is the file that the outcome is about (a rendered source, a statement). nil when none.
	Location *Location
	// Subject is the CALM ID or the claim subject (an environment, a container occurrence) that the result is about.
	// It is the source of the finding. Empty when the rule has no subject.
	Subject string
	// Target is the CALM ID that the subject reaches or depends on (effective access), or empty.
	Target string
	// Environment is the declared environment of the outcome. Empty when it has none. The enforcement mode of the
	// outcome is the mode of the rule in this environment.
	Environment string
	// Occurrence is the discriminator of an occurrence inside the subject (for example a container name).
	Occurrence string
	// Verdict is pass, violation, unknown, not-applicable, or error.
	Verdict RuleVerdict
	// Reason is the closed reason of an `unknown` outcome. An unknown outcome with a reason outside the closed set is
	// an `error`, because every unknown result has exactly one reason.
	Reason UnknownReason
	// Detail says why: the admissibility details of the evidence, or what is missing. For a violation it is the
	// observed evidence, for example both digests of a drift.
	Detail string
	// Message is the finding text of a violation or unknown. Empty: Concordia writes one from the rule and the detail.
	Message string
	// Expected is what the rule requires for this subject. Empty: Concordia writes it from the rule.
	Expected string
	// Kind is the fingerprint kind of the finding (D25): `lineage`, `drift`, `isolation`, `verification`, or
	// `quality`. Empty: the kind of the family of the rule.
	Kind string
	// Related lists the decisions, views, and assessments that the finding relates to.
	Related []RelatedRef
}

// ExternalRuleFunc evaluates one rule of an external family. The bool is false when the evaluator has nothing to say
// about the rule (no evaluator is enabled for it, or its evidence was not loaded): the rule is then `unknown` with the
// default reason of its family. A true result with no outcome means that the rule selects nothing (`not-applicable`).
// It is called once per rule and run, with the plan that Evaluate got.
type ExternalRuleFunc func(plan *policy.RulePlan) ([]ExternalOutcome, bool)

// ExternalCheck is the verdict of one check that a control lists in `check-ids`, taken from the admitted check
// results of the run (the worst verdict over the environments that the results cover).
type ExternalCheck struct {
	// Verdict is pass, violation, unknown, not-applicable, or error.
	Verdict RuleVerdict
	// Reason is the closed reason of an `unknown` verdict.
	Reason UnknownReason
	// Detail says why, for example the admissibility details of the results that were left out.
	Detail string
}

// ExternalEvaluation is what the assurance evidence gives the check pipeline. The nil pointer is valid and means
// that no assurance evidence exists.
type ExternalEvaluation struct {
	// Claims is the registry of the contracts that the workspace loaded. nil: no contract is loaded (the workspace has
	// no `assurance` key), so every claim is not enabled.
	Claims *claims.Registry
	// Rule evaluates the rules of the three external families. nil: no rule has an evaluator.
	Rule ExternalRuleFunc
	// Checks maps a check identifier to its verdict. A check with no entry has no admissible result.
	Checks map[string]ExternalCheck
	// Locate gives the repository location of the rendered source of an environment, nil when the environment has
	// none. An outcome that names no file of its own gets it, so that no finding about rendered evidence is without a
	// location (spec rendered-infrastructure-evidence, "Locations point to repository sources").
	Locate func(environment string) *Location
}

// TypedContext is what the evaluation of typed rules needs besides the evidence and the bindings: the
// workspace environments, the run selection, the loaded bindings, the capability state, and the precedence lists.
// The zero value declares no environment and has no regression, no family state, and no precedence.
type TypedContext struct {
	// Workspace gives the declared environments, and the projects that name a repository. nil: none.
	Workspace *workspace.Workspace
	// Environments is the environment selection of the run. nil selects all declared environments.
	Environments *RunEnvironments
	// Bindings are the loaded bindings. Results record the ID, status, and authority of the bindings that they used.
	Bindings *binding.Loaded
	// Regressions are the families that the lock profile supported and this run does not (observation.CapabilityRegressions).
	Regressions []observation.CapabilityRegression
	// Families is the support of each family in this run (observation.Capabilities.Families). nil: the coverage records decide.
	Families map[string]observation.FamilyState
	// Precedences are the `precedence` lists of the policy packs, in pack order.
	Precedences []policy.NamedPrecedence
	// Conflicts are the groups of competing declarations of one resource identity (observation.Conflicts). The
	// entities of a certain group (same environment and namespace) are not instances and no declaration wins: an
	// obligation that is anchored on one of them is `unknown` with the reason `evidence-conflict`.
	Conflicts []observation.Conflict
}
