package testutil

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/conformance/core"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/workspace"
)

// UpdateGoldenEnv enables intentional regeneration of stored conformance results.
const UpdateGoldenEnv = "CONCORDIA_UPDATE_GOLDEN"

const (
	fixtureMinimumCoverage = 0.9
	fixtureProduction      = "production"
)

// DecodeJSON decodes a test document, failing the test on invalid JSON.
func DecodeJSON(t *testing.T, raw json.RawMessage, into any) {
	t.Helper()

	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatal(err)
	}
}

// PolicyRulePlan makes the standard rule fixture and applies the requested edits.
func PolicyRulePlan(predicate policy.Predicate, edit func(*policy.RulePlan)) policy.RulePlan { //nolint:gocritic // a test helper; the predicate is a small literal.
	rule := policy.RulePlan{
		RuleID: "R-1", Name: "rule", Severity: policy.SeverityError,
		Pack: policy.PackRef{ID: "p", Version: "1"}, Subjects: []string{}, Targets: []string{},
		Traversal: policy.Traversal{
			EdgeKinds:    []observation.CanonicalEdgeKind{observation.KindImports, observation.KindCalls},
			MinimumDepth: 1, MaximumDepth: 1, Direction: "outbound",
		},
		Predicate:            predicate,
		EvidenceRequirements: policy.EvidenceRequirements{MinimumConfidence: observation.ConfidenceSyntactic, MinimumCoverage: fixtureMinimumCoverage, OnUnknown: policy.UnknownFail},
		UnsupportedEdgeKinds: []observation.CanonicalEdgeKind{}, Aggregation: "edge",
	}
	if edit != nil {
		edit(&rule)
	}

	return rule
}

// TypedRulePlan applies compiled obligation defaults to the supplied type and relation.
func TypedRulePlan(ruleID string, subjects []string, spec *policy.ObligationSpec, edit func(*policy.ObligationSpec)) policy.RulePlan {
	kind := spec.Relation.Kind
	spec.Multiplicity, spec.MinimumResolution = policy.DefaultMultiplicity, policy.DefaultMinimumResolution
	spec.Completeness, spec.Roles = policy.DefaultCompleteness, policy.DefaultEvidenceRoles()
	spec.Relation.Target = []string{}
	spec.Scope = policy.ObligationScope{Environments: []string{fixtureProduction}, Repositories: []string{}}

	if edit != nil {
		edit(spec)
	}

	return PolicyRulePlan(policy.Predicate{Family: policy.FamilyTyped}, func(p *policy.RulePlan) {
		p.RuleID, p.Subjects, p.Targets, p.Obligation = ruleID, subjects, spec.Relation.Target, spec
		p.Traversal.EdgeKinds = []observation.CanonicalEdgeKind{kind}
		p.Enforcement = policy.EnforcementMandatory
	})
}

// AsBuiltRule makes an untyped acyclic rule with the standard defaults.
func AsBuiltRule() policy.RulePlan {
	return PolicyRulePlan(policy.Predicate{Family: policy.FamilyAcyclic}, nil)
}

// EnforcementGuarantees makes the guarantees of the selected environments.
func EnforcementGuarantees(families map[string]observation.FamilyState, declared []string, predicates []observation.PredicateCoverage) *core.EnforcementGuarantees {
	return &core.EnforcementGuarantees{
		Environments: core.RunEnvironments{Selected: declared, Excluded: []string{}}, Declared: declared, Families: families, Predicates: predicates,
	}
}

// MandatoryEnforcement requires the deployment family in one environment.
func MandatoryEnforcement(env string) []workspace.EnforcementEntry {
	return []workspace.EnforcementEntry{{Family: "deploy", Environment: env, Mode: workspace.ModeMandatory}}
}

// RollbackWorkspace requires production enforcement with a dated rollback.
func RollbackWorkspace() *workspace.Workspace {
	return &workspace.Workspace{Check: workspace.Check{
		Enforcement: MandatoryEnforcement(fixtureProduction),
		Rollback:    &workspace.Rollback{Reason: "false positives (INC-1)", AuthorizedBy: "jane", Expires: "2026-11-15"},
	}}
}

// RequireDiagnosticMentions checks each required part of a diagnostic message.
func RequireDiagnosticMentions(t *testing.T, failure *diag.Error, parts ...string) {
	t.Helper()

	for _, part := range parts {
		if !strings.Contains(failure.Diagnostic.Message, part) {
			t.Errorf("message %q does not name %q", failure.Diagnostic.Message, part)
		}
	}
}

// ClaimRulePlan makes an advisory assurance claim rule.
func ClaimRulePlan(id string, edit func(*policy.RulePlan)) policy.RulePlan {
	return PolicyRulePlan(policy.Predicate{
		Family: policy.FamilyAssuranceClaim, Maturity: policy.MaturityAdvisory,
		AssuranceClaim: &policy.ClaimRequirement{ID: id},
	}, func(p *policy.RulePlan) {
		p.RuleID, p.Severity, p.Traversal.EdgeKinds = "ASR-T-001", policy.SeverityWarning, nil
		if edit != nil {
			edit(p)
		}
	})
}

// AccessRulePlan makes an advisory denied-network-access rule.
func AccessRulePlan() policy.RulePlan {
	return PolicyRulePlan(policy.Predicate{
		Family: policy.FamilyEffectiveAccess, Maturity: policy.MaturityAdvisory,
		EffectiveAccess: &policy.EffectiveAccess{Dimension: policy.DimensionNetwork, Expect: policy.ExpectDenied, Ports: []int{22}},
	}, func(p *policy.RulePlan) {
		p.RuleID, p.Traversal.EdgeKinds = "ASR-T-002", nil
		p.Subjects, p.Targets = []string{"billing"}, []string{"ledger"}
	})
}

// CheckRulePlan makes an advisory production unit-test check rule.
func CheckRulePlan() policy.RulePlan {
	return PolicyRulePlan(policy.Predicate{
		Family: policy.FamilyCheckResult, Maturity: policy.MaturityAdvisory,
		CheckResult: &policy.CheckResultRequirement{Check: "unit-tests", Environment: fixtureProduction},
	}, func(p *policy.RulePlan) {
		p.RuleID, p.Traversal.EdgeKinds = "ASR-T-003", nil
	})
}

// CoverageRecords makes project and environment coverage records for each kind.
func CoverageRecords(status observation.CoverageStatus, kinds ...observation.CanonicalEdgeKind) []observation.PredicateCoverage {
	out := make([]observation.PredicateCoverage, 0, 3*len(kinds))

	for _, kind := range kinds {
		family, _ := observation.FamilyForKind(kind)

		for _, scope := range []observation.CoverageScope{{Project: "p"}, {Environment: fixtureProduction}, {Environment: "staging"}} {
			out = append(out, predicateCoverageRecord(status, family, scope))
		}
	}

	return out
}

func predicateCoverageRecord(status observation.CoverageStatus, family string, scope observation.CoverageScope) observation.PredicateCoverage {
	rec := observation.PredicateCoverage{Predicate: family, Scope: scope, Status: status, LossModes: []observation.LossMode{}, Reasons: []string{}}
	if status != observation.CoverageComplete {
		rec.Reasons = []string{"test: " + string(status)}
	}

	return rec
}
