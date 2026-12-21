package conformance

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
)

// composedRelated gives a function that says whether one CALM ID is an ancestor of the
// other in the `composed-of` relationships. The edge families skip such pairs: a
// container may use its own parts.
func composedRelated(model *intent.ArchitectureModel) func(a, b string) bool {
	parent := composedParents(model)

	return func(a, b string) bool {
		return isComposedAncestor(parent, [2]string{a, b}) || isComposedAncestor(parent, [2]string{b, a})
	}
}

// composedParents maps each CALM ID to the container that is composed of it.
func composedParents(model *intent.ArchitectureModel) map[string]string {
	parent := map[string]string{}

	for i := range model.Relationships {
		rel := &model.Relationships[i]
		if rel.Kind != intent.RelComposedOf || rel.Container == "" {
			continue
		}

		for _, child := range rel.Targets {
			parent[child] = rel.Container
		}
	}

	return parent
}

// isComposedAncestor says whether pair[1] is on the chain of containers above pair[0]. A loop in the
// chain ends the walk.
func isComposedAncestor(parent map[string]string, pair [2]string) bool {
	seen := map[string]struct{}{}

	for cur, ok := parent[pair[0]]; ok; cur, ok = parent[cur] {
		if cur == pair[1] {
			return true
		}

		if _, loop := seen[cur]; loop {
			return false
		}

		seen[cur] = struct{}{}
	}

	return false
}

// pairCandidates makes one candidate for each bound edge pair of CALM IDs that pick accepts.
// Pairs of CALM nodes that contain each other are skipped.
func (r *planRun) pairCandidates(kind FindingKind, pick func(pair [2]string, bound *BoundEdge) (string, bool)) []candidate {
	related := composedRelated(r.input.Model)

	var out []candidate

	for _, bound := range r.bound {
		for _, pair := range edgePairs(bound) {
			if related(pair[0], pair[1]) {
				continue
			}

			if message, ok := pick(pair, bound); ok {
				out = append(out, r.edgeCandidate(&edgeCandidateSpec{
					kind:    kind,
					src:     pair[0],
					dst:     pair[1],
					bound:   bound,
					message: message,
				}))
			}
		}
	}

	return out
}

func (r *planRun) allowOnly() []candidate {
	return r.pairCandidates(KindDisallowedDep, func(pair [2]string, _ *BoundEdge) (string, bool) {
		if !hasKey(r.subjects, pair[0]) || hasKey(r.targets, pair[1]) {
			return "", false
		}

		return fmt.Sprintf("dependency %s -> %s is outside the allowed targets", pair[0], pair[1]), true
	})
}

func (r *planRun) independent() []candidate {
	return r.pairCandidates(KindPeerDependency, func(pair [2]string, _ *BoundEdge) (string, bool) {
		if !hasKey(r.subjects, pair[0]) || !hasKey(r.subjects, pair[1]) {
			return "", false
		}

		return fmt.Sprintf("peer dependency %s -> %s", pair[0], pair[1]), true
	})
}

func (r *planRun) publicAPIOnly() []candidate {
	isAPI := fsutil.GlobMatcher(r.plan.Predicate.APISourceRoots)

	return r.pairCandidates(KindNonPublicAPI, func(pair [2]string, bound *BoundEdge) (string, bool) {
		if !hasKey(r.subjects, pair[0]) || !hasKey(r.targets, pair[1]) {
			return "", false
		}

		file := fsutil.ToPosix(bound.To.FilePath)
		if isAPI(file) {
			return "", false
		}

		return fmt.Sprintf("%s uses %s outside its public API: %s", pair[0], pair[1], file), true
	})
}

func (r *planRun) ownership() []candidate {
	owners := strings.Join(r.plan.Targets, ", ")

	return r.pairCandidates(KindOwnershipViolation, func(pair [2]string, _ *BoundEdge) (string, bool) {
		if !hasKey(r.subjects, pair[1]) || r.isOwnerOrSubject(pair[0]) {
			return "", false
		}

		return fmt.Sprintf("%s accesses %s, which only %s may access", pair[0], pair[1], owners), true
	})
}

// isOwnerOrSubject says whether the CALM ID is one of the targets (the owners) or one of the subjects.
func (r *planRun) isOwnerOrSubject(id string) bool {
	return hasKey(r.targets, id) || hasKey(r.subjects, id)
}

// budget counts the findings of a measure and gives one finding when the count is above the maximum.
func (r *planRun) budget() ([]candidate, error) {
	budget := r.plan.Predicate.Budget
	if budget == nil {
		return nil, errNoBudget
	}

	var inner []candidate

	switch budget.Measure {
	case policy.BudgetForbiddenEdges:
		inner = r.forbiddenCandidates(newBoundaryAllow(&policy.BoundaryAllow{}))
	case policy.BudgetCycles:
		inner = r.cycleCandidates()
	default:
		return nil, fmt.Errorf("unknown budget measure %q", budget.Measure)
	}

	inner = r.dropSubThreshold(inner)
	found := aggregate(r.plan, inner, r.nodesByID)

	if len(found) <= budget.Max {
		return nil, nil
	}

	first := &found[0]

	extra := make([]Location, 0, len(found)-1)

	for i := 1; i < len(found); i++ {
		if loc := found[i].Location; loc != nil {
			extra = append(extra, *loc)
		}
	}

	budgetParts := Parts{
		RuleID:               r.plan.RuleID,
		SourceArchitectureID: strings.Join(r.plan.Subjects, ","),
		TargetArchitectureID: strings.Join(r.plan.Targets, ","),
		CanonicalEdgeKind:    "budget:" + budget.Measure,
	}

	return []candidate{{
		fingerprint:        Fingerprint(budgetParts),
		legacyFingerprints: []string{LegacyFingerprint(budgetParts)},
		kind:               KindBudgetExceeded,
		sourceID:           first.Source.ArchitectureID,
		targetID:           first.Target.ArchitectureID,
		message:            fmt.Sprintf("%s count %d exceeds the budget %d", budget.Measure, len(found), budget.Max),
		evidencePath:       first.EvidencePath,
		location:           first.Location,
		extraLocations:     extra,
	}}, nil
}

// missingCandidate completes a finding without an edge: something that the rule requires is absent.
func (r *planRun) missingCandidate(missing *candidate) candidate {
	missing.evidencePath = []EvidenceStep{}
	missing.location = &Location{Path: r.input.Model.SourceURI}

	return *missing
}

// requireEdge gives a finding for each subject without an edge of a plan kind to one of the targets.
func (r *planRun) requireEdge() []candidate {
	if !r.coverageOK {
		return nil
	}

	kinds := make([]string, len(r.plan.Traversal.EdgeKinds))
	for i, k := range r.plan.Traversal.EdgeKinds {
		kinds[i] = string(k)
	}

	reached := r.reachedSubjects()

	var out []candidate

	for _, subject := range r.plan.Subjects {
		if hasKey(reached, subject) {
			continue
		}

		out = append(out, r.missingCandidate(&candidate{
			fingerprint:        UnobservedFingerprint(r.plan.RuleID, subject, r.plan.Targets, "require-edge"),
			legacyFingerprints: []string{LegacyUnobservedFingerprint(r.plan.RuleID, subject, r.plan.Targets, "require-edge")},
			kind:               KindMissingEdge,
			sourceID:           subject,
			targetID:           r.plan.Targets[0],
			message:            fmt.Sprintf("no %s edge from %s to any of %s", strings.Join(kinds, "/"), subject, strings.Join(r.plan.Targets, ", ")),
		}))
	}

	return out
}

// reachedSubjects indexes sources with a qualifying edge to a target.
func (r *planRun) reachedSubjects() map[string]struct{} {
	reached := make(map[string]struct{})

	for _, bound := range r.bound {
		if bound.Edge.Confidence.Rank() < r.rankFor(bound.Edge.Kind) {
			continue
		}

		for _, pair := range edgePairs(bound) {
			if hasKey(r.targets, pair[1]) {
				reached[pair[0]] = struct{}{}
			}
		}
	}

	return reached
}

// requireEntity gives a finding for each subject without an observed node of a label (and name).
func (r *planRun) requireEntity() ([]candidate, error) {
	pred := &r.plan.Predicate

	nameMatches, err := nameMatcher(pred.NamePattern)
	if err != nil {
		return nil, err
	}

	if !r.coverageOK {
		return nil, nil
	}

	matched := r.entitySubjects(nameMatches)

	var out []candidate

	for _, subject := range r.plan.Subjects {
		if hasKey(matched, subject) {
			continue
		}

		out = append(out, r.missingCandidate(&candidate{
			fingerprint:        UnobservedFingerprint(r.plan.RuleID, subject, []string{}, "require-entity"),
			legacyFingerprints: []string{LegacyUnobservedFingerprint(r.plan.RuleID, subject, []string{}, "require-entity")},
			kind:               KindMissingEntity,
			sourceID:           subject,
			targetID:           subject,
			message:            fmt.Sprintf("no observed %s entity bound to %s", strings.Join(pred.EntityLabels, "/"), subject),
		}))
	}

	return out, nil
}

// nameMatcher compiles the optional name pattern of an entity rule; an empty pattern matches every name.
func nameMatcher(source string) (func(string) bool, error) {
	if source == "" {
		return func(string) bool { return true }, nil
	}

	pattern, err := regexp.Compile(source)
	if err != nil {
		return nil, fmt.Errorf("namePattern: %w", err)
	}

	return pattern.MatchString, nil
}

// entitySubjects indexes subjects bound to an observed node with a matching label and name.
func (r *planRun) entitySubjects(nameMatches func(string) bool) map[string]struct{} {
	matched := make(map[string]struct{})
	labels := r.plan.Predicate.EntityLabels

	for id := range r.input.Evidence.Nodes {
		node := r.input.Evidence.Nodes[id]
		if !matchesEntity(&node, labels, nameMatches) {
			continue
		}

		for _, subject := range r.input.BindingSet.ByObserved[id] {
			matched[subject] = struct{}{}
		}
	}

	return matched
}

// matchesEntity says whether a node has one of the labels and a name that the matcher accepts.
func matchesEntity(node *observation.ObservedNode, labels []string, nameMatches func(string) bool) bool {
	return slices.Contains(labels, node.Label) && nameMatches(node.QualifiedName)
}
