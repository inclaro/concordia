package conformance

import (
	"slices"
	"time"

	"github.com/inclaro/concordia/internal/conformance/core"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/exceptions"
	"github.com/inclaro/concordia/internal/fsutil"
)

// disposed holds the result of the exception registers.
type disposed struct {
	orphaned []string
	resolved []string
	applied  []AppliedWaiver
	// scoped are the records of the scoped waivers. nil when the register has none.
	scoped []ScopedWaiver
}

type dispositionsIn struct {
	baseline    *exceptions.Baseline
	scoped      *scopedState
	evaluated   *EvaluateOutput
	when        time.Time
	root        string
	waiversPath string
	waivers     []exceptions.Waiver
}

// applyDispositions sets the disposition of each finding. Only rules that gave a real
// answer (pass or violation) can resolve a baseline entry or orphan a waiver.
func applyDispositions(input *dispositionsIn) (*disposed, []diag.Diagnostic, error) {
	ran := ranRuleIDs(input.evaluated.RuleResults)
	findings := input.evaluated.Findings
	result := exceptions.ApplyDispositions(&exceptions.DispositionInput{
		Findings: findingKeys(findings),
		Baseline: input.baseline,
		Waivers:  input.scoped.applicable(input.waivers),
		Now:      input.when,
		RulesRun: ran,
	})

	for i := range findings {
		findings[i].Disposition = result.Assignments[i].Disposition

		if ref := result.Assignments[i].Ref; ref != "" {
			findings[i].DispositionRef = &ref
		}
	}

	waiverByID := make(map[string]*exceptions.Waiver, len(input.waivers))
	for i := range input.waivers {
		waiverByID[input.waivers[i].ID] = &input.waivers[i]
	}

	orphaned := orphanedWaiverIDs(result.OrphanedWaivers, waiverByID, ran)

	diagnostics, err := exceptionDiagnostics(input, &result, orphaned, waiverByID)
	if err != nil {
		return nil, diagnostics, err
	}

	return &disposed{
		orphaned: orphaned, resolved: nonNilStrings(result.ResolvedBaselineEntries), applied: appliedWaivers(findings, waiverByID, input.when),
		scoped: input.scoped.records(input.waivers, findings, input.when),
	}, diagnostics, nil
}

// ranRuleIDs gives the IDs of the rules that gave a real answer.
func ranRuleIDs(results []RuleResult) []string {
	ran := []string{}

	for i := range results {
		if v := results[i].Verdict; v == VerdictPass || v == VerdictViolation {
			ran = append(ran, results[i].RuleID)
		}
	}

	return ran
}

func findingKeys(findings []Finding) []exceptions.Key {
	keys := make([]exceptions.Key, len(findings))

	for i := range findings {
		keys[i] = exceptions.Key{
			Fingerprint: findings[i].Fingerprint, PartialFingerprint: partialFingerprintOf(&findings[i]),
			RuleID: findings[i].RuleID, Subject: findings[i].Subject, Environment: findings[i].Environment,
			ObligationID: findings[i].ObligationID, LegacyFingerprints: findings[i].LegacyFingerprints,
		}
	}

	return keys
}

func partialFingerprintOf(finding *Finding) string {
	edgeKind := string(finding.Kind)
	if finding.Edge != nil && finding.Edge.Kind != "" {
		edgeKind = string(finding.Edge.Kind)
	}

	locPath := ""
	if finding.Location != nil {
		locPath = finding.Location.Path
	}

	srcQN := ""
	if finding.Source.Observed != nil {
		srcQN = finding.Source.Observed.QualifiedName
	}

	dstQN := ""
	if finding.Target.Observed != nil {
		dstQN = finding.Target.Observed.QualifiedName
	}

	return core.TypedPartialFingerprint(Parts{
		RuleID:                   finding.RuleID,
		SourceArchitectureID:     finding.Source.ArchitectureID,
		TargetArchitectureID:     finding.Target.ArchitectureID,
		CanonicalEdgeKind:        edgeKind,
		SourceQualifiedName:      srcQN,
		TargetQualifiedName:      dstQN,
		NormalizedRepositoryPath: locPath,
	}, finding.Environment, finding.ObligationID, finding.Occurrence)
}

// orphanedWaiverIDs keeps the orphaned waivers of the rules that ran.
func orphanedWaiverIDs(ids []string, waiverByID map[string]*exceptions.Waiver, ran []string) []string {
	orphaned := []string{}

	for _, id := range ids {
		if w := waiverByID[id]; w != nil && slices.Contains(ran, w.Rule) {
			orphaned = append(orphaned, id)
		}
	}

	return orphaned
}

func exceptionDiagnostics(
	input *dispositionsIn, result *exceptions.Result, orphaned []string, waiverByID map[string]*exceptions.Waiver,
) ([]diag.Diagnostic, error) {
	waiversRel, err := waiversRelPath(input.root, input.waiversPath)
	if err != nil {
		return nil, err
	}

	var diagnostics []diag.Diagnostic

	for _, d := range result.Diagnostics {
		if d.Code != diag.EXC003 && d.Code != diag.EXC010 {
			diagnostics = append(diagnostics, d)
		}
	}

	return append(diagnostics, orphanDiagnostics(orphaned, waiverByID, waiversRel)...), nil
}

// waiversRelPath gives the workspace-relative path of the waiver file, or "" when there is none.
func waiversRelPath(root, waiversPath string) (string, error) {
	if waiversPath == "" {
		return "", nil
	}

	rel, err := fsutil.ToPosixRelative(root, waiversPath)
	if err != nil {
		return "", err
	}

	return rel, nil
}

// orphanDiagnostics gives one diagnostic per orphaned waiver, sourced at the waiver file when there is one.
func orphanDiagnostics(orphaned []string, waiverByID map[string]*exceptions.Waiver, waiversRel string) []diag.Diagnostic {
	out := make([]diag.Diagnostic, 0, len(orphaned))

	for _, id := range orphaned {
		d := exceptions.OrphanDiagnostic(waiverByID[id])
		if waiversRel != "" {
			d.Source = &diag.Source{URI: waiversRel}
		}

		out = append(out, d)
	}

	return out
}

func appliedWaivers(findings []Finding, waiverByID map[string]*exceptions.Waiver, when time.Time) []AppliedWaiver {
	ids := usedWaiverIDs(findings, waiverByID)
	out := make([]AppliedWaiver, 0, len(ids))

	for _, id := range ids {
		w := waiverByID[id]
		state := waiverStateExpired

		if exceptions.IsWaiverActive(w, when) {
			state = waiverStateActive
		}

		out = append(out, AppliedWaiver{
			ID: w.ID, Rule: w.Rule, Finding: w.Finding, Owner: w.Owner, Reason: w.Reason,
			Issue: w.Issue, Expires: w.Expires, State: state,
		})
	}

	return out
}

// usedWaiverIDs gives the sorted IDs of the known waivers that the findings reference.
func usedWaiverIDs(findings []Finding, waiverByID map[string]*exceptions.Waiver) []string {
	used := map[string]struct{}{}

	for i := range findings {
		ref := findings[i].DispositionRef
		if ref == nil || waiverByID[*ref] == nil {
			continue
		}

		used[*ref] = struct{}{}
	}

	ids := make([]string, 0, len(used))
	for id := range used {
		ids = append(ids, id)
	}

	slices.SortFunc(ids, compareStrings)

	return ids
}
