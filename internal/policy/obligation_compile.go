package policy

import (
	"cmp"
	"slices"

	"github.com/inclaro/concordia/internal/diag"
)

// typedEvidenceKeys are the `evidence` keys that only a rule with an obligation block may set.
var typedEvidenceKeys = []string{"roles", "minimumResolution", "completeness", "passCompleteness"}

// deployedInKey is the selector key that stands for the declared deployment topology: the nodes that a
// `deployed-in` relationship lists (as the subject), or their containers and the other hosting targets (as the relation target).
const deployedInKey = "deployedIn"

// deployedInSelector says whether a selector of an obligation block is the `deployedIn` form, and its value. The key is
// valid only as the whole selector: next to another key it gives CO-POL-002. The schema has already checked that the value is a boolean.
func (c *compiler) deployedInSelector(req selectorRequest) (value, found bool, problem *diag.Diagnostic) {
	raw, ok := req.sel[deployedInKey]
	if !ok {
		return false, false, nil
	}

	if len(req.sel) > 1 {
		return false, true, c.selectorProblem(selectorIssue{
			detail:  "selector key '" + deployedInKey + "' cannot be combined with another key; it is the whole selector",
			pointer: req.pointer,
		})
	}

	value, _ = raw.(bool)

	return value, true, nil
}

// subjectSelector compiles the subject of an obligation block. `{deployedIn: true}` selects the nodes that a
// `deployed-in` relationship lists as deployed nodes; any other form is a selector of the legacy keys.
func (c *compiler) subjectSelector(req selectorRequest) ([]string, *diag.Diagnostic) {
	value, found, problem := c.deployedInSelector(req)

	switch {
	case problem != nil:
		return nil, problem
	case !found:
		return c.selectorAt(req.sel, req.pointer)
	case !value:
		return nil, c.selectorProblem(selectorIssue{
			detail:  "selector key '" + deployedInKey + "' is valid as the subject only with the value true",
			pointer: req.pointer,
		})
	}

	return slices.Clone(c.index.deployed), nil
}

// relationTarget compiles the target of the relation of an obligation block: the CALM IDs of a selector, or, for
// `{deployedIn: true}` and `{deployedIn: false}`, no ID and the target mode that BuildObligations resolves for each subject.
func (c *compiler) relationTarget(req selectorRequest) ([]string, TargetMode, *diag.Diagnostic) {
	if req.sel == nil {
		return []string{}, TargetExplicit, nil
	}

	value, found, problem := c.deployedInSelector(req)

	switch {
	case problem != nil:
		return nil, TargetExplicit, problem
	case !found:
		ids, d := c.selectorAt(req.sel, req.pointer)

		return ids, TargetExplicit, d
	case value:
		return []string{}, TargetDeclaredContainers, nil
	}

	return []string{}, TargetOtherHostingTargets, nil
}

// obligationShape compiles the `obligation` block of a typed rule: the subject, the
// relation with its edge kind and target, and the contract (ObligationSpec).
// The relation kind is the only edge kind of the rule.
func (c *compiler) obligationShape(rule *rawRule, base string) (shape, *diag.Diagnostic) {
	block := rule.Obligation
	built := shape{predicate: Predicate{Family: FamilyTyped}, targets: []string{}}

	mode, problem := c.populateObligationTargets(&built, ruleTarget{rule: rule, base: base})
	if problem != nil {
		return built, problem
	}

	rel := RelationSpec{
		Kind: built.edgeKinds[0], Direction: block.Relation.Direction, Target: nonNil(built.targets), TargetMode: mode,
	}
	spec := buildObligationSpec(rule, &rel)

	if block.Applies != nil {
		if spec.Applies, problem = c.selectorExpr(selectorRequest{sel: block.Applies, pointer: base + "/obligation/applies"}); problem != nil {
			return built, problem
		}
	}

	if isInboundDirection(block.Relation.Direction) {
		built.direction = directionInbound
	}

	built.obligation = spec

	return built, nil
}

func (c *compiler) populateObligationTargets(built *shape, ref ruleTarget) (TargetMode, *diag.Diagnostic) {
	block := ref.rule.Obligation

	var problem *diag.Diagnostic

	if built.subjects, problem = c.subjectSelector(selectorRequest{sel: ref.rule.Subject, pointer: ref.base + "/subject"}); problem != nil {
		return TargetExplicit, problem
	}

	kindPointer := ref.base + "/obligation/relation/kind"
	if built.edgeKinds, problem = c.resolveEdges([]string{block.Relation.Kind}, kindPointer); problem != nil {
		return TargetExplicit, problem
	}

	// The relation kind is the only edge kind of the rule: a token that stands for several kinds is ambiguous.
	if len(built.edgeKinds) != 1 {
		return TargetExplicit, c.edgeKindProblem(edgeKindRef{token: block.Relation.Kind, pointer: kindPointer})
	}

	var mode TargetMode

	built.targets, mode, problem = c.relationTarget(selectorRequest{sel: block.Relation.Target, pointer: ref.base + "/obligation/relation/target"})

	return mode, problem
}

func buildObligationSpec(rule *rawRule, rel *RelationSpec) *ObligationSpec {
	block := rule.Obligation
	spec := &ObligationSpec{
		Type:              block.Type,
		Relation:          *rel,
		Scope:             ObligationScope{Environments: []string{}, Repositories: []string{}},
		Multiplicity:      cmp.Or(block.Multiplicity, DefaultMultiplicity),
		Roles:             DefaultEvidenceRoles(),
		MinimumResolution: DefaultMinimumResolution,
		Completeness:      DefaultCompleteness,
	}

	if block.Scope != nil {
		spec.Scope.Environments = uniqSorted(block.Scope.Environments)
		spec.Scope.Repositories = uniqSorted(block.Scope.Repositories)
	}

	applyObligationEvidence(spec, rule.Evidence)

	return spec
}

func applyObligationEvidence(spec *ObligationSpec, evidence *rawEvidence) {
	if evidence == nil {
		return
	}

	if len(evidence.Roles) > 0 {
		spec.Roles = uniqSorted(evidence.Roles)
	}

	spec.MinimumResolution = cmp.Or(evidence.MinimumResolution, spec.MinimumResolution)
	spec.Completeness = cmp.Or(evidence.Completeness, spec.Completeness)
	spec.PassCompleteness = evidence.PassCompleteness
}

func isInboundDirection(dir RelationDirection) bool {
	return dir == DirectionToSubject || dir == DirectionToWorkload
}
