package cli

import (
	"time"

	"github.com/inclaro/concordia/internal/logger"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/workspace"
)

const (
	// defaultCbmExecutable is the CBM executable when no workspace sets one.
	defaultCbmExecutable = "codebase-memory-mcp"
	// fallbackTimeout is the timeout of CBM calls when no workspace loads.
	fallbackTimeout = 30 * time.Second
)

// DefaultClient gives the ProcessClient for the observation settings of the
// workspace. With a nil workspace (`doctor` without a loadable workspace) it
// uses the defaults: the default executable, a timeout of 30 s and no retries.
//
// A run keeps one client for each distinct setting, so a command that connects
// more than once (`watch`) uses one CBM process. The command handler closes
// the clients when it ends (see CloseClients).
func DefaultClient(wsp *workspace.Workspace, app *Context) *observation.ProcessClient {
	return defaultClientWithDiscover(wsp, app, observation.DiscoverRunningExecutable)
}

func defaultClientWithDiscover(wsp *workspace.Workspace, app *Context, discover func() (string, bool)) *observation.ProcessClient {
	opts := defaultProcessOptions(wsp)
	preferredExec := discoverPreferredExecutable(wsp, app, discover)

	settings := clientSettings{
		executable:   opts.Executable,
		preferred:    preferredExec,
		timeout:      opts.Timeout,
		indexTimeout: opts.IndexTimeout,
		retries:      opts.Retries,
	}

	if existing := app.findOpenClient(settings); existing != nil {
		return existing
	}

	opts.OnCall = func(tool string) {
		app.Logger.Trace(logger.TraceEvent{Phase: "observation", Event: "call", AdapterCommand: "tools/call " + tool})
	}

	client := observation.NewProcessClient(opts)
	if preferredExec != "" {
		client.SetPreferredExecutable(preferredExec)
	}

	app.clients = append(app.clients, openClient{settings: settings, client: client})

	return client
}

func defaultProcessOptions(wsp *workspace.Workspace) observation.ProcessOptions {
	if wsp != nil {
		return observation.ProcessOptionsFrom(&wsp.Observation)
	}

	return observation.ProcessOptions{Executable: defaultCbmExecutable, Timeout: fallbackTimeout, IndexTimeout: fallbackTimeout}
}

func canDiscoverDaemon(wsp *workspace.Workspace, app *Context) bool {
	if app.strictPin {
		return false
	}

	if app.IO.Getenv("CI") != "" {
		return false
	}

	if wsp == nil {
		return true
	}

	if wsp.Observation.ExecutableExplicit {
		return false
	}

	return !wsp.Observation.StrictPin
}

func discoverPreferredExecutable(wsp *workspace.Workspace, app *Context, discover func() (string, bool)) string {
	if discover == nil {
		return ""
	}

	if !canDiscoverDaemon(wsp, app) {
		return ""
	}

	running, ok := discover()
	if !ok {
		return ""
	}

	return running
}

func (c *Context) findOpenClient(settings clientSettings) *observation.ProcessClient {
	for _, open := range c.clients {
		if open.settings == settings {
			return open.client
		}
	}

	return nil
}

// clientSettings are the settings that tell two CBM clients apart.
type clientSettings struct {
	executable   string
	preferred    string
	timeout      time.Duration
	indexTimeout time.Duration
	retries      int
}

// openClient is a CBM client that a run made, with its settings.
type openClient struct {
	client   *observation.ProcessClient
	settings clientSettings
}
