package conformance

import (
	"errors"
	"slices"
	"testing"

	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/workspace"
)

func assertConditionf(t *testing.T, ok bool, format string, args ...any) {
	t.Helper()

	if !ok {
		t.Errorf(format, args...)
	}
}

func requireConditionf(t *testing.T, ok bool, format string, args ...any) {
	t.Helper()

	if !ok {
		t.Fatalf(format, args...)
	}
}

func bindingIDs(bindings []binding.Binding) []string {
	ids := make([]string, len(bindings))
	for i := range bindings {
		ids[i] = bindings[i].ID
	}

	return ids
}

func filterPredicateByEnv(records []observation.PredicateCoverage, predicate, env string) []observation.PredicateCoverage {
	var out []observation.PredicateCoverage

	for i := range records {
		if records[i].Predicate == predicate && records[i].Scope.Environment == env {
			out = append(out, records[i])
		}
	}

	return out
}

func TestFinishCoverageReportsMissingEndpointsWithADiagnostic(t *testing.T) {
	t.Parallel()

	cov := NewRunCoverage()
	diagnostics := finishCoverage(&cov, &EvaluateOutput{Skipped: SkipCounts{EndpointMissing: 3, Unbound: 2}})

	assertConditionf(t, cov.Skipped.EndpointMissing == 3, "coverage = %+v", cov)
	assertConditionf(t, cov.SkipReasons[SkipEndpointMissing] != "", "coverage = %+v", cov)
	assertConditionf(t, cov.SkipReasons[SkipUnbound] != "", "coverage = %+v", cov)
	requireConditionf(t, len(diagnostics) == 1, "diagnostics = %+v", diagnostics)
	requireConditionf(t, diagnostics[0].Code == diag.CON033 && diagnostics[0].Message != "", "diagnostics = %+v", diagnostics)

	clean := finishCoverage(&cov, &EvaluateOutput{})
	assertConditionf(t, len(clean) == 0, "a run without missing endpoints has diagnostics: %+v", clean)
}

func checkScopeFailureCase(t *testing.T, name string, err error, wantScoped bool) {
	t.Helper()

	f, ok := scopeFailureOf("pay", err)
	assertConditionf(t, ok == wantScoped, "%s: scoped = %v failure %+v", name, ok, f)

	if ok {
		assertConditionf(t, f.Project == "pay", "%s: scoped = %v failure %+v", name, ok, f)
		assertConditionf(t, f.Reason != "", "%s: scoped = %v failure %+v", name, ok, f)
	}
}

func TestScopeFailureOfOnlyTakesQueryLevelErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		err    error
		name   string
		scoped bool
	}{
		{diag.Fail(diag.OBS001, diag.Detail("boom")), "cbm error", true},
		{diag.Fail(diag.OBS010, diag.Detail("rows")), "row count", true},
		{diag.Fail(diag.OBS008, diag.Detail("generation")), "graph changed", false},
		{diag.Fail(diag.OBS003, diag.Params{"executable": "cbm"}), "no executable", false},
		{diag.Fail(diag.OBS004, diag.Params{"version": "1"}), "bad version", false},
		{diag.Fail(diag.OBS002, diag.Detail("x")), "not indexed", false},
		{errors.New("crash"), "not diagnostic", false},
	}

	for _, tc := range cases {
		checkScopeFailureCase(t, tc.name, tc.err, tc.scoped)
	}
}

func TestTraversalStopsAtItsLimit(t *testing.T) {
	t.Parallel()

	tr := newTraversal(2)
	first, second := tr.visit(), tr.visit()

	requireConditionf(t, first && second, "two visits within the limit")
	requireConditionf(t, !tr.stopped(), "two visits within the limit")
	requireConditionf(t, !tr.visit(), "the third visit passes the limit")
	requireConditionf(t, tr.stopped(), "the third visit passes the limit")
}

func TestTraversalBreachNamesTheLimitAndTheVisits(t *testing.T) {
	t.Parallel()

	tr := newTraversal(2)
	for range 3 {
		tr.visit()
	}

	b := tr.breach()
	assertConditionf(t, b.Configured == 2 && b.Observed == 3, "breach = %+v", b)
	assertConditionf(t, b.Limit == LimitTraversalMaxVisit, "breach = %+v", b)
}

func TestTraversalWithoutALimitNeverStops(t *testing.T) {
	t.Parallel()

	var none *traversal
	assertConditionf(t, none.visit(), "a traversal without a limit stops")
	assertConditionf(t, !none.stopped(), "a traversal without a limit stops")
	assertConditionf(t, newTraversal(0).visit(), "a traversal without a limit stops")
}

func TestSccsOnACycleAreCompleteWithinTheLimitAndIncompleteOverIt(t *testing.T) {
	t.Parallel()

	adj := map[string][]string{"a": {"b"}, "b": {"a"}}
	comps := sccs(adj, newTraversal(10))
	assertConditionf(t, len(comps) == 1, "components = %v", comps)

	limited := newTraversal(1)
	limitedComps := sccs(adj, limited)
	assertConditionf(t, len(limitedComps) == 0 && limited.stopped(), "components = %v incomplete = %v", limitedComps, limited.stopped())
}

func TestWithoutFailedDependentsKeepsTheRequiredBindingsOfOtherProjects(t *testing.T) {
	t.Parallel()

	ws := &workspace.Workspace{Observation: workspace.Observation{Projects: []workspace.Project{{Name: "demo"}, {Name: "pay"}}}}
	all := []string{"demo", "pay"}
	loaded := &binding.Loaded{Bindings: []binding.Binding{
		{ID: "b-pay", ArchitectureRef: "pay-service", Required: true, Match: []binding.Match{{Kind: binding.MatchSourceRoot, Value: "@pay/src/**"}}},
		{ID: "b-demo", ArchitectureRef: "billing", Required: true, Match: []binding.Match{{Kind: binding.MatchSourceRoot, Value: "services/billing/**"}}},
		{ID: "b-name", ArchitectureRef: "other", Required: true, Match: []binding.Match{{Kind: binding.MatchQualifiedName, Value: "x.y"}}},
		{ID: "b-opt", ArchitectureRef: "pay-service", Match: []binding.Match{{Kind: binding.MatchSourceRoot, Value: "@pay/lib/**"}}},
	}}

	got := withoutFailedDependents(loaded, ws, all, []observation.ScopeFailure{{Project: "pay", Reason: "x"}})
	ids := bindingIDs(got.Bindings)
	assertConditionf(t, slices.Equal(ids, []string{"b-demo", "b-opt"}), "kept bindings = %v", ids)

	same := withoutFailedDependents(loaded, ws, all, nil)
	assertConditionf(t, len(same.Bindings) == 4, "no failure keeps all bindings: %d", len(same.Bindings))

	projects := nodeProjects(loaded, ws, all)
	wantProjects := map[string][]string{"pay-service": {"pay"}, "billing": {"demo"}, "other": all}

	for node, want := range wantProjects {
		assertConditionf(t, slices.Equal(projects[node], want), "node projects = %v", projects)
	}
}

// A plan with a `placed-in` relation fetches the occurrence and selector facts, because the workload nodes are
// provider nodes only as endpoints of these facts, also when the workspace declares no environment.
func TestRequiredNativeKindsForAPlacementPlan(t *testing.T) {
	t.Parallel()

	plain := requiredNativeKinds(&workspace.Workspace{}, nil)
	requireConditionf(t, !slices.Contains(plain, "USAGE"), "a run without environments or placement plans fetches USAGE: %v", plain)

	plans := []policy.RulePlan{{Obligation: &policy.ObligationSpec{Relation: policy.RelationSpec{Kind: observation.KindPlacedIn}}}}
	got := requiredNativeKinds(&workspace.Workspace{}, plans)
	assertConditionf(t, slices.Contains(got, "USAGE") && slices.Contains(got, "INFRA_MAPS"), "native kinds of a placement plan = %v", got)

	traversal := []policy.RulePlan{{Traversal: policy.Traversal{EdgeKinds: []observation.CanonicalEdgeKind{observation.KindPlacedIn}}}}
	gotTrav := requiredNativeKinds(&workspace.Workspace{}, traversal)
	assertConditionf(t, slices.Contains(gotTrav, "USAGE"), "native kinds of a placed-in traversal = %v", gotTrav)
}

// CO-CON-032 names the predicate, the status, the scope, and the detail of a record that is not complete: for the
// deployment workload set of an environment with a Terraform source, the detail is the unsupported source.
func TestPredicateReasonsNameTheUnsupportedDeploymentSource(t *testing.T) {
	t.Parallel()

	profile, ok := observation.ProfileFor("0.12.1", observation.AdapterSchema)
	requireConditionf(t, ok, "no profile for CBM 0.12.1")

	index := observation.IndexRecord{Project: "app", GraphGeneration: "g"}
	records := observation.ComputePredicateCoverage(&observation.PredicateInput{
		Families: observation.DeclaredFamilies(profile),
		Projects: []observation.ProjectScope{{Name: "app", Index: &index}},
		Environments: []observation.EnvironmentScope{{
			ID: "production", Projects: []string{"app"}, CrossChecked: true, UnsupportedSources: []string{"terraform/main.tf"},
		}},
	})

	environment := filterPredicateByEnv(records, observation.FamilyDeploymentWorkloadSet, "production")
	reasons := predicateReasons(environment, nil)
	requireConditionf(t, len(reasons) == 1, "reasons = %+v", reasons)

	const want = "predicate coverage not complete: deployment-workload-set is unknown in production: unsupported deployment source: terraform/main.tf"
	requireConditionf(t, reasons[0].Code == diag.CON032 && reasons[0].Message == want, "reasons = %+v", reasons)
}
