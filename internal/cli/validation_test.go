package cli_test

import (
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/cli"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/workspace"
)

func TestFormatRejectedBeforeWork(t *testing.T) {
	t.Parallel()

	for _, command := range []string{"assessment validate", "assessment status", "assurance validate", "bind validate", "diff", "doctor", "explain R-1", "index", "model validate", "policy verify", "policy list", "render", "trace app", "watch", "check"} {
		t.Run(command, func(t *testing.T) {
			t.Parallel()

			calls := 0
			deps := cli.Deps{NewClient: func(*workspace.Workspace, *cli.Context) observation.Client { calls++; return nil }}

			args := append(strings.Fields(command), "--format", "bogus")

			res := runWith(t, &runConfig{Deps: deps}, args...)
			if res.Code != 2 || !strings.Contains(res.Stderr, "CO-WRK-010") {
				t.Fatalf("result = %+v", res)
			}

			if !strings.Contains(res.Stderr, "--format must be one of:") {
				t.Fatalf("format was not validated: %+v", res)
			}

			if calls != 0 {
				t.Fatalf("client starts = %d", calls)
			}
		})
	}
}

func TestVersionFlagIsNotAnOptionValue(t *testing.T) {
	t.Parallel()

	for _, flag := range []string{"--workspace", "--profile", "--format", "--output", "--fail-on"} {
		t.Run(flag, func(t *testing.T) {
			t.Parallel()

			res := runCLI(t, flag, "--version", "doctor")
			if strings.Contains(res.Stdout, "concordia dev") {
				t.Fatalf("printed version for option value: %+v", res)
			}
		})
	}
}

func TestWaiverRejectsInfiniteDays(t *testing.T) {
	t.Parallel()

	for _, days := range []string{"NaN", "+Inf", "-Inf"} {
		t.Run(days, func(t *testing.T) {
			t.Parallel()

			res := runIn(t, indexDir(t), "waiver", "validate", "--fail-expiring-within", days)
			if res.Code != 2 || !strings.Contains(res.Stderr, "CO-WRK-010") {
				t.Fatalf("result = %+v", res)
			}

			if !strings.Contains(res.Stderr, "--fail-expiring-within must") {
				t.Fatalf("days were not validated: %+v", res)
			}
		})
	}
}

func TestIndexFailedStatusIsAnError(t *testing.T) {
	t.Parallel()

	graph := indexGraph("demo")
	deps := indexDeps(graph, nil)
	client := observation.NewFakeClient(func(tool string, args map[string]any) (any, error) {
		if tool == "index_repository" {
			return map[string]any{"status": "failed", "hint": "index failed"}, nil
		}

		return graph.Handler(tool, args)
	}, "")
	deps.NewClient = func(*workspace.Workspace, *cli.Context) observation.Client { return client }

	res := runWith(t, &runConfig{Dir: indexDir(t), Deps: deps}, "index")
	if !strings.Contains(res.Stderr, "CO-OBS-001") || res.Code == 0 {
		t.Fatalf("result = %+v", res)
	}
}
