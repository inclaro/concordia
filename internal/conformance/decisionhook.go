package conformance

import (
	"context"

	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/redact"
	"github.com/inclaro/concordia/internal/workspace"
)

// DecisionProject is one selected project as the ADR governance checks read it.
type DecisionProject struct {
	// Git is the Git port of the project root.
	Git workspace.GitPort
	// Name is the workspace project name, also for the primary project (the project whose Prefix is "").
	Name string
	// Prefix is "" for the primary project, else "@<name>/" (the prefix of the paths of the project).
	Prefix string
	// Root is the absolute project root.
	Root string
	// Revision is the evaluated commit of the project; "" when the project has no git revision.
	Revision string
	// ChangedBase is the commit that the changed files are compared with; set with --changed.
	ChangedBase string
}

// DecisionEvalInput is the input of Deps.EvaluateDecisions: the state of the run that the ADR governance checks
// read. It is plain data; the hook reads Git through the ports and never writes a file.
type DecisionEvalInput struct {
	// Workspace is the loaded workspace (the `adr` key, the root).
	Workspace *workspace.Workspace
	// Model is the loaded architecture model.
	Model *intent.ArchitectureModel
	// Evidence is the merged evidence of the run (decision entities, `supersedes`, `mentions`, `references-file`
	// edges, file coverage with the stale files). nil when the run has no evidence.
	Evidence *observation.EvidenceQueryResult
	// Policies is the compile result of the run: the selected plans, the packs, and every declared rule.
	Policies *policy.CompileResult
	// Changed is the changed scope of the run; nil without --changed.
	Changed *RunChanged
	// FailOn is the effective `check.failOn` of the run.
	FailOn diag.Severity
	// OnUnknown is the effective `check.unknown` of the run (after --unknown).
	OnUnknown policy.UnknownDisposition
	// Coverage is the file coverage of each selected project, parallel to Projects: the stale files and the
	// extraction completeness that the evidence of a project depends on. Its paths already carry the project prefix.
	Coverage []observation.FileCoverage
	// Capabilities are the provider capabilities of the run (the families of the capability profile).
	Capabilities observation.Capabilities
	// Projects are the selected projects, primary first.
	Projects []DecisionProject
}

// DecisionEvaluation is the output of Deps.EvaluateDecisions: the rule results and findings of the
// `adr-governance` pack, the decision summary, the inputs to record, and the non-blocking diagnostics. Rules and
// findings are treated as the rest: dispositions, `check.failOn`, `check.unknown` and the exit code apply.
type DecisionEvaluation struct {
	// Summary is the per-decision detail (`decisionSummary`). nil when no register is configured.
	Summary *DecisionSummary
	// Rules are the results of GOV-ADR-001..006 that the run selected.
	Rules []RuleResult
	// Findings are the findings of the rules, with their fingerprints.
	Findings []Finding
	// Inputs are the register files and the lifecycle profile (`inputs.decisions`), sorted by path.
	Inputs []InputRef
	// Redactions records the secret values that were removed from the ADR titles shown in findings and in the
	// summary (Output `finding` or `summary`); never the value. Not part of results.json.
	Redactions []redact.Record
	// Diagnostics are the warning and informational CO-ADR diagnostics of the evaluation.
	Diagnostics []diag.Diagnostic
}

// EvaluateDecisionsFunc runs the ADR governance checks. `internal/adr` implements it (this package cannot import
// it); the CLI injects it as Deps.EvaluateDecisions. An invalid register, reference, link, lifecycle profile or
// trigger gives a *diag.Error with exit code 2.
type EvaluateDecisionsFunc func(ctx context.Context, in *DecisionEvalInput) (*DecisionEvaluation, error)
