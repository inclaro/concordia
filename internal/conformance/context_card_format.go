package conformance

import (
	"fmt"
	"strings"
)

type cardFormatter struct {
	buf strings.Builder
}

type labeledIDs struct {
	label string
	ids   []string
}

// FormatArchitectureCard renders a compact, agent-friendly text Architecture Card.
func FormatArchitectureCard(card *ArchitectureCard) string {
	var formatter cardFormatter

	formatter.formatCard(card)

	return formatter.buf.String()
}

func (f *cardFormatter) formatCard(card *ArchitectureCard) {
	fmt.Fprintf(&f.buf, "Architecture Card (v%s)\n", card.SchemaVersion)
	f.formatIDList(labeledIDs{label: "Files", ids: card.Files})
	f.formatNodes(card.Nodes)
	f.formatRelations(card.AllowedOutbound)
	f.formatConstraints(card.ForbiddenTargets)
	f.formatIDList(labeledIDs{label: "Public API boundaries", ids: card.PublicAPIBoundaries})
	f.formatIDList(labeledIDs{
		label: "Governing ADRs",
		ids:   mapIDs(card.GoverningADRs, func(item *CardADR) string { return item.ID }),
	})
	f.formatIDList(labeledIDs{
		label: "Watched assessments",
		ids:   mapIDs(card.WatchedAssessments, func(item *CardAssessment) string { return item.ID }),
	})
	fmt.Fprintf(&f.buf, "Protected paths (do not edit without architect mode): %s\n", strings.Join(card.ProtectedPaths, ", "))
}

func (f *cardFormatter) formatIDList(section labeledIDs) {
	if len(section.ids) == 0 {
		return
	}

	fmt.Fprintf(&f.buf, "%s: %s\n", section.label, strings.Join(section.ids, ", "))
}

func mapIDs[T any](items []T, idOf func(*T) string) []string {
	if len(items) == 0 {
		return nil
	}

	ids := make([]string, len(items))
	for i := range items {
		ids[i] = idOf(&items[i])
	}

	return ids
}

func (f *cardFormatter) formatNodes(nodes []CardNode) {
	if len(nodes) == 0 {
		f.buf.WriteString("Nodes: (none matched)\n")

		return
	}

	f.buf.WriteString("Nodes:\n")

	for i := range nodes {
		f.formatNodeLine(&nodes[i])
	}
}

func (f *cardFormatter) formatNodeLine(node *CardNode) {
	line := fmt.Sprintf("  - %s (%s)", node.ID, node.NodeType)

	if node.Owner != "" {
		line += " owner=" + node.Owner
	}

	if len(node.Tags) > 0 {
		line += " tags=[" + strings.Join(node.Tags, ",") + "]"
	}

	f.buf.WriteString(line + "\n")
}

func (f *cardFormatter) formatRelations(rels []CardRelation) {
	if len(rels) == 0 {
		return
	}

	f.buf.WriteString("Allowed outbound:\n")

	for i := range rels {
		f.formatRelationLine(&rels[i])
	}
}

func (f *cardFormatter) formatRelationLine(rel *CardRelation) {
	line := fmt.Sprintf("  - %s -> %s (%s)", rel.From, rel.To, rel.Kind)

	if rel.Protocol != "" {
		line += " [" + rel.Protocol + "]"
	}

	f.buf.WriteString(line + "\n")
}

func (f *cardFormatter) formatConstraints(rules []CardRuleSummary) {
	if len(rules) == 0 {
		return
	}

	f.buf.WriteString("Constraints:\n")

	for i := range rules {
		rule := &rules[i]
		fmt.Fprintf(&f.buf, "  - [%s] %s: %s\n", rule.Severity, rule.RuleID, rule.Summary)
	}
}
