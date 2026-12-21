package cli_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/inclaro/concordia/internal/cli"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/workspace"
)

func okProbe(_ context.Context, cmd string, _ []string) *cli.ProbeResult {
	switch cmd {
	case "git":
		return &cli.ProbeResult{Stdout: "git version 2.43.0\n"}
	case "java":
		return &cli.ProbeResult{Stderr: "openjdk version \"21.0.1\"\n"}
	default:
		return nil
	}
}

func clientDeps(client observation.Client, probe func(context.Context, string, []string) *cli.ProbeResult) cli.Deps {
	return cli.Deps{
		NewClient: func(*workspace.Workspace, *cli.Context) observation.Client { return client },
		Probe:     probe,
	}
}

func initialized(t *testing.T) string {
	t.Helper()

	dir := filepath.Join(t.TempDir(), "doctor-repo")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	if res := initIn(t, dir, cbmVersion("0.12.1")); res.Code != 0 {
		t.Fatalf("init: exit code = %d, stderr = %q", res.Code, res.Stderr)
	}

	return dir
}

type capabilityList struct {
	Capabilities []struct {
		Name    string `json:"name"`
		Status  string `json:"status"`
		Detail  string `json:"detail"`
		Version string `json:"version"`
	} `json:"capabilities"`
}

// capState is the status, the detail and the version of one capability in the output of `doctor`.
type capState struct{ Status, Detail, Version string }

func capabilities(t *testing.T, stdout string) map[string]capState {
	t.Helper()

	var list capabilityList
	if err := json.Unmarshal([]byte(stdout), &list); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, stdout)
	}

	out := map[string]capState{}
	for _, c := range list.Capabilities {
		out[c.Name] = capState{c.Status, c.Detail, c.Version}
	}

	return out
}
