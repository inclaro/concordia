package cli

import (
	"context"

	"github.com/inclaro/concordia/internal/lockimpact"
	"github.com/inclaro/concordia/internal/workspace"
)

// latestRunImpactOf evaluates the latest recorded run with the CLI's environment and dependencies.
func latestRunImpactOf(ctx context.Context, app *Context, wsp *workspace.Workspace) (*lockimpact.LatestRun, bool, error) {
	env := checkEnv(app)
	deps := checkDeps(app)

	return lockimpact.EvaluateLatest(ctx, &env, &deps, wsp)
}

// writeUpgradeImpact saves the toolchain impact report and prints its text summary.
func writeUpgradeImpact(ctx context.Context, app *Context, wsp *workspace.Workspace, impact *lockimpact.Report) error {
	if impact == nil {
		return nil
	}

	latest, _, err := latestRunImpactOf(ctx, app, wsp)
	if err != nil {
		return err
	}

	if err := impact.Write(wsp, latest); err != nil {
		return err
	}

	app.Out(impact.Summary())

	return nil
}
