package renderer_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/assurance/renderer"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/procexec"
)

func TestIdentifyIsolatesProbe(t *testing.T) {
	t.Setenv("SECRET_X", "1")
	executable := fakeTool(t, "helm", "echo v4.3.1")

	var directory string

	run := func(_ context.Context, _ string, _ []string, opts procexec.Options) (procexec.Result, error) {
		directory = opts.Dir
		if opts.Dir == "" || opts.MaxBuffer <= 0 {
			t.Fatalf("probe is not isolated and bounded: %+v", opts)
		}

		for _, entry := range opts.Env {
			if strings.HasPrefix(entry, "SECRET_X=") {
				t.Fatal("probe inherited a host secret")
			}
		}

		return procexec.Result{Stdout: "v4.3.1"}, nil
	}

	id, err := renderer.Identify(context.Background(), run, "helm", executable)
	if err != nil {
		t.Fatal(err)
	}

	if id.Version != "v4.3.1" || directory == "" {
		t.Fatalf("Identify = %+v, %v", id, err)
	}
}

func TestProbeReturnsUnwrappedCancellation(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := renderer.Probe(ctx, "helm", envOf(map[string]string{"HELM": fakeTool(t, "helm", "echo v4.3.1")}))

	var diagnostic *diag.Error

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Probe cancellation = %v; want context.Canceled", err)
	}

	if errors.Unwrap(err) != nil || errors.As(err, &diagnostic) {
		t.Fatalf("Probe cancellation = %v; want unwrapped context.Canceled", err)
	}
}
