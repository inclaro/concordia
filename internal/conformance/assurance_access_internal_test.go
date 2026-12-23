package conformance

import (
	"slices"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/assurance"
	checkverdict "github.com/inclaro/concordia/internal/assurance/checkresult/verdict"
	"github.com/inclaro/concordia/internal/assurance/evaluate"
	"github.com/inclaro/concordia/internal/assurance/evaluate/netpol"
	"github.com/inclaro/concordia/internal/assurance/evidence"
	"github.com/inclaro/concordia/internal/assurance/render"
	"github.com/inclaro/concordia/internal/assurance/renderer"
	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/workspace"
)

func TestPluralOf(t *testing.T) {
	t.Parallel()

	for kind, want := range map[string]string{
		"Secret": "secrets", "ConfigMap": "configmaps", "Ingress": "ingresses", "NetworkPolicy": "networkpolicies", "Deployment": "deployments",
		// A vowel before the final `y`, a kind that is already plural, and the `ch` ending.
		"Gateway": "gateways", "Endpoints": "endpoints", "Batch": "batches",
	} {
		if got := pluralOf(kind); got != want {
			t.Errorf("pluralOf(%s) = %s, want %s", kind, got, want)
		}
	}
}

// judge applies the three gates of the spec to the answers of one pair: an open answer needs no assumption, a closed
// one needs the declared enforcement, and an unknown one keeps its reason.
func TestJudgeAppliesTheExpectationAndTheAssumptionGate(t *testing.T) {
	t.Parallel()

	const enforced = workspace.AssumeNetworkPolicyEnforced

	open := probe{state: stateOpen, label: "tcp/8080", evidence: "NetworkPolicy shop/allow", assumptions: []string{enforced}}
	closed := probe{state: stateClosed, label: "tcp/22", evidence: "NetworkPolicy shop/deny", assumptions: []string{enforced}}
	unknown := probe{state: stateUnknown, label: "tcp/9", reason: ReasonCoverageIncomplete}

	tests := []struct {
		name       string
		expect     string
		want       RuleVerdict
		wantReason UnknownReason
		assumes    []string
		probes     []probe
	}{
		{"denied expected, all closed, declared", policy.ExpectDenied, VerdictPass, "", []string{enforced}, []probe{closed}},
		{"denied expected, all closed, not declared", policy.ExpectDenied, VerdictUnknown, ReasonEnforcementNotDeclared, nil, []probe{closed}},
		{"denied expected, one open", policy.ExpectDenied, VerdictViolation, "", []string{enforced}, []probe{closed, open}},
		{"denied expected, one open, not declared", policy.ExpectDenied, VerdictViolation, "", nil, []probe{closed, open}},
		{"denied expected, closed and unknown", policy.ExpectDenied, VerdictUnknown, ReasonCoverageIncomplete, []string{enforced}, []probe{closed, unknown}},
		{"denied expected, open and unknown", policy.ExpectDenied, VerdictViolation, "", []string{enforced}, []probe{open, unknown}},
		{"allowed expected, one open", policy.ExpectAllowed, VerdictPass, "", nil, []probe{closed, open}},
		{"allowed expected, all closed, declared", policy.ExpectAllowed, VerdictViolation, "", []string{enforced}, []probe{closed}},
		{"allowed expected, all closed, not declared", policy.ExpectAllowed, VerdictUnknown, ReasonEnforcementNotDeclared, nil, []probe{closed}},
		{"allowed expected, unknown", policy.ExpectAllowed, VerdictUnknown, ReasonCoverageIncomplete, []string{enforced}, []probe{unknown}},
		{"no answer", policy.ExpectDenied, VerdictUnknown, ReasonNoEvidenceSupplied, []string{enforced}, nil},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			ask := &accessAsk{
				plan:        &policy.RulePlan{Predicate: policy.Predicate{EffectiveAccess: &policy.EffectiveAccess{Dimension: policy.DimensionNetwork, Expect: test.expect}}},
				declaration: &workspace.AssuranceEvaluator{Assumes: test.assumes},
			}

			got, reason, detail := ask.judge(test.probes)
			if got != test.want || reason != test.wantReason {
				t.Errorf("judge = %s %q (%s), want %s %q", got, reason, detail, test.want, test.wantReason)
			}
		})
	}
}

// With no port in the rule the queries cover the ports of the destination, the numbers that policies name, and one
// port that nothing names: a policy that allows every port must not be missed because the destination declares none.
func TestDestinationPortsIncludeAProbeOutsideEveryRule(t *testing.T) {
	t.Parallel()

	end := 12
	input := &netpol.Input{Policies: []netpol.NetworkPolicy{{Spec: netpol.PolicySpec{Ingress: []netpol.IngressRule{
		{Ports: []netpol.Port{{Port: netpol.PortNumber(1), EndPort: &end}, {Port: netpol.PortName("http")}}},
	}}}}}

	got := destinationPorts(input, &netpol.Workload{Ports: []netpol.ContainerPort{{ContainerPort: 8080}}})

	seen := map[string]bool{}
	for _, port := range got {
		seen[port.String()] = true
	}

	for _, want := range []string{"tcp/1", "tcp/12", "tcp/8080", "tcp/13"} {
		if !seen[want] {
			t.Errorf("ports %v lack %s (the probe is the lowest port that no rule or range covers)", got, want)
		}
	}
}

// A UDP range on another workload must not hide the unnamed TCP probe that exposes an open destination.
func TestDestinationPortsKeepTCPProbeWhenUDPRangeCoversEveryPort(t *testing.T) {
	t.Parallel()

	end := maxPortNumber
	input := &netpol.Input{
		Evidence:   evaluate.EvidenceRendered,
		Namespaces: []netpol.Namespace{{Name: "shop", Coverage: assurance.CoverageComplete}},
		Workloads: []netpol.Workload{
			{Namespace: "shop", Name: "web"},
			{Namespace: "shop", Name: "api", Labels: map[string]string{"app": "api"}},
		},
		Policies: []netpol.NetworkPolicy{
			{
				Metadata: evaluate.ObjectMeta{Namespace: "shop", Name: "udp-other"},
				Spec: netpol.PolicySpec{
					PodSelector: evaluate.LabelSelector{MatchLabels: map[string]string{"app": "other"}},
					Ingress: []netpol.IngressRule{{Ports: []netpol.Port{
						{Protocol: netpol.ProtocolUDP, Port: netpol.PortNumber(1), EndPort: &end},
					}}},
				},
			},
			{
				Metadata: evaluate.ObjectMeta{Namespace: "shop", Name: "tcp-api"},
				Spec: netpol.PolicySpec{
					PodSelector: evaluate.LabelSelector{MatchLabels: map[string]string{"app": "api"}},
					Ingress:     []netpol.IngressRule{{Ports: []netpol.Port{{Protocol: netpol.ProtocolTCP}}}},
				},
			},
		},
	}
	ports := destinationPorts(input, &input.Workloads[1])

	want := []portKey{{netpol.ProtocolTCP, 1}, {netpol.ProtocolUDP, 1}, {netpol.ProtocolUDP, maxPortNumber}}
	if !slices.Equal(ports, want) {
		t.Errorf("ports = %v, want %v", ports, want)
	}

	ask := &accessAsk{
		run:         &assuranceRun{},
		model:       &envModel{},
		plan:        &policy.RulePlan{Predicate: policy.Predicate{EffectiveAccess: &policy.EffectiveAccess{Dimension: policy.DimensionNetwork, Expect: policy.ExpectDenied}}},
		declaration: &workspace.AssuranceEvaluator{Assumes: []string{workspace.AssumeNetworkPolicyEnforced}},
	}
	network := &networkAsker{ask: ask, input: input, evaluator: netpol.New(input)}
	source := &render.Resource{ID: render.ResourceID{Namespace: "shop", Name: "web"}}
	destination := &render.Resource{ID: render.ResourceID{Namespace: "shop", Name: "api"}}
	probes := network.probeAll([]*render.Resource{source}, []*render.Resource{destination})

	outcomes := ask.portOutcomes([2]string{"web", "api"}, probes)
	if len(outcomes) != 1 || outcomes[0].Verdict != VerdictViolation {
		t.Errorf("outcomes = %+v, want a violation through the unnamed TCP port", outcomes)
	}
}

func TestDestinationPortsProbeEachProtocolIndependently(t *testing.T) {
	t.Parallel()

	input := &netpol.Input{Policies: []netpol.NetworkPolicy{{Spec: netpol.PolicySpec{
		Ingress: []netpol.IngressRule{{Ports: []netpol.Port{
			{Protocol: netpol.ProtocolUDP, Port: netpol.PortNumber(1)},
		}}},
		Egress: []netpol.EgressRule{{Ports: []netpol.Port{
			{Protocol: netpol.ProtocolSCTP},
		}}},
	}}}}
	destination := &netpol.Workload{Ports: []netpol.ContainerPort{
		{Protocol: "udp", ContainerPort: 2},
		{ContainerPort: 1},
	}}
	want := []portKey{
		{netpol.ProtocolSCTP, 1},
		{netpol.ProtocolTCP, 1},
		{netpol.ProtocolTCP, 2},
		{netpol.ProtocolUDP, 1},
		{netpol.ProtocolUDP, 2},
		{netpol.ProtocolUDP, 3},
	}

	if got := destinationPorts(input, destination); !slices.Equal(got, want) {
		t.Errorf("ports = %v, want independent probes in protocol order %v", got, want)
	}
}

// A failed source gives its declared namespace the coverage failed; a failed source with no declared namespace makes
// every namespace of the environment unusable, because the missing documents may select or allow anything.
func TestEnvModelCoverageOfAFailedSource(t *testing.T) {
	t.Parallel()

	complete := &render.Result{
		Environment: "production", Tool: workspace.RenderToolPlain, Path: "a", Coverage: assurance.CoverageComplete,
		Resources: []render.Resource{{ID: render.ResourceID{Kind: "Deployment", Namespace: "shop", Name: "web"}}, {ID: render.ResourceID{Kind: "Deployment", Namespace: "pay", Name: "api"}}},
	}
	failedHelm := &render.Result{Environment: "production", Tool: workspace.RenderToolHelm, Path: "chart", Coverage: assurance.CoverageFailed}
	failedPlain := &render.Result{Environment: "production", Tool: workspace.RenderToolPlain, Path: "b", Coverage: assurance.CoverageFailed}

	cfg := &workspace.Assurance{Rendering: &workspace.AssuranceRendering{Sources: []workspace.RenderSource{
		{Environment: "production", Tool: workspace.RenderToolHelm, Path: "chart", Namespace: "shop"},
		{Environment: "production", Tool: workspace.RenderToolPlain, Path: "b"},
	}}}

	named := newEnvModel("production", []*render.Result{complete, failedHelm}, cfg)
	if named.namespaces["shop"] != assurance.CoverageFailed || named.namespaces["pay"] != assurance.CoverageComplete {
		t.Errorf("namespaces = %v, want shop failed and pay complete", named.namespaces)
	}

	unnamed := newEnvModel("production", []*render.Result{complete, failedPlain}, cfg)
	if unnamed.namespaces["shop"] != assurance.CoverageFailed || unnamed.namespaces["pay"] != assurance.CoverageFailed {
		t.Errorf("namespaces = %v, want every namespace failed", unnamed.namespaces)
	}

	if !named.usable() {
		t.Error("an environment with one complete render is usable")
	}

	if (&envModel{renders: []*render.Result{failedHelm}}).usable() {
		t.Error("an environment whose renders all failed is not usable")
	}
}

// The verdict of a check for a control is the worst over the environments that its results cover.
func TestExternalChecksTakeTheWorstEnvironment(t *testing.T) {
	t.Parallel()

	outcome := func(environment, v, reason string) evidence.CheckOutcome {
		return evidence.CheckOutcome{Environment: environment, Outcome: checkverdict.Outcome{Check: "unit-tests", Verdict: v, Reason: reason}}
	}

	ev := &evidence.Evidence{CheckOutcomes: []evidence.CheckOutcome{
		outcome("production", checkverdict.Pass, ""),
		outcome("staging", checkverdict.Unknown, checkverdict.ReasonNoEvidenceSupplied),
	}}

	got := externalChecks(ev, nil)["unit-tests"]
	if got.Verdict != VerdictUnknown || got.Reason != ReasonNoEvidenceSupplied {
		t.Errorf("check = %+v, want unknown no-evidence-supplied", got)
	}

	ev.CheckOutcomes = append(ev.CheckOutcomes, outcome("canary", checkverdict.Violation, ""))

	if got := externalChecks(ev, nil)["unit-tests"]; got.Verdict != VerdictViolation {
		t.Errorf("check = %+v, want violation", got)
	}

	if _, ok := externalChecks(ev, nil)["other"]; ok {
		t.Error("a check that no result names has an entry")
	}

	// Environments that `--environment` excludes have no verdict, so their results never decide the control.
	if got := externalChecks(ev, []string{"canary", "staging"})["unit-tests"]; got.Verdict != VerdictPass {
		t.Errorf("check with canary and staging excluded = %+v, want pass", got)
	}
}

// A check-result rule gives no outcome for an environment that `--environment` excludes, and is not applicable when
// every environment of its results is excluded.
func TestCheckOutcomesLeaveOutExcludedEnvironments(t *testing.T) {
	t.Parallel()

	ev := &evidence.Evidence{CheckOutcomes: []evidence.CheckOutcome{
		{Environment: "production", Outcome: checkverdict.Outcome{Check: "unit-tests", Verdict: checkverdict.Violation}},
		{Environment: "staging", Outcome: checkverdict.Outcome{Check: "unit-tests", Verdict: checkverdict.Pass}},
	}}
	plan := &policy.RulePlan{Predicate: policy.Predicate{CheckResult: &policy.CheckResultRequirement{Check: "unit-tests"}}}

	environmentsOf := func(excluded ...string) []string {
		input := &assuranceIn{assurance: &assuranceRun{ev: ev}, environments: RunEnvironments{Excluded: excluded}}

		outcomes, ok := checkOutcomes(input, plan)
		if !ok {
			t.Fatal("checkOutcomes gave no answer")
		}

		out := make([]string, 0, len(outcomes))
		for i := range outcomes {
			out = append(out, outcomes[i].Environment)
		}

		return out
	}

	if got := environmentsOf(); !slices.Equal(got, []string{"production", "staging"}) {
		t.Errorf("environments = %v, want production and staging", got)
	}

	if got := environmentsOf("production"); !slices.Equal(got, []string{"staging"}) {
		t.Errorf("environments with production excluded = %v, want staging", got)
	}

	if got := environmentsOf("production", "staging"); len(got) != 0 {
		t.Errorf("environments with both excluded = %v, want none (not applicable)", got)
	}
}

// The renderer digest of `assurance.rendered` keeps the one `sha256:` prefix that renderer.Identity carries, so the
// entry matches the `rendererDigest` schema pattern.
func TestRenderedEntryKeepsTheRendererDigest(t *testing.T) {
	t.Parallel()

	const sum = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	ev := &evidence.Evidence{Renders: []*render.Result{{
		Environment: "production", Tool: "helm", Path: "deploy/chart", Coverage: assurance.CoverageComplete,
		Renderer: &renderer.Identity{Name: "helm", Version: "v4.3.1", SHA256: sum},
	}}}

	entries := renderedEntries(ev)
	if len(entries) != 1 {
		t.Fatalf("entries = %+v, want 1 entry", entries)
	}

	if entries[0].RendererDigest != sum || entries[0].ToolVersion != "v4.3.1" {
		t.Fatalf("entries = %+v, want the renderer digest %s", entries, sum)
	}
}

// Two sources rendered by one renderer list it once in `toolchain.assurance.renderers`, sorted by name.
func TestToolchainListsEachRendererOnce(t *testing.T) {
	t.Parallel()

	helm := renderer.Identity{Name: "helm", Version: "v4.3.1", SHA256: "sha256:" + strings.Repeat("1", 64)}
	kustomize := renderer.Identity{Name: "kustomize", Version: "v5.8.3", SHA256: "sha256:" + strings.Repeat("2", 64)}

	ev := &evidence.Evidence{}
	ev.Toolchain.Renderers = []renderer.Identity{kustomize, helm, helm}

	state := &assuranceRun{cfg: &workspace.Assurance{}, ev: ev, report: newAssuranceReport()}
	run := &Run{}
	applyAssurance(state, run)

	if got := run.Toolchain.Assurance.Renderers; !slices.Equal(got, []renderer.Identity{helm, kustomize}) {
		t.Errorf("renderers = %+v, want helm then kustomize, once each", got)
	}
}

func TestEnvModelMatchesInfraResourceBindings(t *testing.T) {
	t.Parallel()

	renders := []*render.Result{{
		Environment: "production",
		Coverage:    assurance.CoverageComplete,
		Resources: []render.Resource{
			{ID: render.ResourceID{Environment: "production", Group: "", Kind: "Secret", Namespace: "knative-serving", Name: "webhook-certs"}},
			{ID: render.ResourceID{Environment: "production", Group: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: "admin"}},
		},
	}}

	model := newEnvModel("production", renders, &workspace.Assurance{})
	bindings := []binding.Binding{
		{
			ID: "b-secret", ArchitectureRef: "webhook-certs",
			Match: []binding.Match{{Kind: binding.MatchInfraResource, Environment: "production", Address: "core/Secret/knative-serving/webhook-certs"}},
		},
		{
			ID: "b-role", ArchitectureRef: "admin-role",
			Match: []binding.Match{{Kind: binding.MatchInfraResource, Environment: "production", Address: "rbac.authorization.k8s.io/ClusterRole/_/admin"}},
		},
	}

	secrets := model.resourcesOf(bindings, "webhook-certs")
	if len(secrets) != 1 || secrets[0].ID.Name != "webhook-certs" {
		t.Fatalf("secrets = %+v, want webhook-certs", secrets)
	}

	roles := model.resourcesOf(bindings, "admin-role")
	if len(roles) != 1 || roles[0].ID.Name != "admin" {
		t.Fatalf("roles = %+v, want admin", roles)
	}
}

func TestRenderedResourceNodesDeduplicateAndSatisfyRequired(t *testing.T) {
	t.Parallel()

	renders := []*render.Result{{
		Environment: "production",
		Coverage:    assurance.CoverageComplete,
		Resources: []render.Resource{
			{ID: render.ResourceID{Environment: "production", Group: "apps", Kind: "Deployment", Namespace: "airflow", Name: "scheduler"}, Location: "chart/templates/scheduler.yaml"},
			{ID: render.ResourceID{Environment: "production", Group: "apps", Kind: "Deployment", Namespace: "airflow", Name: "webserver"}, Location: "chart/templates/webserver.yaml"},
		},
	}}

	ev := &assuranceEvidence{renderedNodes: renderedResourceNodes(renders)}
	existing := []observation.ObservedNode{{
		ObservedID: "cbm:1", Label: "Resource", Environment: "production",
		Properties: map[string]string{"obj_key": "apps/Deployment/airflow/scheduler"},
	}}

	missing := ev.missingRenderedNodes(existing)
	if len(missing) != 1 || missing[0].Properties["obj_key"] != "apps/Deployment/airflow/webserver" {
		t.Fatalf("missing = %+v, want only webserver", missing)
	}

	all := append(slices.Clone(existing), missing...)
	b := []binding.Binding{{
		ID: "b-web", ArchitectureRef: "webserver", Required: true, Cardinality: binding.CardinalityOne,
		Match: []binding.Match{{Kind: binding.MatchWorkload, Environment: "production", APIGroup: "apps", ResourceKind: "Deployment", Namespace: "airflow", Name: "webserver"}},
	}}

	set := binding.Resolve(b, all, nil)
	if set.MatchCounts["b-web"] != 1 {
		t.Fatalf("match count for b-web = %d, want 1", set.MatchCounts["b-web"])
	}

	if len(set.CardinalityBreaches) != 0 {
		t.Fatalf("cardinality breaches = %+v, want none", set.CardinalityBreaches)
	}

	if unbound := ev.unboundAssuranceNodes(&set, missing); unbound != 0 {
		t.Errorf("unbound rendered = %d, want 0", unbound)
	}
}

func TestRenderedResourceNodesReconcileUnresolvedProviderNamespace(t *testing.T) {
	t.Parallel()

	renders := []*render.Result{
		{
			Environment: "production",
			Coverage:    assurance.CoverageComplete,
			Resources: []render.Resource{
				{ID: render.ResourceID{Environment: "production", Group: "apps", Kind: "Deployment", Namespace: "default", Name: "api"}, Location: "k8s/api.yaml"},
				{ID: render.ResourceID{Environment: "production", Group: "apps", Kind: "Deployment", Namespace: "other", Name: "api"}, Location: "k8s/other/api.yaml"},
			},
		},
		{
			Environment: "staging",
			Coverage:    assurance.CoverageComplete,
			Resources: []render.Resource{
				{ID: render.ResourceID{Environment: "staging", Group: "apps", Kind: "Deployment", Namespace: "default", Name: "api"}, Location: "k8s/staging/api.yaml"},
			},
		},
	}

	ev := &assuranceEvidence{renderedNodes: renderedResourceNodes(renders)}
	existing := []observation.ObservedNode{{
		ObservedID: "cbm:api", Label: labelResource, Environment: "production", FilePath: "k8s/api.yaml",
		Properties: map[string]string{"obj_key": "apps/Deployment/?/api"},
	}}

	missing := ev.missingRenderedNodes(existing)
	if len(missing) != 2 {
		t.Fatalf("missing len = %d, want 2 (production/other and staging/default): %+v", len(missing), missing)
	}

	gotKeys := []string{
		missing[0].Environment + ":" + missing[0].Properties["obj_key"],
		missing[1].Environment + ":" + missing[1].Properties["obj_key"],
	}
	wantKeys := []string{
		"production:apps/Deployment/other/api",
		"staging:apps/Deployment/default/api",
	}

	if !slices.Equal(gotKeys, wantKeys) {
		t.Fatalf("missing keys = %v, want %v", gotKeys, wantKeys)
	}

	// Verify a cardinality: one binding without namespace matches only the single provider node (no CO-BND-008).
	bindings := []binding.Binding{
		{
			ID: "b-api", ArchitectureRef: "api", Required: true, Cardinality: binding.CardinalityOne,
			Match: []binding.Match{{Kind: binding.MatchWorkload, Environment: "production", APIGroup: "apps", ResourceKind: "Deployment", Namespace: "", Name: "api"}},
		},
	}
	onlyDefault := &assuranceEvidence{
		renderedNodes: renderedResourceNodes([]*render.Result{{
			Environment: "production",
			Coverage:    assurance.CoverageComplete,
			Resources:   []render.Resource{renders[0].Resources[0]},
		}}),
	}

	defaultMissing := onlyDefault.missingRenderedNodes(existing)
	if len(defaultMissing) != 0 {
		t.Fatalf("defaultMissing = %+v, want none", defaultMissing)
	}

	set := binding.Resolve(bindings, append(slices.Clone(existing), defaultMissing...), nil)
	if set.MatchCounts["b-api"] != 1 {
		t.Fatalf("match count for b-api = %d, want 1", set.MatchCounts["b-api"])
	}

	if len(set.CardinalityBreaches) != 0 {
		t.Fatalf("cardinality breaches = %+v, want none", set.CardinalityBreaches)
	}
}
