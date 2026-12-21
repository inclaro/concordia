package assessment

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/impact"
)

// currency decides the currency of one assessment version (design D8, steps 3 to 6).
func (e *evaluator) currency(doc *Assessment) Currency {
	pick := e.choices[doc.Key()]
	subj := e.subjects[doc.Key()]

	cur := e.initialCurrency(doc, subj, pick)

	// Step 3: a verified revocation and an expiry time are judged on every call.
	if e.endedApproval(doc, subj, pick, &cur) {
		return cur
	}

	// Step 4: the comparisons.
	if pick.approval == nil {
		addMissingApprovalReason(doc, pick, &cur)
	} else {
		e.compareApproval(doc, subj, pick, &cur)
	}

	e.judgeItems(doc, subj, pick, &cur)

	if mayHaveBeenApproved(pick, &cur) {
		// A record that could not be judged may have been the approval: the result is unknown, not a missing
		// approval.
		cur.Reasons, cur.Details = []string{}, []string{}
	}

	return e.settle(doc, subj, pick, &cur)
}

// initialCurrency starts the currency of a version with the approval that applies or was rejected.
func (e *evaluator) initialCurrency(doc *Assessment, subj *subject, pick *choice) Currency {
	cur := Currency{
		Reasons: []string{}, Details: []string{}, Causes: []UnknownCause{}, NotApplied: e.notApplied(doc.ID, doc.Version),
		Triggers: []impact.ReviewTrigger{}, Undisposed: []impact.Change{}, Disposed: []impact.Disposed{},
		Regressions: e.regressions(doc, subj, pick),
	}

	if pick.basis != nil {
		cur.Basis = pick.basis.ID
	}

	switch {
	case pick.approval != nil:
		cur.Approval = e.approvalInfo(pick.approval)
	case pick.rejected != nil:
		cur.Approval = e.approvalInfo(pick.rejected)
		cur.Approval.Reason = DetailApprovalRejected
	}

	return cur
}

// endedApproval settles a currency whose approval was revoked or has expired and reports whether it did. Only the
// traversal numbers of the comparison are kept.
func (e *evaluator) endedApproval(doc *Assessment, subj *subject, pick *choice, cur *Currency) bool {
	approval := pick.approval
	if approval == nil {
		return false
	}

	switch {
	case pick.review.Revocation != nil:
		rv := pick.review.Revocation

		e.recordTraversal(doc, subj, pick, cur)
		endApproval(cur, CurrencyRevoked, DetailRevoked, fmt.Sprintf("approval %s was revoked by %s (%s): %s",
			approval.ID, rv.ID, rv.Reviewer.Identity, rv.Reason))
	case ApprovalExpired(approval, e.now):
		e.recordTraversal(doc, subj, pick, cur)
		endApproval(cur, CurrencyExpired, DetailExpired, fmt.Sprintf("approval %s expired at %s; the evaluation time is %s",
			approval.ID, approval.Expiry.ExpiresAt.UTC().Format("2006-01-02T15:04:05Z"), e.now.Format("2006-01-02T15:04:05Z")))
	default:
		return false
	}

	return true
}

// endApproval sets the final state of a revoked or expired approval.
func endApproval(cur *Currency, state CurrencyState, reason, detail string) {
	cur.State = state
	cur.Reasons = []string{reason}
	cur.Details = []string{detail}
	cur.Approval.Reason = reason
}

// ApprovalExpired tells whether the approval has an expiry time that the evaluation time has reached.
func ApprovalExpired(approval *Approval, now time.Time) bool {
	if approval.Expiry == nil || approval.Expiry.ExpiresAt.IsZero() {
		return false
	}

	return !now.Before(approval.Expiry.ExpiresAt)
}

// addMissingApprovalReason records why no verified approval binds the version.
func addMissingApprovalReason(doc *Assessment, pick *choice, cur *Currency) {
	reason, detail := DetailNoApproval, "no verified approval binds "+doc.Key()+"; a reviewed flag or a note in the document is not an approval"
	if pick.rejected != nil {
		reason, detail = DetailApprovalRejected, fmt.Sprintf("approval record %s rejected %s", pick.rejected.ID, doc.Key())
	}

	cur.addReason(reason, detail)

	if pick.basis != nil {
		cur.Details = append(cur.Details, fmt.Sprintf("compared with %s, the approval of an earlier version", pick.basis.ID))
	}
}

// mayHaveBeenApproved tells whether a missing approval may be one of the records that could not be judged.
func mayHaveBeenApproved(pick *choice, cur *Currency) bool {
	if pick.approval != nil || len(pick.unknown) == 0 {
		return false
	}

	return len(cur.Reasons) > 0
}

// settle turns the collected reasons and causes into the state (design D8, steps 5 and 6).
func (e *evaluator) settle(doc *Assessment, subj *subject, pick *choice, cur *Currency) Currency {
	causes := slices.Concat(pick.unknown, subj.causes, cur.Causes)
	if cur.Analysis.Incomplete != nil {
		causes = append(causes, UnknownCause{Reason: ReasonLimitExceeded, Detail: fmt.Sprintf(
			"the traversal stopped at %s=%d after %d nodes", cur.Analysis.Incomplete.Limit, cur.Analysis.Incomplete.Configured, cur.Analysis.Incomplete.Visited)})

		e.note(diag.ASM008, diag.Detail(fmt.Sprintf("%s: %s=%d reached after %d nodes", doc.Key(),
			cur.Analysis.Incomplete.Limit, cur.Analysis.Incomplete.Configured, cur.Analysis.Incomplete.Visited)))
	}

	cur.Causes = sortCauses(causes)
	cur.Analysis.Complete = len(cur.Causes) == 0

	// A traversal that a limit stopped cannot say which assessments the changes reach: when the dependency
	// comparison is the only reason, the result is unknown (limit-exceeded), never an apparent answer.
	onlyChanges := len(cur.Reasons) == 1 && cur.Reasons[0] == DetailSubjectDigestMismatch
	if cur.Analysis.Incomplete != nil && onlyChanges {
		cur.Reasons, cur.Details = []string{}, []string{}
	}

	switch {
	case len(cur.Reasons) > 0:
		cur.State = CurrencyReviewRequired
	case len(cur.Causes) > 0:
		cur.State = CurrencyUnknown
		cur.UnknownReason = cur.Causes[0].Reason
	default:
		cur.State = CurrencyCurrent
	}

	return *cur
}

// sortCauses orders the causes by the closed reason order, then by detail, without repeats.
func sortCauses(list []UnknownCause) []UnknownCause {
	out := slices.Clone(list)
	if out == nil {
		out = []UnknownCause{}
	}

	slices.SortStableFunc(out, func(x, y UnknownCause) int {
		return cmp.Or(cmp.Compare(slices.Index(unknownOrder, x.Reason), slices.Index(unknownOrder, y.Reason)),
			canonjson.CompareUTF16(x.Detail, y.Detail))
	})

	return slices.Compact(out)
}

// addReason adds a reason once and its detail.
func (c *Currency) addReason(reason, detail string) {
	if !slices.Contains(c.Reasons, reason) {
		c.Reasons = append(c.Reasons, reason)
	}

	if detail != "" && !slices.Contains(c.Details, detail) {
		c.Details = append(c.Details, detail)
	}
}

// approvalInfo describes a verified approval for the output.
func (e *evaluator) approvalInfo(approval *Approval) *ApprovalInfo {
	info := &ApprovalInfo{
		ID: approval.ID, Decision: approval.Decision, Reviewer: approval.Reviewer.Identity, Authority: approval.Reviewer.Authority, Verified: true,
		DecidedAt: approval.DecidedAt, Conditions: []string{}, ContractVersion: approval.ContractVersion,
	}

	for _, v := range e.verified.Results {
		if v.RecordID == approval.ID && v.Kind == RecordApproval {
			info.Mechanism = v.Mechanism
			info.Authority = cmp.Or(v.Authority, info.Authority)
		}
	}

	if approval.Expiry != nil {
		info.addExpiry(approval.Expiry)
	}

	return info
}

// addExpiry shows the expiry time and the conditions of the record.
func (info *ApprovalInfo) addExpiry(expiry *Expiry) {
	if !expiry.ExpiresAt.IsZero() {
		at := expiry.ExpiresAt.UTC()
		info.ExpiresAt = &at
	}

	info.Conditions = append([]string{}, expiry.Conditions...)
}

// notApplied lists the decision records of an assessment that did not verify.
func (e *evaluator) notApplied(id string, version int) []NotApplied {
	ids := e.decisionRecordIDs(id, version)
	out := []NotApplied{}

	for _, v := range e.verified.Results {
		if ids[v.RecordID] && !v.Applied {
			out = append(out, NotApplied{
				Record: v.RecordID, Kind: v.Kind, Authority: v.Authority, Mechanism: v.Mechanism, Reason: v.Reason, Detail: v.Detail,
			})
		}
	}

	return out
}

// decisionRecordIDs names the approvals of an assessment version and their revocations.
func (e *evaluator) decisionRecordIDs(id string, version int) map[string]bool {
	ids := e.approvalIDs(id, version)
	e.addRevocationIDs(ids)

	return ids
}

// approvalIDs returns the IDs of all approvals targeting the given assessment version.
func (e *evaluator) approvalIDs(id string, version int) map[string]bool {
	ids := map[string]bool{}

	for _, ap := range e.set.Approvals {
		if ap.Assessment.ID == id && ap.Assessment.Version == version {
			ids[ap.ID] = true
		}
	}

	return ids
}

// addRevocationIDs inserts the IDs of revocations that target any approval already in ids.
func (e *evaluator) addRevocationIDs(ids map[string]bool) {
	for _, rv := range e.set.Revocations {
		if ids[rv.Approval.ID] {
			ids[rv.ID] = true
		}
	}
}

// compareApproval compares what the approval bound with the current documents and environment (design D8,
// step 4, before the dependency items).
func (e *evaluator) compareApproval(doc *Assessment, subj *subject, pick *choice, cur *Currency) {
	approval := pick.approval

	if approval.Environment != doc.Environment {
		cur.addReason(DetailEnvironmentMismatch, fmt.Sprintf("approval %s binds environment %s and %s is for %s",
			approval.ID, approval.Environment, doc.Key(), doc.Environment))
	}

	if approval.Assessment.Digest != doc.Digest {
		cur.addReason(DetailVersionDigestMismatch, fmt.Sprintf("approval %s binds version digest %s and %s has %s",
			approval.ID, approval.Assessment.Digest, doc.Key(), doc.Digest))
	}

	if !sameScope(&approval.Scope, &doc.Scope) {
		cur.addReason(DetailScopeMismatch, fmt.Sprintf("the scope of %s differs from the scope that approval %s binds", doc.Key(), approval.ID))
	}

	e.compareRefs(doc, subj, approval, cur)

	e.compareInvalidators(approval, cur)

	if e.in.Facts != nil && approval.CapabilityProfile != e.profile.ID {
		cur.addReason(DetailProfileChanged, fmt.Sprintf("approval %s was bound to the capability profile %s and the current profile is %s",
			approval.ID, approval.CapabilityProfile, e.profile.ID))
	}

	if e.subjectDigest(approval.Subject.Dependencies) != approval.Subject.Digest {
		cur.addReason(DetailSubjectDigestMismatch, fmt.Sprintf("approval %s: the subject digest does not match the dependencies it lists", approval.ID))
	}

	e.checkIncremental(approval, cur)
}

// sameScope compares two scopes as sets.
func sameScope(x, y *Scope) bool {
	same := func(a, b []string) bool { return slices.Equal(sortedValues(a), sortedValues(b)) }

	return same(x.CalmNodes, y.CalmNodes) && same(x.CalmRelationships, y.CalmRelationships) &&
		same(x.NodeTypes, y.NodeTypes) && same(x.Tags, y.Tags)
}

// compareRefs compares the assumption and evidence digests that the approval bound with the current documents.
func (e *evaluator) compareRefs(doc *Assessment, subj *subject, approval *Approval, cur *Currency) {
	if problem := diffRefs(approval.Assumptions, e.assumptionRefs(doc), false); problem != "" {
		cur.addReason(DetailAssumptionDigestMismatch, fmt.Sprintf("approval %s: assumptions: %s", approval.ID, problem))
	}

	if problem := diffRefs(approval.Evidence, subj.evidence, true); problem != "" {
		cur.addReason(DetailEvidenceDigestMismatch, fmt.Sprintf("approval %s: evidence: %s", approval.ID, problem))
	}
}

// assumptionRefs gives the id and digest of each assumption of the assessment that exists.
func (e *evaluator) assumptionRefs(doc *Assessment) []Ref {
	refs := make([]Ref, 0, len(doc.Assumptions))

	for _, id := range doc.Assumptions {
		if asm := e.set.Assumption(id); asm != nil {
			refs = append(refs, Ref{ID: id, Digest: asm.Digest})
		}
	}

	return refs
}

// diffRefs names the first difference between what an approval bound and the current refs, "" when equal. With
// lenient set, a digest is compared only when the approval bound one (an evidence entry may carry no digest).
func diffRefs(bound, current []Ref, lenient bool) string {
	was, now := refDigests(bound), refDigests(current)

	for _, key := range refIDs(was, now) {
		if problem := refDifference(key, was, now, lenient); problem != "" {
			return problem
		}
	}

	return ""
}

// refDigests maps the id of each ref to its digest.
func refDigests(list []Ref) map[string]string {
	m := make(map[string]string, len(list))
	for _, r := range list {
		m[r.ID] = r.Digest
	}

	return m
}

// refIDs lists the ids of both sets of refs, each once, in UTF-16 order.
func refIDs(was, now map[string]string) []string {
	ids := make([]string, 0, len(was)+len(now))
	for key := range was {
		ids = append(ids, key)
	}

	for key := range now {
		if _, ok := was[key]; !ok {
			ids = append(ids, key)
		}
	}

	slices.SortFunc(ids, canonjson.CompareUTF16)

	return ids
}

// refDifference names how the ref with the id differs between what an approval bound and the current refs, "" when
// it does not.
func refDifference(key string, was, now map[string]string, lenient bool) string {
	w, hadBound := was[key]
	n, hasNow := now[key]

	switch {
	case !hadBound:
		return key + " is not bound by the approval"
	case !hasNow:
		return key + " is bound by the approval and no longer listed"
	case lenient && w == "":
		return ""
	case w != n:
		return key + " has another digest"
	}

	return ""
}

// regressions finds the capability losses that touch the dependencies the approval used (A27): the kind, or a
// selector facet of the assessment, that the profile of this run no longer supports. The dependencies are then
// `unknown` and the assessment shows that a review applies.
func (e *evaluator) regressions(doc *Assessment, subj *subject, pick *choice) []impact.Regression {
	if e.in.Facts == nil || pick.approval == nil {
		return []impact.Regression{}
	}

	facets := map[impact.Kind][]string{}

	for _, d := range e.set.Declared(doc) {
		for facet := range d.Selector {
			if slices.Contains([]string{facetCalmNodes, facetIdentity, facetIdentities, facetEnvironment}, facet) {
				continue
			}

			facets[impact.Kind(d.Kind)] = append(facets[impact.Kind(d.Kind)], facet)
		}
	}

	var uses []impact.Use

	for _, it := range pick.approval.Subject.Dependencies {
		kind := impact.Kind(it.Kind)
		uses = append(uses, impact.Use{Assessment: doc.Key(), Kind: kind, Identity: it.Identity, Facets: sortedValues(facets[kind])})
	}

	out := impact.CapabilityRegressions(e.profile, uses)
	for i := range out {
		subj.cause(out[i].Reason, out[i].Detail)
	}

	return out
}

// currentBasis gives the values the run produces now, for the comparison with an approval. A value that the caller
// does not supply is taken from the approval, so it is not compared.
func (e *evaluator) currentBasis(bound impact.Basis) impact.Basis {
	current := impact.Basis{Contract: e.contract.Version, Policy: e.in.PolicyDigest, Authority: e.in.AuthorityDigest}
	if current.Policy == "" {
		current.Policy = bound.Policy
	}

	if current.Authority == "" {
		current.Authority = bound.Authority
	}

	if e.in.Facts != nil {
		current.Evaluators = e.in.Facts.EvaluatorVersions()
	} else {
		current.Evaluators = bound.Evaluators
	}

	return current
}

// boundBasis gives the values an approval was produced under.
func boundBasis(approval *Approval) impact.Basis {
	basis := impact.Basis{
		Contract: approval.ContractVersion, Policy: approval.ProducedUnder.PolicyDigest, Authority: approval.ProducedUnder.AuthorityDigest,
		Evaluators: map[string]string{},
	}

	maps.Copy(basis.Evaluators, approval.ProducedUnder.EvaluatorVersions)

	if approval.ProducedUnder.NormalizationVersion != "" {
		basis.Evaluators[impact.EvaluatorNormalization] = approval.ProducedUnder.NormalizationVersion
	}

	return basis
}

// compareInvalidators compares the digest contract, policy, trust authority, evaluator versions, and
// normalization that the approval was produced under with the current ones (change-impact, "Possible
// invalidators"). Any difference that no shipped equivalence covers makes the approval review-required.
func (e *evaluator) compareInvalidators(approval *Approval, cur *Currency) {
	bound := boundBasis(approval)
	found, invalid := impact.Invalidators(e.registry, bound, e.currentBasis(bound), nil)

	for _, inv := range found {
		detail := fmt.Sprintf("approval %s: %s (%s -> %s)", approval.ID, inv.Detail, cmp.Or(inv.Bound, "none"), cmp.Or(inv.Current, "none"))

		switch inv.Kind {
		case impact.InvalidatorDigestContract:
			detail = fmt.Sprintf("approval %s was bound under %s and the current contract is %s", approval.ID, inv.Bound, inv.Current)
			if len(invalid) > 0 {
				detail += ": " + strings.Join(invalid, "; ")
			}

			cur.addReason(DetailContractChanged, detail)
		case impact.InvalidatorPolicy:
			cur.addReason(DetailPolicyChanged, detail)
		case impact.InvalidatorTrustAuthority:
			cur.addReason(DetailAuthorityChanged, detail)
		case impact.InvalidatorNormalization:
			cur.addReason(DetailNormalizationChanged, detail)
		case impact.InvalidatorEvaluator:
			cur.addReason(DetailEvaluatorChanged, detail)
		}
	}
}
