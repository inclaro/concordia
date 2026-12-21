package calibrate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/conformance/core"
	"github.com/inclaro/concordia/internal/edgekind"
	"github.com/inclaro/concordia/internal/exceptions"
	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/summarize"
)

type calmRelPair struct{ src, dst string }

type patchTargets struct {
	touchedNodes map[string]bool
	allowedSet   map[calmRelPair]bool
	forbiddenSet map[calmRelPair]bool
	allowedPairs []calmRelPair
}

type baselineWriter struct {
	doc     *exceptions.Baseline
	seenFP  map[string]bool
	att     *ScenarioAttestation
	owner   string
	now     string
	ruleSeq int
	added   int
}

type baselineEntryMeta struct {
	ruleID string
	owner  string
	reason string
	now    string
}

type questionBaselineBuilder struct {
	seen         map[string]struct{}
	meta         *baselineEntryMeta
	defaultKinds []string
	entries      []exceptions.BaselineEntry
}

// PatchCALM applies ratified answers to a CALM architecture JSON document:
// every node or relationship referenced by a ratified answer is annotated with
// concordia.provenance (human-ratified, ratifiedBy, attestationRef), and
// IntentAllowDeclared answers append missing `connects` relationships.
func PatchCALM(calmRaw []byte, plan *Plan, answers []Answer, att *ScenarioAttestation) (patched []byte, changes int, err error) {
	if plan == nil || att == nil {
		return nil, 0, errors.New("plan and attestation are required")
	}

	var doc map[string]any
	if err = json.Unmarshal(calmRaw, &doc); err != nil {
		return nil, 0, fmt.Errorf("decode CALM document: %w", err)
	}

	if doc == nil {
		doc = map[string]any{}
	}

	touchedNodes, allowedSet, allowedPairs := collectPatchTargets(plan, answers)
	prov := buildCALMProvenance(att)

	changes = patchNodes(doc, touchedNodes, prov)
	rawRels, existingConnects, relChanges := patchRelationships(doc, allowedSet, prov)
	changes += relChanges

	rawRels, addedRels := appendAllowedConnects(rawRels, existingConnects, allowedPairs, prov)
	changes += addedRels

	if len(rawRels) > 0 {
		doc["relationships"] = rawRels
	}

	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, 0, fmt.Errorf("encode patched CALM document: %w", err)
	}

	return append(encoded, '\n'), changes, nil
}

func collectPatchTargets(plan *Plan, answers []Answer) (touchedNodes map[string]bool, allowedSet map[calmRelPair]bool, allowedPairs []calmRelPair) {
	questionByID := indexQuestions(plan)
	targets := &patchTargets{
		touchedNodes: map[string]bool{},
		allowedSet:   map[calmRelPair]bool{},
		forbiddenSet: map[calmRelPair]bool{},
	}

	for _, ans := range answers {
		question := questionByID[ans.QuestionID]
		if question == nil {
			continue
		}

		opt, ok := findOption(question.Options, ans.Choice)
		if !ok {
			continue
		}

		targets.recordAnswer(question, opt)
	}

	targets.excludeForbidden()

	return targets.touchedNodes, targets.allowedSet, targets.allowedPairs
}

func (pt *patchTargets) recordAnswer(question *Question, opt Option) {
	for _, id := range question.Subjects {
		pt.touchedNodes[id] = true
	}

	for _, id := range question.Targets {
		pt.touchedNodes[id] = true
	}

	switch opt.RuleIntent {
	case IntentAllowDeclared:
		pt.allowedPairs = appendUniquePairs(pt.allowedPairs, pt.allowedSet, question.Subjects, question.Targets)
	case IntentForbid, IntentForbidBaseline:
		markForbiddenPairs(pt.forbiddenSet, question.Subjects, question.Targets)
	}
}

func (pt *patchTargets) excludeForbidden() {
	if len(pt.forbiddenSet) == 0 {
		return
	}

	filtered := make([]calmRelPair, 0, len(pt.allowedPairs))
	for _, pair := range pt.allowedPairs {
		if pt.forbiddenSet[pair] {
			delete(pt.allowedSet, pair)

			continue
		}

		filtered = append(filtered, pair)
	}

	pt.allowedPairs = filtered
}

func appendUniquePairs(dstList []calmRelPair, seen map[calmRelPair]bool, subjects, targets []string) []calmRelPair {
	for _, src := range subjects {
		for _, dst := range targets {
			if src == dst {
				continue
			}

			pair := calmRelPair{src: src, dst: dst}
			if seen[pair] {
				continue
			}

			seen[pair] = true
			dstList = append(dstList, pair)
		}
	}

	return dstList
}

func markForbiddenPairs(forbidden map[calmRelPair]bool, subjects, targets []string) {
	for _, src := range subjects {
		for _, dst := range targets {
			if src != dst {
				forbidden[calmRelPair{src: src, dst: dst}] = true
			}
		}
	}
}

func buildCALMProvenance(att *ScenarioAttestation) map[string]any {
	prov := map[string]any{
		"origin":         intent.OriginHumanRatified,
		"attestationRef": att.ID,
	}
	if att.RatifiedBy != "" {
		prov["ratifiedBy"] = att.RatifiedBy
	}

	return prov
}

func patchNodes(doc map[string]any, touched map[string]bool, prov map[string]any) int {
	rawNodes, _ := doc["nodes"].([]any)
	changes := 0

	for _, item := range rawNodes {
		nodeMap, ok := item.(map[string]any)
		if !ok {
			continue
		}

		id, _ := nodeMap["unique-id"].(string)
		if touched[id] {
			setConcordiaProvenance(nodeMap, prov)

			changes++
		}
	}

	return changes
}

func patchRelationships(doc map[string]any, allowedPairs map[calmRelPair]bool, prov map[string]any) (rels []any, existing map[calmRelPair]int, changes int) {
	rawRels, _ := doc["relationships"].([]any)
	existing = map[calmRelPair]int{}

	for idx, item := range rawRels {
		relMap, ok := item.(map[string]any)
		if !ok {
			continue
		}

		src, dst, isConn := connectsPair(relMap)
		if !isConn {
			continue
		}

		pair := calmRelPair{src: src, dst: dst}
		existing[pair] = idx

		if !allowedPairs[pair] {
			continue
		}

		setConcordiaProvenance(relMap, prov)

		changes++
	}

	return rawRels, existing, changes
}

func appendAllowedConnects(rawRels []any, existing map[calmRelPair]int, allowed []calmRelPair, prov map[string]any) (updated []any, added int) {
	for _, pair := range allowed {
		if _, exists := existing[pair]; exists {
			continue
		}

		newRel := map[string]any{
			"unique-id": fmt.Sprintf("cal-rel-%s-to-%s", pair.src, pair.dst),
			"relationship-type": map[string]any{
				"connects": map[string]any{
					"source":      map[string]any{"node": pair.src},
					"destination": map[string]any{"node": pair.dst},
				},
			},
			"concordia": map[string]any{
				"provenance": cloneStringAnyMap(prov),
			},
		}
		rawRels = append(rawRels, newRel)
		existing[pair] = len(rawRels) - 1
		added++
	}

	return rawRels, added
}

// BaselineWriteInput holds the inputs to WriteBaselineEntries.
type BaselineWriteInput struct {
	Plan        *Plan
	Attestation *ScenarioAttestation
	Now         string
	Existing    []byte
	Answers     []Answer
}

func (in *BaselineWriteInput) valid() bool {
	return in != nil && in.Plan != nil && in.Attestation != nil
}

// WriteBaselineEntries creates or merges baseline entries for every IntentForbidBaseline
// answer into a valid Concordia baseline JSON document.
func WriteBaselineEntries(input *BaselineWriteInput) (encodedOut []byte, added int, err error) {
	if !input.valid() {
		return nil, 0, errors.New("plan and attestation are required")
	}

	doc, err := loadOrInitBaseline(input.Existing, input.Attestation)
	if err != nil {
		return nil, 0, err
	}

	writer := newBaselineWriter(&doc, input.Attestation, input.Now)
	added = writer.applyAnswers(input.Plan, input.Answers)

	slices.SortStableFunc(doc.Findings, func(a, b exceptions.BaselineEntry) int {
		return canonjson.CompareUTF16(a.Fingerprint, b.Fingerprint)
	})

	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, 0, fmt.Errorf("encode baseline JSON: %w", err)
	}

	return append(encoded, '\n'), added, nil
}

func loadOrInitBaseline(existing []byte, att *ScenarioAttestation) (exceptions.Baseline, error) {
	if len(bytes.TrimSpace(existing)) > 0 {
		return exceptions.ParseBaselineJSON(existing, "exceptions/concordia.baseline.json")
	}

	return exceptions.Baseline{
		SchemaVersion: exceptions.BaselineVersion,
		CreatedFrom: exceptions.CreatedFrom{
			SourceRevision:  nil,
			GraphGeneration: "calibrate:" + att.ID,
			PolicyDigest:    att.PlanDigest,
		},
		Findings: []exceptions.BaselineEntry{},
	}, nil
}

func newBaselineWriter(doc *exceptions.Baseline, att *ScenarioAttestation, now string) *baselineWriter {
	seenFP := make(map[string]bool, len(doc.Findings))
	for i := range doc.Findings {
		seenFP[doc.Findings[i].Fingerprint] = true
	}

	owner := att.RatifiedBy
	if owner == "" {
		owner = "architect"
	}

	return &baselineWriter{
		doc:     doc,
		seenFP:  seenFP,
		att:     att,
		owner:   owner,
		now:     now,
		ruleSeq: 1,
	}
}

func (w *baselineWriter) applyAnswers(plan *Plan, answers []Answer) int {
	questionByID := indexQuestions(plan)

	for _, ans := range answers {
		question := questionByID[ans.QuestionID]
		if question == nil {
			continue
		}

		w.applyAnswer(question, ans)
	}

	return w.added
}

func (w *baselineWriter) applyAnswer(question *Question, ans Answer) {
	opt, ok := findOption(question.Options, ans.Choice)
	if !ok || !ruleIntentEmitsRule(opt.RuleIntent) {
		return
	}

	ruleID := fmt.Sprintf("CAL-%03d", w.ruleSeq)
	w.ruleSeq++

	if opt.RuleIntent != IntentForbidBaseline {
		return
	}

	reason := ans.Rationale
	if reason == "" {
		reason = fmt.Sprintf("Ratified drift baseline via calibration %s (%s)", w.att.ID, question.ID)
	}

	meta := &baselineEntryMeta{
		ruleID: ruleID,
		owner:  w.owner,
		reason: reason,
		now:    w.now,
	}

	w.addEntries(baselineEntriesForQuestion(question, meta))
}

func (w *baselineWriter) addEntries(entries []exceptions.BaselineEntry) {
	for i := range entries {
		if w.seenFP[entries[i].Fingerprint] {
			continue
		}

		w.seenFP[entries[i].Fingerprint] = true
		w.doc.Findings = append(w.doc.Findings, entries[i])
		w.added++
	}
}

func baselineEntriesForQuestion(question *Question, meta *baselineEntryMeta) []exceptions.BaselineEntry {
	examples := question.Examples
	if len(examples) == 0 {
		examples = []summarize.ExampleEdge{{}}
	}

	builder := &questionBaselineBuilder{
		seen:         make(map[string]struct{}),
		meta:         meta,
		defaultKinds: resolveCanonicalEdgeKinds(question),
		entries:      make([]exceptions.BaselineEntry, 0, len(question.Subjects)*len(question.Targets)*len(examples)),
	}

	for _, pair := range questionPairs(question) {
		builder.addPair(pair, examples)
	}

	return builder.entries
}

func questionPairs(question *Question) []calmRelPair {
	pairs := make([]calmRelPair, 0, len(question.Subjects)*len(question.Targets))
	for _, src := range question.Subjects {
		for _, dst := range question.Targets {
			pairs = append(pairs, calmRelPair{src: src, dst: dst})
		}
	}

	return pairs
}

func (b *questionBaselineBuilder) addPair(pair calmRelPair, examples []summarize.ExampleEdge) {
	for i := range examples {
		b.addExample(pair, &examples[i])
	}
}

func (b *questionBaselineBuilder) addExample(pair calmRelPair, ex *summarize.ExampleEdge) {
	for _, kind := range canonicalKindsForExample(ex, b.defaultKinds) {
		b.addKind(pair, ex, kind)
	}
}

func (b *questionBaselineBuilder) addKind(pair calmRelPair, ex *summarize.ExampleEdge, kind string) {
	parts := core.Parts{
		RuleID:                   b.meta.ruleID,
		SourceArchitectureID:     pair.src,
		TargetArchitectureID:     pair.dst,
		CanonicalEdgeKind:        kind,
		SourceQualifiedName:      ex.FromQualifiedName,
		TargetQualifiedName:      ex.ToQualifiedName,
		NormalizedRepositoryPath: fsutil.ToPosix(ex.FromPath),
	}

	fp := core.Fingerprint(parts)
	if _, dup := b.seen[fp]; dup {
		return
	}

	b.seen[fp] = struct{}{}
	b.entries = append(b.entries, exceptions.BaselineEntry{
		Fingerprint:        fp,
		PartialFingerprint: core.PartialFingerprint(parts, "", ""),
		RuleID:             b.meta.ruleID,
		Owner:              b.meta.owner,
		Reason:             b.meta.reason,
		CreatedAt:          b.meta.now,
	})
}

func resolveCanonicalEdgeKinds(question *Question) []string {
	seen := map[string]struct{}{}
	out := []string{}

	for _, raw := range question.EdgeKinds {
		for _, kind := range normalizeCanonicalEdgeKind(raw) {
			if _, dup := seen[kind]; dup {
				continue
			}

			seen[kind] = struct{}{}
			out = append(out, kind)
		}
	}

	if len(out) == 0 {
		return []string{string(observation.KindImports)}
	}

	return out
}

func canonicalKindsForExample(ex *summarize.ExampleEdge, fallback []string) []string {
	if kinds := normalizeCanonicalEdgeKind(ex.Kind); len(kinds) > 0 {
		return kinds
	}

	return fallback
}

func normalizeCanonicalEdgeKind(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}

	if resolved, ok := edgekind.Resolve(trimmed); ok {
		out := make([]string, 0, len(resolved))
		for _, k := range resolved {
			out = append(out, string(k))
		}

		return out
	}

	return []string{trimmed}
}

func indexQuestions(plan *Plan) map[string]*Question {
	out := make(map[string]*Question, len(plan.Questions))
	for i := range plan.Questions {
		out[plan.Questions[i].ID] = &plan.Questions[i]
	}

	return out
}

func setConcordiaProvenance(elem, prov map[string]any) {
	ext, ok := elem["concordia"].(map[string]any)
	if !ok || ext == nil {
		ext = map[string]any{}
		elem["concordia"] = ext
	}

	ext["provenance"] = cloneStringAnyMap(prov)
}

func cloneStringAnyMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}

	return out
}

func connectsPair(relMap map[string]any) (src, dst string, ok bool) {
	relType, isObj := relMap["relationship-type"].(map[string]any)
	if !isObj {
		return "", "", false
	}

	conn, hasConn := relType["connects"].(map[string]any)
	if !hasConn {
		return "", "", false
	}

	srcObj, _ := conn["source"].(map[string]any)
	dstObj, _ := conn["destination"].(map[string]any)
	src, _ = srcObj["node"].(string)
	dst, _ = dstObj["node"].(string)

	return src, dst, src != "" && dst != ""
}
