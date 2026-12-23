package impact

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/fsutil"
)

// ReviewDigestV2 is the contract version identifier for materiality-aware
// tiered review currency.
const ReviewDigestV2 = "review-digest/2"

// MaterialityTier classifies the architectural review materiality of a change set.
type MaterialityTier string

// Materiality tiers ordered from highest to lowest review impact.
const (
	Tier1Mandatory   MaterialityTier = "tier-1-mandatory"
	Tier2Recommended MaterialityTier = "tier-2-recommended"
	Tier3NoImpact    MaterialityTier = "tier-3-no-impact"
)

// ReviewCurrencyAction is the derived review state action for a materiality tier.
type ReviewCurrencyAction string

// Review currency actions.
const (
	CurrencyCurrent           ReviewCurrencyAction = "current"
	CurrencyReviewRecommended ReviewCurrencyAction = "review-recommended"
	CurrencyReviewRequired    ReviewCurrencyAction = "review-required"
)

const (
	tierRankMandatory   = 3
	tierRankRecommended = 2
	tierRankNoImpact    = 1
)

var (
	testOrDocSuffixes = []string{
		".md", ".txt", ".rst",
		"_test.go", ".test.ts", ".test.tsx", ".spec.ts", ".spec.tsx", "_test.py",
	}
	testOrDocDirPrefixes = []string{"test/", "tests/", "__tests__/", "docs/"}
)

// PreAuthorizedEnvelope defines a bounded, architect-approved change envelope
// within which non-Tier-1 edits remain current without mandatory re-review.
type PreAuthorizedEnvelope struct {
	ID                      string   `json:"id"`
	MaxTier                 string   `json:"maxTier"`
	ApprovedBy              string   `json:"approvedBy,omitempty"`
	AllowedPaths            []string `json:"allowedPaths,omitempty"`
	AllowedKinds            []string `json:"allowedKinds,omitempty"`
	AllowNewExternalTargets bool     `json:"allowNewExternalTargets,omitempty"`
}

// FileChange describes one source file edit evaluated for structural vs. raw materiality.
type FileChange struct {
	Path                      string `json:"path"`
	BeforeContent             string `json:"beforeContent,omitempty"`
	AfterContent              string `json:"afterContent,omitempty"`
	ExportedSignaturesChanged bool   `json:"exportedSignaturesChanged,omitempty"`
	DependencyTargetsChanged  bool   `json:"dependencyTargetsChanged,omitempty"`
}

// ChangeMaterialityInput bundles file edits, dependency graph changes, optional
// dependency-to-path mappings, and configured pre-authorized envelopes for
// review-digest/2 classification.
type ChangeMaterialityInput struct {
	DependencyPaths   map[string][]string
	ChangedFiles      []FileChange
	DependencyChanges []Change
	Envelopes         []PreAuthorizedEnvelope
}

// DependencyPathKey returns the canonical lookup key for a dependency change's
// affected file paths in ChangeMaterialityInput.DependencyPaths.
func DependencyPathKey(kind Kind, identity string) string {
	return string(kind) + "\x00" + identity
}

// MaterialityResult is the deterministic output of ClassifyMateriality.
type MaterialityResult struct {
	ContractVersion  string               `json:"contractVersion"`
	Tier             MaterialityTier      `json:"tier"`
	CurrencyAction   ReviewCurrencyAction `json:"currencyAction"`
	StructuralDigest string               `json:"structuralDigest"`
	RawDigest        string               `json:"rawDigest"`
	EnvelopeApplied  string               `json:"envelopeApplied,omitempty"`
	Reasons          []string             `json:"reasons"`
}

// ClassifyMateriality evaluates file edits and dependency graph changes into
// Tier 1 (mandatory re-review), Tier 2 (review-recommended), or Tier 3 (current,
// no architectural impact), while preserving both structural and raw digests for
// auditability.
//
//nolint:gocritic // plain-data value; public API takes input by value.
func ClassifyMateriality(input ChangeMaterialityInput) MaterialityResult {
	depTier, depReasons := classifyItems(input.DependencyChanges, classifyDependencyChange)
	fileTier, fileReasons := classifyItems(input.ChangedFiles, classifyFileChange)
	tier := highestTier(depTier, fileTier)

	reasons := make([]string, 0, len(depReasons)+len(fileReasons)+1)
	reasons = append(reasons, depReasons...)
	reasons = append(reasons, fileReasons...)

	action, envelopeApplied := applyPreAuthorizedEnvelope(tier, &input)
	if envelopeApplied != "" {
		reasons = append(reasons, "authorized by envelope "+envelopeApplied)
	}

	return MaterialityResult{
		ContractVersion:  ReviewDigestV2,
		Tier:             tier,
		CurrencyAction:   action,
		StructuralDigest: structuralDigestMode.digest(&input),
		RawDigest:        rawDigestMode.digest(&input),
		EnvelopeApplied:  envelopeApplied,
		Reasons:          reasons,
	}
}

func highestTier(current, candidate MaterialityTier) MaterialityTier {
	if tierRank(candidate) > tierRank(current) {
		return candidate
	}

	return current
}

func classifyItems[T any](items []T, classify func(*T) (MaterialityTier, string)) (tier MaterialityTier, reasons []string) {
	tier = Tier3NoImpact
	reasons = make([]string, 0, len(items))

	for i := range items {
		itemTier, reason := classify(&items[i])
		tier = highestTier(tier, itemTier)

		reasons = append(reasons, reason)
	}

	return tier, reasons
}

func applyPreAuthorizedEnvelope(tier MaterialityTier, input *ChangeMaterialityInput) (action ReviewCurrencyAction, envelopeID string) {
	action = actionForTier(tier)
	if tier == Tier1Mandatory || len(input.Envelopes) == 0 {
		return action, ""
	}

	matched, ok := matchEnvelope(tier, input)
	if !ok {
		return action, ""
	}

	return CurrencyCurrent, matched.ID
}

func classifyDependencyChange(change *Change) (tier MaterialityTier, reason string) {
	if change.Op == ChangeRemoved {
		return Tier1Mandatory, fmt.Sprintf("removed %s %s triggers mandatory review", change.Kind, change.Identity)
	}

	class, ok := ClassOfKind(change.Kind)
	if !ok || class != ClassImplementation {
		return Tier1Mandatory, fmt.Sprintf("%s %s %s crosses security/topology boundary", change.Op, change.Kind, change.Identity)
	}

	return Tier2Recommended, fmt.Sprintf("%s %s %s affects implementation evidence", change.Op, change.Kind, change.Identity)
}

func classifyFileChange(file *FileChange) (tier MaterialityTier, reason string) {
	clean := filepath.ToSlash(filepath.Clean(file.Path))

	if isTestOrDocPath(clean) {
		return Tier3NoImpact, clean + " is test/documentation only"
	}

	if file.ExportedSignaturesChanged || file.DependencyTargetsChanged {
		return Tier1Mandatory, clean + " modifies exported API signatures or dependency targets"
	}

	if NormalizeStructuralSource(file.BeforeContent) == NormalizeStructuralSource(file.AfterContent) {
		return Tier3NoImpact, clean + " has comment/whitespace-only edits"
	}

	return Tier2Recommended, clean + " modifies internal implementation with unchanged signatures and targets"
}

type structuralScanner struct {
	line         string
	out          strings.Builder
	idx          int
	quote        byte
	inBlock      bool
	inRaw        bool
	pendingSpace bool
}

func (s *structuralScanner) emitSpace() {
	if s.out.Len() > 0 {
		s.pendingSpace = true
	}
}

func (s *structuralScanner) writeCurrentByte() {
	if s.pendingSpace {
		s.out.WriteByte(' ')

		s.pendingSpace = false
	}

	s.out.WriteByte(s.line[s.idx])
}

func (s *structuralScanner) scanLine(line string) string {
	s.out.Reset()
	s.line = line
	s.idx = 0
	s.quote = 0
	s.pendingSpace = false

	for s.idx < len(s.line) {
		s.step()
	}

	return s.out.String()
}

func (s *structuralScanner) step() {
	switch {
	case s.inRaw:
		s.stepRaw()
	case s.quote != 0:
		s.stepQuoted()
	case s.inBlock:
		s.stepBlock()
	default:
		s.stepCode()
	}
}

func (s *structuralScanner) stepRaw() {
	char := s.line[s.idx]
	s.out.WriteByte(char)

	if char == '`' {
		s.inRaw = false
	}

	s.idx++
}

func (s *structuralScanner) stepBlock() {
	if strings.HasPrefix(s.line[s.idx:], "*/") {
		s.inBlock = false
		s.emitSpace()
		s.idx += 2

		return
	}

	s.idx++
}

func (s *structuralScanner) stepQuoted() {
	char := s.line[s.idx]
	s.out.WriteByte(char)

	if char == '\\' && s.idx+1 < len(s.line) {
		s.out.WriteByte(s.line[s.idx+1])
		s.idx += 2

		return
	}

	if char == s.quote {
		s.quote = 0
	}

	s.idx++
}

func (s *structuralScanner) stepCode() {
	rest := s.line[s.idx:]
	if strings.HasPrefix(rest, "//") || strings.HasPrefix(rest, "#") {
		s.idx = len(s.line)

		return
	}

	if strings.HasPrefix(rest, "/*") {
		s.inBlock = true
		s.idx += 2

		return
	}

	s.stepCodeByte()
}

func (s *structuralScanner) stepCodeByte() {
	char := s.line[s.idx]

	switch {
	case strings.IndexByte("\"'", char) >= 0:
		s.writeCurrentByte()
		s.quote = char
	case char == '`':
		s.writeCurrentByte()
		s.inRaw = true
	case strings.IndexByte(" \t\r", char) >= 0:
		s.emitSpace()
	default:
		s.writeCurrentByte()
	}

	s.idx++
}

// NormalizeStructuralSource strips line comments, block comments, and outer
// whitespace while preserving string literal contents (including URLs like
// "https://..." and meaningful spaces inside quotes) verbatim.
func NormalizeStructuralSource(source string) string {
	var (
		out     strings.Builder
		scanner structuralScanner
	)

	for rawLine := range strings.SplitSeq(source, "\n") {
		if normalized := scanner.scanLine(rawLine); normalized != "" {
			out.WriteString(normalized)
			out.WriteByte('\n')
		}
	}

	return out.String()
}

func isTestOrDocPath(path string) bool {
	lower := strings.ToLower(path)

	return hasAnySuffix(lower, testOrDocSuffixes) || hasPathSegmentPrefix(lower, testOrDocDirPrefixes)
}

func hasAnySuffix(value string, suffixes []string) bool {
	for _, suffix := range suffixes {
		if strings.HasSuffix(value, suffix) {
			return true
		}
	}

	return false
}

func hasPathSegmentPrefix(lowerPath string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(lowerPath, prefix) || strings.Contains(lowerPath, "/"+prefix) {
			return true
		}
	}

	return false
}

func matchEnvelope(tier MaterialityTier, input *ChangeMaterialityInput) (PreAuthorizedEnvelope, bool) {
	for i := range input.Envelopes {
		env := &input.Envelopes[i]
		if tierRank(tier) > tierRank(MaterialityTier(env.MaxTier)) {
			continue
		}

		if !envelopeCoversFiles(env, input.ChangedFiles) {
			continue
		}

		if !envelopeCoversDeps(env, input.DependencyChanges, input.DependencyPaths) {
			continue
		}

		return *env, true
	}

	return PreAuthorizedEnvelope{}, false
}

func envelopePathMatcher(env *PreAuthorizedEnvelope) func(string) bool {
	if len(env.AllowedPaths) == 0 {
		return nil
	}

	return fsutil.GlobMatcher(env.AllowedPaths)
}

func envelopeCoversFiles(env *PreAuthorizedEnvelope, files []FileChange) bool {
	match := envelopePathMatcher(env)

	for i := range files {
		if !envelopeCoversFile(env, &files[i], match) {
			return false
		}
	}

	return true
}

func envelopeCoversFile(env *PreAuthorizedEnvelope, file *FileChange, match func(string) bool) bool {
	if !env.AllowNewExternalTargets && file.DependencyTargetsChanged {
		return false
	}

	if match == nil {
		return true
	}

	clean := cleanEnvelopePath(file.Path)

	return clean != "" && match(clean)
}

func envelopeCoversDeps(env *PreAuthorizedEnvelope, deps []Change, depPaths map[string][]string) bool {
	if len(env.AllowedKinds) == 0 {
		return len(deps) == 0
	}

	match := envelopePathMatcher(env)

	for i := range deps {
		if !envelopeCoversDep(env, &deps[i], depPaths, match) {
			return false
		}
	}

	return true
}

func envelopeCoversDep(env *PreAuthorizedEnvelope, dep *Change, depPaths map[string][]string, match func(string) bool) bool {
	if !slices.Contains(env.AllowedKinds, string(dep.Kind)) {
		return false
	}

	if match == nil {
		return true
	}

	return allPathsMatch(establishedDependencyPaths(dep, depPaths), match)
}

func allPathsMatch(paths []string, match func(string) bool) bool {
	if len(paths) == 0 {
		return false
	}

	for _, path := range paths {
		if !match(path) {
			return false
		}
	}

	return true
}

func cleanEnvelopePath(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}

	clean := filepath.ToSlash(filepath.Clean(trimmed))
	if clean == "." || clean == "" {
		return ""
	}

	return clean
}

func appendCleanEnvelopePath(dst []string, raw string) []string {
	if clean := cleanEnvelopePath(raw); clean != "" {
		return append(dst, clean)
	}

	return dst
}

func establishedDependencyPaths(dep *Change, depPaths map[string][]string) []string {
	var collected []string

	for _, raw := range depPaths[DependencyPathKey(dep.Kind, dep.Identity)] {
		collected = appendCleanEnvelopePath(collected, raw)
	}

	if raw, ok := strings.CutPrefix(dep.Identity, "file:"); ok {
		collected = appendCleanEnvelopePath(collected, raw)
	}

	if len(collected) == 0 {
		return nil
	}

	slices.Sort(collected)

	return slices.Compact(collected)
}

func sortedFileChanges(files []FileChange) []FileChange {
	sorted := slices.Clone(files)
	slices.SortFunc(sorted, func(left, right FileChange) int {
		return strings.Compare(left.Path, right.Path)
	})

	return sorted
}

type materialityDigestMode struct {
	tag             string
	normalizeSource bool
	includeBaseline bool
}

var (
	structuralDigestMode = materialityDigestMode{tag: "contract", normalizeSource: true}
	rawDigestMode        = materialityDigestMode{tag: "raw", includeBaseline: true}
)

func (m materialityDigestMode) digest(input *ChangeMaterialityInput) string {
	hasher := NewHasher()
	hasher.Add(m.tag, ReviewDigestV2)

	sortedFiles := sortedFileChanges(input.ChangedFiles)
	for i := range sortedFiles {
		m.addFile(hasher, &sortedFiles[i])
	}

	for i := range input.DependencyChanges {
		m.addDep(hasher, &input.DependencyChanges[i])
	}

	return hasher.Sum()
}

func (m materialityDigestMode) addFile(hasher *Hasher, file *FileChange) {
	content := file.AfterContent
	if m.normalizeSource {
		content = NormalizeStructuralSource(content)
	}

	hasher.Add("file", filepath.ToSlash(filepath.Clean(file.Path)), content)
}

func (m materialityDigestMode) addDep(hasher *Hasher, dep *Change) {
	if m.includeBaseline {
		hasher.Add("dep", string(dep.Op), string(dep.Kind), dep.Identity, dep.BaselineDigest, dep.CurrentDigest)

		return
	}

	hasher.Add("dep", string(dep.Op), string(dep.Kind), dep.Identity, dep.CurrentDigest)
}

func tierRank(tier MaterialityTier) int {
	switch tier {
	case Tier1Mandatory:
		return tierRankMandatory
	case Tier2Recommended:
		return tierRankRecommended
	case Tier3NoImpact:
		return tierRankNoImpact
	default:
		return 0
	}
}

func actionForTier(tier MaterialityTier) ReviewCurrencyAction {
	switch tier {
	case Tier1Mandatory:
		return CurrencyReviewRequired
	case Tier2Recommended:
		return CurrencyReviewRecommended
	case Tier3NoImpact:
		return CurrencyCurrent
	default:
		return CurrencyCurrent
	}
}
