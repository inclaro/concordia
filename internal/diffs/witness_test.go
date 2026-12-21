package diffs_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/diffs"
	"github.com/inclaro/concordia/internal/exceptions"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/workspace"
)

type enforcementPrecedenceCase struct {
	name     string
	wantText string
	from     []workspace.EnforcementEntry
	to       []workspace.EnforcementEntry
	wantWit  bool
}

type policySourceWeakeningCase struct {
	input    diffs.WitnessInput
	name     string
	wantText string
	wantNum  int
}

func TestWitnessesDetectsReachabilityFindingsAndGovernanceWeakening(t *testing.T) {
	t.Parallel()

	input := reachabilityAndGovernanceInput()
	witnesses := diffs.Witnesses(input)

	assertWitnessIDsAndCommands(t, witnesses)

	// Expected governance weakenings:
	// control removed + check.unknown + check.minimumCoverage + check.failOn +
	// enforcement + exclude glob + rule disabled + rule confidence + rule onUnknown = 9.
	assertWitnessKindCounts(t, witnesses, map[diffs.WitnessKind]int{
		diffs.WitnessReachability: 1,
		diffs.WitnessFinding:      1,
		diffs.WitnessGovernance:   9,
	})

	// Deterministic IDs across repeated calls.
	again := diffs.Witnesses(input)
	ids1 := witnessIDs(witnesses)
	ids2 := witnessIDs(again)

	if !slices.Equal(ids1, ids2) {
		t.Errorf("witness IDs not deterministic: %v vs %v", ids1, ids2)
	}
}

func TestWitnessesEmptyWhenNoRegressions(t *testing.T) {
	t.Parallel()

	wsp := &workspace.Workspace{
		Check: workspace.Check{
			Unknown:         workspace.UnknownFail,
			MinimumCoverage: 0.95,
			FailOn:          diag.SeverityError,
		},
	}

	witnesses := diffs.Witnesses(diffs.WitnessInput{
		FromWorkspace: wsp,
		ToWorkspace:   wsp,
	})

	assertWitnessCount(t, witnesses, 0)
}

func TestWitnessesDetectsEffectiveAccessOpenings(t *testing.T) {
	t.Parallel()

	witnesses := diffs.Witnesses(effectiveAccessInput())
	assertWitnessCount(t, witnesses, 2)
	assertAllWitnessKind(t, witnesses, diffs.WitnessAccess)
}

func TestWitnessesEnforcementFirstMatchPrecedence(t *testing.T) {
	t.Parallel()

	for _, tc := range enforcementPrecedenceCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertEnforcementPrecedenceCase(t, &tc)
		})
	}
}

func TestWitnessesPreservesNonDefaultEndpointsInRatifyCommand(t *testing.T) {
	t.Parallel()

	wits := diffs.Witnesses(endpointsFixtureInput(&diffs.WitnessEndpoints{
		From: "origin/main",
		To:   "my dir/head.json",
	}))
	assertWitnessCount(t, wits, 4)
	assertRatifyCommands(t, wits, " --from origin/main --to 'my dir/head.json'")

	defaultWits := diffs.Witnesses(endpointsFixtureInput(&diffs.WitnessEndpoints{
		From: "HEAD",
		To:   "worktree",
	}))
	assertRatifyCommands(t, defaultWits, "")
}

func TestQuoteCLIArg(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "relative arg", in: "base.json", want: "base.json"},
		{name: "git ref", in: "origin/main", want: "origin/main"},
		{name: "windows path with tilde and backslashes", in: `C:\Users\RUNNER~1\base.json`, want: `'C:\Users\RUNNER~1\base.json'`},
		{name: "space in path", in: "my dir/head.json", want: "'my dir/head.json'"},
		{name: "single quote", in: "a'b", want: `'a'\''b'`},
		{name: "empty", in: "", want: "''"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := diffs.QuoteCLIArg(tc.in); got != tc.want {
				t.Errorf("QuoteCLIArg(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestWitnessesDetectsCustomPolicySourceWeakening(t *testing.T) {
	t.Parallel()

	for _, tc := range customPolicySourceCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertPolicySourceCase(t, &tc)
		})
	}
}

func assertWitnessCount(t *testing.T, witnesses []diffs.BehavioralWitness, want int) {
	t.Helper()

	if len(witnesses) != want {
		t.Fatalf("got %d witnesses, want %d: %+v", len(witnesses), want, witnesses)
	}
}

func assertWitnessIDsAndCommands(t *testing.T, witnesses []diffs.BehavioralWitness) {
	t.Helper()

	for i := range witnesses {
		w := &witnesses[i]
		if !strings.HasPrefix(w.ID, "wit-") {
			t.Errorf("witness %d has unexpected id %q", i, w.ID)
		}

		if !strings.Contains(w.RatifyCommand, w.ID) {
			t.Errorf("witness %s missing ratify command", w.ID)
		}
	}
}

func assertWitnessKindCounts(
	t *testing.T,
	witnesses []diffs.BehavioralWitness,
	want map[diffs.WitnessKind]int,
) {
	t.Helper()

	got := map[diffs.WitnessKind]int{}
	for i := range witnesses {
		got[witnesses[i].Kind]++
	}

	for kind, wantCount := range want {
		if got[kind] != wantCount {
			t.Errorf("%s witnesses = %d, want %d (all=%+v)", kind, got[kind], wantCount, witnesses)
		}
	}
}

func witnessIDs(witnesses []diffs.BehavioralWitness) []string {
	ids := make([]string, len(witnesses))
	for i := range witnesses {
		ids[i] = witnesses[i].ID
	}

	return ids
}

func assertAllWitnessKind(t *testing.T, witnesses []diffs.BehavioralWitness, want diffs.WitnessKind) {
	t.Helper()

	for i := range witnesses {
		if witnesses[i].Kind != want {
			t.Errorf("witness[%d].Kind = %q, want %q", i, witnesses[i].Kind, want)
		}
	}
}

func assertRatifyCommands(t *testing.T, witnesses []diffs.BehavioralWitness, suffix string) {
	t.Helper()

	for i := range witnesses {
		want := "concordia ratify --witness " + witnesses[i].ID + suffix
		if witnesses[i].RatifyCommand != want {
			t.Errorf("witness[%d].RatifyCommand = %q, want %q", i, witnesses[i].RatifyCommand, want)
		}
	}
}

func assertWitnessTextContainsAll(t *testing.T, witness *diffs.BehavioralWitness, needles []string) {
	t.Helper()

	joined := witness.Summary + " " + strings.Join(witness.Evidence, " ")
	for _, needle := range needles {
		if !strings.Contains(joined, needle) {
			t.Errorf("witness text %q missing %q", joined, needle)
		}
	}
}

func assertEnforcementPrecedenceCase(t *testing.T, tc *enforcementPrecedenceCase) {
	t.Helper()

	wits := diffs.Witnesses(diffs.WitnessInput{
		FromWorkspace: &workspace.Workspace{Check: workspace.Check{Enforcement: tc.from}},
		ToWorkspace:   &workspace.Workspace{Check: workspace.Check{Enforcement: tc.to}},
	})

	if !tc.wantWit {
		assertWitnessCount(t, wits, 0)

		return
	}

	assertWitnessCount(t, wits, 1)
	assertAllWitnessKind(t, wits, diffs.WitnessGovernance)
	assertWitnessTextContainsAll(t, &wits[0], []string{tc.wantText, "mandatory", "advisory"})
}

func assertPolicySourceCase(t *testing.T, tc *policySourceWeakeningCase) {
	t.Helper()

	wits := diffs.Witnesses(tc.input)
	assertWitnessCount(t, wits, tc.wantNum)

	if tc.wantNum == 0 {
		return
	}

	w := &wits[0]
	if w.Kind != diffs.WitnessGovernance || w.Severity != diffs.WitnessHigh {
		t.Errorf("got kind=%q severity=%q, want %q %q", w.Kind, w.Severity, diffs.WitnessGovernance, diffs.WitnessHigh)
	}

	assertWitnessTextContainsAll(t, w, []string{tc.wantText})
}

func reachabilityAndGovernanceInput() diffs.WitnessInput {
	fromRun, toRun := reachabilityFixtureRuns()
	fromWsp, toWsp := governanceWeakeningWorkspaces()

	return diffs.WitnessInput{
		FromModel: &intent.ArchitectureModel{
			Controls: []intent.ControlAttachment{{ControlID: "CTRL-TLS", Scope: intent.ControlScope{Level: intent.ScopeArchitecture}}},
		},
		ToModel:       &intent.ArchitectureModel{},
		FromRun:       fromRun,
		ToRun:         toRun,
		FromWorkspace: fromWsp,
		ToWorkspace:   toWsp,
	}
}

func reachabilityFixtureRuns() (fromRun, toRun *conformance.Run) {
	fromRun = &conformance.Run{
		Reconciliation: []conformance.ReconciliationEntry{
			{From: "api", To: "orders", Classification: conformance.ClassConforming},
		},
		Findings: []conformance.Finding{},
	}
	toRun = &conformance.Run{
		Reconciliation: []conformance.ReconciliationEntry{
			{From: "api", To: "orders", Classification: conformance.ClassConforming},
			{From: "web", To: "payments-db", Classification: conformance.ClassContradiction},
		},
		Findings: []conformance.Finding{
			{
				Fingerprint: "fp-new-1",
				RuleID:      "ARCH-NET-001",
				Message:     "web reaches payments-db directly",
				Disposition: exceptions.DispositionActive,
				Location:    &conformance.Location{Path: "web/handler.go", Line: 42},
			},
		},
	}

	return fromRun, toRun
}

func governanceWeakeningWorkspaces() (fromWsp, toWsp *workspace.Workspace) {
	disabled := false
	fromWsp = &workspace.Workspace{
		Check: workspace.Check{
			Unknown:         workspace.UnknownFail,
			MinimumCoverage: 0.95,
			FailOn:          diag.SeverityWarning,
			Enforcement:     []workspace.EnforcementEntry{{Pack: "core", Mode: "mandatory"}},
		},
		Observation: workspace.Observation{
			Projects: []workspace.Project{{Name: "app", Exclude: []string{"vendor/**"}}},
		},
		Policies: workspace.Policies{
			Packs: []workspace.PolicyPackUse{{Use: "builtin:core", Rules: map[string]workspace.RuleOverride{}}},
		},
	}
	toWsp = &workspace.Workspace{
		Check: workspace.Check{
			Unknown:         workspace.UnknownIgnore,
			MinimumCoverage: 0.50,
			FailOn:          diag.SeverityError,
			Enforcement:     []workspace.EnforcementEntry{{Pack: "core", Mode: "advisory"}},
		},
		Observation: workspace.Observation{
			Projects: []workspace.Project{{Name: "app", Exclude: []string{"vendor/**", "legacy/**"}}},
		},
		Policies: workspace.Policies{
			Packs: []workspace.PolicyPackUse{
				{
					Use: "builtin:core",
					Rules: map[string]workspace.RuleOverride{
						"ARCH-NET-001": {
							Enabled: &disabled,
							Evidence: &workspace.RuleEvidenceOverride{
								MinimumConfidence: "heuristic",
								OnUnknown:         "warn",
							},
						},
					},
				},
			},
		},
	}

	return fromWsp, toWsp
}

func effectiveAccessInput() diffs.WitnessInput {
	return diffs.WitnessInput{
		FromRun: &conformance.Run{
			Assurance: &conformance.AssuranceReport{
				Evaluations: []conformance.EvaluationEntry{
					{
						Environment: "production",
						Kind:        "network-policy",
						Query:       "tcp/5432 from web to db",
						Verdict:     "denied",
						Policies:    []string{"deny-db"},
					},
					{
						Environment: "production",
						Kind:        "rbac",
						Query:       "get secrets/db in prod for ServiceAccount web",
						Verdict:     "not-granted",
					},
				},
			},
		},
		ToRun: &conformance.Run{
			Assurance: &conformance.AssuranceReport{
				Evaluations: []conformance.EvaluationEntry{
					{
						Environment: "production",
						Kind:        "network-policy",
						Query:       "tcp/5432 from web to db",
						Verdict:     "allowed",
						Policies:    []string{"allow-db"},
					},
					{
						Environment: "production",
						Kind:        "rbac",
						Query:       "get secrets/db in prod for ServiceAccount web",
						Verdict:     "granted",
						Policies:    []string{"Role/read-secrets"},
					},
				},
			},
		},
	}
}

func endpointsFixtureInput(endpoints *diffs.WitnessEndpoints) diffs.WitnessInput {
	return diffs.WitnessInput{
		FromRun: &conformance.Run{
			Findings: []conformance.Finding{},
			Assurance: &conformance.AssuranceReport{
				Evaluations: []conformance.EvaluationEntry{
					{Environment: "prod", Kind: "rbac", Query: "get secret", Verdict: "denied"},
				},
			},
		},
		ToRun: &conformance.Run{
			Reconciliation: []conformance.ReconciliationEntry{
				{From: "web", To: "db", Classification: conformance.ClassContradiction},
			},
			Findings: []conformance.Finding{
				{Fingerprint: "fp-1", RuleID: "CORE-DB-001", Message: "violation", Disposition: exceptions.DispositionActive},
			},
			Assurance: &conformance.AssuranceReport{
				Evaluations: []conformance.EvaluationEntry{
					{Environment: "prod", Kind: "rbac", Query: "get secret", Verdict: "granted"},
				},
			},
		},
		FromWorkspace: &workspace.Workspace{Check: workspace.Check{Unknown: workspace.UnknownFail}},
		ToWorkspace:   &workspace.Workspace{Check: workspace.Check{Unknown: workspace.UnknownIgnore}},
		Endpoints:     endpoints,
	}
}

func enforcementPrecedenceCases() []enforcementPrecedenceCase {
	return []enforcementPrecedenceCase{
		{
			name: "reordered advisory pack entry ahead of mandatory rule entry",
			from: []workspace.EnforcementEntry{
				{Pack: "core", Rules: []string{"CORE-DB-001"}, Mode: "mandatory"},
				{Pack: "core", Mode: "advisory"},
			},
			to: []workspace.EnforcementEntry{
				{Pack: "core", Mode: "advisory"},
				{Pack: "core", Rules: []string{"CORE-DB-001"}, Mode: "mandatory"},
			},
			wantWit:  true,
			wantText: "core|||CORE-DB-001",
		},
		{
			name: "inserted shadowing advisory pack entry before mandatory rule entry",
			from: []workspace.EnforcementEntry{
				{Pack: "core", Rules: []string{"CORE-DB-001"}, Mode: "mandatory"},
			},
			to: []workspace.EnforcementEntry{
				{Pack: "core", Mode: "advisory"},
				{Pack: "core", Rules: []string{"CORE-DB-001"}, Mode: "mandatory"},
			},
			wantWit:  true,
			wantText: "core|||CORE-DB-001",
		},
		{
			name: "inserted shadowing advisory rule entry before mandatory pack entry",
			from: []workspace.EnforcementEntry{
				{Pack: "core", Mode: "mandatory"},
			},
			to: []workspace.EnforcementEntry{
				{Pack: "core", Rules: []string{"CORE-DB-001"}, Mode: "advisory"},
				{Pack: "core", Mode: "mandatory"},
			},
			wantWit:  true,
			wantText: "core|||CORE-DB-001",
		},
		{
			name: "inserted shadowing advisory pack entry before mandatory env entry",
			from: []workspace.EnforcementEntry{
				{Pack: "core", Environment: "production", Mode: "mandatory"},
			},
			to: []workspace.EnforcementEntry{
				{Pack: "core", Mode: "advisory"},
				{Pack: "core", Environment: "production", Mode: "mandatory"},
			},
			wantWit:  true,
			wantText: "core||production|",
		},
		{
			name: "removing already-shadowed mandatory entry is not a weakening",
			from: []workspace.EnforcementEntry{
				{Pack: "core", Mode: "advisory"},
				{Pack: "core", Rules: []string{"CORE-DB-001"}, Mode: "mandatory"},
			},
			to: []workspace.EnforcementEntry{
				{Pack: "core", Mode: "advisory"},
			},
			wantWit: false,
		},
	}
}

func policyFilesWorkspace(files ...string) *workspace.Workspace {
	return &workspace.Workspace{Policies: workspace.Policies{Files: files}}
}

func policyInputRun(refs ...conformance.InputRef) *conformance.Run {
	return &conformance.Run{Inputs: conformance.RunInputs{Policies: refs}}
}

func customPolicySourceCases() []policySourceWeakeningCase {
	return append(workspacePolicyFileCases(), runPolicyInputCases()...)
}

func workspacePolicyFileCases() []policySourceWeakeningCase {
	return []policySourceWeakeningCase{
		{
			name: "workspace policies.files glob removed",
			input: diffs.WitnessInput{
				FromWorkspace: policyFilesWorkspace("policies/**/*.policy.yaml", "custom/*.policy.yaml"),
				ToWorkspace:   policyFilesWorkspace("policies/**/*.policy.yaml"),
			},
			wantNum:  1,
			wantText: "custom/*.policy.yaml",
		},
		{
			name: "workspace policies.files glob added is not weakening",
			input: diffs.WitnessInput{
				FromWorkspace: policyFilesWorkspace("policies/**/*.policy.yaml"),
				ToWorkspace:   policyFilesWorkspace("policies/**/*.policy.yaml", "extra/*.policy.yaml"),
			},
			wantNum: 0,
		},
	}
}

func runPolicyInputCases() []policySourceWeakeningCase {
	return []policySourceWeakeningCase{
		{
			name: "run input policy file removed",
			input: diffs.WitnessInput{
				FromRun: policyInputRun(conformance.InputRef{Path: "policies/custom.policy.yaml", Digest: "sha256:aaa"}),
				ToRun:   policyInputRun(),
			},
			wantNum:  1,
			wantText: "policies/custom.policy.yaml",
		},
		{
			name: "run input policy file digest changed",
			input: diffs.WitnessInput{
				FromRun: policyInputRun(conformance.InputRef{Path: "policies/custom.policy.yaml", Digest: "sha256:aaa"}),
				ToRun:   policyInputRun(conformance.InputRef{Path: "policies/custom.policy.yaml", Digest: "sha256:bbb"}),
			},
			wantNum:  1,
			wantText: "sha256:bbb",
		},
		{
			name: "run input policy file replaced at different path with different digest",
			input: diffs.WitnessInput{
				FromRun: policyInputRun(conformance.InputRef{Path: "policies/custom.policy.yaml", Digest: "sha256:aaa"}),
				ToRun:   policyInputRun(conformance.InputRef{Path: "policies/other.policy.yaml", Digest: "sha256:bbb"}),
			},
			wantNum:  1,
			wantText: "policies/custom.policy.yaml",
		},
		{
			name: "run input policy file renamed with identical digest keeps identity",
			input: diffs.WitnessInput{
				FromRun: policyInputRun(conformance.InputRef{Path: "policies/custom.policy.yaml", Digest: "sha256:aaa"}),
				ToRun:   policyInputRun(conformance.InputRef{Path: "policies/renamed.policy.yaml", Digest: "sha256:aaa"}),
			},
			wantNum: 0,
		},
		{
			name: "removing one of two identical-digest policy files still emits witness",
			input: diffs.WitnessInput{
				FromRun: policyInputRun(
					conformance.InputRef{Path: "policies/a.policy.yaml", Digest: "sha256:aaa"},
					conformance.InputRef{Path: "policies/b.policy.yaml", Digest: "sha256:aaa"},
				),
				ToRun: policyInputRun(conformance.InputRef{Path: "policies/b.policy.yaml", Digest: "sha256:aaa"}),
			},
			wantNum:  1,
			wantText: "policies/a.policy.yaml",
		},
		{
			name: "removing pack from both workspace and run does not duplicate witness",
			input: diffs.WitnessInput{
				FromWorkspace: &workspace.Workspace{
					Policies: workspace.Policies{Packs: []workspace.PolicyPackUse{{Use: "builtin:core"}}},
				},
				ToWorkspace: &workspace.Workspace{},
				FromRun:     policyInputRun(conformance.InputRef{Path: "builtin:core", Digest: "sha256:core"}),
				ToRun:       &conformance.Run{},
			},
			wantNum:  1,
			wantText: "builtin:core",
		},
	}
}
