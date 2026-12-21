package render_test

import (
	"context"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/assurance/render"
	"github.com/inclaro/concordia/internal/assurance/renderer"
)

func TestResolveRendererWithMatchingPin(t *testing.T) {
	t.Parallel()

	exe, pin := fakeRenderer(t, "echo unused")
	run := &recorder{}

	req := &render.ResolveRequest{Run: run.run, Locate: locator(map[string]string{"helm": exe}), Tool: "helm", Pins: render.Pins{"helm": pin}}

	got, id, err := render.ResolveRenderer(context.Background(), req)
	if err != nil {
		t.Fatalf("ResolveRenderer: %v", err)
	}

	if got != exe && !strings.HasSuffix(got, "fake-renderer") {
		t.Errorf("path = %s", got)
	}

	// The run manifest records name, version, and digest.
	if want := (renderer.Identity{Name: "helm", Version: "v4.3.0", SHA256: pin.SHA256}); id != want {
		t.Errorf("identity = %+v, want %+v", id, want)
	}

	// A pin without the `v` and without the `sha256:` prefix, in upper case, still matches.
	pin.Version = "4.3.0"
	pin.SHA256 = strings.ToUpper(strings.TrimPrefix(pin.SHA256, "sha256:"))
	req.Pins = render.Pins{"helm": pin}

	if _, _, err := render.ResolveRenderer(context.Background(), req); err != nil {
		t.Errorf("a pin in another spelling: %v", err)
	}
}

func TestResolveRendererDoesNotRunUnpinnedBinary(t *testing.T) {
	t.Parallel()

	exe, _ := fakeRenderer(t, "echo unused")
	assertRendererNotStarted(t, exe, nil)
}

func TestResolveRendererWithDifferentDigestDoesNotRun(t *testing.T) {
	t.Parallel()

	exe, pin := fakeRenderer(t, "echo unused")
	pin.SHA256 = strings.Repeat("0", 64)
	assertRendererNotStarted(t, exe, render.Pins{"helm": pin})
}

func assertRendererNotStarted(t *testing.T, exe string, pins render.Pins) {
	t.Helper()

	run := &recorder{}

	_, _, err := render.ResolveRenderer(context.Background(), &render.ResolveRequest{
		Run: run.run, Locate: locator(map[string]string{"helm": exe}), Tool: "helm", Pins: pins,
	})
	expectToolchainPRV003(t, err)

	if len(run.calls) != 0 {
		t.Errorf("renderer was started before its digest was trusted: %v", run.calls)
	}
}

func TestResolveRendererToolchainErrors(t *testing.T) {
	t.Parallel()

	exe, pin := fakeRenderer(t, "echo unused")
	other, _ := fakeRenderer(t, "echo different")

	tests := []struct {
		name   string
		locate renderer.Locator
		pins   render.Pins
		want   []string
	}{
		{name: "renderer is missing", locate: locator(nil), pins: render.Pins{"helm": pin}, want: []string{"helm was not found"}},
		{name: "renderer is not pinned", locate: locator(map[string]string{"helm": exe}), pins: nil, want: []string{"not pinned", pin.SHA256}},
		{name: "pin without digest", locate: locator(map[string]string{"helm": exe}), pins: render.Pins{"helm": {Version: "4.3.0"}}, want: []string{"not pinned"}},
		{
			name: "different digest", locate: locator(map[string]string{"helm": other}), pins: render.Pins{"helm": pin},
			want: []string{"expected helm v4.3.0 (" + pin.SHA256 + ")", "found helm unknown (sha256:"},
		},
		{
			name: "different version", locate: locator(map[string]string{"helm": exe}), pins: render.Pins{"helm": {Version: "4.2.0", SHA256: pin.SHA256}},
			want: []string{"expected helm 4.2.0", "found helm v4.3.0"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, _, err := render.ResolveRenderer(context.Background(), &render.ResolveRequest{
				Locate: tc.locate, Tool: "helm", Pins: tc.pins,
			})
			assertToolchainErrorContains(t, err, tc.want)
		})
	}
}

func assertToolchainErrorContains(t *testing.T, err error, want []string) {
	t.Helper()

	d := expectToolchainPRV003(t, err)

	for _, w := range want {
		if !strings.Contains(d.Message, w) {
			t.Errorf("message %q does not contain %q", d.Message, w)
		}
	}
}

func TestIdentifyReadsRealToolVersion(t *testing.T) {
	t.Parallel()

	_, id := requireRealHelm(t)
	if !isWellFormedIdentity(id) {
		t.Errorf("identity = %+v", id)
	}
}

func isWellFormedIdentity(id renderer.Identity) bool {
	if !strings.HasPrefix(id.Version, "v") {
		return false
	}

	return strings.HasPrefix(id.SHA256, "sha256:") && len(id.SHA256) == len("sha256:")+64
}

func TestRenderStopsWithoutPin(t *testing.T) {
	t.Parallel()

	exe, _ := fakeRenderer(t, "echo unused")
	run := &recorder{}

	res, err := render.Render(context.Background(), &render.Options{
		Root: fixtures(t), Source: *helmSource("production", "helm-shop/chart", "helm-shop/values/production.yaml"),
		Run: run.run, Locate: locator(map[string]string{"helm": exe}),
	})

	expectToolchainPRV003(t, err)
	assertNoRenderedEvidence(t, res)

	if len(run.renders()) != 0 {
		t.Errorf("the renderer rendered: %v", run.renders())
	}
}

func assertNoRenderedEvidence(t *testing.T, res *render.Result) {
	t.Helper()

	if res.Renderer != nil {
		t.Errorf("no rendered evidence from a renderer that failed its pin: %+v", res)
	}

	if len(res.Resources) != 0 || res.OutputDigest != "" {
		t.Errorf("no rendered evidence from a renderer that failed its pin: %+v", res)
	}
}
