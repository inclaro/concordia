// Package prove implements Automated Policy Mutation Verification (Stage 3 P4):
// cloning an in-memory architecture graph (never touching files on disk), injecting
// targeted synthetic breach mutants for each compiled rule, and producing a
// deterministic Guardrail Proof Card classifying every rule as proven, weak,
// or unverifiable.
package prove

import (
	"fmt"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/digest"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/workspace"
)

// SchemaVersion is the JSON schema version of ProofCard.
const SchemaVersion = "1.0"

// Status classifies how well a rule killed synthetic breach mutants.
type Status string

const (
	StatusProven       Status = "proven"
	StatusWeak         Status = "weak"
	StatusUnverifiable Status = "unverifiable"
)

// MutantResult records the evaluation outcome of one synthetic breach mutant.
type MutantResult struct {
	Operator    string `json:"operator"`
	Description string `json:"description"`
	Verdict     string `json:"verdict"`
	Killed      bool   `json:"killed"`
}

// RuleProof records the proof verdict and mutant outcomes for one rule.
type RuleProof struct {
	RuleID  string         `json:"ruleId"`
	Name    string         `json:"name"`
	Family  string         `json:"family"`
	Status  Status         `json:"status"`
	Reason  string         `json:"reason,omitempty"`
	Mutants []MutantResult `json:"mutants,omitempty"`
}

// ProofCard is the deterministic Guardrail Proof Card output of Prove.
type ProofCard struct {
	SchemaVersion string      `json:"schemaVersion"`
	Digest        string      `json:"digest"`
	Rules         []RuleProof `json:"rules"`
	Proven        int         `json:"proven"`
	Weak          int         `json:"weak"`
	Unverifiable  int         `json:"unverifiable"`
}

// Input holds the loaded CALM model and compiled rule plans for mutation verification.
type Input struct {
	Model *intent.ArchitectureModel
	Plans []policy.RulePlan
}

type syntheticMutant struct {
	extraNodes  map[string]observation.ObservedNode
	extraBinds  map[string][]string
	external    *conformance.ExternalEvaluation
	typed       *conformance.TypedContext
	extraFiles  []string
	operator    string
	description string
	edges       []*observation.EvidenceEdge
}

type mutantBuildInput struct {
	model      *intent.ArchitectureModel
	plan       *policy.RulePlan
	kind       observation.CanonicalEdgeKind
	allNodeIDs []string
}

type mutantBuilderFunc func(req *mutantBuildInput) ([]syntheticMutant, string)

type syntheticGraph struct {
	nodes        map[string]observation.ObservedNode
	byObserved   map[string][]string
	indexedFiles []string
}

var nonEdgeEvidenceFamilies = map[policy.PredicateFamily]bool{
	policy.FamilyObservedRequired:   true,
	policy.FamilyBudget:             true,
	policy.FamilyRequireEdge:        true,
	policy.FamilyRequireEntity:      true,
	policy.FamilyView:               true,
	policy.FamilyDecisionGovernance: true,
	policy.FamilyAssessmentCurrency: true,
	policy.FamilyCheckResult:        true,
	policy.FamilyAssuranceClaim:     true,
}

func mutantBuilderFor(family policy.PredicateFamily) mutantBuilderFunc {
	builders := map[policy.PredicateFamily]mutantBuilderFunc{
		policy.FamilyBoundary:        buildBoundaryMutant,
		policy.FamilyDenyPath:        buildBoundaryMutant,
		policy.FamilyLayer:           buildLayerMutant,
		policy.FamilyAcyclic:         buildAcyclicMutant,
		policy.FamilyIndependent:     buildIndependentMutant,
		policy.FamilyAllowOnly:       buildAllowOnlyMutant,
		policy.FamilyPublicAPIOnly:   buildPublicAPIMutant,
		policy.FamilyDeclaredOnly:    buildDeclaredOnlyMutant,
		policy.FamilyOwnership:       buildOwnershipMutant,
		policy.FamilyEffectiveAccess: func(req *mutantBuildInput) ([]syntheticMutant, string) { return buildEffectiveAccessMutants(req.plan) },
		policy.FamilyTyped: func(req *mutantBuildInput) ([]syntheticMutant, string) {
			return buildTypedMutant(req.plan, req.allNodeIDs)
		},
	}

	return builders[family]
}

// Prove runs in-memory synthetic breach mutants against each plan and returns a ProofCard.
func Prove(input *Input) *ProofCard {
	card := &ProofCard{
		SchemaVersion: SchemaVersion,
		Rules:         []RuleProof{},
	}

	if input == nil || input.Model == nil {
		card.Digest = computeProofDigest(card)

		return card
	}

	allNodeIDs := sortedModelNodeIDs(input.Model)

	for i := range input.Plans {
		proof := proveRule(input.Model, &input.Plans[i], allNodeIDs)
		card.Rules = append(card.Rules, proof)
		tallyRuleProof(card, proof.Status)
	}

	card.Digest = computeProofDigest(card)

	return card
}

func sortedModelNodeIDs(model *intent.ArchitectureModel) []string {
	allNodeIDs := make([]string, 0, len(model.Nodes))
	for i := range model.Nodes {
		allNodeIDs = append(allNodeIDs, model.Nodes[i].ID)
	}

	slices.SortFunc(allNodeIDs, canonjson.CompareUTF16)

	return allNodeIDs
}

func tallyRuleProof(card *ProofCard, status Status) {
	switch status {
	case StatusProven:
		card.Proven++
	case StatusWeak:
		card.Weak++
	case StatusUnverifiable:
		card.Unverifiable++
	}
}

func proveRule(model *intent.ArchitectureModel, plan *policy.RulePlan, allNodeIDs []string) RuleProof {
	proof := RuleProof{
		RuleID: plan.RuleID,
		Name:   plan.Name,
		Family: string(plan.Predicate.Family),
	}

	mutants, reason := buildMutants(&mutantBuildInput{
		model:      model,
		plan:       plan,
		allNodeIDs: allNodeIDs,
		kind:       primaryEdgeKind(plan),
	})
	if len(mutants) == 0 {
		proof.Status = StatusUnverifiable
		proof.Reason = reason

		return proof
	}

	results, allKilled, anyUnknown := evaluateRuleMutants(model, plan, allNodeIDs, mutants)
	proof.Mutants = results
	proof.Status, proof.Reason = classifyProofOutcome(allKilled, anyUnknown)

	return proof
}

func evaluateRuleMutants(
	model *intent.ArchitectureModel, plan *policy.RulePlan, allNodeIDs []string, mutants []syntheticMutant,
) (results []MutantResult, allKilled, anyUnknown bool) {
	allKilled = true
	results = make([]MutantResult, 0, len(mutants))

	for i := range mutants {
		mutant := &mutants[i]
		verdict := evalMutant(model, plan, allNodeIDs, mutant)
		killed := verdict == conformance.VerdictViolation

		if verdict == conformance.VerdictUnknown {
			anyUnknown = true
		}

		if !killed {
			allKilled = false
		}

		results = append(results, MutantResult{
			Operator:    mutant.operator,
			Description: mutant.description,
			Verdict:     string(verdict),
			Killed:      killed,
		})
	}

	return results, allKilled, anyUnknown
}

func classifyProofOutcome(allKilled, anyUnknown bool) (status Status, reason string) {
	switch {
	case allKilled:
		return StatusProven, ""
	case anyUnknown:
		return StatusUnverifiable, "rule returned unknown on synthetic mutant"
	default:
		return StatusWeak, "one or more synthetic breach mutants survived without triggering a violation"
	}
}

func primaryEdgeKind(plan *policy.RulePlan) observation.CanonicalEdgeKind {
	if len(plan.Traversal.EdgeKinds) > 0 {
		return plan.Traversal.EdgeKinds[0]
	}

	return observation.KindImports
}

func synthNodeID(calmID string) string { return "prove:" + calmID }

func synthEdge(fromCalm, toCalm string, kind observation.CanonicalEdgeKind) *observation.EvidenceEdge {
	return &observation.EvidenceEdge{
		ID:         "prove-edge:" + fromCalm + "->" + toCalm + ":" + string(kind),
		From:       synthNodeID(fromCalm),
		To:         synthNodeID(toCalm),
		Kind:       kind,
		NativeKind: "IMPORTS",
		Confidence: observation.ConfidenceResolved,
	}
}

func buildMutants(req *mutantBuildInput) (mutants []syntheticMutant, reason string) {
	family := req.plan.Predicate.Family
	if builder := mutantBuilderFor(family); builder != nil {
		return builder(req)
	}

	if nonEdgeEvidenceFamilies[family] {
		return nil, "requires deployment, assurance, or non-edge evidence outside static code mutation probes"
	}

	return nil, "unsupported predicate family for synthetic mutation"
}

func buildBoundaryMutant(req *mutantBuildInput) (mutants []syntheticMutant, reason string) {
	if len(req.plan.Subjects) == 0 || len(req.plan.Targets) == 0 {
		return nil, "rule has empty subjects or targets"
	}

	src, dst := req.plan.Subjects[0], req.plan.Targets[0]

	return []syntheticMutant{{
		operator:    "FORBIDDEN_IMPORT",
		description: fmt.Sprintf("inject %s edge %s -> %s", req.kind, src, dst),
		edges:       []*observation.EvidenceEdge{synthEdge(src, dst, req.kind)},
	}}, ""
}

func buildLayerMutant(req *mutantBuildInput) (mutants []syntheticMutant, reason string) {
	if !hasTwoPopulatedLayers(req.plan.Layers) {
		return nil, "layer rule needs at least two populated layers"
	}

	lower, upper := req.plan.Layers[1][0], req.plan.Layers[0][0]

	return []syntheticMutant{{
		operator:    "CROSS_LAYER_CALL",
		description: fmt.Sprintf("inject upward layer edge %s -> %s", lower, upper),
		edges:       []*observation.EvidenceEdge{synthEdge(lower, upper, req.kind)},
	}}, ""
}

func hasTwoPopulatedLayers(layers [][]string) bool {
	if len(layers) < 2 {
		return false
	}

	return len(layers[0]) > 0 && len(layers[1]) > 0
}

func buildAcyclicMutant(req *mutantBuildInput) (mutants []syntheticMutant, reason string) {
	if len(req.plan.Subjects) < 2 {
		return nil, "acyclic rule needs at least two subject nodes"
	}

	first, second := req.plan.Subjects[0], req.plan.Subjects[1]

	return []syntheticMutant{{
		operator:    "INJECT_CYCLE",
		description: fmt.Sprintf("inject bidirectional cycle %s <-> %s", first, second),
		edges:       []*observation.EvidenceEdge{synthEdge(first, second, req.kind), synthEdge(second, first, req.kind)},
	}}, ""
}

func buildIndependentMutant(req *mutantBuildInput) (mutants []syntheticMutant, reason string) {
	if len(req.plan.Subjects) < 2 {
		return nil, "independent rule needs at least two subject nodes"
	}

	first, second := req.plan.Subjects[0], req.plan.Subjects[1]

	return []syntheticMutant{{
		operator:    "INDEPENDENT_BREACH",
		description: fmt.Sprintf("inject cross-edge %s -> %s between independent nodes", first, second),
		edges:       []*observation.EvidenceEdge{synthEdge(first, second, req.kind)},
	}}, ""
}

func buildAllowOnlyMutant(req *mutantBuildInput) (mutants []syntheticMutant, reason string) {
	if len(req.plan.Subjects) == 0 {
		return nil, "allowOnly rule has no subjects"
	}

	src := req.plan.Subjects[0]
	for _, candidate := range req.allNodeIDs {
		if candidate != src && !slices.Contains(req.plan.Targets, candidate) {
			return []syntheticMutant{{
				operator:    "ALLOW_ONLY_ESCAPE",
				description: fmt.Sprintf("inject disallowed edge %s -> %s outside allowed targets", src, candidate),
				edges:       []*observation.EvidenceEdge{synthEdge(src, candidate, req.kind)},
			}}, ""
		}
	}

	return nil, "every CALM node is already in allowOnly targets; no outside node exists to test escape"
}

func buildPublicAPIMutant(req *mutantBuildInput) (mutants []syntheticMutant, reason string) {
	if len(req.plan.Subjects) == 0 || len(req.plan.Targets) == 0 {
		return nil, "publicApiOnly rule has empty subjects or targets"
	}

	src, dst := req.plan.Subjects[0], req.plan.Targets[0]
	privateID := "prove:private:" + dst
	edge := &observation.EvidenceEdge{
		ID:         "prove-edge:bypass-api:" + src + "->" + dst,
		From:       synthNodeID(src),
		To:         privateID,
		Kind:       req.kind,
		NativeKind: "IMPORTS",
		Confidence: observation.ConfidenceResolved,
	}

	return []syntheticMutant{{
		operator:    "BYPASS_PUBLIC_API",
		description: fmt.Sprintf("inject direct private import %s -> %s (internal/private_impl.go)", src, dst),
		edges:       []*observation.EvidenceEdge{edge},
		extraNodes: map[string]observation.ObservedNode{
			privateID: {
				ObservedID:    privateID,
				Label:         "Function",
				QualifiedName: dst + ".internal.PrivateImpl",
				FilePath:      "__prove_private__/" + dst + "/internal/private_impl.go",
				StartLine:     1,
			},
		},
		extraBinds: map[string][]string{privateID: {dst}},
	}}, ""
}

func buildDeclaredOnlyMutant(req *mutantBuildInput) (mutants []syntheticMutant, reason string) {
	if len(req.plan.Subjects) == 0 {
		return nil, "declaredOnly rule has no subjects"
	}

	declared := declaredEdgeSet(req.model)

	for _, src := range req.plan.Subjects {
		dst, ok := findUndeclaredTarget(src, req.allNodeIDs, declared)
		if !ok {
			continue
		}

		return []syntheticMutant{{
			operator:    "UNDECLARED_EDGE",
			description: fmt.Sprintf("inject undeclared edge %s -> %s", src, dst),
			edges:       []*observation.EvidenceEdge{synthEdge(src, dst, req.kind)},
		}}, ""
	}

	return nil, "all CALM node pairs already have declared relationships"
}

func declaredEdgeSet(model *intent.ArchitectureModel) map[string]bool {
	declared := map[string]bool{}

	for i := range model.Relationships {
		rel := &model.Relationships[i]
		for _, target := range rel.Targets {
			declared[rel.Source+"\x00"+target] = true
		}
	}

	return declared
}

func findUndeclaredTarget(src string, allNodeIDs []string, declared map[string]bool) (string, bool) {
	for _, dst := range allNodeIDs {
		if src != dst && !declared[src+"\x00"+dst] {
			return dst, true
		}
	}

	return "", false
}

func buildOwnershipMutant(req *mutantBuildInput) (mutants []syntheticMutant, reason string) {
	if len(req.plan.Subjects) == 0 {
		return nil, "ownership rule has no subjects"
	}

	target := req.plan.Subjects[0]
	for _, caller := range req.allNodeIDs {
		if caller != target && !slices.Contains(req.plan.Targets, caller) {
			return []syntheticMutant{{
				operator:    "OWNERSHIP_BYPASS",
				description: fmt.Sprintf("inject unauthorized inbound edge %s -> %s", caller, target),
				edges:       []*observation.EvidenceEdge{synthEdge(caller, target, req.kind)},
			}}, ""
		}
	}

	return nil, "no non-owner CALM node exists to test ownership bypass"
}

func evalMutant(
	model *intent.ArchitectureModel, plan *policy.RulePlan, allNodeIDs []string, mutant *syntheticMutant,
) conformance.RuleVerdict {
	graph := buildSyntheticGraph(allNodeIDs, mutant)
	evalInput := &conformance.EvaluateInput{
		Plans:    []policy.RulePlan{*plan},
		External: mutant.external,
		Typed:    resolveTypedContext(mutant),
		ReconcileInput: conformance.ReconcileInput{
			Model:                   model,
			SupportedCanonicalKinds: observation.SupportedCanonicalKinds(),
			Evidence:                conformance.EvidenceSet{Nodes: graph.nodes, Edges: mutant.edges},
			BindingSet:              binding.Set{ByObserved: graph.byObserved},
			CoverageInputs: conformance.CoverageInputs{
				WorkspaceFiles: graph.indexedFiles,
				CbmFiles:       graph.indexedFiles,
			},
		},
	}

	out := conformance.Evaluate(evalInput)
	if len(out.RuleResults) == 0 {
		return conformance.VerdictUnknown
	}

	return out.RuleResults[0].Verdict
}

func buildSyntheticGraph(allNodeIDs []string, mutant *syntheticMutant) syntheticGraph {
	nodes := make(map[string]observation.ObservedNode, len(allNodeIDs)+len(mutant.extraNodes))
	byObserved := make(map[string][]string, len(allNodeIDs)+len(mutant.extraBinds))
	indexedFiles := make([]string, 0, len(allNodeIDs)+len(mutant.extraNodes))

	for _, calmID := range allNodeIDs {
		obsID := synthNodeID(calmID)
		filePath := "__prove__/" + calmID + "/main.go"
		nodes[obsID] = observation.ObservedNode{
			ObservedID:    obsID,
			Label:         "Function",
			QualifiedName: calmID + ".Main",
			FilePath:      filePath,
			StartLine:     1,
		}
		byObserved[obsID] = []string{calmID}

		indexedFiles = append(indexedFiles, filePath)
	}

	for id := range mutant.extraNodes {
		node := mutant.extraNodes[id]
		nodes[id] = node
		indexedFiles = append(indexedFiles, node.FilePath)
	}

	for id, calmIDs := range mutant.extraBinds {
		byObserved[id] = calmIDs
	}

	indexedFiles = append(indexedFiles, mutant.extraFiles...)

	return syntheticGraph{
		nodes:        nodes,
		byObserved:   byObserved,
		indexedFiles: indexedFiles,
	}
}

func resolveTypedContext(mutant *syntheticMutant) conformance.TypedContext {
	var typedCtx conformance.TypedContext
	if mutant.typed != nil {
		typedCtx = *mutant.typed
	}

	if typedCtx.Workspace == nil {
		typedCtx.Workspace = &workspace.Workspace{}
	}

	return typedCtx
}

func computeProofDigest(card *ProofCard) string {
	copyCard := *card
	copyCard.Digest = ""

	raw, err := canonjson.Marshal(&copyCard)
	if err != nil {
		return ""
	}

	return digest.OfBytes(raw)
}

// FormatPretty renders a concise Guardrail Proof Card for terminal or PR review.
func FormatPretty(card *ProofCard) string {
	var buf strings.Builder

	fmt.Fprintf(&buf, "Guardrail Proof Card (v%s) — %d proven, %d weak, %d unverifiable [digest %s]\n",
		card.SchemaVersion, card.Proven, card.Weak, card.Unverifiable, card.Digest)

	for i := range card.Rules {
		formatRuleProof(&buf, &card.Rules[i])
	}

	return buf.String()
}

func formatRuleProof(buf *strings.Builder, rule *RuleProof) {
	fmt.Fprintf(buf, "  [%s] %s (%s) — %s\n", strings.ToUpper(string(rule.Status)), rule.RuleID, rule.Family, rule.Name)

	for _, mutant := range rule.Mutants {
		outcome := "SURVIVED"
		if mutant.Killed {
			outcome = "KILLED"
		}

		fmt.Fprintf(buf, "      mutant %s (%s): %s -> %s\n", mutant.Operator, outcome, mutant.Description, mutant.Verdict)
	}

	if rule.Reason != "" {
		fmt.Fprintf(buf, "      note: %s\n", rule.Reason)
	}
}
