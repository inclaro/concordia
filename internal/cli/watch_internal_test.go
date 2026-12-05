package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/exceptions"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/testutil"
	"github.com/inclaro/concordia/internal/workspace"
)

func watchRun(code int, verdict conformance.RuleVerdict, fingerprints ...string) *conformance.Run {
	run := &conformance.Run{
		Rules:   []conformance.RuleResult{{RuleID: "R1", Verdict: verdict}},
		Summary: conformance.RunSummary{ExitCode: code},
	}
	for _, fp := range fingerprints {
		run.Findings = append(run.Findings, conformance.Finding{
			Fingerprint: fp, RuleID: "R1", Message: "m", Disposition: exceptions.DispositionActive,
			Location: &conformance.Location{Path: "a.go", Line: 3},
		})
	}

	return run
}

func types(list []transition) []string {
	out := make([]string, len(list))
	for i := range list {
		out[i] = list[i].Type
	}

	return out
}

func TestTransitions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		prev, next *conformance.Run
		want       []string
	}{
		{"first cycle", nil, watchRun(1, "violation", "f1"), []string{"new", "summary"}},
		{"verdict change", watchRun(1, "violation", "f1"), watchRun(0, "pass"), []string{"verdict", "resolved", "summary"}},
		{"new finding", watchRun(1, "violation", "f1"), watchRun(1, "violation", "f1", "f2"), []string{"new"}},
		{"unchanged", watchRun(1, "violation", "f1"), watchRun(1, "violation", "f1"), nil},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := types(transitions(tc.prev, tc.next))
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}

			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("got %v, want %v", got, tc.want)
				}
			}
		})
	}
}

func TestTickDecisionStableChangeStartsCycle(t *testing.T) {
	t.Parallel()

	gen := func() string { return "g" }
	s := &tickState{lastKey: "a", lastGeneration: "g"}

	steps := []struct {
		key  string
		want tickAction
	}{
		{"a", tickNone},
		{"b", tickNone},          // changed: pending
		{"b", tickIndexAndCheck}, // stable: cycle
		{"b", tickNone},          // lastKey updated: nothing more
		{"c", tickNone},          // changed again
		{"d", tickNone},          // still changing: new pending
		{"d", tickIndexAndCheck},
	}

	for i, st := range steps {
		if got := s.decide(st.key, gen); got != st.want {
			t.Fatalf("step %d key %q: got %d want %d", i, st.key, got, st.want)
		}

		if st.want == tickIndexAndCheck {
			s.lastKey = st.key // A successful cycle acknowledges the source state.
		}
	}
}

func TestTickDecisionRevertedChangeAndGeneration(t *testing.T) {
	t.Parallel()

	generation := "g1"
	gen := func() string { return generation }
	s := &tickState{lastKey: "a", lastGeneration: "g1"}

	if got := s.decide("b", gen); got != tickNone {
		t.Fatalf("pending: got %d", got)
	}

	if got := s.decide("a", gen); got != tickNone || s.pending {
		t.Fatalf("revert: got %d pending %v", got, s.pending)
	}

	generation = "g2"

	if got := s.decide("a", gen); got != tickCheckOnly {
		t.Fatalf("generation change: got %d", got)
	}
}

func TestWatchTickOnceCancelled(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	// Any source read or cycle would dereference the deliberately absent dependencies.
	done, code := (&watcher{}).tickOnce(ctx)
	if !done || code != diag.Interrupted {
		t.Fatalf("cancelled tick = %v, %d", done, code)
	}
}

func TestWatchPrintSanitizesTerminalEscapes(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer

	w := &watcher{app: &Context{IO: IO{Stdout: &out}}}
	w.print(&transition{Type: transitionNew, Message: "\x1b[31mx"})

	if strings.ContainsRune(out.String(), '\x1b') || !strings.Contains(out.String(), "x") {
		t.Fatalf("unsafe or missing message: %q", out.String())
	}
}

const watchWorkspace = `apiVersion: concordia.io/v1alpha1
kind: Workspace
metadata: {name: watch}
architecture: {source: architecture.json}
observation:
  projects:
    - {name: demo, root: .}
projection: {output: diagrams}
`

func newTestWatcher(t *testing.T) (monitor *watcher, stdout, stderr *bytes.Buffer) {
	t.Helper()

	root := t.TempDir()
	testutil.WriteTree(t, root, map[string]string{
		"concordia.yaml": watchWorkspace,
		"architecture.json": `{"$schema":"https://calm.finos.org/release/1.2/meta/calm.json","nodes":[
{"unique-id":"service","node-type":"service","name":"Service","description":"Service"}],"relationships":[]}`,
	})

	var out, errs bytes.Buffer

	graph := testutil.NewFakeGraph("demo", nil, nil)
	app := NewContext(&GlobalOptions{Workspace: "concordia.yaml"}, &IO{
		Cwd: root, Stdout: &out, Stderr: &errs,
	}, Deps{
		NewGit: func(string) workspace.GitPort { return &workspace.FakeGit{Rev: "abc123"} },
		NewClient: func(*workspace.Workspace, *Context) observation.Client {
			return observation.NewFakeClient(func(tool string, args map[string]any) (any, error) {
				if tool == "index_repository" {
					return map[string]any{"project": "demo", "status": "indexed"}, nil
				}

				return graph.Handler(tool, args)
			}, "")
		},
	}, BuildInfo{})
	t.Cleanup(app.CloseClients)

	wsp, err := app.LoadWorkspace()
	if err != nil {
		t.Fatal(err)
	}

	return &watcher{app: app, wsp: wsp, opts: &watchOptions{}}, &out, &errs
}

func TestWatchReloadsChangedWorkspace(t *testing.T) {
	t.Parallel()

	w, _, errs := newTestWatcher(t)
	w.cycle(t.Context(), true)

	if w.prev == nil {
		t.Fatalf("initial cycle failed: %s", errs)
	}

	old := w.sourceKey(t.Context())
	testutil.WriteTree(t, w.wsp.Root, map[string]string{
		"concordia.yaml": strings.Replace(watchWorkspace, "output: diagrams", "output: revised", 1),
	})

	if w.sourceKey(t.Context()) == old {
		t.Fatal("workspace edit did not change the source key")
	}

	w.opts.render = true
	w.tickOnce(t.Context())
	w.tickOnce(t.Context())

	if _, err := os.Stat(filepath.Join(w.wsp.Root, "revised", "workspace.dsl")); err != nil {
		t.Fatalf("reloaded render output missing: %v; stderr: %s", err, errs)
	}

	if w.wsp.Projection.Output != "revised" {
		t.Fatalf("watch retained old workspace: %s", w.wsp.Projection.Output)
	}
}

func TestWatchRetriesFailedRender(t *testing.T) {
	t.Parallel()

	w, out, errs := newTestWatcher(t)
	w.opts.render = true

	blocked := filepath.Join(w.wsp.Root, "diagrams", "workspace.dsl")
	if err := os.MkdirAll(blocked, 0o755); err != nil {
		t.Fatal(err)
	}

	w.cycle(t.Context(), true)

	if !strings.Contains(errs.String(), "CO-REP-001") {
		t.Fatalf("expected render failure: %s", errs)
	}

	if strings.Contains(out.String(), "SUMMARY") {
		t.Fatalf("failed cycle was published: %s", out)
	}

	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}

	w.tickOnce(t.Context())
	w.tickOnce(t.Context())

	if _, err := os.Stat(blocked); err != nil {
		t.Fatalf("render was not retried: %v; stderr: %s", err, errs)
	}

	if !strings.Contains(out.String(), "SUMMARY") {
		t.Fatalf("successful retry was not published: %s", out)
	}
}

func TestWatchRetriesInvalidWorkspaceReload(t *testing.T) {
	t.Parallel()

	w, out, errs := newTestWatcher(t)
	w.cycle(t.Context(), true)

	if w.prev == nil {
		t.Fatalf("initial cycle failed: %s", errs)
	}

	out.Reset()
	testutil.WriteTree(t, w.wsp.Root, map[string]string{"concordia.yaml": "kind: ["})
	w.tickOnce(t.Context())
	w.tickOnce(t.Context())

	if !strings.Contains(errs.String(), "CO-WRK-002") {
		t.Fatalf("reload error not reported: %s", errs)
	}

	errs.Reset()
	w.tickOnce(t.Context())
	w.tickOnce(t.Context())

	if !strings.Contains(errs.String(), "CO-WRK-002") || out.Len() != 0 {
		t.Fatalf("failed reload was acknowledged: stdout %q, stderr %q", out, errs)
	}
}
