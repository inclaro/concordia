package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/reporting"
)

const defaultRunsHistoryDir = ".concordia/runs"

type statsOptions struct {
	history     string
	results     []string
	fpThreshold float64
}

func newStatsCmd(host *Host) *cobra.Command {
	opts := statsOptions{
		fpThreshold: reporting.DefaultFPThreshold,
	}

	cmd := &cobra.Command{
		Use:   "stats",
		Short: "Report per-rule health, exception rates, and effective false-positive telemetry",
		Args:  cobra.NoArgs,
		RunE: host.Action(func(_ context.Context, app *Context, _ []string) (int, error) {
			return diag.OK, statsHandler(app, &opts)
		}),
	}

	cmd.Flags().StringVar(&opts.history, "history", "", "directory containing historical results JSON files (defaults to .concordia/runs when present)")
	cmd.Flags().StringArrayVar(&opts.results, "results", nil, "explicit results JSON file(s) to analyze (repeatable)")
	cmd.Flags().Float64Var(&opts.fpThreshold, "fp-threshold", opts.fpThreshold, "effective false-positive threshold above which rules are flagged noisy (0-1)")

	return cmd
}

func statsHandler(app *Context, opts *statsOptions) error {
	format, err := resolveStatsFormat(app, opts.fpThreshold)
	if err != nil {
		return err
	}

	paths, err := collectStatsPaths(app, opts)
	if err != nil {
		return err
	}

	runs, err := loadStatsRuns(paths)
	if err != nil {
		return err
	}

	report := reporting.ComputeStats(runs, opts.fpThreshold)

	return writeStatsReport(app, format, &report)
}

func resolveStatsFormat(app *Context, fpThreshold float64) (string, error) {
	format := app.Opts.Format
	if format == "" {
		format = modelFormatPretty
	}

	if err := requireFormat(app, modelFormatPretty, modelFormatJSON); err != nil {
		return "", err
	}

	if fpThreshold <= 0 || fpThreshold > 1 {
		return "", diag.Fail(diag.WRK010, diag.Detail("--fp-threshold must be in (0, 1]"))
	}

	return format, nil
}

func loadStatsRuns(paths []string) ([]*conformance.Run, error) {
	runs := make([]*conformance.Run, 0, len(paths))

	for _, path := range paths {
		run, err := readRunFile(path)
		if err != nil {
			return nil, diag.Fail(diag.WRK010, diag.Detail(fmt.Sprintf("read %s: %v", path, err)))
		}

		runs = append(runs, run)
	}

	return runs, nil
}

func writeStatsReport(app *Context, format string, report *reporting.StatsReport) error {
	if format != modelFormatJSON {
		app.Out(reporting.FormatStatsPretty(report))

		return nil
	}

	raw, err := canonjson.Marshal(report)
	if err != nil {
		return fmt.Errorf("encode stats json: %w", err)
	}

	app.Out(string(raw) + "\n")

	return nil
}

func collectStatsPaths(app *Context, opts *statsOptions) ([]string, error) {
	if len(opts.results) > 0 {
		return resolveAbsPaths(app, opts.results), nil
	}

	if opts.history != "" {
		return listJSONFiles(app.Abs(opts.history))
	}

	if files := defaultHistoryFiles(app); len(files) > 0 {
		return files, nil
	}

	if candidate := workspaceReportFile(app); candidate != "" {
		return []string{candidate}, nil
	}

	return []string{}, nil
}

func resolveAbsPaths(app *Context, rawPaths []string) []string {
	paths := make([]string, 0, len(rawPaths))
	for _, path := range rawPaths {
		paths = append(paths, app.Abs(path))
	}

	return paths
}

func defaultHistoryFiles(app *Context) []string {
	files, err := listJSONFiles(app.Abs(defaultRunsHistoryDir))
	if err != nil {
		return nil
	}

	return files
}

func workspaceReportFile(app *Context) string {
	wsp, err := app.LoadWorkspace()
	if err != nil {
		return ""
	}

	candidate := wsp.ResolveInRoot(jsonReportPath(wsp))
	if !isFile(candidate) {
		return ""
	}

	return candidate
}

func listJSONFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, diag.Fail(diag.WRK010, diag.Detail(fmt.Sprintf("cannot read history directory %s: %v", dir, err)))
	}

	files := make([]string, 0, len(entries))

	for _, entry := range entries {
		if entry.IsDir() {
			nested := filepath.Join(dir, entry.Name(), "results.json")
			if isFile(nested) {
				files = append(files, nested)
			}

			continue
		}

		name := entry.Name()
		if !strings.HasSuffix(name, ".json") || name == "manifest.json" {
			continue
		}

		files = append(files, filepath.Join(dir, name))
	}

	slices.Sort(files)

	return files, nil
}
