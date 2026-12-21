package render_test

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/assurance"
	"github.com/inclaro/concordia/internal/assurance/render"
	"github.com/inclaro/concordia/internal/diag"
)

// TestHostileHelmChartIsRefusedBeforeAnyProgram: a chart with dependencies that are not vendored and a values file
// that asks for a post-renderer. Nothing is fetched and no program starts, not even the version probe (A38).
func TestHostileHelmChartIsRefusedBeforeAnyProgram(t *testing.T) {
	t.Parallel()

	root := filepath.Join(fixtures(t), "helm-hostile")
	opts := fakeOptions(t, fakeRenderSpec{
		root: root,
		src:  helmSource("production", "chart", "values/post-renderer.yaml"),
		body: minimalManifest,
		run:  forbidden(t),
	})

	res := mustRender(t, opts)

	kinds := gapKinds(res)
	slices.Sort(kinds)
	expectDeep(t, "gaps", kinds, []string{render.GapPostRenderer, render.GapRemoteChartRepo, render.GapUnvendoredDependency})
	expectFailedEmptyResult(t, res)
	assertHostileChartGapDetails(t, res.Gaps)

	if !hasDiag(res, diag.PRV006) {
		t.Errorf("no CO-PRV-006 warning: %+v", res.Diagnostics)
	}
}

func assertHostileChartGapDetails(t *testing.T, gaps []assurance.Gap) {
	t.Helper()

	for _, g := range gaps {
		switch g.Kind {
		case render.GapRemoteChartRepo:
			if !strings.Contains(g.Detail, "redis") || !strings.Contains(g.Detail, "https://charts.example.invalid/stable") {
				t.Errorf("gap %+v does not name the dependency and the repository", g)
			}
		case render.GapUnvendoredDependency:
			if !strings.Contains(g.Detail, "common") {
				t.Errorf("gap %+v does not name the dependency", g)
			}
		}
	}
}

func TestPostRendererRequestIsIgnoredAndPartial(t *testing.T) {
	t.Parallel()

	root := filepath.Join(fixtures(t), "helm-hostile")
	run := &recorder{}

	res := mustRender(t, fakeOptions(t, fakeRenderSpec{
		root: root,
		src:  helmSource("production", "reader", "values/post-renderer.yaml"),
		body: minimalManifest,
		run:  run.run,
	}))

	if res.Coverage != assurance.CoveragePartial {
		t.Errorf("coverage %s, gaps %v", res.Coverage, res.Gaps)
	}

	expectDeep(t, "gaps", gapKinds(res), []string{render.GapPostRenderer})
	expectLen(t, "resources", res.Resources, 1)

	renders := run.renders()
	expectLen(t, "renders", renders, 1)
	assertNoPostRendererArg(t, renders[0])

	if !hasDiag(res, diag.PRV006) {
		t.Errorf("no warning that the request was ignored: %+v", res.Diagnostics)
	}
}

func assertNoPostRendererArg(t *testing.T, args []string) {
	t.Helper()

	for _, arg := range args {
		if arg == "--post-renderer" || strings.Contains(arg, "evil.sh") {
			t.Errorf("the post-renderer reached the command line: %v", args)
		}
	}
}

func TestHostileKustomizeOverlaysAreRefused(t *testing.T) {
	t.Parallel()

	root := filepath.Join(fixtures(t), "kustomize-hostile")

	tests := []struct {
		dir  string
		want []string
	}{
		{dir: "remote-base", want: []string{render.GapRemoteBase, render.GapRemoteBase, render.GapRemoteBase}},
		{dir: "exec-plugin", want: []string{render.GapExecGenerator}},
		{dir: "krm-function", want: []string{render.GapKRMFunction}},
		{dir: "helm-inflation", want: []string{render.GapHelmInflation}},
		{dir: "escape", want: []string{render.GapPathEscape}},
		{dir: "plugin-escape", want: []string{render.GapPathEscape}},
	}

	for _, tc := range tests {
		t.Run(tc.dir, func(t *testing.T) {
			t.Parallel()

			res := mustRender(t, fakeOptions(t, fakeRenderSpec{
				root: root,
				src:  kustomizeSource("production", tc.dir),
				body: minimalManifest,
				run:  forbidden(t),
			}))

			if got := gapKinds(res); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("gaps = %v, want %v", got, tc.want)
			}

			if res.Coverage != assurance.CoverageFailed || len(res.Resources) != 0 {
				t.Errorf("coverage = %s, resources %d", res.Coverage, len(res.Resources))
			}

			if !strings.HasSuffix(tc.dir, "escape") && !hasDiag(res, diag.PRV006) {
				t.Errorf("no CO-PRV-006 warning naming the construct: %+v", res.Diagnostics)
			}
		})
	}
}
