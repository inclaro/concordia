package conformance

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
)

// factSlot indexes the facts by kind and one endpoint.
type factSlot struct {
	kind observation.CanonicalEdgeKind
	id   string
}

// ObligationEvaluator evaluates obligations against the facts of one run. It indexes the facts by kind and
// endpoint once, so that the cost of an obligation does not grow with the number of facts of the run.
type ObligationEvaluator struct {
	input        *EvaluateInput
	typed        *TypedContext
	nodes        map[string]observation.ObservedNode
	from         map[factSlot][]*observation.EvidenceEdge
	to           map[factSlot][]*observation.EvidenceEdge
	anchors      map[string][]string
	conflicted   map[string]*observation.Conflict
	excluded     func(string) bool
	bindingsByID map[string]*binding.Binding
	regressions  map[string]observation.CapabilityRegression
	nodesByID    map[string]*intent.NodeDeclaration
	// imageSubjects are the CALM IDs that an active `image` binding names.
	imageSubjects map[string]bool
	declared      []string
}

// NewObligationEvaluator indexes the evidence of the input. The input is read, never changed.
func NewObligationEvaluator(input *EvaluateInput) *ObligationEvaluator {
	evaluator := &ObligationEvaluator{
		input: input, typed: &input.Typed, nodes: input.Evidence.Nodes,
		from: map[factSlot][]*observation.EvidenceEdge{}, to: map[factSlot][]*observation.EvidenceEdge{},
		anchors: map[string][]string{}, conflicted: map[string]*observation.Conflict{}, excluded: excludedFile(&input.ReconcileInput),
		bindingsByID: map[string]*binding.Binding{}, regressions: map[string]observation.CapabilityRegression{},
		nodesByID: map[string]*intent.NodeDeclaration{}, imageSubjects: map[string]bool{},
	}

	evaluator.indexFacts()
	evaluator.indexDeclarations()

	return evaluator
}

// EvaluateObligation evaluates one obligation of a typed plan against the evidence of the input: one
// OccurrenceResult for each admissible fact (or for the absence of one), and the verdict. A `not-permitted`
// relation (see OccurrenceNotPermitted) is found among the facts that no result of this obligation decided.
// Use ObligationEvaluator.EvaluateAll to evaluate the obligations of a run together.
func EvaluateObligation(input *EvaluateInput, obl *Obligation, plan *policy.RulePlan) ObligationResult {
	results := NewObligationEvaluator(input).EvaluateAll([]PlannedObligation{{Obligation: *obl, Plan: plan}})

	return results[0]
}

// PlannedObligation is an obligation with the plan of its rule.
type PlannedObligation struct {
	Plan *policy.RulePlan
	Obligation
}

// EvaluateAll evaluates the obligations together and gives the results in the same order. An `allowed`
// obligation also reports the observed relations of its pair that no obligation decides and that the allowed
// relation does not cover, because policy that allows one relation does not allow the others.
func (e *ObligationEvaluator) EvaluateAll(obligations []PlannedObligation) []ObligationResult {
	results := make([]ObligationResult, len(obligations))
	decided := map[string]struct{}{}

	for i := range obligations {
		results[i] = e.evaluate(&obligations[i].Obligation, obligations[i].Plan)
		collectDecidedFacts(&results[i], decided)
	}

	for i := range obligations {
		e.addNotPermitted(&obligations[i], &results[i], decided)
	}

	return results
}

// collectDecidedFacts adds the keys of the facts that a result decided to the set.
func collectDecidedFacts(result *ObligationResult, decided map[string]struct{}) {
	for j := range result.Occurrences {
		if occ := &result.Occurrences[j]; occ.Key != "" && decidesFact(occ.Class) {
			decided[occ.Key] = struct{}{}
		}
	}
}

// addNotPermitted adds the relations that an `allowed` obligation does not cover to its result, unless it failed.
func (e *ObligationEvaluator) addNotPermitted(planned *PlannedObligation, result *ObligationResult, decided map[string]struct{}) {
	if planned.Type != policy.ObligationAllowed || result.Verdict == VerdictError {
		return
	}

	if extra := e.notPermitted(&planned.Obligation, planned.Plan, decided); len(extra) > 0 {
		result.Occurrences = append(result.Occurrences, extra...)
		finish(result)
	}
}

// connectionKinds are the kinds of a connection between two entities. Policy that allows one connection
// relation does not allow the others between the same entities.
var connectionKinds = []observation.CanonicalEdgeKind{
	observation.KindCallsService, observation.KindCallsGRPC, observation.KindCallsGraphQL, observation.KindCallsTRPC,
	observation.KindConfiguredConnection, observation.KindRoutesTo, observation.KindDispatchesAsync, observation.KindDataFlows,
}

func isConnectionKind(kind observation.CanonicalEdgeKind) bool {
	return slices.Contains(connectionKinds, kind)
}

// decidesFact says whether a result of this class means that an obligation decided the fact that it shows. A fact
// that only appears as a reverse, other-environment, or not permitted relation is still undecided.
func decidesFact(class OccurrenceClass) bool {
	return class != OccurrenceWrongDirection && class != OccurrenceWrongEnvironment && class != OccurrenceNotPermitted
}

// workloadKinds are the Kubernetes kinds of a workload.
var workloadKinds = []string{"Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "Job", "CronJob", "Pod"}

func isWorkload(n *observation.ObservedNode) bool {
	return n.Label == labelResource && slices.Contains(workloadKinds, observation.ResourceKindOf(n))
}

// obligationRun is the evaluation of one obligation.
type obligationRun struct {
	e    *ObligationEvaluator
	ob   *Obligation
	plan *policy.RulePlan
	spec *policy.ObligationSpec
	// blocks are the claim gates by the completeness that the claim needs; a gate that is in the map was computed.
	blocks map[policy.Completeness]*claimBlock
	out    []OccurrenceResult
	// sawInapplicable says that the selector of the rule was false for a fact of the obligation.
	sawInapplicable bool
}

// claimBlock says why a claim (a pass or an absence) cannot be made.
type claimBlock struct {
	reason UnknownReason
	detail string
}

func (e *ObligationEvaluator) evaluate(obl *Obligation, plan *policy.RulePlan) ObligationResult {
	result := ObligationResult{Obligation: *obl, Occurrences: []OccurrenceResult{}}

	if plan == nil || plan.Obligation == nil {
		result.Verdict = VerdictError
		result.Detail = "the rule of obligation " + obl.ID + " has no obligation contract"

		return result
	}

	run := &obligationRun{e: e, ob: obl, plan: plan, spec: plan.Obligation}

	if obl.EnvironmentUndeclared {
		run.add(run.entity(OccurrenceAbsent, VerdictUnknown, ReasonEnvironmentUnresolved,
			fmt.Sprintf("the rule scope names the environment %q, which the workspace does not declare", obl.Environment)))
	} else {
		run.run()
	}

	result.Occurrences = run.out
	finish(&result)

	return result
}

// finish computes the verdict, the reason, and the detail from the decisive results.
func finish(result *ObligationResult) {
	var verdicts []RuleVerdict

	result.Reason, result.Detail = "", ""
	best := unknownReasonOrder("")

	for i := range result.Occurrences {
		occ := &result.Occurrences[i]
		if !occ.Decisive {
			continue
		}

		verdicts = append(verdicts, occ.Result)

		if occ.Result != VerdictUnknown {
			continue
		}

		if rank := unknownReasonOrder(occ.Reason); rank < best {
			best = rank
			result.Reason, result.Detail = occ.Reason, occ.Detail
		}
	}

	result.Verdict = WorstVerdict(verdicts)

	if result.Verdict != VerdictUnknown {
		result.Reason, result.Detail = "", ""
	}
}

// entity makes a result for the subject itself: there is no fact to show.
func (r *obligationRun) entity(class OccurrenceClass, result RuleVerdict, reason UnknownReason, detail string) OccurrenceResult {
	occ := OccurrenceResult{
		ObligationID: r.ob.ID, Result: result, Reason: reason, Class: class, Subject: r.ob.Subject, Environment: r.ob.Environment,
		Kind: r.ob.Relation.Kind, Detail: detail, Decisive: true,
	}

	switch result {
	case VerdictViolation:
		occ.NextAction = nextActionFix
	case VerdictUnknown:
		occ.NextAction = nextActionFor(reason)
	case VerdictPass, VerdictNotApplicable, VerdictError:
	}

	if r.pointsAtModel(class, result) {
		occ.Location = &Location{Path: r.e.input.Model.SourceURI}
	}

	return occ
}

// pointsAtModel says whether the result of an absence shows the CALM model as its location.
func (r *obligationRun) pointsAtModel(class OccurrenceClass, result RuleVerdict) bool {
	return r.e.input.Model != nil && class == OccurrenceAbsent && result != VerdictNotApplicable
}

// Next actions of typed results (the vocabulary of the OUT-02 finding field).
const (
	nextActionFix      = "fix implementation"
	nextActionEvidence = "supply evidence"
	nextActionConfig   = "fix analysis configuration"
)

func nextActionFor(reason UnknownReason) string {
	switch reason {
	case ReasonBindingGap, ReasonAmbiguousBinding:
		return NextActionResolveBinding
	case ReasonLimitExceeded, ReasonUnsupportedFamily, ReasonCapabilityRegression, ReasonTrustAnchorUnreadable, ReasonVerificationUnavailable,
		ReasonClaimNotEnabled, ReasonNoEvaluatorAvailable, ReasonEnforcementNotDeclared, ReasonReviewedModeNotAvailable:
		// A claim that no contract enables, an evaluator that is not set up, an assumption that the workspace does not
		// declare, and a mode that needs `assessments` are each fixed in the workspace, not by more evidence.
		return nextActionConfig
	case ReasonCoverageIncomplete, ReasonEnvironmentUnresolved, ReasonEvidenceConflict, ReasonSelectorPropertyUnknown,
		ReasonTargetNotDeclared, ReasonReferenceUnresolved, ReasonNoEvidenceSupplied, ReasonRenderedEvidenceMissing:
		return nextActionEvidence
	}

	return nextActionEvidence
}

func (r *obligationRun) add(occ OccurrenceResult) { r.out = append(r.out, occ) } //nolint:gocritic // the results are built as values and kept in a slice of values.

// occurrenceOutcome holds the classification, verdict, reason, and detail of a fact result.
type occurrenceOutcome struct {
	class  OccurrenceClass
	result RuleVerdict
	reason UnknownReason
	detail string
}

// occurrenceOf makes a result for one fact. anchor is the observed entity of the subject.
func (r *obligationRun) occurrenceOf(anchor string, bound *BoundEdge, outcome occurrenceOutcome) OccurrenceResult {
	occ := r.entity(outcome.class, outcome.result, outcome.reason, outcome.detail)
	loc := edgeLocation(bound)
	occ.Bound, occ.Anchor = bound, anchor
	occ.Key = observation.EdgeKeyOf(bound.Edge).String()
	occ.Edge = edgeRef(bound)
	occ.Source, occ.Target = observedRef(&bound.From), observedRef(&bound.To)
	occ.Location = &loc
	occ.Role = bound.Edge.Role
	occ.Occurrence = bound.Edge.Occurrence
	occ.Bindings = r.e.bindingRefs(anchor)

	return occ
}

// bindingRefs gives the bindings that bound the observed entity, with their status and authority.
func (e *ObligationEvaluator) bindingRefs(observedID string) []BindingRef {
	ids := e.input.BindingSet.UsedBy[observedID]
	if len(ids) == 0 {
		return nil
	}

	refs := make([]BindingRef, 0, len(ids))

	for _, id := range ids {
		ref := BindingRef{ID: id}
		if b := e.bindingsByID[id]; b != nil {
			ref.Status, ref.Authority = b.Status, b.Authority
		}

		refs = append(refs, ref)
	}

	return refs
}

// existential says whether one satisfying entity satisfies the others: multiplicity `exists`, or the bindings of the subject say agreement `any`.
func (r *obligationRun) existential() bool {
	return r.spec.Multiplicity == policy.MultiplicityExists || r.e.input.BindingSet.AgreementOf(r.ob.Subject) == binding.AgreementAny
}

// repositoryOf gives the project of the observed entity. Empty when the workspace is not known.
func (r *obligationRun) repositoryOf(n *observation.ObservedNode) string {
	if ws := r.e.input.Typed.Workspace; ws != nil && n.FilePath != "" {
		return projectOfPath(ws, n.FilePath)
	}

	return ""
}

// sortFacts orders facts by native kind, names, line, and ID.
func sortFacts(facts []*BoundEdge) {
	slices.SortFunc(facts, func(a, b *BoundEdge) int {
		return cmp.Or(compareEdges(a, b), compareStrings(a.Edge.Occurrence, b.Edge.Occurrence))
	})
}

// joinSorted gives the sorted, comma separated values.
func joinSorted(values []string) string {
	sorted := slices.Clone(values)
	slices.SortFunc(sorted, canonjson.CompareUTF16)

	return strings.Join(sorted, ", ")
}
