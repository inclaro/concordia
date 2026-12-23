package cli_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/inclaro/concordia/internal/cli"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/workspace"
)

type watchOutput struct {
	cancel context.CancelFunc
	buffer bytes.Buffer
}

func (w *watchOutput) Write(data []byte) (int, error) {
	n, err := w.buffer.Write(data)
	if strings.Contains(w.String(), "SUMMARY") {
		w.cancel()
	}

	return n, err
}

func (w *watchOutput) String() string {
	return w.buffer.String()
}

func TestWatchCLIPrintsThenStopsOnCancellation(t *testing.T) {
	t.Parallel()

	setup := newChkSetup(t, nil, nil)
	setup.cfg.Deps.NewClient = func(*workspace.Workspace, *cli.Context) observation.Client {
		return observation.NewFakeClient(func(tool string, args map[string]any) (any, error) {
			if tool == "index_repository" {
				return map[string]any{"project": "demo", "status": "indexed"}, nil
			}

			return setup.graph.Handler(tool, args)
		}, "")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()

	out := &watchOutput{cancel: cancel}

	var errs bytes.Buffer

	code := cli.Run(ctx, []string{"watch", "--debounce", "200"}, &cli.RunOptions{
		IO: &cli.IO{
			Cwd: setup.dir, Env: setup.cfg.Env, Stdout: out, Stderr: &errs,
		},
		Deps: setup.cfg.Deps,
	})
	if code != diag.Interrupted || !strings.Contains(out.String(), "SUMMARY") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), errs.String())
	}

	if ctx.Err() == context.DeadlineExceeded {
		t.Fatalf("watch stopped on its deadline instead of output cancellation: %v", ctx.Err())
	}
}
