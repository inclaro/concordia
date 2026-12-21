package conformance

import (
	"cmp"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/assessment"
	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/workspace"
)

// ArchitectureCardSchemaVersion is the schema version of ArchitectureCard JSON output.
const ArchitectureCardSchemaVersion = "1.0"

const (
	calmNodePrefix   = "calm:node:"
	labelFile        = "File"
	probePlaceholder = "_"
	globDoubleStar   = "**"
	maxBraceVariants = 64
)

// ArchitectureCard is the compact, deterministic architectural context handed to an
// engineer or AI coding agent before planning edits to a set of files or CALM nodes.
type ArchitectureCard struct {
	SchemaVersion       string            `json:"schemaVersion"`
	Files               []string          `json:"files"`
	Nodes               []CardNode        `json:"nodes"`
	AllowedOutbound     []CardRelation    `json:"allowedOutbound"`
	ForbiddenTargets    []CardRuleSummary `json:"forbiddenTargets"`
	PublicAPIBoundaries []string          `json:"publicApiBoundaries,omitempty"`
	GoverningADRs       []CardADR         `json:"governingAdrs,omitempty"`
	WatchedAssessments  []CardAssessment  `json:"watchedAssessments,omitempty"`
	ProtectedPaths      []string          `json:"protectedPaths"`
}

// CardNode summarizes one CALM node resolved from the requested files or node IDs.
type CardNode struct {
	ID       string   `json:"id"`
	NodeType string   `json:"nodeType"`
	Name     string   `json:"name"`
	Owner    string   `json:"owner,omitempty"`
	Tags     []string `json:"tags,omitempty"`
}

// CardRelation summarizes an allowed outbound relationship from a resolved node.
type CardRelation struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Kind     string `json:"kind"`
	Protocol string `json:"protocol,omitempty"`
}

// CardRuleSummary summarizes one policy constraint governing the resolved nodes.
type CardRuleSummary struct {
	RuleID      string   `json:"ruleId"`
	Name        string   `json:"name"`
	Family      string   `json:"family"`
	Severity    string   `json:"severity"`
	Summary     string   `json:"summary"`
	Remediation string   `json:"remediation,omitempty"`
	Targets     []string `json:"targets,omitempty"`
}

// CardADR summarizes an ADR governing one or more resolved nodes or rules.
type CardADR struct {
	ID          string   `json:"id"`
	Path        string   `json:"path,omitempty"`
	Enforcement string   `json:"enforcement,omitempty"`
	Governs     []string `json:"governs,omitempty"`
	EnforcedBy  []string `json:"enforcedBy,omitempty"`
	Categories  []string `json:"categories,omitempty"`
}

// CardAssessment summarizes a review assessment watching one or more resolved nodes.
type CardAssessment struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Environment string `json:"environment,omitempty"`
	Title       string `json:"title,omitempty"`
	State       string `json:"state,omitempty"`
}

// ContextCardInput holds the loaded workspace artifacts needed to build an ArchitectureCard.
type ContextCardInput struct {
	Workspace   *workspace.Workspace
	Model       *intent.ArchitectureModel
	Bindings    []binding.Binding
	Plans       []policy.RulePlan
	ADRs        []CardADR
	Assessments []assessment.Assessment
	Targets     []string
}

// BuildArchitectureCard constructs a deterministic ArchitectureCard for the requested
// file paths or CALM node IDs.
func BuildArchitectureCard(input *ContextCardInput) *ArchitectureCard {
	card := &ArchitectureCard{
		SchemaVersion:    ArchitectureCardSchemaVersion,
		Files:            []string{},
		Nodes:            []CardNode{},
		AllowedOutbound:  []CardRelation{},
		ForbiddenTargets: []CardRuleSummary{},
		ProtectedPaths:   ProtectedPaths(input.Workspace),
	}

	if input.Model == nil {
		return card
	}

	nodeIndex := indexCalmNodes(input.Model)
	files, matchedIDs := resolveCardTargets(input, nodeIndex)
	card.Files = files

	nodeSet := make(map[string]struct{}, len(matchedIDs))
	for _, nodeID := range matchedIDs {
		nodeSet[nodeID] = struct{}{}
		card.Nodes = append(card.Nodes, cardNodeOf(nodeIndex[nodeID]))
	}

	card.AllowedOutbound = collectAllowedOutbound(input.Model, nodeSet)
	forbidden, apiBoundaries, touchedRules := collectCardConstraints(input.Plans, nodeSet)
	card.ForbiddenTargets = forbidden
	card.PublicAPIBoundaries = apiBoundaries
	card.GoverningADRs = collectCardADRs(input.ADRs, nodeSet, touchedRules)
	card.WatchedAssessments = collectCardAssessments(input.Assessments, nodeIndex, nodeSet)

	return card
}

func indexCalmNodes(model *intent.ArchitectureModel) map[string]*intent.NodeDeclaration {
	index := make(map[string]*intent.NodeDeclaration, len(model.Nodes))
	for i := range model.Nodes {
		index[model.Nodes[i].ID] = &model.Nodes[i]
	}

	return index
}

func cardNodeOf(node *intent.NodeDeclaration) CardNode {
	tags := slices.Clone(node.Tags)
	slices.SortFunc(tags, canonjson.CompareUTF16)

	return CardNode{
		ID:       node.ID,
		NodeType: node.NodeType,
		Name:     node.Name,
		Owner:    node.Owner,
		Tags:     tags,
	}
}

func collectAllowedOutbound(model *intent.ArchitectureModel, nodeSet map[string]struct{}) []CardRelation {
	out := []CardRelation{}

	for i := range model.Relationships {
		rel := &model.Relationships[i]
		if !isAllowedOutboundRel(rel, nodeSet) {
			continue
		}

		out = appendCardRelations(out, rel)
	}

	slices.SortFunc(out, func(left, right CardRelation) int {
		return cmp.Or(
			canonjson.CompareUTF16(left.From, right.From),
			canonjson.CompareUTF16(left.To, right.To),
			canonjson.CompareUTF16(left.Kind, right.Kind),
		)
	})

	return slices.Compact(out)
}

func isAllowedOutboundRel(rel *intent.RelationshipDeclaration, nodeSet map[string]struct{}) bool {
	if rel.Kind != intent.RelConnects && rel.Kind != intent.RelInteracts {
		return false
	}

	_, ok := nodeSet[rel.Source]

	return ok
}

func appendCardRelations(out []CardRelation, rel *intent.RelationshipDeclaration) []CardRelation {
	for _, target := range rel.Targets {
		out = append(out, CardRelation{
			From:     rel.Source,
			To:       target,
			Kind:     string(rel.Kind),
			Protocol: rel.Protocol,
		})
	}

	return out
}

func collectCardADRs(adrs []CardADR, nodeSet, touchedRules map[string]struct{}) []CardADR {
	var out []CardADR

	for i := range adrs {
		entry := adrs[i]
		if adrMatchesContext(&entry, nodeSet, touchedRules) {
			out = append(out, entry)
		}
	}

	slices.SortFunc(out, func(left, right CardADR) int {
		return canonjson.CompareUTF16(left.ID, right.ID)
	})

	return out
}

func adrMatchesContext(entry *CardADR, nodeSet, touchedRules map[string]struct{}) bool {
	return adrGovernsNodes(entry.Governs, nodeSet) || containsAnyNode(entry.EnforcedBy, touchedRules)
}

func adrGovernsNodes(refs []string, nodeSet map[string]struct{}) bool {
	return slices.ContainsFunc(refs, func(ref string) bool {
		_, ok := nodeSet[strings.TrimPrefix(ref, calmNodePrefix)]

		return ok
	})
}

func collectCardAssessments(
	items []assessment.Assessment, nodeIndex map[string]*intent.NodeDeclaration, nodeSet map[string]struct{},
) []CardAssessment {
	var out []CardAssessment

	for i := range items {
		item := &items[i]
		if !assessmentMatchesNodes(item, nodeIndex, nodeSet) {
			continue
		}

		out = append(out, CardAssessment{
			ID:          item.ID,
			Type:        string(item.Type),
			Environment: item.Environment,
			Title:       item.Title,
			State:       string(item.State),
		})
	}

	slices.SortFunc(out, func(left, right CardAssessment) int {
		return canonjson.CompareUTF16(left.ID, right.ID)
	})

	return out
}

func assessmentMatchesNodes(
	item *assessment.Assessment, nodeIndex map[string]*intent.NodeDeclaration, nodeSet map[string]struct{},
) bool {
	if containsAnyNode(item.Scope.CalmNodes, nodeSet) {
		return true
	}

	for nodeID := range nodeSet {
		if assessmentMatchesNode(item, nodeIndex[nodeID]) {
			return true
		}
	}

	return false
}

func assessmentMatchesNode(item *assessment.Assessment, node *intent.NodeDeclaration) bool {
	if node == nil {
		return false
	}

	if slices.Contains(item.Scope.NodeTypes, node.NodeType) {
		return true
	}

	return slices.ContainsFunc(node.Tags, func(tag string) bool {
		return slices.Contains(item.Scope.Tags, tag)
	})
}
