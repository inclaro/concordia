package lockimpact

import (
	"fmt"
	"strings"
)

// Summary is the text summary of the report.
func (u *Report) Summary() string {
	var out strings.Builder

	out.WriteString("digest impact (" + digestImpactPath + ")\n")

	for _, change := range u.Changes {
		fmt.Fprintf(&out, "  %s: %s -> %s\n", change.Component, change.From, change.To)
	}

	if u.Capabilities != nil {
		u.writeCapabilities(&out, u.Capabilities)
	}

	if u.Latest != nil {
		writeLatest(&out, u.Latest)
	} else {
		out.WriteString("  latest run: none recorded\n")
	}

	out.WriteString("  " + u.Equivalence.Statement + "\n")

	for _, reason := range u.Equivalence.Reasons {
		out.WriteString("    - " + reason + "\n")
	}

	return out.String()
}

func (u *Report) writeCapabilities(out *strings.Builder, caps *capabilityImpact) {
	if !caps.Comparable {
		out.WriteString("  capabilities: " + caps.Note + "\n")

		return
	}

	writeFamilyChanges(out, caps.Families)

	for i := range caps.Regressions {
		fmt.Fprintf(out, "  capability regression: %s %s -> %s\n", caps.Regressions[i].Family, caps.Regressions[i].Was, caps.Regressions[i].Now)
	}

	if len(caps.Fixtures) > 0 {
		fmt.Fprintf(out, "  fixtures that validate the changed families: %s\n", preview(caps.Fixtures))
	}

	if len(caps.ProfileFixtures) > 0 {
		fmt.Fprintf(out, "  fixtures of the new profile: %s\n", preview(caps.ProfileFixtures))
	}
}

// writeFamilyChanges lists the changed families by kind of change.
func writeFamilyChanges(out *strings.Builder, families []familyDelta) {
	if len(families) == 0 {
		out.WriteString("  capabilities: no family changes\n")
	}

	byChange := map[string][]string{}
	for i := range families {
		byChange[families[i].Change] = append(byChange[families[i].Change], families[i].Family)
	}

	for _, change := range []string{changeAdded, changeImproved, changeReduced, changeRemoved, changeMaturity, changeLossModes} {
		if names := byChange[change]; len(names) > 0 {
			fmt.Fprintf(out, "  capabilities %s: %s\n", change, preview(names))
		}
	}
}

func writeLatest(out *strings.Builder, latest *LatestRun) {
	if !latest.Reevaluated {
		fmt.Fprintf(out, "  latest run %s: not evaluated with the new toolchain: %s\n", latest.RunID, latest.Reason)

		return
	}

	fmt.Fprintf(out, "  latest run %s:\n", latest.RunID)

	for i := range latest.Digests {
		switch d := &latest.Digests[i]; {
		case !d.Recorded:
			fmt.Fprintf(out, "    %s digest: not recorded by the latest run; now %s\n", d.Name, d.After)
		case d.Changed:
			fmt.Fprintf(out, "    %s digest: %s -> %s\n", d.Name, d.Before, d.After)
		default:
			fmt.Fprintf(out, "    %s digest: unchanged\n", d.Name)
		}
	}

	for i := range latest.FindingsRemoved {
		fmt.Fprintf(out, "    fingerprint removed: %s %s\n", latest.FindingsRemoved[i].RuleID, latest.FindingsRemoved[i].Fingerprint)
	}

	for i := range latest.FindingsAdded {
		fmt.Fprintf(out, "    fingerprint added: %s %s\n", latest.FindingsAdded[i].RuleID, latest.FindingsAdded[i].Fingerprint)
	}

	for i := range latest.VerdictChanges {
		v := &latest.VerdictChanges[i]
		fmt.Fprintf(out, "    verdict of %s: %s -> %s\n", v.RuleID, v.Before, v.After)
	}
}

// preview joins the first names of a list.
func preview(names []string) string {
	if len(names) <= listPreview {
		return strings.Join(names, ", ")
	}

	return fmt.Sprintf("%s and %d more", strings.Join(names[:listPreview], ", "), len(names)-listPreview)
}
