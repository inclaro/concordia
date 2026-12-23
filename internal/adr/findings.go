package adr

import (
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/redact"
)

// Evidence reasons of an `unknown` result that are not finding reasons of design D7: they say why a result could
// not be decided. They are the ones that Presence and the history give, plus the trigger reason below.
const (
	reasonTriggerUnknown = "trigger-unknown"
	reasonNoRegister     = "no-register"
)

// Outputs of the redaction records of this package.
const (
	outputFinding = "finding"
	outputSummary = "summary"
)

// Output kind prefix: the kind of a governance finding is `adr-<reason>`.
const findingKindPrefix = "adr-"

// fingerprintInput holds the inputs of a governance finding fingerprint.
type fingerprintInput struct {
	ruleID  string
	source  string
	reason  string
	targets []string
}

func fingerprintParts(input *fingerprintInput) conformance.Parts {
	return conformance.Parts{
		RuleID:               input.ruleID,
		SourceArchitectureID: input.source,
		TargetArchitectureID: strings.Join(sortedUnique(input.targets), ","),
		CanonicalEdgeKind:    "adr:" + input.reason,
	}
}

// FindingFingerprint gives the fingerprint of a governance finding (design D7): the rule, the source (the register
// decision ID in canonical form, the canonical label of an unregistered member of a history anomaly, the linked rule
// ID for GOV-ADR-003, the trigger ID for GOV-ADR-006), the sorted comma-joined targets (the subject, rule, and
// successor IDs of the reason), and the canonical edge kind `adr:<reason>`. The path of an ADR file, its title,
// its body and its line are not inputs: renaming the file or editing the text keeps the identity, while a change of
// status that changes the reason (`superseded` instead of nothing) gives a new one.
func FindingFingerprint(ruleID, source string, targets []string, reason string) string {
	return conformance.Fingerprint(fingerprintParts(&fingerprintInput{ruleID: ruleID, source: source, reason: reason, targets: targets}))
}

// LegacyFindingFingerprint computes the concordia-fingerprint/2 hash for backward compatibility.
func LegacyFindingFingerprint(ruleID, source string, targets []string, reason string) string {
	return conformance.LegacyFingerprint(fingerprintParts(&fingerprintInput{ruleID: ruleID, source: source, reason: reason, targets: targets}))
}

// NextActionOf gives the next-action category of a finding reason (design D7): `supply evidence` for index-only,
// absent, path-mismatch, and trigger-unsatisfied; `get review` for superseded, inactive, historical-link, and
// rule-unjustified; `correct intent` for the enforcement and history reasons; `fix analysis configuration` when
// the capability, the revision, or the extraction coverage is unavailable (or a trigger cannot be evaluated); and
// `supply evidence` for an uncommitted or unrecognized file.
func NextActionOf(reason string) string {
	switch reason {
	case string(ReasonIndexOnly), string(ReasonAbsent), string(ReasonPathMismatch), string(ReasonTriggerUnsatisfied),
		reasonUncommittedEdit, reasonNotRecognized, EvidenceNotCommitted:
		return NextActionSupplyEvidence
	case string(ReasonSuperseded), string(ReasonInactive), string(ReasonHistoricalLink), string(ReasonRuleUnjustified):
		return NextActionGetReview
	case EvidenceNoRevision, EvidenceNoCapability, EvidenceExtractionIncomplete, reasonTriggerUnknown:
		return NextActionFixAnalysis
	default:
		return NextActionCorrectIntent
	}
}

// UnknownReasonOf maps a reason of an `unknown` result to the closed unknown reason of the finding: a missing
// capability is an unsupported family, the history anomalies and duplicate IDs are conflicting evidence, and the
// rest is incomplete coverage.
func UnknownReasonOf(reason string) conformance.UnknownReason {
	switch reason {
	case EvidenceNoCapability:
		return conformance.ReasonUnsupportedFamily
	case string(ReasonCycle), string(ReasonMissingTarget), string(ReasonDuplicateID), string(ReasonContradictoryStatus),
		string(ReasonCompetingSuccessors):
		return conformance.ReasonEvidenceConflict
	default:
		return conformance.ReasonCoverageIncomplete
	}
}

// redactor removes secret values from the ADR text that a finding or the summary shows (an ADR title is untrusted
// repository text) and records each removal: output, file, line, class; never the value.
type redactor struct {
	records []redact.Record
}

func stampRedactRecords(records []redact.Record, template *redact.Record) {
	for i := range records {
		records[i].File = template.File
		records[i].Line = template.Line
		records[i].Output = template.Output
	}
}

// title redacts a title and neutralizes control sequences. The path chooses the redaction passes and is the File
// of the records; output names where the marker is shown.
func (r *redactor) title(path string, line int, title, output string) string {
	text, records := redact.Default().Redact(path, title)
	stampRedactRecords(records, &redact.Record{File: path, Line: line, Output: output})

	r.records = append(r.records, records...)

	return redact.SanitizeLine(text)
}

func compareRedactRecord(left, right redact.Record) int {
	for _, diff := range []int{
		canonjson.CompareUTF16(left.Output, right.Output),
		canonjson.CompareUTF16(left.File, right.File),
		left.Line - right.Line,
		canonjson.CompareUTF16(left.Property, right.Property),
		canonjson.CompareUTF16(left.Class, right.Class),
	} {
		if diff != 0 {
			return diff
		}
	}

	return 0
}

// sorted gives the records without duplicates in a fixed order; never nil.
func (r *redactor) sorted() []redact.Record {
	out := slices.Clone(r.records)
	if out == nil {
		return []redact.Record{}
	}

	slices.SortStableFunc(out, compareRedactRecord)

	return slices.Compact(out)
}

// blockSpec holds what the `decision` block of a finding is made from.
type blockSpec struct {
	// ID is the decision ID as the finding shows it.
	ID string
	// Evidence is the provider entity; nil when the decision has none (absent, index-only without entity).
	Evidence *EvidenceDecision
	// Path is the decision path when Evidence is nil (the path pin).
	Path                                          string
	Successors, Predecessors, Governs, EnforcedBy []string
	Candidates                                    []conformance.CandidateSuccessor
}

func (r *redactor) applyEvidence(out *conformance.FindingDecision, ev *EvidenceDecision) {
	if ev == nil {
		return
	}

	out.Path, out.Line = ev.Path, ev.Line
	out.Status, out.StatusText = ev.Status, ev.StatusText
	out.Title = r.title(ev.Path, ev.Line, ev.Title, outputFinding)
}

func normalizeCandidates(candidates []conformance.CandidateSuccessor) []conformance.CandidateSuccessor {
	if candidates == nil {
		return []conformance.CandidateSuccessor{}
	}

	return candidates
}

// block makes the `decision` block (design D7); the title is redacted.
func (r *redactor) block(spec *blockSpec) *conformance.FindingDecision {
	out := &conformance.FindingDecision{
		ID: spec.ID, Path: spec.Path, Successors: sortedUnique(spec.Successors), Predecessors: sortedUnique(spec.Predecessors),
		Governs: sortedUnique(spec.Governs), EnforcedBy: sortedUnique(spec.EnforcedBy),
		CandidateSuccessors: normalizeCandidates(spec.Candidates),
	}

	r.applyEvidence(out, spec.Evidence)

	return out
}

func decisionBlockSpec(decision *Decision, candidates []conformance.CandidateSuccessor) blockSpec {
	return blockSpec{
		ID:           decision.Entry.ID,
		Evidence:     decision.Presence.Decision,
		Path:         decision.Presence.Path,
		Successors:   neighborIDs(decision.Successors),
		Predecessors: neighborIDs(decision.Predecessors),
		Governs:      decision.Subjects,
		EnforcedBy:   decision.RuleRefs(),
		Candidates:   candidates,
	}
}

// blockOf makes the `decision` block of a registered decision.
func (r *redactor) blockOf(d *Decision, candidates []conformance.CandidateSuccessor) *conformance.FindingDecision {
	spec := decisionBlockSpec(d, candidates)

	return r.block(&spec)
}

func neighborIDs(list []Neighbor) []string {
	out := make([]string, 0, len(list))
	for _, n := range list {
		out = append(out, n.ID)
	}

	return out
}

// findingSpec is one governance finding before the common fields are set.
type findingSpec struct {
	// Result is `violation` or `unknown`.
	Result conformance.RuleVerdict
	// Reason is the finding reason (design D7) of a violation, or the evidence reason of an unknown.
	Reason string
	// Source and Targets are the fingerprint inputs (see FindingFingerprint).
	Source  string
	Targets []string
	// Subject is the decision ID or rule ID that the finding is about.
	Subject                     string
	Message, Expected, Observed string
	Location                    *conformance.Location
	Decision                    *conformance.FindingDecision
	// Related are the decision IDs that the finding relates to.
	Related []string
}

func findingParts(plan *policy.RulePlan, spec *findingSpec) conformance.Parts {
	return fingerprintParts(&fingerprintInput{
		ruleID:  plan.RuleID,
		source:  spec.Source,
		reason:  spec.Reason,
		targets: spec.Targets,
	})
}

func (spec *findingSpec) relatedRefs() []conformance.RelatedRef {
	related := make([]conformance.RelatedRef, 0, len(spec.Related))
	for _, id := range sortedUnique(spec.Related) {
		related = append(related, conformance.RelatedRef{Kind: relatedDecision, ID: id})
	}

	return related
}

func applyFindingOwner(finding *conformance.Finding, plan *policy.RulePlan) {
	if plan.Owner == "" {
		return
	}

	owner := plan.Owner
	finding.Owner = &owner
}

func applyUnknownReason(finding *conformance.Finding, spec *findingSpec) {
	if spec.Result != conformance.VerdictUnknown {
		return
	}

	finding.Reason = UnknownReasonOf(spec.Reason)
}

// buildFinding makes a finding of the plan's rule: severity and owner of the rule, the area, the obligation, the
// next action of the reason, and the unknown reason when the result is `unknown`.
func buildFinding(plan *policy.RulePlan, spec *findingSpec) conformance.Finding {
	parts := findingParts(plan, spec)

	finding := conformance.Finding{
		Fingerprint:        conformance.Fingerprint(parts),
		LegacyFingerprints: []string{conformance.LegacyFingerprint(parts)},
		RuleID:             plan.RuleID,
		Severity:           plan.Severity,
		Kind:               conformance.FindingKind(findingKindPrefix + spec.Reason),
		Message:            spec.Message,
		Source:             conformance.Endpoint{ArchitectureID: spec.Source},
		Target:             conformance.Endpoint{ArchitectureID: parts.TargetArchitectureID},
		EvidencePath:       []conformance.EvidenceStep{},
		RelatedLocations:   []conformance.Location{},
		Location:           spec.Location,
		NextAction:         NextActionOf(spec.Reason),
		ObligationID:       plan.Predicate.Decisions,
		Subject:            spec.Subject,
		Result:             spec.Result,
		Expected:           spec.Expected,
		Observed:           spec.Observed,
		ProviderLimits:     conformance.ProviderLimits{Families: []conformance.FamilyLimit{}},
		Area:               conformance.AreaADRGovernance,
		Related:            spec.relatedRefs(),
		Decision:           spec.Decision,
	}

	applyFindingOwner(&finding, plan)
	applyUnknownReason(&finding, spec)

	return finding
}

// relatedDecision is the kind of the related reference of a finding to a decision.
const relatedDecision = "decision"
