package assessment_test

import (
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/assessment"
	"github.com/inclaro/concordia/internal/impact"
)

func tieredEdgeFiles() map[string]string {
	files := edgeFiles()
	files["assessments/ASM-EDGE/v1.yaml"] = strings.Replace(
		securityAssessment,
		"      selector:\n        calmNodes: [api-gateway]\n",
		"      selector:\n        calmNodes: [api-gateway]\n    - kind: implementation\n      selector:\n        calmNodes: [api-gateway]\n",
		1,
	)

	return files
}

func TestTieredModeUsesV2EquivalenceAndEnforcesMaterialityTiers(t *testing.T) {
	t.Parallel()

	files := tieredEdgeFiles()

	implBefore := impact.V1().NewItem(&impact.ItemInput{
		Kind:     impact.KindImplementation,
		Identity: "impl/gateway",
		Facets:   impact.Facets{"subject": {"v1"}},
	})
	implAfter := impact.V1().NewItem(&impact.ItemInput{
		Kind:     impact.KindImplementation,
		Identity: "impl/gateway",
		Facets:   impact.Facets{"subject": {"v2"}},
	})
	edgeBefore := entryPoint("prod/ingress/api", "api.example.com")
	edgeAfter := entryPoint("prod/ingress/api", "public.example.com")

	facts := &fakeFacts{
		matches: map[impact.Kind]impact.Match{
			impact.KindPublicEntryPoint: found(edgeBefore),
			impact.KindImplementation:   found(implBefore),
		},
		profile: "cbm-0.12.1",
		files:   map[string]string{"docs/security/edge-review.md": digestA},
	}

	in := edgeInputOf(t, facts, files)
	ap := approve(t, in, "AP-EDGE-0001", atDecision)

	if ap.ContractVersion != impact.ContractVersion {
		t.Fatalf("expected approval bound under %q, got %q", impact.ContractVersion, ap.ContractVersion)
	}

	// Switch evaluation into tiered mode (`review-digest/2`) without re-approving the v1 record.
	in.DigestMode = assessment.DigestModeTiered
	in.Contract = impact.Contract{}
	in.Contracts = impact.Registry{}
	in.PreAuthorizedEnvelopes = []impact.PreAuthorizedEnvelope{{
		ID:           "ENV-IMPL",
		MaxTier:      string(impact.Tier2Recommended),
		ApprovedBy:   "lead-architect",
		AllowedKinds: []string{string(impact.KindImplementation)},
	}}

	// 1. Unchanged items under v2 remain current via v1 -> v2 equivalence.
	ev := evaluate(t, in)
	if ev.ContractVersion != impact.ReviewDigestV2 {
		t.Fatalf("expected contractVersion %q, got %q", impact.ReviewDigestV2, ev.ContractVersion)
	}

	res := edgeResult(t, ev)
	if res.Currency.State != assessment.CurrencyCurrent {
		t.Fatalf("expected unchanged tiered evaluation to stay current via v1->v2 equivalence, got %s (%v)", res.Currency.State, res.Currency.Details)
	}

	// 2. Tier 2 implementation drift within the pre-authorized envelope stays current.
	facts.matches[impact.KindImplementation] = found(implAfter)

	res = edgeResult(t, evaluate(t, in))
	if res.Currency.State != assessment.CurrencyCurrent {
		t.Fatalf("expected Tier 2 implementation drift within envelope to stay current, got %s (%v)", res.Currency.State, res.Currency.Details)
	}

	// 3. Tier 1 security topology drift never gets overridden by a pre-authorized envelope.
	facts.matches[impact.KindPublicEntryPoint] = found(edgeAfter)

	res = edgeResult(t, evaluate(t, in))
	if res.Currency.State != assessment.CurrencyReviewRequired {
		t.Fatalf("expected Tier 1 public-entry-point drift to require review, got %s (%v)", res.Currency.State, res.Currency.Details)
	}

	if !strings.Contains(strings.Join(res.Currency.Details, "\n"), string(impact.Tier1Mandatory)) {
		t.Fatalf("expected [%s] marker in currency details, got %v", impact.Tier1Mandatory, res.Currency.Details)
	}
}

func TestTieredModeNonBlockingRecommendationAndPathBoundedEnvelopes(t *testing.T) {
	t.Parallel()

	in, facts := newTieredBillingInput(t)

	implAfter := billingImplItem("v2", []string{"services/billing/charge.go"}, []string{"services/billing/charge_test.go"})
	implOutsideAfter := billingImplItem("v2", []string{"services/other/outside.go"}, nil)
	implUnmappedAfter := billingImplItem("v2", nil, nil)

	// 1. Tier 2 drift without an envelope stays non-blocking (CurrencyCurrent) and records recommendation metadata.
	facts.matches[impact.KindImplementation] = found(implAfter)
	res := edgeResult(t, evaluate(t, in))
	assertNonBlockingTier2Recommendation(t, &res.Currency)

	// 2. Path-bounded envelope clears recommendation when changed item paths are all covered.
	in.PreAuthorizedEnvelopes = []impact.PreAuthorizedEnvelope{{
		ID:           "ENV-BILLING",
		MaxTier:      string(impact.Tier2Recommended),
		AllowedPaths: []string{"services/billing/**"},
		AllowedKinds: []string{string(impact.KindImplementation)},
	}}

	res = edgeResult(t, evaluate(t, in))
	assertClearedRecommendation(t, &res.Currency)

	// 3. Path-bounded envelope does NOT match when item path is outside AllowedPaths.
	facts.matches[impact.KindImplementation] = found(implOutsideAfter)
	res = edgeResult(t, evaluate(t, in))
	assertUnmatchedEnvelope(t, "outside path", &res.Currency)

	// 4. Path-bounded envelope does NOT match when item has no established paths.
	facts.matches[impact.KindImplementation] = found(implUnmappedAfter)
	res = edgeResult(t, evaluate(t, in))
	assertUnmatchedEnvelope(t, "unmapped item without paths", &res.Currency)
}

func billingImplItem(version string, implRefs, verifyRefs []string) impact.Item {
	return impact.V1().NewItem(&impact.ItemInput{
		Kind:               impact.KindImplementation,
		Identity:           "impl/billing",
		Facets:             impact.Facets{"subject": {version}},
		ImplementationRefs: implRefs,
		VerificationRefs:   verifyRefs,
	})
}

func newTieredBillingInput(t *testing.T) (*assessment.EvalInput, *fakeFacts) {
	t.Helper()

	implBefore := billingImplItem("v1", []string{"services/billing/charge.go"}, []string{"services/billing/charge_test.go"})
	facts := &fakeFacts{
		matches: map[impact.Kind]impact.Match{
			impact.KindPublicEntryPoint: found(entryPoint("prod/ingress/api", "api.example.com")),
			impact.KindImplementation:   found(implBefore),
		},
		profile: "cbm-0.12.1",
		files: map[string]string{
			"docs/security/edge-review.md":    digestA,
			"services/billing/charge.go":      digestA,
			"services/billing/charge_test.go": digestA,
			"services/other/outside.go":       digestB,
		},
	}

	in := edgeInputOf(t, facts, tieredEdgeFiles())
	_ = approve(t, in, "AP-EDGE-0001", atDecision)

	in.DigestMode = assessment.DigestModeTiered
	in.Contract = impact.Contract{}
	in.Contracts = impact.Registry{}

	return in, facts
}

func assertNonBlockingTier2Recommendation(t *testing.T, cur *assessment.Currency) {
	t.Helper()

	if cur.State != assessment.CurrencyCurrent {
		t.Fatalf("expected Tier 2 review-recommended to keep CurrencyCurrent, got %s (reasons=%v details=%v)",
			cur.State, cur.Reasons, cur.Details)
	}

	if len(cur.Reasons) != 0 {
		t.Fatalf("expected no blocking reasons for Tier 2 review-recommended, got %v", cur.Reasons)
	}

	if !cur.RecommendedReview || len(cur.RecommendationDetails) == 0 {
		t.Fatalf("expected RecommendedReview=true and RecommendationDetails, got %+v", *cur)
	}

	if !strings.Contains(strings.Join(cur.RecommendationDetails, "\n"), string(impact.Tier2Recommended)) {
		t.Fatalf("expected [%s] marker in RecommendationDetails, got %v", impact.Tier2Recommended, cur.RecommendationDetails)
	}

	if verdict := cur.Verdict(); verdict.Result != assessment.VerdictPass {
		t.Fatalf("expected non-blocking VerdictPass for Tier 2 review-recommended, got %+v", verdict)
	}
}

func assertClearedRecommendation(t *testing.T, cur *assessment.Currency) {
	t.Helper()

	if cur.State != assessment.CurrencyCurrent {
		t.Fatalf("expected covered path-bounded envelope to keep CurrencyCurrent, got %+v", *cur)
	}

	if cur.RecommendedReview || len(cur.RecommendationDetails) != 0 {
		t.Fatalf("expected covered path-bounded envelope to clear recommendation, got %+v", *cur)
	}
}

func assertUnmatchedEnvelope(t *testing.T, label string, cur *assessment.Currency) {
	t.Helper()

	if cur.State != assessment.CurrencyCurrent {
		t.Fatalf("expected %s to keep CurrencyCurrent, got %+v", label, *cur)
	}

	if !cur.RecommendedReview {
		t.Fatalf("expected %s to NOT match envelope (keep RecommendedReview=true), got %+v", label, *cur)
	}
}
