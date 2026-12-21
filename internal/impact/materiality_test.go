package impact_test

import (
	"testing"

	"github.com/inclaro/concordia/internal/impact"
)

func TestClassifyMaterialityTier3CommentsAndTestsStayCurrent(t *testing.T) {
	t.Parallel()

	before := "package billing\n\nfunc Charge(amount int) int {\n\treturn amount\n}\n"
	after := "package billing\n\n// Charge returns the billed amount.\nfunc Charge(amount int) int {\n\t/* formatting tweak */\n\treturn   amount\n}\n"

	res := impact.ClassifyMateriality(impact.ChangeMaterialityInput{
		ChangedFiles: []impact.FileChange{
			{Path: "services/billing/charge.go", BeforeContent: before, AfterContent: after},
			{Path: "services/billing/charge_test.go", BeforeContent: "old", AfterContent: "new"},
			{Path: "docs/billing.md", BeforeContent: "a", AfterContent: "b"},
		},
	})

	if res.ContractVersion != impact.ReviewDigestV2 {
		t.Fatalf("contractVersion = %q, want %q", res.ContractVersion, impact.ReviewDigestV2)
	}

	if res.Tier != impact.Tier3NoImpact {
		t.Fatalf("tier = %s, want %s (reasons=%v)", res.Tier, impact.Tier3NoImpact, res.Reasons)
	}

	if res.CurrencyAction != impact.CurrencyCurrent {
		t.Fatalf("action = %s, want %s", res.CurrencyAction, impact.CurrencyCurrent)
	}

	if res.StructuralDigest == "" || res.RawDigest == "" {
		t.Fatalf("expected non-empty digests: %+v", res)
	}
}

func TestClassifyMaterialityTier2InternalBodyAndPreAuthorizedEnvelope(t *testing.T) {
	t.Parallel()

	before := "package billing\nfunc charge(a int) int { return a }\n"
	after := "package billing\nfunc charge(a int) int { return a + 1 }\n"

	withoutEnvelope := impact.ClassifyMateriality(impact.ChangeMaterialityInput{
		ChangedFiles: []impact.FileChange{
			{Path: "services/billing/internal.go", BeforeContent: before, AfterContent: after},
		},
	})

	if withoutEnvelope.Tier != impact.Tier2Recommended || withoutEnvelope.CurrencyAction != impact.CurrencyReviewRecommended {
		t.Fatalf("without envelope = %+v", withoutEnvelope)
	}

	withEnvelope := impact.ClassifyMateriality(impact.ChangeMaterialityInput{
		ChangedFiles: []impact.FileChange{
			{Path: "services/billing/internal.go", BeforeContent: before, AfterContent: after},
		},
		Envelopes: []impact.PreAuthorizedEnvelope{
			{
				ID:           "ENV-BILLING-INTERNAL",
				MaxTier:      string(impact.Tier2Recommended),
				AllowedPaths: []string{"services/billing/**"},
				ApprovedBy:   "sec-arch",
			},
		},
	})

	if withEnvelope.CurrencyAction != impact.CurrencyCurrent || withEnvelope.EnvelopeApplied != "ENV-BILLING-INTERNAL" {
		t.Fatalf("with envelope = %+v", withEnvelope)
	}
}

func TestClassifyMaterialityTier1NeverOverriddenByEnvelope(t *testing.T) {
	t.Parallel()

	res := impact.ClassifyMateriality(impact.ChangeMaterialityInput{
		DependencyChanges: []impact.Change{
			{Op: impact.ChangeAdded, Kind: impact.KindSecretReference, Identity: "STRIPE_API_KEY"},
		},
		Envelopes: []impact.PreAuthorizedEnvelope{
			{
				ID:           "ENV-ALL",
				MaxTier:      string(impact.Tier2Recommended),
				AllowedPaths: []string{"**"},
			},
		},
	})

	if res.Tier != impact.Tier1Mandatory || res.CurrencyAction != impact.CurrencyReviewRequired {
		t.Fatalf("expected Tier 1 mandatory review, got %+v", res)
	}

	if res.EnvelopeApplied != "" {
		t.Fatalf("envelope must never override Tier 1: %+v", res)
	}
}

func TestNormalizeStructuralSourcePreservesStringLiterals(t *testing.T) {
	t.Parallel()

	before := "package api\nfunc Endpoint() string {\n\treturn \"https://example.com/old\"\n}\n"
	after := "package api\nfunc Endpoint() string {\n\treturn \"https://example.com/new\"\n}\n"

	res := impact.ClassifyMateriality(impact.ChangeMaterialityInput{
		ChangedFiles: []impact.FileChange{
			{Path: "services/api/url.go", BeforeContent: before, AfterContent: after},
		},
	})

	if res.Tier != impact.Tier2Recommended {
		t.Fatalf("URL literal edit classified as %s, want %s", res.Tier, impact.Tier2Recommended)
	}

	spacedBefore := `const msg = "hello  world"`
	spacedAfter := `const msg = "hello world"`

	if impact.NormalizeStructuralSource(spacedBefore) == impact.NormalizeStructuralSource(spacedAfter) {
		t.Fatal("whitespace inside string literals was wrongly collapsed")
	}
}

func TestClassifyMaterialityPathBoundedEnvelopeRequiresEstablishedPaths(t *testing.T) {
	t.Parallel()

	env := impact.PreAuthorizedEnvelope{
		ID:           "ENV-BILLING",
		MaxTier:      string(impact.Tier2Recommended),
		AllowedPaths: []string{"services/billing/**"},
		AllowedKinds: []string{string(impact.KindImplementation)},
	}

	cases := []struct {
		name         string
		wantEnvelope string
		wantAction   impact.ReviewCurrencyAction
		input        impact.ChangeMaterialityInput
	}{
		{
			name: "empty changed files with unmapped dependency",
			input: impact.ChangeMaterialityInput{
				DependencyChanges: []impact.Change{
					{Op: impact.ChangeModified, Kind: impact.KindImplementation, Identity: "impl/gateway"},
				},
				Envelopes: []impact.PreAuthorizedEnvelope{env},
			},
			wantEnvelope: "",
			wantAction:   impact.CurrencyReviewRecommended,
		},
		{
			name: "unmapped dependency with unrelated changed files",
			input: impact.ChangeMaterialityInput{
				ChangedFiles: []impact.FileChange{
					{Path: "services/billing/charge.go", BeforeContent: "a", AfterContent: "b"},
				},
				DependencyChanges: []impact.Change{
					{Op: impact.ChangeModified, Kind: impact.KindImplementation, Identity: "impl/gateway"},
				},
				Envelopes: []impact.PreAuthorizedEnvelope{env},
			},
			wantEnvelope: "",
			wantAction:   impact.CurrencyReviewRecommended,
		},
		{
			name: "dependency with established path outside allowed paths",
			input: impact.ChangeMaterialityInput{
				DependencyChanges: []impact.Change{
					{Op: impact.ChangeModified, Kind: impact.KindImplementation, Identity: "impl/auth"},
				},
				DependencyPaths: map[string][]string{
					impact.DependencyPathKey(impact.KindImplementation, "impl/auth"): {"services/auth/login.go"},
				},
				Envelopes: []impact.PreAuthorizedEnvelope{env},
			},
			wantEnvelope: "",
			wantAction:   impact.CurrencyReviewRecommended,
		},
		{
			name: "dependency with established paths inside allowed paths",
			input: impact.ChangeMaterialityInput{
				DependencyChanges: []impact.Change{
					{Op: impact.ChangeModified, Kind: impact.KindImplementation, Identity: "impl/billing"},
					{Op: impact.ChangeModified, Kind: impact.KindImplementation, Identity: "file:services/billing/util.go"},
				},
				DependencyPaths: map[string][]string{
					impact.DependencyPathKey(impact.KindImplementation, "impl/billing"): {"services/billing/charge.go", "services/billing/charge_test.go"},
				},
				Envelopes: []impact.PreAuthorizedEnvelope{env},
			},
			wantEnvelope: "ENV-BILLING",
			wantAction:   impact.CurrencyCurrent,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := impact.ClassifyMateriality(tc.input)
			checkEq(t, "envelopeApplied", got.EnvelopeApplied, tc.wantEnvelope)
			checkEq(t, "currencyAction", got.CurrencyAction, tc.wantAction)
		})
	}
}
