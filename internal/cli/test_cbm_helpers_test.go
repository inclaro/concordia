package cli_test

import (
	"context"
	"errors"

	"github.com/inclaro/concordia/internal/cli"
	"github.com/inclaro/concordia/internal/observation"
)

func cbmVersion(version string) cli.Deps {
	return cli.Deps{Cbm: &cli.CbmDeps{Find: func(context.Context) cli.CbmBuild { return cli.CbmBuild{Version: version} }}}
}

func fakeCbm(version string, projects ...string) *observation.FakeClient {
	return observation.NewFakeClient(func(tool string, _ map[string]any) (any, error) {
		if tool != "list_projects" {
			return nil, errors.New("unexpected " + tool)
		}

		list := []map[string]any{}
		for _, name := range projects {
			list = append(list, map[string]any{"name": name})
		}

		return map[string]any{"projects": list}, nil
	}, version)
}
