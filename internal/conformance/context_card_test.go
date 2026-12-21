package conformance_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/assessment"
	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/workspace"
)

func TestBuildArchitectureCardResolvesFilesAndConstraints(t *testing.T) {
	t.Parallel()

	model := &intent.ArchitectureModel{
		Nodes: []intent.NodeDeclaration{
			{ID: "billing-service", NodeType: "service", Name: "Billing", Owner: "payments-team", Tags: []string{"core"}},
			{ID: "fulfillment-service", NodeType: "service", Name: "Fulfillment", Owner: "ops-team"},
			{ID: "ledger-db", NodeType: "database", Name: "Ledger DB"},
		},
		Relationships: []intent.RelationshipDeclaration{
			{ID: "r1", Kind: intent.RelConnects, Source: "billing-service", Targets: []string{"ledger-db"}, Protocol: "PostgreSQL"},
		},
	}

	bindings := []binding.Binding{
		{ID: "b1", ArchitectureRef: "billing-service", Match: []binding.Match{{Kind: binding.MatchSourceRoot, Value: "services/billing/**"}}},
		{ID: "b2", ArchitectureRef: "fulfillment-service", Match: []binding.Match{{Kind: binding.MatchSourceRoot, Value: "services/fulfillment/**"}}},
	}

	plans := []policy.RulePlan{
		{
			RuleID: "CO-BND-001", Name: "Billing must not call Fulfillment", Severity: policy.SeverityError,
			Predicate: policy.Predicate{Family: policy.FamilyBoundary},
			Subjects:  []string{"billing-service"}, Targets: []string{"fulfillment-service"},
			Remediation: "Publish a domain event instead.",
		},
		{
			RuleID: "CO-API-001", Name: "Public API only", Severity: policy.SeverityError,
			Predicate: policy.Predicate{Family: policy.FamilyPublicAPIOnly, APISourceRoots: []string{"services/billing/api/**"}},
			Subjects:  []string{"fulfillment-service"}, Targets: []string{"billing-service"},
		},
	}

	adrs := []conformance.CardADR{
		{ID: "ADR-7", Governs: []string{"calm:node:billing-service"}, EnforcedBy: []string{"CO-BND-001"}},
		{ID: "ADR-99", Governs: []string{"calm:node:unrelated"}},
	}

	assessments := []assessment.Assessment{
		{ID: "ASM-1", Type: "security", Title: "Billing threat model", Scope: assessment.Scope{CalmNodes: []string{"billing-service"}}},
	}

	card := conformance.BuildArchitectureCard(&conformance.ContextCardInput{
		Workspace:   &workspace.Workspace{Root: "/repo", Path: "/repo/concordia.yaml"},
		Model:       model,
		Bindings:    bindings,
		Plans:       plans,
		ADRs:        adrs,
		Assessments: assessments,
		Targets:     []string{"services/billing/src/invoice.go"},
	})

	assertResolvedBillingCard(t, card)

	formatted := conformance.FormatArchitectureCard(card)
	assertContainsAll(t, formatted, []string{"billing-service", "ledger-db", "CO-BND-001", "ADR-7", "ASM-1", "Protected paths"})
}

func assertResolvedBillingCard(t *testing.T, card *conformance.ArchitectureCard) {
	t.Helper()

	assertEqualStrings(t, "nodes", cardNodeIDs(card.Nodes), []string{"billing-service"})
	assertEqualStrings(t, "allowed outbound", relationTargets(card.AllowedOutbound), []string{"ledger-db"})
	assertEqualStrings(t, "public api boundaries", card.PublicAPIBoundaries, []string{"services/billing/api/**"})
	assertEqualStrings(t, "governing ADRs", adrIDs(card.GoverningADRs), []string{"ADR-7"})
	assertEqualStrings(t, "watched assessments", assessmentIDs(card.WatchedAssessments), []string{"ASM-1"})

	if len(card.ForbiddenTargets) != 2 {
		t.Fatalf("constraints = %+v, want 2", card.ForbiddenTargets)
	}
}

func TestIsProtectedPathCoversDefaultsAndWorkspaceOverrides(t *testing.T) {
	t.Parallel()

	wsp := &workspace.Workspace{
		Root:         "/repo",
		Path:         "/repo/concordia.yaml",
		Architecture: workspace.Architecture{Source: "docs/arch/system.calm.json"},
		Policies:     workspace.Policies{Files: []string{"custom-rules/*.policy.yaml"}},
	}

	assertProtectedStates(t, wsp, []string{
		"concordia.yaml",
		".concordia.lock",
		"architecture/payments.calm.json",
		"policies/core.policy.yaml",
		"bindings/concordia.bindings.yaml",
		"exceptions/waivers.yaml",
		"assessments/security.yaml",
		"docs/arch/system.calm.json",
		"custom-rules/strict.policy.yaml",
	}, true)

	assertProtectedStates(t, wsp, []string{
		"services/billing/main.go",
		"internal/api/handler.go",
		"README.md",
	}, false)
}

func TestFilterPlansForFilesSelectsOnlyTouchedRules(t *testing.T) {
	t.Parallel()

	model := &intent.ArchitectureModel{
		Nodes: []intent.NodeDeclaration{
			{ID: "billing", NodeType: "service"},
			{ID: "shipping", NodeType: "service"},
			{ID: "analytics", NodeType: "service"},
		},
	}

	bindings := []binding.Binding{
		{ID: "b1", ArchitectureRef: "billing", Match: []binding.Match{{Kind: binding.MatchSourceRoot, Value: "services/billing/**"}}},
		{ID: "b2", ArchitectureRef: "shipping", Match: []binding.Match{{Kind: binding.MatchSourceRoot, Value: "services/shipping/**"}}},
		{ID: "b3", ArchitectureRef: "analytics", Match: []binding.Match{{Kind: binding.MatchSourceRoot, Value: "services/analytics/**"}}},
	}

	plans := []policy.RulePlan{
		{RuleID: "R-BILL", Subjects: []string{"billing"}, Targets: []string{"shipping"}},
		{RuleID: "R-ANA", Subjects: []string{"analytics"}, Targets: []string{"shipping"}},
	}

	kept := conformance.FilterPlansForFiles(&conformance.PlanFilterInput{
		Model:    model,
		Bindings: bindings,
		Plans:    plans,
		Paths:    []string{"services/billing/invoice.go"},
	})
	assertEqualStrings(t, "kept", planIDs(kept), []string{"R-BILL"})

	none := conformance.FilterPlansForFiles(&conformance.PlanFilterInput{
		Model:    model,
		Bindings: bindings,
		Plans:    plans,
		Paths:    []string{"README.md"},
	})
	assertEqualStrings(t, "none", planIDs(none), []string{})
}

func TestBuildArchitectureCardResolvesDirectoryTargets(t *testing.T) {
	t.Parallel()

	model := &intent.ArchitectureModel{
		Nodes: []intent.NodeDeclaration{
			{ID: "billing", NodeType: "service", Name: "Billing"},
			{ID: "fulfillment", NodeType: "service", Name: "Fulfillment"},
			{ID: "shipping", NodeType: "service", Name: "Shipping"},
			{ID: "jobs", NodeType: "service", Name: "Jobs"},
			{ID: "api", NodeType: "service", Name: "API"},
			{ID: "billing-v2", NodeType: "service", Name: "Billing V2"},
			{ID: "web", NodeType: "service", Name: "Web"},
			{ID: "proposed-svc", NodeType: "service", Name: "Proposed"},
			{ID: "shared-go", NodeType: "service", Name: "Shared Go"},
		},
	}

	bindings := []binding.Binding{
		{ID: "b1", ArchitectureRef: "billing", Match: []binding.Match{{Kind: binding.MatchSourceRoot, Value: "services/billing/**"}}},
		{ID: "b2", ArchitectureRef: "fulfillment", Match: []binding.Match{{Kind: binding.MatchSourceRoot, Value: "services/fulfillment/*.go"}}},
		{ID: "b3", ArchitectureRef: "shipping", Match: []binding.Match{{Kind: binding.MatchSourceRoot, Value: "services/shipping/src/main.go"}}},
		{ID: "b4", ArchitectureRef: "jobs", Match: []binding.Match{{Kind: binding.MatchSourceRoot, Value: "services/*/jobs/**"}}},
		{ID: "b5", ArchitectureRef: "api", Match: []binding.Match{{Kind: binding.MatchSourceRoot, Value: "services/{api,worker}/**"}}},
		{ID: "b6", ArchitectureRef: "billing-v2", Match: []binding.Match{{Kind: binding.MatchSourceRoot, Value: "services/billing-v2/**"}}},
		{ID: "b7", ArchitectureRef: "web", Match: []binding.Match{{Kind: binding.MatchSourceRoot, Value: "apps/web/**"}}},
		{ID: "b8", ArchitectureRef: "proposed-svc", Status: binding.StatusProposed, Match: []binding.Match{{Kind: binding.MatchSourceRoot, Value: "services/proposed/**"}}},
		{ID: "b9", ArchitectureRef: "shared-go", Match: []binding.Match{{Kind: binding.MatchSourceRoot, Value: "**/*.go"}}},
	}

	card := conformance.BuildArchitectureCard(&conformance.ContextCardInput{
		Workspace: &workspace.Workspace{Root: "/nonexistent-repo"},
		Model:     model,
		Bindings:  bindings,
		Targets:   []string{"services"},
	})
	assertEqualStrings(t, "directory target services", cardNodeIDs(card.Nodes), []string{"api", "billing", "billing-v2", "fulfillment", "jobs", "shipping"})

	nestedCard := conformance.BuildArchitectureCard(&conformance.ContextCardInput{
		Workspace: &workspace.Workspace{Root: "/nonexistent-repo"},
		Model:     model,
		Bindings:  bindings,
		Targets:   []string{"services/billing"},
	})
	assertEqualStrings(t, "directory target services/billing", cardNodeIDs(nestedCard.Nodes), []string{"billing"})

	// Real directory on disk also resolves existing files matched by wildcard-rooted globs (e.g. **/*.go),
	// while an existing regular file does not match descendant patterns.
	rootDir := writeFixtureFiles(t, []string{"packages/custom/handler.go", "docs/readme"})

	diskDirCard := conformance.BuildArchitectureCard(&conformance.ContextCardInput{
		Workspace: &workspace.Workspace{Root: rootDir},
		Model:     model,
		Bindings:  bindings,
		Targets:   []string{"packages/custom"},
	})
	assertEqualStrings(t, "on-disk directory target", cardNodeIDs(diskDirCard.Nodes), []string{"shared-go"})

	diskFileCard := conformance.BuildArchitectureCard(&conformance.ContextCardInput{
		Workspace: &workspace.Workspace{Root: rootDir},
		Model:     model,
		Bindings:  bindings,
		Targets:   []string{"docs/readme"},
	})
	assertEqualStrings(t, "on-disk regular file docs/readme", cardNodeIDs(diskFileCard.Nodes), []string{})
}

func TestBuildArchitectureCardPreservesIndependentConstraints(t *testing.T) {
	t.Parallel()

	model := &intent.ArchitectureModel{
		Nodes: []intent.NodeDeclaration{
			{ID: "analytics", NodeType: "service", Name: "Analytics"},
			{ID: "billing", NodeType: "service", Name: "Billing"},
			{ID: "shipping", NodeType: "service", Name: "Shipping"},
		},
	}

	bindings := []binding.Binding{
		{ID: "b1", ArchitectureRef: "billing", Match: []binding.Match{{Kind: binding.MatchSourceRoot, Value: "services/billing/**"}}},
		{ID: "b2", ArchitectureRef: "shipping", Match: []binding.Match{{Kind: binding.MatchSourceRoot, Value: "services/shipping/**"}}},
		{ID: "b3", ArchitectureRef: "analytics", Match: []binding.Match{{Kind: binding.MatchSourceRoot, Value: "services/analytics/**"}}},
	}

	twoPeerPlan := policy.RulePlan{
		RuleID:    "IND-2",
		Name:      "Billing and Shipping are independent",
		Severity:  policy.SeverityError,
		Predicate: policy.Predicate{Family: policy.FamilyIndependent},
		Subjects:  []string{"billing", "shipping"},
	}

	allIncluded := conformance.BuildArchitectureCard(&conformance.ContextCardInput{
		Model:    model,
		Bindings: bindings,
		Plans:    []policy.RulePlan{twoPeerPlan},
		Targets:  []string{"services"},
	})
	assertSingleConstraintTargets(t, "IND-2 all subjects", allIncluded.ForbiddenTargets, []string{"billing", "shipping"})

	threePeerPlan := policy.RulePlan{
		RuleID:    "IND-3",
		Name:      "Core services are mutually independent",
		Severity:  policy.SeverityError,
		Predicate: policy.Predicate{Family: policy.FamilyIndependent},
		Subjects:  []string{"analytics", "billing", "shipping"},
	}

	partialMulti := conformance.BuildArchitectureCard(&conformance.ContextCardInput{
		Model:    model,
		Bindings: bindings,
		Plans:    []policy.RulePlan{threePeerPlan},
		Targets:  []string{"billing", "shipping"},
	})
	assertSingleConstraintTargets(t, "IND-3 2 of 3 subjects", partialMulti.ForbiddenTargets, []string{"analytics", "billing", "shipping"})

	singleOnly := conformance.BuildArchitectureCard(&conformance.ContextCardInput{
		Model:    model,
		Bindings: bindings,
		Plans:    []policy.RulePlan{twoPeerPlan},
		Targets:  []string{"billing"},
	})
	assertSingleConstraintTargets(t, "IND-2 single subject", singleOnly.ForbiddenTargets, []string{"shipping"})
}

func TestFilterPlansForFilesPreservesNodeLessAndNonFileMappedRules(t *testing.T) {
	t.Parallel()

	model := &intent.ArchitectureModel{
		Nodes: []intent.NodeDeclaration{
			{ID: "billing", NodeType: "service"},
			{ID: "shipping", NodeType: "service"},
			{ID: "analytics", NodeType: "service"},
		},
	}

	bindings := []binding.Binding{
		{ID: "b1", ArchitectureRef: "billing", Match: []binding.Match{{Kind: binding.MatchSourceRoot, Value: "services/billing/**"}}},
		{ID: "b2", ArchitectureRef: "shipping", Match: []binding.Match{{Kind: binding.MatchSourceRoot, Value: "services/shipping/**"}}},
		{ID: "b3", ArchitectureRef: "analytics", Match: []binding.Match{{Kind: binding.MatchSourceRoot, Value: "services/analytics/**"}}},
	}

	plans := []policy.RulePlan{
		{RuleID: "CO-BND-001", Predicate: policy.Predicate{Family: policy.FamilyBoundary}, Subjects: []string{"billing"}, Targets: []string{"shipping"}},
		{RuleID: "CO-ANA-001", Predicate: policy.Predicate{Family: policy.FamilyBoundary}, Subjects: []string{"analytics"}, Targets: []string{"shipping"}},
		{RuleID: "REV-APR-001", Predicate: policy.Predicate{Family: policy.FamilyAssessmentCurrency, AssessmentCurrency: "approval"}, Subjects: []string{}, Targets: []string{}},
		{RuleID: "DEC-001", Predicate: policy.Predicate{Family: policy.FamilyDecisionGovernance, Decisions: "presence"}, Subjects: []string{}, Targets: []string{}},
		{RuleID: "VIEW-PRES-001", Predicate: policy.Predicate{Family: policy.FamilyView}, Subjects: []string{}, Targets: []string{}},
		{RuleID: "CLM-001", Predicate: policy.Predicate{Family: policy.FamilyAssuranceClaim, AssuranceClaim: &policy.ClaimRequirement{ID: "c1"}}, Subjects: []string{}, Targets: []string{}},
		{RuleID: "CHK-001", Predicate: policy.Predicate{Family: policy.FamilyCheckResult, CheckResult: &policy.CheckResultRequirement{Check: "sast"}}, Subjects: []string{"analytics"}, Targets: []string{}},
		{RuleID: "ACC-001", Predicate: policy.Predicate{Family: policy.FamilyEffectiveAccess}, Subjects: []string{"analytics"}, Targets: []string{"shipping"}},
		{RuleID: "TYP-001", Predicate: policy.Predicate{Family: policy.FamilyTyped}, Subjects: []string{"analytics"}, Targets: []string{}},
	}

	unrelated := conformance.FilterPlansForFiles(&conformance.PlanFilterInput{
		Model:    model,
		Bindings: bindings,
		Plans:    plans,
		Paths:    []string{"README.md"},
	})
	assertEqualStrings(t, "unrelated file kept", planIDs(unrelated), []string{"REV-APR-001", "DEC-001", "VIEW-PRES-001", "CLM-001", "CHK-001", "ACC-001", "TYP-001"})

	billingEdit := conformance.FilterPlansForFiles(&conformance.PlanFilterInput{
		Model:    model,
		Bindings: bindings,
		Plans:    plans,
		Paths:    []string{"services/billing/invoice.go"},
	})
	assertEqualStrings(t, "billing file kept", planIDs(billingEdit), []string{"CO-BND-001", "REV-APR-001", "DEC-001", "VIEW-PRES-001", "CLM-001", "CHK-001", "ACC-001", "TYP-001"})
}

func TestScopedCheckPreservesMandatoryReviewViolation(t *testing.T) {
	t.Parallel()

	s := reviewSetup(t, reviewKeys(true)+enforcementEntry("mandatory"), nil)

	run, err := s.check(t, func(o *conformance.CheckOptions) {
		o.ScopeFiles = []string{"README.md"}
	})
	if err != nil {
		t.Fatalf("scoped check error = %v", err)
	}

	rule := reviewRuleOf(t, run, "REV-APR-001")
	if rule.Verdict != conformance.VerdictViolation || rule.Enforcement != policy.EnforcementMandatory {
		t.Fatalf("REV-APR-001 = %+v, want mandatory violation", rule)
	}

	if run.Summary.ExitCode != diag.Violation {
		t.Fatalf("exit code = %d, want %d", run.Summary.ExitCode, diag.Violation)
	}
}

func assertEqualStrings(t *testing.T, label string, got, want []string) {
	t.Helper()

	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", label, got, want)
	}
}

func assertContainsAll(t *testing.T, text string, wants []string) {
	t.Helper()

	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("formatted card missing %q:\n%s", want, text)
		}
	}
}

func assertProtectedStates(t *testing.T, wsp *workspace.Workspace, paths []string, want bool) {
	t.Helper()

	for _, candidate := range paths {
		if conformance.IsProtectedPath(wsp, candidate) != want {
			t.Errorf("IsProtectedPath(%q) = %v, want %v", candidate, !want, want)
		}
	}
}

func assertSingleConstraintTargets(t *testing.T, label string, constraints []conformance.CardRuleSummary, want []string) {
	t.Helper()

	if len(constraints) != 1 {
		t.Fatalf("%s: got %d constraints (%+v), want 1", label, len(constraints), constraints)
	}

	assertEqualStrings(t, label+" targets", constraints[0].Targets, want)
}

func writeFixtureFiles(t *testing.T, relPaths []string) string {
	t.Helper()

	rootDir := t.TempDir()
	for _, rel := range relPaths {
		full := filepath.Join(rootDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(full, []byte("package main\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	return rootDir
}

func cardNodeIDs(nodes []conformance.CardNode) []string {
	ids := make([]string, len(nodes))
	for i := range nodes {
		ids[i] = nodes[i].ID
	}

	return ids
}

func relationTargets(rels []conformance.CardRelation) []string {
	ids := make([]string, len(rels))
	for i := range rels {
		ids[i] = rels[i].To
	}

	return ids
}

func adrIDs(adrs []conformance.CardADR) []string {
	ids := make([]string, len(adrs))
	for i := range adrs {
		ids[i] = adrs[i].ID
	}

	return ids
}

func assessmentIDs(items []conformance.CardAssessment) []string {
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = items[i].ID
	}

	return ids
}

func planIDs(plans []policy.RulePlan) []string {
	ids := make([]string, len(plans))
	for i := range plans {
		ids[i] = plans[i].RuleID
	}

	return ids
}
