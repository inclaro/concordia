package diffs

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/exceptions"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/workspace"
)

// WitnessKind classifies a semantic behavioral or governance change between two states.
type WitnessKind string

// Behavioral witness kinds.
const (
	WitnessReachability WitnessKind = "new-reachability"
	WitnessFinding      WitnessKind = "new-violation"
	WitnessGovernance   WitnessKind = "weakened-governance"
	WitnessAccess       WitnessKind = "new-effective-access"
)

// WitnessSeverity classifies how urgently an architect must inspect a witness.
type WitnessSeverity string

// Behavioral witness severities.
const (
	WitnessHigh   WitnessSeverity = "high"
	WitnessMedium WitnessSeverity = "medium"
	WitnessLow    WitnessSeverity = "low"
)

type accessVerdict string

type findingTag string

const (
	witnessIDPrefix        = "wit-"
	witnessIDHexLen        = 12
	defaultWitnessFrom     = "HEAD"
	defaultWitnessTo       = "worktree"
	ratifyCmdPrefix        = "concordia ratify --witness "
	absentLabel            = "absent"
	safeCLIArgChars        = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._/-:@~^+=,"
	modeMandatory          = "mandatory"
	modeAdvisory           = "advisory"
	modeShadow             = "shadow"
	strictHigh             = 3
	strictMedium           = 2
	strictLow              = 1
	strictUnknown          = 0
	findingTagNew          = findingTag("new")
	findingTagReintroduced = findingTag("reintroduced")
)

// BehavioralWitness is a concrete, machine-verified counterexample of a
// semantic change in reachability, violations, or governance strictness
// between a base state and a head state.
type BehavioralWitness struct {
	Location      *conformance.Location `json:"location,omitempty"`
	ID            string                `json:"id"`
	Kind          WitnessKind           `json:"kind"`
	Severity      WitnessSeverity       `json:"severity"`
	Summary       string                `json:"summary"`
	FromNode      string                `json:"fromNode,omitempty"`
	ToNode        string                `json:"toNode,omitempty"`
	RuleID        string                `json:"ruleId,omitempty"`
	Fingerprint   string                `json:"fingerprint,omitempty"`
	RatifyCommand string                `json:"ratifyCommand"`
	Evidence      []string              `json:"evidence"`
}

// WitnessEndpoints records optional diff endpoints (git refs, worktree,
// results files, or bundles) so emitted ratify commands preserve non-default flags.
type WitnessEndpoints struct {
	From string
	To   string
}

// WitnessInput carries the base ("From") and head ("To") states compared when
// generating semantic behavioral witnesses. Nil fields are safely skipped.
type WitnessInput struct {
	FromModel     *intent.ArchitectureModel
	ToModel       *intent.ArchitectureModel
	FromRun       *conformance.Run
	ToRun         *conformance.Run
	FromWorkspace *workspace.Workspace
	ToWorkspace   *workspace.Workspace
	Endpoints     *WitnessEndpoints
}

type witnessIDSpec struct {
	kind  WitnessKind
	parts []string
}

type governanceSpec struct {
	severity WitnessSeverity
	key      string
	summary  string
	evidence string
}

// Witnesses computes sorted, deterministic semantic behavioral witnesses
// describing newly reachable CALM pairs, newly opened/reintroduced findings,
// and weakened governance configurations between From and To.
func Witnesses(input WitnessInput) []BehavioralWitness {
	reach := reachabilityWitnesses(input.FromRun, input.ToRun)
	find := findingWitnesses(input.FromRun, input.ToRun)
	acc := accessWitnesses(input.FromRun, input.ToRun)
	ctrl := modelControlWitnesses(input.FromModel, input.ToModel)
	gov := workspaceAndPolicyWitnesses(&input)

	out := make([]BehavioralWitness, 0, len(reach)+len(find)+len(acc)+len(ctrl)+len(gov))
	out = append(out, reach...)
	out = append(out, find...)
	out = append(out, acc...)
	out = append(out, ctrl...)
	out = append(out, gov...)

	for i := range out {
		out[i].RatifyCommand = ratifyCommand(&out[i], input.Endpoints)
	}

	slices.SortFunc(out, func(left, right BehavioralWitness) int {
		return compareWitness(&left, &right)
	})

	return out
}

// QuoteCLIArg quotes a CLI argument in single quotes when it contains
// whitespace or shell metacharacters so emitted commands are safe to copy.
func QuoteCLIArg(arg string) string {
	if arg == "" {
		return "''"
	}

	for i := range len(arg) {
		if !strings.ContainsRune(safeCLIArgChars, rune(arg[i])) {
			return "'" + strings.ReplaceAll(arg, "'", "'\\''") + "'"
		}
	}

	return arg
}

func ratifyCommand(witness *BehavioralWitness, endpoints *WitnessEndpoints) string {
	cmd := ratifyCmdPrefix + witness.ID
	if endpoints == nil {
		return cmd
	}

	if endpoints.From != "" && endpoints.From != defaultWitnessFrom {
		cmd += " --from " + QuoteCLIArg(endpoints.From)
	}

	if endpoints.To != "" && endpoints.To != defaultWitnessTo {
		cmd += " --to " + QuoteCLIArg(endpoints.To)
	}

	return cmd
}

func makeWitnessID(spec *witnessIDSpec) string {
	hasher := sha256.New()
	_, _ = hasher.Write([]byte(string(spec.kind)))

	for _, part := range spec.parts {
		_, _ = hasher.Write([]byte{0})
		_, _ = hasher.Write([]byte(part))
	}

	digest := hex.EncodeToString(hasher.Sum(nil))

	return witnessIDPrefix + digest[:witnessIDHexLen]
}

func governanceWitness(spec *governanceSpec) BehavioralWitness {
	witnessID := makeWitnessID(&witnessIDSpec{
		kind:  WitnessGovernance,
		parts: []string{spec.key, spec.evidence},
	})

	return BehavioralWitness{
		ID:            witnessID,
		Kind:          WitnessGovernance,
		Severity:      spec.severity,
		Summary:       spec.summary,
		Evidence:      []string{spec.evidence},
		RatifyCommand: ratifyCmdPrefix + witnessID,
	}
}

func severityRank(sev WitnessSeverity) int {
	switch sev {
	case WitnessHigh:
		return strictUnknown
	case WitnessMedium:
		return strictLow
	case WitnessLow:
		return strictMedium
	default:
		return strictHigh
	}
}

func compareWitness(left, right *BehavioralWitness) int {
	if diff := severityRank(left.Severity) - severityRank(right.Severity); diff != 0 {
		return diff
	}

	if diff := canonjson.CompareUTF16(string(left.Kind), string(right.Kind)); diff != 0 {
		return diff
	}

	return canonjson.CompareUTF16(left.ID, right.ID)
}

func hasAssuranceEvaluations(fromRun, toRun *conformance.Run) bool {
	if fromRun == nil || toRun == nil {
		return false
	}

	return toRun.Assurance != nil && len(toRun.Assurance.Evaluations) > 0
}

func evaluationKey(ev *conformance.EvaluationEntry) string {
	return ev.Environment + "\x00" + ev.Kind + "\x00" + ev.Query
}

func indexBaseVerdicts(fromRun *conformance.Run) map[string]accessVerdict {
	baseVerdicts := map[string]accessVerdict{}
	if fromRun.Assurance == nil {
		return baseVerdicts
	}

	for i := range fromRun.Assurance.Evaluations {
		ev := &fromRun.Assurance.Evaluations[i]
		baseVerdicts[evaluationKey(ev)] = accessVerdict(ev.Verdict)
	}

	return baseVerdicts
}

func accessWitnesses(fromRun, toRun *conformance.Run) []BehavioralWitness {
	if !hasAssuranceEvaluations(fromRun, toRun) {
		return nil
	}

	baseVerdicts := indexBaseVerdicts(fromRun)

	var out []BehavioralWitness

	for i := range toRun.Assurance.Evaluations {
		headEval := &toRun.Assurance.Evaluations[i]
		prev := baseVerdicts[evaluationKey(headEval)]

		if witness, ok := accessWitnessFor(headEval, prev); ok {
			out = append(out, witness)
		}
	}

	return out
}

func accessWitnessFor(headEval *conformance.EvaluationEntry, prev accessVerdict) (BehavioralWitness, bool) {
	if !accessVerdict(headEval.Verdict).isPermissive() || prev.isPermissive() {
		return BehavioralWitness{}, false
	}

	witnessID := makeWitnessID(&witnessIDSpec{
		kind:  WitnessAccess,
		parts: []string{headEval.Environment, headEval.Kind, headEval.Query},
	})

	evidenceLines := []string{
		fmt.Sprintf("effective access (%s, %s): %s -> %s", headEval.Kind, headEval.Environment, cmp.Or(string(prev), absentLabel), headEval.Verdict),
	}
	if len(headEval.Policies) > 0 {
		evidenceLines = append(evidenceLines, "policies: "+strings.Join(headEval.Policies, ", "))
	}

	return BehavioralWitness{
		ID:            witnessID,
		Kind:          WitnessAccess,
		Severity:      WitnessHigh,
		Summary:       fmt.Sprintf("Newly %s effective %s access in %s: %s", headEval.Verdict, headEval.Kind, headEval.Environment, headEval.Query),
		Evidence:      evidenceLines,
		RatifyCommand: ratifyCmdPrefix + witnessID,
	}, true
}

func (v accessVerdict) isPermissive() bool {
	return v == "allowed" || v == "granted"
}

func reachabilityWitnesses(fromRun, toRun *conformance.Run) []BehavioralWitness {
	if fromRun == nil || toRun == nil {
		return nil
	}

	obs := Observed(fromRun, toRun)
	out := make([]BehavioralWitness, 0, len(obs.Added)+len(obs.Changed))

	for i := range obs.Added {
		out = append(out, addedReachabilityWitness(&obs.Added[i]))
	}

	for i := range obs.Changed {
		change := &obs.Changed[i]
		if !isRiskyClassification(conformance.Classification(change.ToClassification)) {
			continue
		}

		out = append(out, changedReachabilityWitness(change))
	}

	return out
}

func addedReachabilityWitness(pair *ObservedPair) BehavioralWitness {
	witnessID := makeWitnessID(&witnessIDSpec{
		kind:  WitnessReachability,
		parts: []string{"added", pair.From, pair.To, pair.RelationshipID, pair.Classification},
	})

	return BehavioralWitness{
		ID:            witnessID,
		Kind:          WitnessReachability,
		Severity:      reachabilitySeverity(conformance.Classification(pair.Classification)),
		Summary:       fmt.Sprintf("Newly observed pair %s -> %s (%s)", pair.From, pair.To, pair.Classification),
		FromNode:      pair.From,
		ToNode:        pair.To,
		Evidence:      []string{fmt.Sprintf("observed pair added: %s -> %s (classification=%s)", pair.From, pair.To, pair.Classification)},
		RatifyCommand: ratifyCmdPrefix + witnessID,
	}
}

func changedReachabilityWitness(change *ObservedChange) BehavioralWitness {
	witnessID := makeWitnessID(&witnessIDSpec{
		kind:  WitnessReachability,
		parts: []string{"changed", change.From, change.To, change.RelationshipID, change.ToClassification},
	})

	return BehavioralWitness{
		ID:            witnessID,
		Kind:          WitnessReachability,
		Severity:      reachabilitySeverity(conformance.Classification(change.ToClassification)),
		Summary:       fmt.Sprintf("Pair %s -> %s regressed from %s to %s", change.From, change.To, change.FromClassification, change.ToClassification),
		FromNode:      change.From,
		ToNode:        change.To,
		Evidence:      []string{fmt.Sprintf("classification changed: %s -> %s", change.FromClassification, change.ToClassification)},
		RatifyCommand: ratifyCmdPrefix + witnessID,
	}
}

func reachabilitySeverity(classification conformance.Classification) WitnessSeverity {
	if isRiskyClassification(classification) {
		return WitnessHigh
	}

	return WitnessMedium
}

func isRiskyClassification(classification conformance.Classification) bool {
	return classification == conformance.ClassContradiction ||
		classification == conformance.ClassUndeclared
}

func findingWitnesses(fromRun, toRun *conformance.Run) []BehavioralWitness {
	if fromRun == nil || toRun == nil {
		return nil
	}

	diff := Findings(fromRun, toRun)
	out := make([]BehavioralWitness, 0, len(diff.New)+len(diff.Reintroduced)+len(diff.Changed))

	for i := range diff.New {
		out = append(out, witnessFromFinding(findingTagNew, &diff.New[i]))
	}

	for i := range diff.Reintroduced {
		out = append(out, witnessFromFinding(findingTagReintroduced, &diff.Reintroduced[i]))
	}

	for i := range diff.Changed {
		change := &diff.Changed[i]
		if change.To != string(exceptions.DispositionActive) {
			continue
		}

		out = append(out, reactivatedFindingWitness(change))
	}

	return out
}

func reactivatedFindingWitness(change *FindingChange) BehavioralWitness {
	witnessID := makeWitnessID(&witnessIDSpec{
		kind:  WitnessFinding,
		parts: []string{"reactivated", change.RuleID, change.Fingerprint},
	})

	return BehavioralWitness{
		ID:            witnessID,
		Kind:          WitnessFinding,
		Severity:      WitnessHigh,
		Summary:       fmt.Sprintf("Finding %s became active (%s -> %s)", change.RuleID, change.From, change.To),
		RuleID:        change.RuleID,
		Fingerprint:   change.Fingerprint,
		Evidence:      []string{fmt.Sprintf("disposition: %s -> %s (fingerprint=%s)", change.From, change.To, change.Fingerprint)},
		RatifyCommand: ratifyCmdPrefix + witnessID,
	}
}

func witnessFromFinding(tag findingTag, ref *FindingRef) BehavioralWitness {
	witnessID := makeWitnessID(&witnessIDSpec{
		kind:  WitnessFinding,
		parts: []string{string(tag), ref.RuleID, ref.Fingerprint},
	})
	evidence := []string{fmt.Sprintf("%s finding %s: %s", tag, ref.RuleID, ref.Message)}

	if ref.Location != nil {
		evidence = append(evidence, fmt.Sprintf("location: %s:%d", ref.Location.Path, ref.Location.Line))
	}

	return BehavioralWitness{
		ID:            witnessID,
		Kind:          WitnessFinding,
		Severity:      WitnessHigh,
		Summary:       fmt.Sprintf("%s violation on rule %s: %s", tag.title(), ref.RuleID, ref.Message),
		RuleID:        ref.RuleID,
		Fingerprint:   ref.Fingerprint,
		Location:      ref.Location,
		Evidence:      evidence,
		RatifyCommand: ratifyCmdPrefix + witnessID,
	}
}

func (t findingTag) title() string {
	raw := string(t)
	if raw == "" {
		return ""
	}

	return strings.ToUpper(raw[:1]) + raw[1:]
}

func modelControlWitnesses(fromModel, toModel *intent.ArchitectureModel) []BehavioralWitness {
	if fromModel == nil || toModel == nil {
		return nil
	}

	toIndex := make(map[string]*intent.ControlAttachment, len(toModel.Controls))
	for i := range toModel.Controls {
		ctrl := &toModel.Controls[i]
		toIndex[controlKey(string(ctrl.Scope.Level), ctrl.Scope.ID, ctrl.ControlID)] = ctrl
	}

	out := []BehavioralWitness{}

	for i := range fromModel.Controls {
		prev := &fromModel.Controls[i]
		key := controlKey(string(prev.Scope.Level), prev.Scope.ID, prev.ControlID)

		next, exists := toIndex[key]
		if !exists {
			out = append(out, governanceWitness(&governanceSpec{
				severity: WitnessHigh,
				key:      "control-removed:" + key,
				summary:  fmt.Sprintf("CALM control %s removed from %s %s", prev.ControlID, prev.Scope.Level, prev.Scope.ID),
				evidence: fmt.Sprintf("control %s present in base, missing in head", prev.ControlID),
			}))

			continue
		}

		out = append(out, compareControlConfig(prev, next)...)
	}

	return out
}

func compareControlConfig(prev, next *intent.ControlAttachment) []BehavioralWitness {
	if prev.Config == nil {
		return nil
	}

	if next.Config == nil {
		return []BehavioralWitness{governanceWitness(&governanceSpec{
			severity: WitnessHigh,
			key:      "control-config-removed:" + prev.ControlID,
			summary:  "Concordia enforcement removed from CALM control " + prev.ControlID,
			evidence: "control engine=concordia removed",
		})}
	}

	out := []BehavioralWitness{}

	if witness, weakened := controlCoverageWitness(prev, next); weakened {
		out = append(out, witness)
	}

	prevUnknown := workspace.UnknownPolicy(prev.Config.UnknownDisposition)
	nextUnknown := workspace.UnknownPolicy(next.Config.UnknownDisposition)

	if unknownStrictness(nextUnknown) < unknownStrictness(prevUnknown) {
		out = append(out, governanceWitness(&governanceSpec{
			severity: WitnessHigh,
			key:      "control-unknown:" + prev.ControlID,
			summary:  fmt.Sprintf("CALM control %s unknownDisposition weakened (%s -> %s)", prev.ControlID, prev.Config.UnknownDisposition, next.Config.UnknownDisposition),
			evidence: fmt.Sprintf("unknownDisposition: %s -> %s", prev.Config.UnknownDisposition, next.Config.UnknownDisposition),
		}))
	}

	return out
}

func controlCoverageWitness(prev, next *intent.ControlAttachment) (BehavioralWitness, bool) {
	if prev.Config.MinimumPolicyCoverage == nil {
		return BehavioralWitness{}, false
	}

	prevCov := *prev.Config.MinimumPolicyCoverage
	if next.Config.MinimumPolicyCoverage != nil && *next.Config.MinimumPolicyCoverage >= prevCov {
		return BehavioralWitness{}, false
	}

	detail := fmt.Sprintf("minimumPolicyCoverage lowered from %.2f", prevCov)
	if next.Config.MinimumPolicyCoverage != nil {
		detail = fmt.Sprintf("minimumPolicyCoverage lowered %.2f -> %.2f", prevCov, *next.Config.MinimumPolicyCoverage)
	}

	return governanceWitness(&governanceSpec{
		severity: WitnessMedium,
		key:      "control-cov:" + prev.ControlID,
		summary:  "CALM control " + prev.ControlID + " coverage weakened",
		evidence: detail,
	}), true
}

func unknownStrictness(policy workspace.UnknownPolicy) int {
	switch policy {
	case "", workspace.UnknownFail:
		return strictHigh
	case workspace.UnknownWarn:
		return strictMedium
	case workspace.UnknownIgnore:
		return strictLow
	default:
		return strictUnknown
	}
}
