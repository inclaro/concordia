package assessment

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/impact"
)

// listedChanges is the number of changes that a reason names.
const listedChanges = 5

// comparisonInput groups the inputs to a single baseline-vs-current item comparison.
type comparisonInput struct {
	doc          *Assessment
	subj         *subject
	baseline     []impact.Entry
	current      []impact.Entry
	dispositions []impact.Disposition
}

// usableBaseline gives the choice whose items the comparison may use. The digests of two digest contracts are not
// comparable, so an approval bound under another contract that is not equivalent gives false (the contract
// change is the reason), and a basis approval of such a contract is dropped: everything counts as new.
func (e *evaluator) usableBaseline(pick *choice) (*choice, bool) {
	bound := pick.approval
	if bound == nil {
		bound = pick.basis
	}

	if bound == nil || bound.ContractVersion == e.contract.Version {
		return pick, true
	}

	if equivalent, _ := e.registry.EquivalentFrom(e.contract.Version, bound.ContractVersion); equivalent {
		return pick, true
	}

	if pick.approval != nil {
		return pick, false
	}

	return &choice{review: pick.review, rejected: pick.rejected, unknown: pick.unknown}, true
}

// dispositionsOf gives the dispositions that count: those that the version lists, when a verified approval binds
// the version digest.
func dispositionsOf(doc *Assessment, pick *choice) []impact.Disposition {
	if pick.approval == nil || pick.approval.Assessment.Digest != doc.Digest {
		return nil
	}

	out := make([]impact.Disposition, 0, len(doc.Dispositions))

	for _, disp := range doc.Dispositions {
		out = append(out, impact.Disposition{
			Identity: disp.Identity, Type: impact.DispositionType(disp.Disposition), MovedTo: disp.MovedTo, Verified: true,
		})
	}

	return out
}

// recordItems compares the items that the approval (or the basis) lists with the current subject through
// impact.Diff, traverses from the changes, and records the traversal numbers. It gives the choice whose items were
// compared and the comparison, nil when the digests of the baseline cannot be compared.
func (e *evaluator) recordItems(doc *Assessment, subj *subject, pick *choice, cur *Currency) (*choice, *itemComparison) {
	pick, ok := e.usableBaseline(pick)
	if !ok {
		return pick, nil
	}

	cmpn := e.compareWithCache(&comparisonInput{
		doc:          doc,
		subj:         subj,
		baseline:     entriesOf(pick.baseline(), subj.excluded),
		current:      subj.entries(),
		dispositions: dispositionsOf(doc, pick),
	})

	cur.Causes = append(cur.Causes, cmpn.Causes...)
	cur.Analysis = cmpn.Analysis
	cur.Undisposed = cmpn.Undisposed
	cur.Disposed = cmpn.Disposed

	e.noteCycles(cmpn.Cycles)

	return pick, &cmpn
}

// recordTraversal fills in only the traversal numbers: a revoked or expired approval keeps its result and shows what
// changed.
func (e *evaluator) recordTraversal(doc *Assessment, subj *subject, pick *choice, cur *Currency) {
	e.recordItems(doc, subj, pick, cur)
}

// judgeItems records the traversal numbers, the triggers, and the reason that the changed items give.
func (e *evaluator) judgeItems(doc *Assessment, subj *subject, pick *choice, cur *Currency) {
	pick, cmpn := e.recordItems(doc, subj, pick, cur)
	if cmpn == nil || len(cmpn.Changes) == 0 {
		return
	}

	cur.Triggers = cmpn.Triggers

	if pick.approval == nil {
		return
	}

	if e.in.DigestMode == DigestModeTiered {
		e.judgeTieredItems(subj, pick, cmpn, cur)

		return
	}

	cur.addReason(DetailSubjectDigestMismatch, fmt.Sprintf("%d dependency item(s) differ from the subject that approval %s binds: %s",
		len(cmpn.Changes), pick.approval.ID, describeChanges(cmpn.Changes)))
}

// judgeTieredItems classifies dependency drift under tiered materiality and records either a recommendation or a
// blocking mismatch reason.
func (e *evaluator) judgeTieredItems(subj *subject, pick *choice, cmpn *itemComparison, cur *Currency) {
	mat := impact.ClassifyMateriality(impact.ChangeMaterialityInput{
		DependencyChanges: cmpn.Changes,
		DependencyPaths:   dependencyPathsForChanges(subj.sealed, cmpn.Changes),
		Envelopes:         e.in.PreAuthorizedEnvelopes,
	})

	detail := fmt.Sprintf("%d dependency item(s) [%s] differ from the subject that approval %s binds: %s",
		len(cmpn.Changes), mat.Tier, pick.approval.ID, describeChanges(cmpn.Changes))

	switch mat.CurrencyAction {
	case impact.CurrencyCurrent:
		return
	case impact.CurrencyReviewRecommended:
		cur.RecommendedReview = true
		cur.RecommendationDetails = append(cur.RecommendationDetails, detail)
	case impact.CurrencyReviewRequired:
		cur.addReason(DetailSubjectDigestMismatch, detail)
	default:
		cur.addReason(DetailSubjectDigestMismatch, detail)
	}
}

func dependencyPathsForChanges(sealed []impact.Sealed, changes []impact.Change) map[string][]string {
	byItem := make(map[itemKey]*impact.Item, len(sealed))
	for i := range sealed {
		byItem[itemKey{kind: sealed[i].Item.Kind, identity: sealed[i].Item.Identity}] = &sealed[i].Item
	}

	out := map[string][]string{}

	for i := range changes {
		change := &changes[i]

		cleaned := cleanItemPaths(pathsForChange(byItem, change))
		if len(cleaned) > 0 {
			out[impact.DependencyPathKey(change.Kind, change.Identity)] = cleaned
		}
	}

	if len(out) == 0 {
		return nil
	}

	return out
}

func pathsForChange(byItem map[itemKey]*impact.Item, change *impact.Change) []string {
	var paths []string
	if item, ok := byItem[itemKey{kind: change.Kind, identity: change.Identity}]; ok {
		paths = append(paths, item.ImplementationRefs...)
		paths = append(paths, item.VerificationRefs...)
	}

	if raw, ok := strings.CutPrefix(change.Identity, "file:"); ok {
		paths = append(paths, raw)
	}

	return paths
}

func cleanItemPaths(paths []string) []string {
	if len(paths) == 0 {
		return nil
	}

	out := make([]string, 0, len(paths))

	for _, raw := range paths {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}

		clean := filepath.ToSlash(filepath.Clean(trimmed))
		if clean == "." || clean == "" {
			continue
		}

		out = append(out, clean)
	}

	if len(out) == 0 {
		return nil
	}

	slices.Sort(out)

	return slices.Compact(out)
}

// evaluateComparison is the comparison that the incremental cache stores: impact.Diff of the baseline with the
// current entries, the traversal from the changes, and the triggers. It reads no clock and no verification result.
func (e *evaluator) evaluateComparison(cmpIn *comparisonInput) itemComparison {
	diff := impact.Diff(cmpIn.baseline, cmpIn.current, cmpIn.dispositions)
	out := itemComparison{Causes: []UnknownCause{}, Triggers: []impact.ReviewTrigger{}, Changes: []impact.Change{}}

	for _, unk := range diff.Unknown {
		out.Causes = append(out.Causes, UnknownCause{Reason: closedReason(unk.Reason), Detail: fmt.Sprintf(
			"the digest of %s %s cannot be told (%s)", unk.Kind, unk.Identity, unk.Reason)})
	}

	node := nodeOf(cmpIn.doc)
	res := e.graph.Traverse(diff.Seeds(), impact.Options{Limits: e.in.Limits, TargetTypes: []impact.NodeType{impact.NodeAssessment}})

	out.Analysis = Analysis{
		Visited: len(res.Visited), ClosureSize: len(e.graph.Closure(node)), Widened: cmpIn.subj.widened, Incomplete: res.Incomplete,
	}
	out.Undisposed = diff.Undisposed
	out.Disposed = diff.Disposed
	out.Cycles = res.Cycles

	if changes := diff.Triggers(); len(changes) > 0 {
		out.Changes = changes
		out.Triggers = e.triggersOf(node, &diff, &res)
	}

	return out
}

// noteCycles records the dependency cycles that a traversal saw, each once, as informational notes.
func (e *evaluator) noteCycles(cycles []impact.Cycle) {
	for _, cyc := range cycles {
		if len(cyc.Nodes) > 0 {
			key := nodesKey(cyc.Nodes)
			e.cycles[key] = cyc
			e.note(diag.ASM009, diag.Detail(key))
		}
	}
}

// triggersOf gives the trigger of the assessment node from the traversal. A change that the graph did not reach is
// still a trigger: it is never dropped.
func (e *evaluator) triggersOf(node impact.NodeID, diff *impact.DiffResult, res *impact.Result) []impact.ReviewTrigger {
	out := []impact.ReviewTrigger{}

	for _, trig := range res.Triggers {
		if trig.Target == node {
			out = append(out, impact.NewReviewTrigger(trig, e.graph))
		}
	}

	if len(out) > 0 {
		return out
	}

	seeds := diff.Seeds()
	evidence := make([]impact.NodeID, 0, len(seeds))

	for _, seed := range seeds {
		evidence = append(evidence, seed.Node)
	}

	return append(out, impact.NewReviewTrigger(impact.Trigger{
		Target: node, Path: []impact.NodeID{seeds[0].Node, node}, Changed: seeds, Evidence: evidence,
	}, e.graph))
}

// nodesKey names a cycle by its sorted nodes.
func nodesKey(nodes []impact.NodeID) string {
	names := make([]string, 0, len(nodes))
	for _, n := range nodes {
		names = append(names, n.String())
	}

	slices.Sort(names)

	return strings.Join(names, " -> ")
}

// describeChanges lists the first changes in words.
func describeChanges(changes []impact.Change) string {
	parts := make([]string, 0, len(changes))

	for i, chg := range changes {
		if i == listedChanges {
			parts = append(parts, "and "+strconv.Itoa(len(changes)-listedChanges)+" more")

			break
		}

		parts = append(parts, fmt.Sprintf("%s %s %s", chg.Op, chg.Kind, chg.Identity))
	}

	return strings.Join(parts, ", ")
}
