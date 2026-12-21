package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/inclaro/concordia/internal/bundle/export"
	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/diffs"
	"github.com/inclaro/concordia/internal/prove"
	"github.com/inclaro/concordia/internal/reporting"
)

const defaultSiteDir = "build/concordia/site"

type exportSiteOptions struct {
	results   string
	witnesses string
	proofCard string
	stats     string
	dir       string
	title     string
}

func newExportSiteCmd(host *Host) *cobra.Command {
	opts := exportSiteOptions{}

	cmd := &cobra.Command{
		Use:   "site",
		Short: "Export a zero-server, CI-publishable static HTML/JS architecture audit portal",
		Args:  cobra.NoArgs,
		RunE: host.Action(func(_ context.Context, app *Context, _ []string) (int, error) {
			return diag.OK, exportSiteHandler(app, &opts)
		}),
	}

	cmd.Flags().StringVar(&opts.results, "results", "", "results JSON file to embed (defaults to workspace report path)")
	cmd.Flags().StringVar(&opts.witnesses, "witnesses", "", "optional diff JSON or behavioral witnesses JSON file")
	cmd.Flags().StringVar(&opts.proofCard, "proof-card", "", "optional policy prove JSON file")
	cmd.Flags().StringVar(&opts.stats, "stats", "", "optional stats JSON file")
	cmd.Flags().StringVar(&opts.dir, "dir", "", "output directory for the static site (defaults to --output or build/concordia/site)")
	cmd.Flags().StringVar(&opts.title, "title", "", "portal title (defaults to workspace metadata.name)")

	return cmd
}

func exportSiteHandler(app *Context, opts *exportSiteOptions) error {
	format := app.Opts.Format
	if format == "" {
		format = modelFormatPretty
	}

	if err := requireFormat(app, modelFormatPretty, modelFormatJSON); err != nil {
		return err
	}

	summary, err := buildStaticSite(app, opts)
	if err != nil {
		return err
	}

	if format == modelFormatJSON {
		raw, err := canonjson.Marshal(summary)
		if err != nil {
			return fmt.Errorf("encode site summary: %w", err)
		}

		app.Out(string(raw) + "\n")

		return nil
	}

	app.Out(fmt.Sprintf("Exported static audit portal to %s (verdict=%s, coverage=%.1f%%, activeFindings=%d, pairs=%d)\n",
		summary.OutputDir, summary.Verdict, summary.CoveragePercent, summary.ActiveFindings, summary.ObservedPairs))

	return nil
}

func buildStaticSite(app *Context, opts *exportSiteOptions) (*export.SiteSummary, error) {
	outDir := resolveSiteOutputDir(app, opts)

	run, wsTitle, err := loadSiteRun(app, opts.results)
	if err != nil {
		return nil, err
	}

	title := cmp.Or(strings.TrimSpace(opts.title), wsTitle)

	witnesses, err := loadOptionalWitnesses(app, opts.witnesses)
	if err != nil {
		return nil, err
	}

	proofCard, err := loadOptionalSiteJSON[prove.ProofCard](app, opts.proofCard, "proof-card")
	if err != nil {
		return nil, err
	}

	stats, err := loadOptionalSiteJSON[reporting.StatsReport](app, opts.stats, "stats")
	if err != nil {
		return nil, err
	}

	return export.BuildSite(app.Abs(outDir), &export.SiteInput{
		Title:       title,
		GeneratedAt: app.Now().UTC().Format(time.RFC3339),
		Run:         run,
		Stats:       stats,
		Witnesses:   witnesses,
		ProofCard:   proofCard,
	})
}

func resolveSiteOutputDir(app *Context, opts *exportSiteOptions) string {
	return cmp.Or(strings.TrimSpace(opts.dir), strings.TrimSpace(app.Opts.Output), defaultSiteDir)
}

func loadSiteRun(app *Context, resultsPath string) (run *conformance.Run, title string, err error) {
	if strings.TrimSpace(resultsPath) != "" {
		loaded, readErr := readRunFile(app.Abs(resultsPath))
		if readErr != nil {
			return nil, "", diag.Fail(diag.WRK010, diag.Detail(readErr.Error()))
		}

		return loaded, "", nil
	}

	wsp, wsErr := app.LoadWorkspace()
	if wsErr != nil {
		return nil, "", diag.Fail(diag.WRK010, diag.Detail("no --results file provided and workspace could not be loaded: "+wsErr.Error()))
	}

	title = wsp.Metadata.Name
	candidate := wsp.ResolveInRoot(jsonReportPath(wsp))

	if !isFile(candidate) {
		return nil, title, diag.Fail(diag.WRK010, diag.Detail("no results file found at "+jsonReportPath(wsp)+"; run `concordia check` or pass --results <path>"))
	}

	loaded, readErr := readRunFile(candidate)
	if readErr != nil {
		return nil, title, diag.Fail(diag.WRK010, diag.Detail(readErr.Error()))
	}

	return loaded, title, nil
}

func loadOptionalWitnesses(app *Context, path string) ([]diffs.BehavioralWitness, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}

	raw, err := os.ReadFile(app.Abs(path))
	if err != nil {
		return nil, diag.Fail(diag.WRK010, diag.Detail("read witnesses: "+err.Error()))
	}

	var wrapped struct {
		Witnesses []diffs.BehavioralWitness `json:"witnesses"`
	}
	if err := json.Unmarshal(raw, &wrapped); err == nil && wrapped.Witnesses != nil {
		return wrapped.Witnesses, nil
	}

	var list []diffs.BehavioralWitness
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, diag.Fail(diag.WRK010, diag.Detail("decode witnesses json: "+err.Error()))
	}

	return list, nil
}

func loadOptionalSiteJSON[T any](app *Context, path, label string) (*T, error) {
	if strings.TrimSpace(path) == "" {
		var zero *T

		return zero, nil
	}

	raw, err := os.ReadFile(app.Abs(path))
	if err != nil {
		return nil, diag.Fail(diag.WRK010, diag.Detail("read "+label+": "+err.Error()))
	}

	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, diag.Fail(diag.WRK010, diag.Detail("decode "+label+" json: "+err.Error()))
	}

	return &value, nil
}
