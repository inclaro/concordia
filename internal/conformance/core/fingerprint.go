package core

import (
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/digest"
	"github.com/inclaro/concordia/internal/fsutil"
)

// Parts are the inputs of a finding fingerprint.
type Parts struct {
	RuleID               string
	SourceArchitectureID string
	TargetArchitectureID string
	// CanonicalEdgeKind is the semantic evidence kind (`observation.EvidenceEdge.Kind`, for
	// example `imports` or `routes-to`), never the provider's native kind, or a fixed word
	// (`cycle`, `path`, `unobserved`, `budget:<measure>`) for findings without one edge.
	CanonicalEdgeKind   string
	SourceQualifiedName string
	TargetQualifiedName string
	// NormalizedRepositoryPath is the source file path. Line and column are never part of the fingerprint.
	NormalizedRepositoryPath string
}

// TypedParts are the inputs of the fingerprint of a finding of a typed obligation: the
// common parts plus the environment of the obligation and the discriminator of the
// occurrence (for example a container name), so that the same rule and subject give one
// fingerprint for each environment and occurrence.
type TypedParts struct {
	Parts
	// Environment is the declared environment of the obligation (empty when it has none).
	Environment string
	// Occurrence is the occurrence discriminator of the finding (empty when it has none).
	Occurrence string
}

type fingerprintVersionTag string

type fingerprintInputs []string

type qualifiedSymbol string

type sortedCycleIDs []string

type partialFingerprintSpec struct {
	parts        *Parts
	environment  string
	obligationID string
	occurrence   string
}

type cycleSpec struct {
	ruleID   string
	cycleIDs []string
}

type unobservedSpec struct {
	ruleID         string
	sourceID       string
	relationshipID string
	targetIDs      []string
}

// Fingerprint version tags. A tag is the first hashed input, so a later change to the input
// list or to the hashing contract is visible in every fingerprint: change the tag and the
// golden vectors (`test/golden/fingerprints.json`) in the same commit.
const (
	fingerprintVersion        fingerprintVersionTag = "concordia-fingerprint/3"
	typedFingerprintVersion   fingerprintVersionTag = "concordia-fingerprint/3+typed"
	legacyFingerprintVersion  fingerprintVersionTag = "concordia-fingerprint/2"
	legacyTypedFingerprintVer fingerprintVersionTag = "concordia-fingerprint/2+typed"
	partialFingerprintVersion fingerprintVersionTag = "concordia-partial-fingerprint/1"
)

const fingerprintSeparator = "\x1f"

func leafSymbol(symbol qualifiedSymbol) string {
	name := string(symbol)

	idx := strings.LastIndexAny(name, ".:/")
	if idx < 0 {
		return name
	}

	return name[idx+1:]
}

func commonInputs(version fingerprintVersionTag, parts *Parts) fingerprintInputs {
	return fingerprintInputs{
		string(version),
		parts.RuleID,
		parts.SourceArchitectureID,
		parts.TargetArchitectureID,
		parts.CanonicalEdgeKind,
		parts.SourceQualifiedName,
		parts.TargetQualifiedName,
		fsutil.ToPosix(parts.NormalizedRepositoryPath),
	}
}

func hashFingerprintInputs(inputs fingerprintInputs) string {
	return digest.Prefix + digest.SHA256HexString(strings.Join(inputs, fingerprintSeparator))
}

func hashParts(version fingerprintVersionTag, parts *Parts) string {
	return hashFingerprintInputs(commonInputs(version, parts))
}

// Fingerprint gives `sha256:<hex>`. Stored contract: baselines and waivers depend on
// these inputs and on the separator.
func Fingerprint(parts Parts) string { //nolint:gocritic // the contract signature takes the parts by value.
	return hashParts(fingerprintVersion, &parts)
}

// LegacyFingerprint computes the `concordia-fingerprint/2` hash for the same Parts so
// existing baseline entries and finding waivers keep matching across the v3 upgrade.
func LegacyFingerprint(parts Parts) string { //nolint:gocritic // mirrors Fingerprint signature.
	return hashParts(legacyFingerprintVersion, &parts)
}

func partialBaseParts(parts *Parts) Parts {
	normalized := *parts
	normalized.SourceQualifiedName = leafSymbol(qualifiedSymbol(parts.SourceQualifiedName))
	normalized.TargetQualifiedName = leafSymbol(qualifiedSymbol(parts.TargetQualifiedName))

	return normalized
}

func appendOptionalOccurrence(inputs fingerprintInputs, spec *partialFingerprintSpec) fingerprintInputs {
	if spec.occurrence == "" {
		return inputs
	}

	return append(inputs, spec.occurrence)
}

func partialInputs(spec *partialFingerprintSpec) fingerprintInputs {
	normalized := partialBaseParts(spec.parts)
	inputs := append(commonInputs(partialFingerprintVersion, &normalized), spec.environment, spec.obligationID)

	return appendOptionalOccurrence(inputs, spec)
}

func hashPartial(spec *partialFingerprintSpec) string {
	return hashFingerprintInputs(partialInputs(spec))
}

// PartialFingerprint gives a location- and qualification-prefix-resilient fallback
// fingerprint (SARIF partialFingerprints / Semgrep match_based_id style) so
// baselines survive CBM symbol-qualification shifts across re-indexes (D13) while
// distinguishing different symbols in the same file.
// Environment and obligationID are included so per-environment or per-obligation
// findings never collide across environments.
func PartialFingerprint(parts Parts, environment, obligationID string) string { //nolint:gocritic // mirrors Fingerprint signature.
	return hashPartial(&partialFingerprintSpec{
		parts:        &parts,
		environment:  environment,
		obligationID: obligationID,
	})
}

// TypedPartialFingerprint extends PartialFingerprint with the typed-obligation
// occurrence discriminator when non-empty so distinct occurrences in the same
// file, rule, and endpoint pair do not collide.
func TypedPartialFingerprint(parts Parts, environment, obligationID, occurrence string) string { //nolint:gocritic // mirrors PartialFingerprint signature.
	return hashPartial(&partialFingerprintSpec{
		parts:        &parts,
		environment:  environment,
		obligationID: obligationID,
		occurrence:   occurrence,
	})
}

func typedInputs(version fingerprintVersionTag, parts *TypedParts) fingerprintInputs {
	return append(commonInputs(version, &parts.Parts), parts.Environment, parts.Occurrence)
}

func hashTypedParts(version fingerprintVersionTag, parts *TypedParts) string {
	return hashFingerprintInputs(typedInputs(version, parts))
}

// TypedFingerprint gives the fingerprint of a finding of a typed obligation: the inputs of
// Fingerprint (under the typed version tag) followed by the environment and the occurrence
// discriminator.
func TypedFingerprint(parts *TypedParts) string {
	return hashTypedParts(typedFingerprintVersion, parts)
}

// LegacyTypedFingerprint computes the `concordia-fingerprint/2+typed` hash for backward-compatible
// baseline and waiver matching.
func LegacyTypedFingerprint(parts *TypedParts) string {
	return hashTypedParts(legacyTypedFingerprintVer, parts)
}

func sortCycleIDs(spec *cycleSpec) sortedCycleIDs {
	sorted := slices.Clone(spec.cycleIDs)
	slices.SortFunc(sorted, canonjson.CompareUTF16)

	return sorted
}

func firstCycleID(ids sortedCycleIDs) string {
	if len(ids) == 0 {
		return ""
	}

	return ids[0]
}

func cycleParts(spec *cycleSpec) Parts {
	sorted := sortCycleIDs(spec)

	return Parts{
		RuleID:               spec.ruleID,
		SourceArchitectureID: firstCycleID(sorted),
		TargetArchitectureID: strings.Join(sorted, ","),
		CanonicalEdgeKind:    "cycle",
	}
}

func hashCycle(version fingerprintVersionTag, spec *cycleSpec) string {
	parts := cycleParts(spec)

	return hashParts(version, &parts)
}

// CycleFingerprint is the fingerprint of a dependency cycle through the given CALM IDs.
func CycleFingerprint(ruleID string, cycleIDs []string) string {
	return hashCycle(fingerprintVersion, &cycleSpec{ruleID: ruleID, cycleIDs: cycleIDs})
}

// LegacyCycleFingerprint computes the `concordia-fingerprint/2` cycle hash.
func LegacyCycleFingerprint(ruleID string, cycleIDs []string) string {
	return hashCycle(legacyFingerprintVersion, &cycleSpec{ruleID: ruleID, cycleIDs: cycleIDs})
}

func unobservedParts(spec *unobservedSpec) Parts {
	return Parts{
		RuleID:               spec.ruleID,
		SourceArchitectureID: spec.sourceID,
		TargetArchitectureID: strings.Join(spec.targetIDs, ","),
		CanonicalEdgeKind:    "unobserved",
		SourceQualifiedName:  spec.relationshipID,
	}
}

func hashUnobserved(version fingerprintVersionTag, spec *unobservedSpec) string {
	parts := unobservedParts(spec)

	return hashParts(version, &parts)
}

// UnobservedFingerprint is the fingerprint of a declared relationship that was not observed.
func UnobservedFingerprint(ruleID, sourceID string, targetIDs []string, relationshipID string) string {
	return hashUnobserved(fingerprintVersion, &unobservedSpec{
		ruleID:         ruleID,
		sourceID:       sourceID,
		relationshipID: relationshipID,
		targetIDs:      targetIDs,
	})
}

// LegacyUnobservedFingerprint computes the `concordia-fingerprint/2` unobserved hash.
func LegacyUnobservedFingerprint(ruleID, sourceID string, targetIDs []string, relationshipID string) string {
	return hashUnobserved(legacyFingerprintVersion, &unobservedSpec{
		ruleID:         ruleID,
		sourceID:       sourceID,
		relationshipID: relationshipID,
		targetIDs:      targetIDs,
	})
}
