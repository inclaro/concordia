package conformance

import (
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/workspace"
)

// PlanFilterInput holds the inputs needed to filter rule plans for a set of file paths.
type PlanFilterInput struct {
	Workspace *workspace.Workspace
	Model     *intent.ArchitectureModel
	Bindings  []binding.Binding
	Plans     []policy.RulePlan
	Paths     []string
}

type ruleSummarizer struct {
	plan      *policy.RulePlan
	nodeSet   map[string]struct{}
	base      CardRuleSummary
	isSubject bool
	isTarget  bool
}

type ruleOutcome struct {
	summary string
	targets []string
}

type independentPartition struct {
	subjects []string
	matched  []string
	others   []string
}

// FilterPlansForFiles returns the compiled rule plans whose subjects or targets
// intersect the CALM nodes bound to the given repository-relative file paths,
// while preserving node-less rules and rule families that cannot be safely
// scoped to file-bound nodes (such as review, decision, view, and assurance rules).
func FilterPlansForFiles(input *PlanFilterInput) []policy.RulePlan {
	if len(input.Paths) == 0 || input.Model == nil {
		return input.Plans
	}

	nodeIndex := indexCalmNodes(input.Model)
	_, matchedIDs := resolveCardTargets(&ContextCardInput{
		Workspace: input.Workspace,
		Model:     input.Model,
		Bindings:  input.Bindings,
		Targets:   input.Paths,
	}, nodeIndex)

	nodeSet := nonSourceRootBoundNodes(input.Bindings, nodeIndex)
	for _, nodeID := range matchedIDs {
		nodeSet[nodeID] = struct{}{}
	}

	kept := make([]policy.RulePlan, 0, len(input.Plans))

	for i := range input.Plans {
		if preserveUnscopedPlan(&input.Plans[i]) || planTouchesNodes(&input.Plans[i], nodeSet) {
			kept = append(kept, input.Plans[i])
		}
	}

	return kept
}

func collectCardConstraints(
	plans []policy.RulePlan, nodeSet map[string]struct{},
) (forbidden []CardRuleSummary, apiBoundaries []string, touchedRules map[string]struct{}) {
	forbidden = []CardRuleSummary{}
	touchedRules = map[string]struct{}{}

	for i := range plans {
		plan := &plans[i]
		if !planTouchesNodes(plan, nodeSet) {
			continue
		}

		touchedRules[plan.RuleID] = struct{}{}

		if plan.Predicate.Family == policy.FamilyPublicAPIOnly {
			apiBoundaries = append(apiBoundaries, plan.Predicate.APISourceRoots...)
		}

		if summary, ok := summarizePlanForNodes(plan, nodeSet); ok {
			forbidden = append(forbidden, summary)
		}
	}

	slices.SortFunc(forbidden, func(left, right CardRuleSummary) int {
		return canonjson.CompareUTF16(left.RuleID, right.RuleID)
	})

	slices.SortFunc(apiBoundaries, canonjson.CompareUTF16)
	apiBoundaries = slices.Compact(apiBoundaries)

	return forbidden, apiBoundaries, touchedRules
}

func planTouchesNodes(plan *policy.RulePlan, nodeSet map[string]struct{}) bool {
	return containsAnyNode(plan.Subjects, nodeSet) || containsAnyNode(plan.Targets, nodeSet)
}

func containsAnyNode(ids []string, nodeSet map[string]struct{}) bool {
	return slices.ContainsFunc(ids, func(id string) bool {
		_, ok := nodeSet[id]

		return ok
	})
}

func summarizePlanForNodes(plan *policy.RulePlan, nodeSet map[string]struct{}) (CardRuleSummary, bool) {
	summarizer := &ruleSummarizer{
		plan:      plan,
		nodeSet:   nodeSet,
		isSubject: containsAnyNode(plan.Subjects, nodeSet),
		isTarget:  containsAnyNode(plan.Targets, nodeSet),
		base: CardRuleSummary{
			RuleID:      plan.RuleID,
			Name:        plan.Name,
			Family:      string(plan.Predicate.Family),
			Severity:    string(plan.Severity),
			Remediation: plan.Remediation,
		},
	}

	if summary, ok := summarizer.summarizeTargetRule(); ok {
		return summary, true
	}

	return summarizer.summarizeScopeRule()
}

func (s *ruleSummarizer) summarizeTargetRule() (CardRuleSummary, bool) {
	switch s.plan.Predicate.Family {
	case policy.FamilyBoundary, policy.FamilyDenyPath:
		return s.summarizeBoundary()
	case policy.FamilyLayer:
		return s.summarizeLayer()
	case policy.FamilyAllowOnly:
		return s.summarizeAllowOnly()
	case policy.FamilyIndependent:
		return s.summarizeIndependent()
	case policy.FamilyOwnership:
		return s.summarizeOwnership()
	case policy.FamilyDeclaredOnly, policy.FamilyObservedRequired, policy.FamilyAcyclic,
		policy.FamilyPublicAPIOnly, policy.FamilyBudget, policy.FamilyRequireEdge,
		policy.FamilyRequireEntity, policy.FamilyTyped, policy.FamilyView,
		policy.FamilyDecisionGovernance, policy.FamilyAssessmentCurrency,
		policy.FamilyEffectiveAccess, policy.FamilyCheckResult, policy.FamilyAssuranceClaim:
		return CardRuleSummary{}, false
	}

	return CardRuleSummary{}, false
}

func (s *ruleSummarizer) summarizeBoundary() (CardRuleSummary, bool) {
	if !s.isSubject || len(s.plan.Targets) == 0 {
		return CardRuleSummary{}, false
	}

	return s.buildSummary(&ruleOutcome{
		targets: s.plan.Targets,
		summary: "forbid edges to " + strings.Join(s.plan.Targets, ", "),
	}), true
}

func (s *ruleSummarizer) summarizeLayer() (CardRuleSummary, bool) {
	targets := s.forbiddenLayerTargets()
	if len(targets) == 0 {
		return CardRuleSummary{}, false
	}

	out := s.base
	out.Targets = targets
	out.Summary = "layer order forbids edges to " + strings.Join(targets, ", ")

	return out, true
}

func (s *ruleSummarizer) summarizeAllowOnly() (CardRuleSummary, bool) {
	if !s.isSubject {
		return CardRuleSummary{}, false
	}

	return s.buildSummary(&ruleOutcome{
		targets: s.plan.Targets,
		summary: "allow outbound edges only to " + strings.Join(s.plan.Targets, ", "),
	}), true
}

func (s *ruleSummarizer) summarizeOwnership() (CardRuleSummary, bool) {
	if !s.isSubject {
		return CardRuleSummary{}, false
	}

	return s.buildSummary(&ruleOutcome{
		targets: s.plan.Targets,
		summary: "inbound access restricted to owners: " + strings.Join(s.plan.Targets, ", "),
	}), true
}

func (s *ruleSummarizer) summarizeIndependent() (CardRuleSummary, bool) {
	if !s.isSubject {
		return CardRuleSummary{}, false
	}

	part := s.partitionIndependentSubjects()
	if len(part.subjects) < 2 {
		return CardRuleSummary{}, false
	}

	if len(part.matched) == 1 {
		return s.buildSummary(&ruleOutcome{
			targets: part.others,
			summary: "must remain independent of " + strings.Join(part.others, ", "),
		}), true
	}

	return s.buildSummary(&ruleOutcome{
		targets: part.subjects,
		summary: part.multiSummary(),
	}), true
}

func (s *ruleSummarizer) partitionIndependentSubjects() independentPartition {
	subjects := uniqueSortedStrings(s.plan.Subjects)

	var matched, others []string

	for _, id := range subjects {
		if _, ok := s.nodeSet[id]; ok {
			matched = append(matched, id)
		} else {
			others = append(others, id)
		}
	}

	slices.SortFunc(matched, canonjson.CompareUTF16)
	slices.SortFunc(others, canonjson.CompareUTF16)

	return independentPartition{
		subjects: subjects,
		matched:  matched,
		others:   others,
	}
}

func (p *independentPartition) multiSummary() string {
	if len(p.others) == 0 {
		return "must remain independent of each other: " + strings.Join(p.subjects, ", ")
	}

	return "must remain independent of each other (" + strings.Join(p.matched, ", ") + ") and of " + strings.Join(p.others, ", ")
}

func (s *ruleSummarizer) summarizeScopeRule() (CardRuleSummary, bool) {
	switch s.plan.Predicate.Family {
	case policy.FamilyDeclaredOnly:
		return s.subjectSummary(ruleOutcome{summary: "outbound dependencies must be declared in CALM"})
	case policy.FamilyPublicAPIOnly:
		return s.touchedSummary(ruleOutcome{summary: "access only through public API boundaries"})
	case policy.FamilyAcyclic:
		return s.subjectSummary(ruleOutcome{summary: "must remain acyclic across bound CALM nodes"})
	case policy.FamilyBoundary, policy.FamilyLayer, policy.FamilyObservedRequired,
		policy.FamilyDenyPath, policy.FamilyAllowOnly, policy.FamilyIndependent,
		policy.FamilyOwnership, policy.FamilyBudget, policy.FamilyRequireEdge,
		policy.FamilyRequireEntity, policy.FamilyTyped, policy.FamilyView,
		policy.FamilyDecisionGovernance, policy.FamilyAssessmentCurrency,
		policy.FamilyEffectiveAccess, policy.FamilyCheckResult, policy.FamilyAssuranceClaim:
		return CardRuleSummary{}, false
	}

	return CardRuleSummary{}, false
}

func (s *ruleSummarizer) subjectSummary(outcome ruleOutcome) (CardRuleSummary, bool) {
	if !s.isSubject {
		return CardRuleSummary{}, false
	}

	out := s.base
	out.Summary = outcome.summary

	return out, true
}

func (s *ruleSummarizer) touchedSummary(outcome ruleOutcome) (CardRuleSummary, bool) {
	if !s.isTarget && !s.isSubject {
		return CardRuleSummary{}, false
	}

	out := s.base
	out.Summary = outcome.summary

	return out, true
}

func (s *ruleSummarizer) buildSummary(outcome *ruleOutcome) CardRuleSummary {
	out := s.base
	out.Targets = slices.Clone(outcome.targets)
	out.Summary = outcome.summary

	return out
}

func (s *ruleSummarizer) forbiddenLayerTargets() []string {
	var targets []string

	for idx, layer := range s.plan.Layers {
		if !containsAnyNode(layer, s.nodeSet) {
			continue
		}

		for upper := range idx {
			targets = append(targets, s.plan.Layers[upper]...)
		}
	}

	slices.SortFunc(targets, canonjson.CompareUTF16)

	return slices.Compact(targets)
}

func uniqueSortedStrings(items []string) []string {
	if len(items) == 0 {
		return nil
	}

	out := slices.Clone(items)
	slices.SortFunc(out, canonjson.CompareUTF16)

	return slices.Compact(out)
}

func preserveUnscopedPlan(plan *policy.RulePlan) bool {
	if len(plan.Subjects) == 0 && len(plan.Targets) == 0 {
		return true
	}

	switch plan.Predicate.Family {
	case policy.FamilyAssessmentCurrency,
		policy.FamilyDecisionGovernance,
		policy.FamilyView,
		policy.FamilyEffectiveAccess,
		policy.FamilyCheckResult,
		policy.FamilyAssuranceClaim,
		policy.FamilyTyped:
		return true
	case policy.FamilyBoundary, policy.FamilyLayer, policy.FamilyDeclaredOnly,
		policy.FamilyObservedRequired, policy.FamilyAcyclic, policy.FamilyDenyPath,
		policy.FamilyAllowOnly, policy.FamilyIndependent, policy.FamilyPublicAPIOnly,
		policy.FamilyOwnership, policy.FamilyBudget, policy.FamilyRequireEdge,
		policy.FamilyRequireEntity:
		return false
	}

	return false
}

// nonSourceRootBoundNodes returns CALM node IDs governed by bindings that rely
// on symbol-level or build-file matchers (`package`, `qualifiedName`,
// `buildTarget`) which file-path-only resolution cannot disprove, so scoped
// checks conservatively retain their rules.
func nonSourceRootBoundNodes(bindings []binding.Binding, nodeIndex map[string]*intent.NodeDeclaration) map[string]struct{} {
	retained := map[string]struct{}{}

	for i := range bindings {
		bnd := &bindings[i]
		if bnd.Status == binding.StatusProposed || !hasNonSourceRootCodeMatcher(bnd.Match) {
			continue
		}

		calmID := strings.TrimPrefix(bnd.ArchitectureRef, calmNodePrefix)
		if _, ok := nodeIndex[calmID]; ok {
			retained[calmID] = struct{}{}
		}
	}

	return retained
}

func hasNonSourceRootCodeMatcher(matches []binding.Match) bool {
	for i := range matches {
		switch matches[i].Kind {
		case binding.MatchPackage, binding.MatchQualifiedName, binding.MatchBuildTarget:
			return true
		case binding.MatchSourceRoot, binding.MatchOtelService, binding.MatchWorkload,
			binding.MatchImage, binding.MatchRoute, binding.MatchInfraResource, binding.MatchComposeService:
		}
	}

	return false
}
