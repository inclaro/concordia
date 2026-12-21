package calibrate

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/edgekind"
	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/summarize"
	"github.com/inclaro/concordia/internal/workspace"
)

const (
	defaultPackID        = "calibrated-architecture"
	defaultPackVersion   = "1.0.0"
	defaultAttestationID = "ATT-001"
	defaultRuleSeverity  = "error"
	yamlIndentSpaces     = 2
)

// ErrUnknownQuestion indicates an answer refers to a question ID not present in the Plan.
var ErrUnknownQuestion = errors.New("unknown calibration question")

// ErrInvalidChoice indicates an answer choice key is not among the question's options.
var ErrInvalidChoice = errors.New("invalid calibration choice")

// ErrUnsupportedPlanVersion indicates a Plan has a missing or unsupported schemaVersion.
var ErrUnsupportedPlanVersion = errors.New("unsupported calibration plan schema version")

// ErrInvalidPlanDigest indicates a Plan has a missing or mismatched digest.
var ErrInvalidPlanDigest = errors.New("invalid calibration plan digest")

// ErrInvalidQuestionKind indicates a Question has an unknown QuestionKind.
var ErrInvalidQuestionKind = errors.New("unknown calibration question kind")

// ErrInvalidRuleIntent indicates an Option has a RuleIntent disallowed for its QuestionKind.
var ErrInvalidRuleIntent = errors.New("invalid calibration rule intent")

type compiledPolicyPack struct {
	APIVersion string         `yaml:"apiVersion"`
	Kind       string         `yaml:"kind"`
	Metadata   policyMetadata `yaml:"metadata"`
	Rules      []compiledRule `yaml:"rules"`
}

type policyMetadata struct {
	ID      string `yaml:"id"`
	Version string `yaml:"version"`
}

type compiledRule struct {
	Subject       *ruleSelector `yaml:"subject,omitempty"`
	Forbid        *forbidClause `yaml:"forbid,omitempty"`
	Require       *acyclicSpec  `yaml:"require,omitempty"`
	PublicAPIOnly *publicAPIObj `yaml:"publicApiOnly,omitempty"`
	ID            string        `yaml:"id"`
	Name          string        `yaml:"name"`
	Severity      string        `yaml:"severity"`
	Rationale     string        `yaml:"rationale,omitempty"`
}

type ruleSelector struct {
	CalmNodes []string `yaml:"calmNodes"`
}

type forbidClause struct {
	Target ruleSelector `yaml:"target"`
	Edges  []string     `yaml:"edges"`
}

type acyclicSpec struct {
	GraphProperty string   `yaml:"graphProperty"`
	CollapseBy    string   `yaml:"collapseBy"`
	Edges         []string `yaml:"edges"`
}

type publicAPISourceRoots struct {
	SourceRoots []string `yaml:"sourceRoots"`
}

type publicAPIObj struct {
	Target ruleSelector         `yaml:"target"`
	API    publicAPISourceRoots `yaml:"api"`
	Edges  []string             `yaml:"edges"`
}

type compiledAnswerSet struct {
	intentByQuestion map[string]string
	attested         []AttestedAnswer
	rules            []compiledRule
	ruleIDs          []string
	baselinePending  []string
	skippedWarnings  []string
	ruleSeq          int
}

type answerCompiler struct {
	questionByID map[string]*Question
	opts         *CompileOptions
	res          *compiledAnswerSet
}

type ruleMeta struct {
	id        string
	intent    string
	rationale string
}

type apiSourcePath struct {
	value string
}

// Compile validates architect answers against plan, runs consistency checks, and
// deterministically emits a Concordia PolicyPack YAML and ScenarioAttestation YAML.
func Compile(plan *Plan, answers []Answer, opts *CompileOptions) (*CompiledOutput, error) {
	if plan == nil {
		return nil, errors.New("calibration plan is nil")
	}

	if err := validatePlan(plan); err != nil {
		return nil, err
	}

	opts = normalizeCompileOptions(opts)

	result, err := compileAnswers(plan, answers, opts)
	if err != nil {
		return nil, err
	}

	warnings := result.skippedWarnings
	warnings = append(warnings, checkConsistency(plan.Questions, result.intentByQuestion)...)
	vigilanceResult, vigWarnings := evaluatePlanVigilance(plan, result.intentByQuestion)
	warnings = append(warnings, vigWarnings...)

	att := ScenarioAttestation{
		APIVersion:           AttestationAPIVersion,
		Kind:                 AttestationKind,
		ID:                   opts.AttestationID,
		RatifiedBy:           opts.RatifiedBy,
		CreatedAt:            opts.CreatedAt,
		PlanDigest:           plan.Digest,
		ProofDigest:          opts.ProofDigest,
		Vigilance:            vigilanceResult,
		Answers:              result.attested,
		ConsistencyWarnings:  warnings,
		GeneratedRules:       result.ruleIDs,
		BaselinePendingRules: result.baselinePending,
	}

	pack := compiledPolicyPack{
		APIVersion: AttestationAPIVersion,
		Kind:       "PolicyPack",
		Metadata:   policyMetadata{ID: opts.PackID, Version: defaultPackVersion},
		Rules:      result.rules,
	}

	policyYAML, err := encodeYAML(pack)
	if err != nil {
		return nil, fmt.Errorf("encode policy pack: %w", err)
	}

	attYAML, err := encodeYAML(att)
	if err != nil {
		return nil, fmt.Errorf("encode attestation: %w", err)
	}

	return &CompiledOutput{
		Attestation:     att,
		PolicyYAML:      policyYAML,
		AttestationYAML: attYAML,
	}, nil
}

func normalizeCompileOptions(opts *CompileOptions) *CompileOptions {
	if opts == nil {
		return &CompileOptions{
			PackID:        defaultPackID,
			AttestationID: defaultAttestationID,
		}
	}

	copied := *opts
	if copied.PackID == "" {
		copied.PackID = defaultPackID
	}

	if copied.AttestationID == "" {
		copied.AttestationID = defaultAttestationID
	}

	return &copied
}

func compileAnswers(plan *Plan, answers []Answer, opts *CompileOptions) (*compiledAnswerSet, error) {
	compiler := &answerCompiler{
		questionByID: indexQuestions(plan),
		opts:         opts,
		res: &compiledAnswerSet{
			intentByQuestion: make(map[string]string, len(answers)),
			attested:         make([]AttestedAnswer, 0, len(answers)),
			rules:            []compiledRule{},
			ruleIDs:          []string{},
			baselinePending:  []string{},
			skippedWarnings:  []string{},
			ruleSeq:          1,
		},
	}

	for _, ans := range answers {
		if err := compiler.compileAnswer(ans); err != nil {
			return nil, err
		}
	}

	return compiler.res, nil
}

func (c *answerCompiler) compileAnswer(ans Answer) error {
	question := c.questionByID[ans.QuestionID]
	if question == nil {
		return fmt.Errorf("%w: %s", ErrUnknownQuestion, ans.QuestionID)
	}

	opt, ok := findOption(question.Options, ans.Choice)
	if !ok {
		return fmt.Errorf("%w %q for %s", ErrInvalidChoice, ans.Choice, ans.QuestionID)
	}

	c.recordAttested(question, opt, ans)
	c.emitRuleOrWarning(question, opt, ans)

	return nil
}

func (c *answerCompiler) recordAttested(question *Question, opt Option, ans Answer) {
	c.res.intentByQuestion[question.ID] = opt.RuleIntent
	c.res.attested = append(c.res.attested, AttestedAnswer{
		QuestionID:     question.ID,
		Kind:           question.Kind,
		Prompt:         question.Prompt,
		Choice:         opt.Key,
		RuleIntent:     opt.RuleIntent,
		ObservedReveal: question.ObservedReveal,
		Rationale:      ans.Rationale,
	})
}

func (c *answerCompiler) emitRuleOrWarning(question *Question, opt Option, ans Answer) {
	if !ruleIntentEmitsRule(opt.RuleIntent) {
		return
	}

	if unresolved := unresolvedCALMIDs(question, c.opts.KnownCALMNodes); len(unresolved) > 0 {
		c.res.skippedWarnings = append(c.res.skippedWarnings, fmt.Sprintf(
			"question %s skipped rule emission: unresolved non-CALM module(s) [%s]; bind them to CALM nodes first",
			question.ID, strings.Join(unresolved, ", "),
		))

		return
	}

	rule, generated := compileQuestionRule(question, c.newRuleMeta(question, opt, ans), c.opts.NodeSourceRoots)
	if !generated {
		return
	}

	c.res.rules = append(c.res.rules, rule)
	c.res.ruleIDs = append(c.res.ruleIDs, rule.ID)

	if opt.RuleIntent == IntentForbidBaseline {
		c.res.baselinePending = append(c.res.baselinePending, rule.ID)
	}

	c.res.ruleSeq++
}

func (c *answerCompiler) newRuleMeta(question *Question, opt Option, ans Answer) ruleMeta {
	rationale := ans.Rationale
	if rationale == "" {
		rationale = "Ratified via calibration question " + question.ID
	}

	return ruleMeta{
		id:        fmt.Sprintf("CAL-%03d", c.res.ruleSeq),
		intent:    opt.RuleIntent,
		rationale: rationale,
	}
}

func validatePlan(plan *Plan) error {
	if plan.SchemaVersion != PlanSchemaVersion {
		return fmt.Errorf("%w %q (want %q)", ErrUnsupportedPlanVersion, plan.SchemaVersion, PlanSchemaVersion)
	}

	if plan.Digest == "" {
		return fmt.Errorf("%w: digest is required", ErrInvalidPlanDigest)
	}

	expectedDigest := computePlanDigest(plan)
	if expectedDigest == "" || plan.Digest != expectedDigest {
		return fmt.Errorf("%w: got %q, want %q", ErrInvalidPlanDigest, plan.Digest, expectedDigest)
	}

	for i := range plan.Questions {
		if err := validateQuestion(&plan.Questions[i]); err != nil {
			return err
		}
	}

	return nil
}

func validateQuestion(question *Question) error {
	allowed, ok := allowedRuleIntents(question.Kind)
	if !ok {
		return fmt.Errorf("%w %q on question %s", ErrInvalidQuestionKind, question.Kind, question.ID)
	}

	for _, opt := range question.Options {
		if !slices.Contains(allowed, opt.RuleIntent) {
			return fmt.Errorf(
				"%w %q on question %s (kind %s, option %s)",
				ErrInvalidRuleIntent, opt.RuleIntent, question.ID, question.Kind, opt.Key,
			)
		}
	}

	return nil
}

func allowedRuleIntents(kind QuestionKind) ([]string, bool) {
	switch kind {
	case QuestionCycle:
		return []string{IntentAcyclic, IntentAllowDeclared}, true
	case QuestionAPIBoundary:
		return []string{IntentPublicAPIOnly, IntentAllowDeclared}, true
	case QuestionBoundaryForbid:
		return []string{IntentForbid, IntentForbidBaseline, IntentAllowDeclared}, true
	case QuestionConsistencyCheck:
		return []string{IntentConfirmForbidden, IntentConfirmPermitted}, true
	case QuestionVigilanceProbe:
		return []string{IntentVigilanceReject, IntentVigilanceApprove}, true
	default:
		return nil, false
	}
}

func findOption(options []Option, choice string) (Option, bool) {
	trimmed := strings.TrimSpace(choice)
	for _, opt := range options {
		if strings.EqualFold(opt.Key, trimmed) {
			return opt, true
		}
	}

	return Option{}, false
}

func defaultRuleEdges() []string {
	return []string{"IMPORTS", "CALLS"}
}

func compileQuestionRule(question *Question, meta ruleMeta, nodeSourceRoots map[string][]string) (compiledRule, bool) {
	switch meta.intent {
	case IntentForbid, IntentForbidBaseline:
		return buildForbidRule(question, meta)
	case IntentAcyclic:
		return buildAcyclicRule(question, meta)
	case IntentPublicAPIOnly:
		return buildPublicAPIRule(question, meta, nodeSourceRoots)
	default:
		return compiledRule{}, false
	}
}

func buildForbidRule(question *Question, meta ruleMeta) (compiledRule, bool) {
	if len(question.Subjects) == 0 || len(question.Targets) == 0 {
		return compiledRule{}, false
	}

	severity := defaultRuleSeverity
	if meta.intent == IntentForbidBaseline {
		severity = "warning"
	}

	return compiledRule{
		ID:        meta.id,
		Name:      fmt.Sprintf("%s must not depend on %s", strings.Join(question.Subjects, ","), strings.Join(question.Targets, ",")),
		Severity:  severity,
		Rationale: meta.rationale,
		Subject:   &ruleSelector{CalmNodes: question.Subjects},
		Forbid:    &forbidClause{Target: ruleSelector{CalmNodes: question.Targets}, Edges: resolveRuleEdgeKinds(question)},
	}, true
}

func buildAcyclicRule(question *Question, meta ruleMeta) (compiledRule, bool) {
	if len(question.Subjects) < 2 {
		return compiledRule{}, false
	}

	return compiledRule{
		ID:        meta.id,
		Name:      fmt.Sprintf("Modules [%s] must remain acyclic", strings.Join(question.Subjects, ", ")),
		Severity:  defaultRuleSeverity,
		Rationale: meta.rationale,
		Subject:   &ruleSelector{CalmNodes: question.Subjects},
		Require:   &acyclicSpec{GraphProperty: "acyclic", CollapseBy: "architectureBinding", Edges: defaultRuleEdges()},
	}, true
}

func buildPublicAPIRule(question *Question, meta ruleMeta, nodeSourceRoots map[string][]string) (compiledRule, bool) {
	if len(question.Targets) == 0 {
		return compiledRule{}, false
	}

	target := question.Targets[0]

	return compiledRule{
		ID:        meta.id,
		Name:      fmt.Sprintf("Access %s only through its public API", target),
		Severity:  defaultRuleSeverity,
		Rationale: meta.rationale,
		Subject:   &ruleSelector{CalmNodes: question.Subjects},
		PublicAPIOnly: &publicAPIObj{
			Target: ruleSelector{CalmNodes: question.Targets},
			API:    publicAPISourceRoots{SourceRoots: resolvePublicAPISourceRoots(question, nodeSourceRoots)},
			Edges:  defaultRuleEdges(),
		},
	}, true
}

func resolveRuleEdgeKinds(question *Question) []string {
	out := dedupeValidEdgeKinds(candidateEdgeKinds(question))
	if len(out) == 0 {
		return defaultRuleEdges()
	}

	return out
}

func candidateEdgeKinds(question *Question) []string {
	if len(question.EdgeKinds) > 0 {
		return question.EdgeKinds
	}

	candidates := make([]string, 0, len(question.Examples))
	for i := range question.Examples {
		if kind := strings.TrimSpace(question.Examples[i].Kind); kind != "" {
			candidates = append(candidates, kind)
		}
	}

	return candidates
}

func dedupeValidEdgeKinds(candidates []string) []string {
	seen := make(map[string]struct{}, len(candidates))
	out := make([]string, 0, len(candidates))

	for _, raw := range candidates {
		kind := strings.TrimSpace(raw)
		if kind == "" {
			continue
		}

		if _, ok := edgekind.Resolve(kind); !ok {
			continue
		}

		if _, dup := seen[kind]; dup {
			continue
		}

		seen[kind] = struct{}{}
		out = append(out, kind)
	}

	return out
}

func resolvePublicAPISourceRoots(question *Question, nodeSourceRoots map[string][]string) []string {
	target := question.Targets[0]

	out := sourceRootAPIGlobs(nodeSourceRoots[target])
	if len(out) == 0 {
		out = examplePathAPIGlobs(question.Examples)
	}

	if len(out) == 0 {
		return []string{target + "/api/**", target + "/public/**"}
	}

	slices.SortFunc(out, canonjson.CompareUTF16)

	return out
}

func sourceRootAPIGlobs(roots []string) []string {
	seen := map[string]struct{}{}
	out := []string{}

	for _, root := range roots {
		out = appendUniqueStrings(out, seen, apiSourcePath{value: root}.fromSourceRoot())
	}

	return out
}

func examplePathAPIGlobs(examples []summarize.ExampleEdge) []string {
	seen := map[string]struct{}{}
	out := []string{}

	for i := range examples {
		out = appendUniqueStrings(out, seen, apiSourcePath{value: examples[i].ToPath}.fromExample())
	}

	return out
}

func appendUniqueStrings(dst []string, seen map[string]struct{}, items []string) []string {
	for _, item := range items {
		if _, dup := seen[item]; dup {
			continue
		}

		seen[item] = struct{}{}
		dst = append(dst, item)
	}

	return dst
}

func (p apiSourcePath) fromSourceRoot() []string {
	clean := strings.TrimPrefix(fsutil.ToPosix(strings.TrimSpace(p.value)), "./")
	if clean == "" {
		return nil
	}

	if _, rel := workspace.SplitProjectPath(clean); rel != clean {
		clean = rel
	}

	return apiSourcePath{value: clean}.trimGlobSuffix().globs()
}

func (p apiSourcePath) trimGlobSuffix() apiSourcePath {
	clean := p.value

	for {
		trimmed := strings.TrimSuffix(clean, "/**")
		trimmed = strings.TrimSuffix(trimmed, "/*")
		trimmed = strings.TrimSuffix(trimmed, "/")

		if trimmed == clean {
			return apiSourcePath{value: clean}
		}

		clean = trimmed
	}
}

func (p apiSourcePath) fromExample() []string {
	clean := strings.TrimPrefix(path.Clean(fsutil.ToPosix(strings.TrimSpace(p.value))), "./")
	if clean == "" || clean == "." {
		return nil
	}

	normalized := apiSourcePath{value: clean}
	if base, ok := normalized.boundaryBase(); ok {
		return base.globs()
	}

	return normalized.fallbackBase().globs()
}

func (p apiSourcePath) boundaryBase() (apiSourcePath, bool) {
	parts := strings.Split(p.value, "/")
	for idx := len(parts) - 2; idx >= 0; idx-- {
		if isAPIBoundarySegment(parts[idx]) {
			return apiSourcePath{value: strings.Join(parts[:idx], "/")}, true
		}
	}

	return apiSourcePath{}, false
}

func isAPIBoundarySegment(segment string) bool {
	switch strings.ToLower(segment) {
	case "api", "public", "internal", "private", "impl":
		return true
	default:
		return false
	}
}

func (p apiSourcePath) fallbackBase() apiSourcePath {
	if mod := summarize.InferModuleFromPath(p.value); mod != "" && mod != "root" {
		return apiSourcePath{value: mod}
	}

	if dir := path.Dir(p.value); dir != "." && dir != "" {
		return apiSourcePath{value: dir}
	}

	return apiSourcePath{}
}

func (p apiSourcePath) globs() []string {
	if p.isRoot() {
		return []string{"api/**", "public/**"}
	}

	if p.isPublicAPI() {
		return []string{p.value + "/**"}
	}

	return []string{p.value + "/api/**", p.value + "/public/**"}
}

func (p apiSourcePath) isRoot() bool {
	return slices.Contains([]string{"", ".", "*", "**"}, p.value)
}

func (p apiSourcePath) isPublicAPI() bool {
	lower := strings.ToLower(p.value)
	if lower == "api" || lower == "public" {
		return true
	}

	return strings.HasSuffix(lower, "/api") || strings.HasSuffix(lower, "/public")
}

func ruleIntentEmitsRule(ruleIntent string) bool {
	switch ruleIntent {
	case IntentForbid, IntentForbidBaseline, IntentAcyclic, IntentPublicAPIOnly:
		return true
	default:
		return false
	}
}

func unresolvedCALMIDs(question *Question, known map[string]struct{}) []string {
	if len(known) == 0 {
		return nil
	}

	seen := map[string]struct{}{}
	unresolved := []string{}

	for _, id := range slices.Concat(question.Subjects, question.Targets) {
		if _, ok := known[id]; ok {
			continue
		}

		if _, dup := seen[id]; dup {
			continue
		}

		seen[id] = struct{}{}
		unresolved = append(unresolved, id)
	}

	return unresolved
}

func checkConsistency(questions []Question, intents map[string]string) []string {
	var warnings []string

	for i := range questions {
		if warning, ok := consistencyWarning(&questions[i], intents); ok {
			warnings = append(warnings, warning)
		}
	}

	return warnings
}

func consistencyWarning(question *Question, intents map[string]string) (string, bool) {
	if question.Kind != QuestionConsistencyCheck || question.PairedWith == "" {
		return "", false
	}

	primary, hasPrimary := intents[question.PairedWith]
	check, hasCheck := intents[question.ID]

	if !hasPrimary || !hasCheck {
		return "", false
	}

	primaryForbids := primary == IntentForbid || primary == IntentForbidBaseline
	checkForbids := check == IntentConfirmForbidden

	if primaryForbids == checkForbids {
		return "", false
	}

	return fmt.Sprintf(
		"inconsistent answers between %s (%s) and %s (%s): review before ratifying",
		question.PairedWith, primary, question.ID, check,
	), true
}

func encodeYAML(val any) (string, error) {
	var buf bytes.Buffer

	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(yamlIndentSpaces)

	if err := enc.Encode(val); err != nil {
		return "", err
	}

	return buf.String(), nil
}
