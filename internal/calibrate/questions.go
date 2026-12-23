package calibrate

import (
	"fmt"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/digest"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/summarize"
)

const (
	defaultMaxQuestions = 10
	maxConsistencyPairs = 1
)

// BuildPlan translates a risk-ranked Summary into a bounded set of Predict-Then-Reveal
// calibration questions plus logical consistency check pairs.
func BuildPlan(summary *summarize.Summary, maxQuestions int) *Plan {
	if maxQuestions <= 0 {
		maxQuestions = defaultMaxQuestions
	}

	plan := &Plan{
		SchemaVersion: PlanSchemaVersion,
		Questions:     []Question{},
	}

	if summary == nil || len(summary.Strata) == 0 {
		plan.Digest = computePlanDigest(plan)

		return plan
	}

	candidates, seq := collectCandidateQuestions(summary.Strata)
	plan.TotalCandidates = len(candidates)

	candidates = capPrimaryQuestions(candidates, maxQuestions)

	if pair, ok := buildConsistencyQuestion(candidates, seq); ok && len(candidates) < maxQuestions {
		candidates = append(candidates, pair)
	}

	plan.Questions = candidates
	plan.Digest = computePlanDigest(plan)

	return plan
}

func collectCandidateQuestions(strata []summarize.Stratum) (candidates []Question, nextSeq int) {
	candidates = make([]Question, 0, len(strata)+maxConsistencyPairs)
	seenKey := make(map[string]bool, len(strata))
	nextSeq = 1

	for i := range strata {
		question, key, ok := questionForStratum(&strata[i], nextSeq)
		if !ok || seenKey[key] {
			continue
		}

		seenKey[key] = true

		candidates = append(candidates, question)
		nextSeq++
	}

	return candidates, nextSeq
}

func capPrimaryQuestions(candidates []Question, maxQuestions int) []Question {
	// Reserve one slot for a consistency check pair if we have boundary questions.
	primaryLimit := maxQuestions
	if primaryLimit > 2 {
		primaryLimit--
	}

	if len(candidates) > primaryLimit {
		return candidates[:primaryLimit]
	}

	return candidates
}

func questionForStratum(stratum *summarize.Stratum, seq int) (Question, string, bool) {
	qid := fmt.Sprintf("Q-%02d", seq)

	switch stratum.Kind {
	case summarize.StratumCycle:
		return cycleQuestion(stratum, qid)
	case summarize.StratumAPIBoundary:
		return apiBoundaryQuestion(stratum, qid)
	case summarize.StratumGitOutlier, summarize.StratumDataAccess, summarize.StratumCrossModule:
		return boundaryForbidQuestion(stratum, qid)
	default:
		return Question{}, "", false
	}
}

func cycleQuestion(stratum *summarize.Stratum, qid string) (Question, string, bool) {
	if len(stratum.Modules) < 2 {
		return Question{}, "", false
	}

	key := "cycle:" + strings.Join(stratum.Modules, ",")

	return Question{
		ID:             qid,
		Kind:           QuestionCycle,
		Prompt:         fmt.Sprintf("Should dependency cycles across [%s] be forbidden?", strings.Join(stratum.Modules, ", ")),
		ObservedReveal: stratum.Detail,
		Subjects:       stratum.Modules,
		EdgeKinds:      edgeKindsForStratum(stratum),
		Examples:       stratum.Examples,
		InfoGain:       stratum.RiskScore,
		Options: []Option{
			{Key: "A", Label: "Forbid cycles across these modules (enforce acyclic)", RuleIntent: IntentAcyclic},
			{Key: "B", Label: "Allow bidirectional dependencies here", RuleIntent: IntentAllowDeclared},
		},
	}, key, true
}

func apiBoundaryQuestion(stratum *summarize.Stratum, qid string) (Question, string, bool) {
	if stratum.To == "" {
		return Question{}, "", false
	}

	key := "api:" + stratum.To

	return Question{
		ID:             qid,
		Kind:           QuestionAPIBoundary,
		Prompt:         fmt.Sprintf("Must other modules access %q exclusively through its public API (forbidding internal imports)?", stratum.To),
		ObservedReveal: stratum.Detail,
		Subjects:       stratum.Modules,
		Targets:        []string{stratum.To},
		EdgeKinds:      edgeKindsForStratum(stratum),
		Examples:       stratum.Examples,
		InfoGain:       stratum.RiskScore,
		Options: []Option{
			{Key: "A", Label: "Enforce public API boundary (publicApiOnly)", RuleIntent: IntentPublicAPIOnly},
			{Key: "B", Label: "Allow direct internal imports into " + stratum.To, RuleIntent: IntentAllowDeclared},
		},
	}, key, true
}

func boundaryForbidQuestion(stratum *summarize.Stratum, qid string) (Question, string, bool) {
	if stratum.From == "" || stratum.To == "" {
		return Question{}, "", false
	}

	key := "edge:" + stratum.From + "->" + stratum.To

	return Question{
		ID:             qid,
		Kind:           QuestionBoundaryForbid,
		Prompt:         fmt.Sprintf("Is %q allowed to depend directly on %q?", stratum.From, stratum.To),
		ObservedReveal: stratum.Detail,
		Subjects:       []string{stratum.From},
		Targets:        []string{stratum.To},
		EdgeKinds:      edgeKindsForStratum(stratum),
		Examples:       stratum.Examples,
		InfoGain:       stratum.RiskScore,
		Options: []Option{
			{Key: "A", Label: "No — forbid direct dependencies (block immediately)", RuleIntent: IntentForbid},
			{Key: "B", Label: "No — forbid as warning until existing debt is baselined (concordia baseline update --accept)", RuleIntent: IntentForbidBaseline},
			{Key: "C", Label: "Yes — intended architectural dependency", RuleIntent: IntentAllowDeclared},
		},
	}, key, true
}

func edgeKindsForStratum(stratum *summarize.Stratum) []string {
	out := collectExampleEdgeKinds(stratum.Examples)
	if len(out) > 0 {
		slices.SortFunc(out, canonjson.CompareUTF16)

		return out
	}

	if stratum.Kind == summarize.StratumDataAccess {
		return defaultDataAccessEdgeKinds()
	}

	return nil
}

func collectExampleEdgeKinds(examples []summarize.ExampleEdge) []string {
	seen := make(map[string]struct{}, len(examples))
	out := make([]string, 0, len(examples))

	for i := range examples {
		kind := strings.TrimSpace(examples[i].Kind)
		if kind == "" {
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

func defaultDataAccessEdgeKinds() []string {
	return []string{
		string(observation.KindReferencesConfiguration),
		string(observation.KindReferencesSecret),
		string(observation.KindReferencesStorage),
	}
}

func buildConsistencyQuestion(questions []Question, seq int) (Question, bool) {
	for i := range questions {
		question := &questions[i]
		if !isConsistencyEligible(question) {
			continue
		}

		return newConsistencyQuestion(question, seq), true
	}

	return Question{}, false
}

func isConsistencyEligible(question *Question) bool {
	if question.Kind != QuestionBoundaryForbid {
		return false
	}

	return len(question.Subjects) > 0 && len(question.Targets) > 0
}

func newConsistencyQuestion(question *Question, seq int) Question {
	src := question.Subjects[0]
	dst := question.Targets[0]

	return Question{
		ID:             fmt.Sprintf("Q-%02d", seq),
		Kind:           QuestionConsistencyCheck,
		PairedWith:     question.ID,
		Prompt:         fmt.Sprintf("Consistency check: If an engineer adds a new import from %q to %q in a PR, should CI reject it?", src, dst),
		ObservedReveal: "Logical consistency verification paired with " + question.ID,
		Subjects:       question.Subjects,
		Targets:        question.Targets,
		InfoGain:       question.InfoGain - 1,
		Options: []Option{
			{Key: "A", Label: "Yes — CI should reject new imports from " + src + " to " + dst, RuleIntent: IntentConfirmForbidden},
			{Key: "B", Label: "No — CI should permit imports from " + src + " to " + dst, RuleIntent: IntentConfirmPermitted},
		},
	}
}

// ComputePlanDigest returns the canonical SHA-256 digest of plan excluding its Digest field.
func ComputePlanDigest(plan *Plan) string {
	return computePlanDigest(plan)
}

func computePlanDigest(plan *Plan) string {
	if plan == nil {
		return ""
	}

	copyPlan := *plan
	copyPlan.Digest = ""

	raw, err := canonjson.Marshal(&copyPlan)
	if err != nil {
		return ""
	}

	return digest.OfBytes(raw)
}

// FormatPlanPretty renders a Predict-Then-Reveal prompt sheet without leaking ObservedReveal answers.
func FormatPlanPretty(plan *Plan) string {
	var buf strings.Builder

	fmt.Fprintf(&buf, "Concordia Calibration Plan (v%s) — %d question(s) [digest %s]\n",
		plan.SchemaVersion, len(plan.Questions), plan.Digest)
	buf.WriteString("Answer each question based on INTENDED architecture before checking observed codebase status.\n\n")

	for i := range plan.Questions {
		q := &plan.Questions[i]
		fmt.Fprintf(&buf, "%s [%s]: %s\n", q.ID, q.Kind, q.Prompt)

		for _, opt := range q.Options {
			fmt.Fprintf(&buf, "  %s) %s\n", opt.Key, opt.Label)
		}

		buf.WriteString("\n")
	}

	return buf.String()
}
