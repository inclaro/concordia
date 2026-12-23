package cli

import (
	"testing"

	"github.com/inclaro/concordia/internal/workspace"
)

func TestDefaultClientDiscoveryRespectsExecutableExplicit(t *testing.T) {
	t.Parallel()

	discoveredPath := "/opt/cbm/bin/codebase-memory-mcp"

	cases := []struct {
		name          string
		wantPreferred string
		explicit      bool
		wantCalled    bool
	}{
		{
			name:          "defaulted executable runs daemon discovery",
			explicit:      false,
			wantCalled:    true,
			wantPreferred: discoveredPath,
		},
		{
			name:          "explicit executable skips daemon discovery even when matching default",
			explicit:      true,
			wantCalled:    false,
			wantPreferred: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			app := &Context{}
			wsp := &workspace.Workspace{
				Observation: workspace.Observation{
					Executable:         workspace.DefaultExecutable,
					ExecutableExplicit: tc.explicit,
				},
			}

			called := false
			client := defaultClientWithDiscover(wsp, app, func() (string, bool) {
				called = true

				return discoveredPath, true
			})

			if called != tc.wantCalled {
				t.Fatalf("daemon discovery called = %v, want %v", called, tc.wantCalled)
			}

			assertSinglePreferredClient(t, app, client, tc.wantPreferred)
		})
	}
}

func assertSinglePreferredClient(t *testing.T, app *Context, client any, wantPreferred string) {
	t.Helper()

	if client == nil {
		t.Fatalf("expected non-nil client, got nil")
	}

	if len(app.clients) != 1 {
		t.Fatalf("expected 1 recorded client, got %+v", app.clients)
	}

	if app.clients[0].settings.preferred != wantPreferred {
		t.Fatalf("expected preferred=%q recorded in clientSettings, got %+v", wantPreferred, app.clients)
	}
}
