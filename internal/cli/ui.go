package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/inclaro/concordia/internal/diag"
)

const (
	defaultUIAddr         = "127.0.0.1:8787"
	uiReadHeaderTimeout   = 5 * time.Second
	uiShutdownGracePeriod = 3 * time.Second
)

type uiOptions struct {
	siteDir string
	addr    string
	results string
	rebuild bool
}

func newUICmd(host *Host) *cobra.Command {
	opts := uiOptions{
		siteDir: defaultSiteDir,
		addr:    defaultUIAddr,
	}

	cmd := &cobra.Command{
		Use:   "ui",
		Short: "Serve the static architecture audit portal locally on localhost",
		Args:  cobra.NoArgs,
		RunE: host.Action(func(ctx context.Context, app *Context, _ []string) (int, error) {
			return diag.OK, uiHandler(ctx, app, &opts)
		}),
	}

	cmd.Flags().StringVar(&opts.siteDir, "site", opts.siteDir, "directory of the static audit portal to serve")
	cmd.Flags().StringVar(&opts.addr, "addr", opts.addr, "local address to bind (default 127.0.0.1:8787)")
	cmd.Flags().StringVar(&opts.results, "results", "", "optional results JSON file to build the site from if missing")
	cmd.Flags().BoolVar(&opts.rebuild, "build", false, "rebuild the static portal before serving")

	return cmd
}

func uiHandler(ctx context.Context, app *Context, opts *uiOptions) error {
	siteAbs, err := ensureStaticPortal(app, opts)
	if err != nil {
		return err
	}

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", opts.addr)
	if err != nil {
		return diag.Fail(diag.WRK099, diag.Detail("listen "+opts.addr+": "+err.Error()))
	}

	server := &http.Server{
		Handler:           NewUIHandler(siteAbs),
		ReadHeaderTimeout: uiReadHeaderTimeout,
	}

	app.Out(fmt.Sprintf("Serving Concordia audit portal (%s) at http://%s\n", filepath.ToSlash(opts.siteDir), listener.Addr().String()))

	return serveUntilCanceled(ctx, server, listener)
}

func ensureStaticPortal(app *Context, opts *uiOptions) (string, error) {
	siteAbs := app.Abs(opts.siteDir)
	indexFile := filepath.Join(siteAbs, "index.html")

	if opts.rebuild || !isFile(indexFile) {
		if _, err := buildStaticSite(app, &exportSiteOptions{
			dir:     opts.siteDir,
			results: opts.results,
		}); err != nil {
			return "", err
		}
	}

	if _, err := os.Stat(indexFile); err != nil {
		return "", diag.Fail(diag.WRK010, diag.Detail("static portal index.html not found at "+indexFile))
	}

	return siteAbs, nil
}

func serveUntilCanceled(ctx context.Context, server *http.Server, listener net.Listener) error {
	errCh := make(chan error, 1)

	go func() {
		errCh <- server.Serve(listener)
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), uiShutdownGracePeriod)
		defer cancel()

		_ = server.Shutdown(shutCtx)

		return nil
	case serveErr := <-errCh:
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			return diag.Fail(diag.WRK099, diag.Detail(serveErr.Error()))
		}

		return nil
	}
}

// NewUIHandler returns an http.Handler that serves the exported static audit
// site directory with cache-busting headers for local inspection.
func NewUIHandler(siteDir string) http.Handler {
	fileServer := http.FileServer(http.Dir(siteDir))

	return http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		if isNoStorePortalPath(req.URL.Path) {
			writer.Header().Set("Cache-Control", "no-store")
		}

		fileServer.ServeHTTP(writer, req)
	})
}

func isNoStorePortalPath(reqPath string) bool {
	switch {
	case reqPath == "/":
		return true
	case strings.HasSuffix(reqPath, ".json"):
		return true
	case strings.HasSuffix(reqPath, ".html"):
		return true
	default:
		return false
	}
}
