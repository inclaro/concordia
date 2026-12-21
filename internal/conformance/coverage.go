package conformance

import (
	"fmt"
	"slices"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/conformance/core"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/workspace"
)

// Diagnostic parameter names of the coverage diagnostics.
const (
	paramDetail  = "detail"
	paramProject = "project"
	paramCount   = "count"
	paramPath    = "path"
)

// unsupportedKind gives 1 for a fact kind that no rule can read (`unsupported`, `ambiguous`), else 0.
func unsupportedKind(kind observation.CanonicalEdgeKind) int {
	if kind == observation.KindUnsupported || kind == observation.KindAmbiguous {
		return 1
	}

	return 0
}

type skipCounter struct {
	input    *ReconcileInput
	excluded func(string) bool
	counts   SkipCounts
}

func (c *skipCounter) countEdge(edge *observation.EvidenceEdge) {
	if isPrunedEdge(edge) {
		return
	}

	if unsupportedKind(edge.Kind) == 1 {
		c.counts.Unsupported++

		return
	}

	if IsStructuralKind(edge.Kind) {
		return
	}

	c.countEndpointSkip(edge)
}

func (c *skipCounter) countEndpointSkip(edge *observation.EvidenceEdge) {
	from, okFrom := c.input.Evidence.Nodes[edge.From]
	dest, okTo := c.input.Evidence.Nodes[edge.To]

	if !okFrom || !okTo {
		c.counts.EndpointMissing++

		return
	}

	if isNodeExcluded(&from, c.excluded) || isNodeExcluded(&dest, c.excluded) {
		c.counts.OutOfScope++

		return
	}

	if len(c.input.BindingSet.ByObserved[edge.From]) == 0 || len(c.input.BindingSet.ByObserved[edge.To]) == 0 {
		c.counts.Unbound++
	}
}

// RunSkipCounts counts, over the facts of every kind (structure aside), the edges that no evaluation can read:
// an endpoint with no binding, an endpoint missing from the graph, an endpoint outside the coverage scope,
// and facts of unsupported kinds. unsupportedFacts is the number of provider facts that the adapter kept as
// unsupported evidence. Nothing is removed from the evidence.
func RunSkipCounts(input *ReconcileInput, unsupportedFacts int) SkipCounts {
	counter := skipCounter{
		input:    input,
		excluded: excludedFile(input),
		counts:   SkipCounts{Unsupported: unsupportedFacts},
	}

	for _, edge := range input.Evidence.Edges {
		counter.countEdge(edge)
	}

	return counter.counts
}

// CheckGraphLimits compares the size of the evidence of a run with the graph and
// evidence limits. It gives one breach for each limit that is exceeded, sorted by
// limit. The evidence is read, not changed: no node, edge, or fact is cut.
func CheckGraphLimits(limits workspace.Limits, res *observation.EvidenceQueryResult) []LimitBreach {
	var out []LimitBreach

	nodes := len(res.Nodes)
	edges := len(res.Edges) + len(res.Unsupported)
	facts := len(res.Edges) + len(res.Entities)

	if nodes > limits.Graph.MaxNodes {
		out = append(out, LimitBreach{Limit: LimitGraphMaxNodes, Configured: limits.Graph.MaxNodes, Observed: nodes})
	}

	if edges > limits.Graph.MaxEdges {
		out = append(out, LimitBreach{Limit: LimitGraphMaxEdges, Configured: limits.Graph.MaxEdges, Observed: edges})
	}

	if facts > limits.Evidence.MaxFacts {
		out = append(out, LimitBreach{Limit: LimitEvidenceMaxFacts, Configured: limits.Evidence.MaxFacts, Observed: facts})
	}

	slices.SortFunc(out, func(a, b LimitBreach) int { return canonjson.CompareUTF16(a.Limit, b.Limit) })

	return out
}

// traversal counts the nodes that one graph traversal visits against the traversal limit.
// A nil traversal has no limit. Once a traversal stops, it is incomplete: it cannot support a `pass`.
type traversal struct {
	limit      int
	visited    int
	incomplete bool
}

// newTraversal makes a traversal with a limit of visited nodes. A limit of 0 or less means no limit.
func newTraversal(limit int) *traversal { return &traversal{limit: limit} }

// visit counts one visited node. It gives false once the limit is reached: the caller stops the traversal.
func (t *traversal) visit() bool {
	if t == nil || t.limit <= 0 {
		return true
	}

	if t.visited >= t.limit {
		t.incomplete = true

		return false
	}

	t.visited++

	return true
}

// stopped says whether the traversal stopped at its limit.
func (t *traversal) stopped() bool { return t != nil && t.incomplete }

// breach gives the limit breach of a traversal that stopped. The observed value is the
// number of nodes visited when it stopped plus the node that it refused: a lower bound.
func (t *traversal) breach() LimitBreach {
	return LimitBreach{Limit: LimitTraversalMaxVisit, Configured: t.limit, Observed: t.visited + 1}
}

// scopeFailureReason gives the rule reason of a failed scope (CO-OBS-018).
func scopeFailureReason(f observation.ScopeFailure) Reason {
	return Reason{Code: diag.OBS018, Message: diag.New(diag.OBS018, diag.Params{paramProject: f.Project, paramDetail: f.Reason}).Message}
}

// PredicatesOf gives the project-scope coverage records of the families of edge kinds
// in the projects, sorted as the records are. The result is never nil.
func PredicatesOf(records []observation.PredicateCoverage, kinds []observation.CanonicalEdgeKind, projects []string) []observation.PredicateCoverage {
	families := edgeKindFamilies(kinds)
	out := []observation.PredicateCoverage{}

	for i := range records {
		rec := &records[i]
		if matchesProjectPredicate(rec, families, projects) {
			out = append(out, *rec)
		}
	}

	return out
}

func edgeKindFamilies(kinds []observation.CanonicalEdgeKind) map[string]struct{} {
	families := map[string]struct{}{}

	for _, kind := range kinds {
		if name, ok := observation.FamilyForKind(kind); ok {
			families[name] = struct{}{}
		}
	}

	return families
}

func matchesProjectPredicate(rec *observation.PredicateCoverage, families map[string]struct{}, projects []string) bool {
	if rec.Scope.Environment != "" {
		return false
	}

	if _, ok := families[rec.Predicate]; !ok {
		return false
	}

	return slices.Contains(projects, rec.Scope.Project)
}

// predicateReasons gives the rule reasons of the records that are not complete (CO-CON-032), and
// CO-CON-031 for a family that the provider profile does not support. A kind that the rule already reports as unsupported (CO-POL-009)
// gives no second reason.
func predicateReasons(records []observation.PredicateCoverage, reported map[string]struct{}) []Reason {
	var out []Reason

	for i := range records {
		rec := &records[i]
		if rec.Complete() {
			continue
		}

		if _, done := reported[rec.Predicate]; done && rec.Status == observation.CoverageUnsupported {
			continue
		}

		scope := rec.Scope.Project
		if scope == "" {
			scope = rec.Scope.Environment
		}

		if rec.Status == observation.CoverageUnsupported {
			out = append(out, Reason{Code: diag.CON031, Message: diag.New(diag.CON031, diag.Params{"family": rec.Predicate}).Message})

			continue
		}

		detail := fmt.Sprintf("%d unresolved", rec.Unresolved)
		if len(rec.Reasons) > 0 {
			detail = rec.Reasons[0]
		}

		out = append(out, Reason{Code: diag.CON032, Message: diag.New(diag.CON032, diag.Params{
			"predicate": rec.Predicate, "status": string(rec.Status), "scope": scope, paramDetail: detail,
		}).Message})
	}

	return out
}

// planScope is what the scopes of the run say about one rule: the predicate
// records it depends on, the reasons that a failed scope or an exceeded limit
// give (they block every claim), and the reasons of predicates that are not
// complete (they block a claim of absence).
type planScope struct {
	records []observation.PredicateCoverage
	// blocking are the failed scopes and exceeded limits that the rule depends on.
	blocking []Reason
	// incomplete are the predicates of the rule that are not `complete`.
	incomplete []Reason
}

// complete says that nothing in the scopes blocks a definite absence for the rule.
func (p *planScope) complete() bool { return len(p.blocking) == 0 && len(p.incomplete) == 0 }

// reasonsFor gives the reasons that the scopes add to a rule of a family. A rule that claims an absence
// (`requireEdge`, `observedRequired`, `requireEntity`) is also blocked by predicates that are not complete:
// a missing item is a violation only with complete qualified coverage. A rule that forbids something keeps
// its result with a partial predicate, which the coverage records show.
func (p *planScope) reasonsFor(family policy.PredicateFamily) []Reason {
	if isAbsenceFamily(family) {
		return slices.Concat(p.blocking, p.incomplete)
	}

	return slices.Clone(p.blocking)
}

// isAbsenceFamily says whether the family claims that a necessary item is absent.
func isAbsenceFamily(family policy.PredicateFamily) bool {
	return slices.Contains([]policy.PredicateFamily{policy.FamilyRequireEdge, policy.FamilyObservedRequired, policy.FamilyRequireEntity}, family)
}

// scopeForPlan gives the scope of a rule. A run without scope information (no records,
// no failures, no breaches) gives an empty scope that blocks nothing.
func scopeForPlan(ctx *ScopeContext, plan *policy.RulePlan) planScope {
	nodes := slices.Concat(plan.Subjects, plan.Targets)
	projects := ctx.ProjectsOfNodes(nodes)
	scope := planScope{records: PredicatesOf(ctx.Predicates, plan.Traversal.EdgeKinds, projects)}

	reported := map[string]struct{}{}

	for _, k := range plan.UnsupportedEdgeKinds {
		if name, ok := observation.FamilyForKind(k); ok {
			reported[name] = struct{}{}
		}
	}

	scope.incomplete = predicateReasons(scope.records, reported)

	for _, f := range ctx.FailedScopesOf(projects) {
		scope.blocking = append(scope.blocking, scopeFailureReason(f))
	}

	for _, b := range ctx.Breaches {
		scope.blocking = append(scope.blocking, b.Reason())
	}

	return scope
}

// newTraversal makes the traversal counter of one cycle or path search of the rule.
func (r *planRun) newTraversal() *traversal {
	return newTraversal(r.input.Scope.Limits.Traversal.MaxVisited)
}

// noteTraversal records that a traversal stopped at its limit. The rule is then incomplete and cannot pass.
func (r *planRun) noteTraversal(t *traversal) {
	if t.stopped() && r.breach == nil {
		breach := t.breach()
		r.breach = &breach
	}
}

// UnobservedFingerprint computes the fingerprint of an unobserved relationship finding.
func UnobservedFingerprint(ruleID, sourceID string, targetIDs []string, relationshipID string) string {
	return core.UnobservedFingerprint(ruleID, sourceID, targetIDs, relationshipID)
}
