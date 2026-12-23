package conformance

import (
	"cmp"
	"slices"

	"github.com/inclaro/concordia/internal/assurance"
	"github.com/inclaro/concordia/internal/assurance/evidence"
	"github.com/inclaro/concordia/internal/assurance/renderer"
	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/workspace"
)

// assuranceRun is the assurance state of one check run: the evidence loaded once by internal/assurance/evidence and
// the report that the run carries. It is nil when the workspace has no `assurance` key.
type assuranceRun struct {
	// cfg is the `assurance` configuration that the evidence was loaded from.
	cfg *workspace.Assurance
	// ctx is the evaluation context that the evidence was admitted against: run start time, evaluated revision,
	// offline, dirty tree.
	ctx assurance.Context
	// bindings are the loaded bindings of the workspace; the evaluators map CALM nodes to rendered workloads and
	// planned resources through them. nil in `assurance validate`, which loads no bindings.
	bindings []binding.Binding
	ev       *evidence.Evidence
	report   *AssuranceReport
	// warned records evaluator gap kinds already reported during this run.
	warned map[string]struct{}
	// lineage caches the lineage evaluation of the run (assurance_claims_state.go).
	lineage lineageCache
	// candidates are the TESTS and TESTS_FILE edges of the code graph that name a CALM element: candidates for a
	// check, never evidence (assurance_candidates.go).
	candidates []TestCandidate
}

type assuranceIn struct {
	assurance    *assuranceRun
	environments RunEnvironments
}

type assuranceOut struct {
	assurance *assuranceRun
}

// newAssuranceReport gives a report with no content and no nil list, so every key of the object is an array.
func newAssuranceReport() *AssuranceReport {
	return &AssuranceReport{
		Rendered: []RenderedEntry{}, Plans: []PlanEntry{}, Statements: []evidence.StatementSummary{},
		Lineage: []LineageEntry{}, Evaluations: []EvaluationEntry{}, CheckResults: []CheckResultEntry{},
		Quality: []QualityEntry{}, QualityAreas: []QualityAreaEntry{}, Candidates: []TestCandidate{},
	}
}

// renderedEntries lists the rendered sources of the evidence, sorted by environment, source, and tool.
func renderedEntries(ev *evidence.Evidence) []RenderedEntry {
	out := make([]RenderedEntry, 0, len(ev.Renders))

	for _, res := range ev.Renders {
		entry := RenderedEntry{
			Environment: res.Environment, Source: res.Path, Tool: res.Tool, Confinement: res.Confinement,
			InputDigest: res.InputDigest, OutputDigest: res.OutputDigest, ResourceCount: res.ResourceCount(),
			Coverage: res.Coverage, Level: res.Level, Gaps: gapsOrEmpty(res.Gaps),
		}

		if res.Renderer != nil {
			// renderer.Identity carries the digest in the repository form `sha256:<hex>` (digest.OfFile).
			entry.ToolVersion, entry.RendererDigest = res.Renderer.Version, res.Renderer.SHA256
		}

		out = append(out, entry)
	}

	slices.SortStableFunc(out, func(a, b RenderedEntry) int {
		return compareKeys3([3]string{a.Environment, a.Source, a.Tool}, [3]string{b.Environment, b.Source, b.Tool})
	})

	return out
}

// planEntries lists the declared plans of the evidence, sorted by environment, file, and tool.
func planEntries(ev *evidence.Evidence) []PlanEntry {
	out := make([]PlanEntry, 0, len(ev.Plans))

	for i := range ev.Plans {
		declared := &ev.Plans[i]

		entry := PlanEntry{
			Environment: declared.Declared.Environment, Tool: declared.Declared.Tool, File: declared.Declared.File,
			Integrity: declared.Binding.Admission.Integrity, Admissible: declared.Binding.Admissible(),
			Details: declared.Binding.Admission.Details, Coverage: declared.Coverage, Level: planLevel,
		}

		gaps := slices.Clone(declared.Gaps)

		if p := declared.Plan; p != nil {
			entry.Digest, entry.FormatVersion, entry.ResourceCount = p.Digest, p.FormatVersion, len(p.Resources)
			gaps = append(gaps, p.Gaps...)
		}

		entry.Gaps = gapsOrEmpty(gaps)

		if entry.Details == nil {
			entry.Details = []assurance.Detail{}
		}

		out = append(out, entry)
	}

	slices.SortStableFunc(out, func(a, b PlanEntry) int {
		return compareKeys3([3]string{a.Environment, a.File, a.Tool}, [3]string{b.Environment, b.File, b.Tool})
	})

	return out
}

// planLevel is the evidence level of a plan: evaluated, never `deployment-execution` (a plan says what would be
// applied, not that anything was).
const planLevel = "rendered-or-evaluated"

func gapsOrEmpty(gaps []assurance.Gap) []assurance.Gap {
	if gaps == nil {
		return []assurance.Gap{}
	}

	return gaps
}

// compareKeys3 orders two triples of strings in UTF-16 order.
func compareKeys3(a, b [3]string) int {
	for i := range a {
		if c := canonjson.CompareUTF16(a[i], b[i]); c != 0 {
			return c
		}
	}

	return 0
}

// applyAssurance sets the assurance report, the toolchain of the assurance evidence, and the bundle evidence on the
// run. Without an `assurance` key the run carries none of them.
func applyAssurance(state *assuranceRun, run *Run) {
	if state == nil {
		return
	}

	state.report.Lineage = state.lineageEntries()

	run.Assurance = state.report
	run.AssuranceEvidence = &AssuranceEvidence{Evidence: state.ev, Contracts: loadedContracts(state.cfg).Contracts()}

	evaluators := evaluatorIdentities(state.cfg)
	if evaluators == nil {
		evaluators = []EvaluatorIdentity{}
	}

	// The loader keeps one identity per rendered source; the toolchain lists each renderer once, sorted by name.
	renderers := slices.Clone(state.ev.Toolchain.Renderers)
	slices.SortFunc(renderers, func(a, b renderer.Identity) int {
		return cmp.Or(canonjson.CompareUTF16(a.Name, b.Name), canonjson.CompareUTF16(a.Version, b.Version), canonjson.CompareUTF16(a.SHA256, b.SHA256))
	})

	renderers = slices.Compact(renderers)
	if renderers == nil {
		renderers = []renderer.Identity{}
	}

	run.Toolchain.Assurance = &AssuranceToolchain{
		Renderers: renderers, Cosign: state.ev.Toolchain.Cosign, Evaluators: evaluators,
		ClaimsRegistryDigest: state.ev.ClaimsDigest, TrustContractDigest: trustContractDigestOf(state),
	}
}

// externalRule gives the outcomes of a rule of an external family (see ExternalRuleFunc).
func externalRule(input *assuranceIn, plan *policy.RulePlan) (resultOutcomes []ExternalOutcome, resultAvailable bool, resultDiagnostics []diag.Diagnostic) {
	var outcomes []ExternalOutcome

	var available bool

	switch plan.Predicate.Family { //nolint:exhaustive // only the three external families have outcomes here.
	case policy.FamilyAssuranceClaim:
		outcomes, available = claimOutcomes(input, plan)
	case policy.FamilyEffectiveAccess:
		return accessOutcomes(input, plan)
	case policy.FamilyCheckResult:
		outcomes, available = checkOutcomes(input, plan)
	}

	return outcomes, available, nil
}
