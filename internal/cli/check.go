package cli

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/inclaro/concordia/internal/adr"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/impact"
	"github.com/inclaro/concordia/internal/logger"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/reporting"
	"github.com/inclaro/concordia/internal/views"
	"github.com/inclaro/concordia/internal/workspace"
)

// ratioValue is a flag value that is a number from 0 to 1.
type ratioValue struct {
	target **float64
}

func (v ratioValue) String() string {
	if v.target == nil || *v.target == nil {
		return ""
	}

	return strconv.FormatFloat(**v.target, 'g', -1, 64)
}

func (v ratioValue) Set(text string) error {
	number, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	if err != nil || !isUnitRatio(number) {
		return errors.New("must be a number from 0 to 1")
	}

	*v.target = &number

	return nil
}

func isUnitRatio(number float64) bool {
	return number >= 0 && number <= 1
}

func (v ratioValue) Type() string { return "ratio" }

type checkOptions struct {
	minimumCoverage *float64
	architecture    string
	projects        []string
	useBaseline     string
	waivers         string
	unknown         string
	evidenceDir     string
	policy          []string
	rule            []string
	control         []string
	changed         string
	rolloutReport   string
	environment     []string
	scopeFiles      []string
	incremental     bool
	autoIndex       bool
	frozen          bool
	strict          bool
}

const changedWithoutRef = "\x00"

func newCheckCmd(host *Host) *cobra.Command {
	var opts checkOptions

	cmd := &cobra.Command{
		Use:   "check",
		Short: "Run the conformance pipeline: CALM intent versus the observed code graph",
		Args:  cobra.MaximumNArgs(1),
		RunE: host.Action(func(ctx context.Context, app *Context, args []string) (int, error) {
			if len(args) > 0 {
				switch opts.changed {
				case "":
					return diag.InvalidInput, diag.Fail(diag.WRK010, diag.Detail("check takes no positional argument"))
				case changedWithoutRef:
					opts.changed = args[0]
				default:
					return diag.InvalidInput, diag.Fail(diag.WRK010, diag.Detail("give the git reference once: --changed=<ref> or a positional <ref>, not both"))
				}
			} else if opts.changed == changedWithoutRef {
				opts.changed = refHead
			}

			return checkHandler(ctx, app, &opts)
		}),
	}

	flags := cmd.Flags()
	flags.StringVar(&opts.architecture, "architecture", "", "CALM architecture file (default: architecture.source)")
	flags.StringArrayVar(&opts.policy, "policy", nil, "policy pack file; repeatable; replaces policies.files and policies.packs")
	flags.BoolVar(&opts.incremental, "incremental", false,
		"reuse the review evaluation of an earlier run from the derived cache "+impact.CacheDir+" (the result is the one of a full evaluation)")
	flags.BoolVar(&opts.autoIndex, "auto-index", false,
		"automatically re-index the workspace when the graph is stale (CO-OBS-008); disabled in CI")
	flags.BoolVar(&opts.frozen, "frozen", false,
		"require the frozen index generation (never auto-index stale graphs)")
	flags.BoolVar(&opts.strict, "strict", false,
		"enforce exact pinned CBM binary digest match and disable running-daemon sharing")
	flags.StringArrayVar(&opts.rule, "rule", nil, "run only this rule; repeatable")
	flags.StringArrayVar(&opts.control, "control", nil, "run only the rules of this CALM control; repeatable")
	flags.StringArrayVar(&opts.environment, "environment", nil, "declared environment id; repeatable; excluded environments have no verdict (default: all)")
	flags.StringArrayVar(&opts.projects, "project", nil, "workspace project name; repeatable (default: all projects)")
	flags.StringVar(&opts.useBaseline, "use-baseline", "", "baseline file (default: exceptions.baseline)")
	flags.StringVar(&opts.waivers, "waivers", "", "waiver register (default: exceptions.waivers)")
	flags.Var(ratioValue{target: &opts.minimumCoverage}, "minimum-coverage", "required file coverage, 0..1")
	addChoiceFlag(cmd, choiceFlag{
		target:  &opts.unknown,
		name:    "unknown",
		usage:   "what an unknown rule verdict does",
		choices: []string{string(policy.UnknownFail), string(policy.UnknownWarn), string(policy.UnknownIgnore)},
	})
	flags.StringVar(&opts.evidenceDir, "evidence-dir", "", "write one evidence file for each finding")
	flags.StringVar(&opts.changed, "changed", "",
		"limit reporting to findings that touch files changed since the merge base of <git-ref> and HEAD (default: working-tree changes)")
	flags.Lookup("changed").NoOptDefVal = changedWithoutRef
	flags.StringSliceVar(&opts.scopeFiles, "scope-files", nil,
		"limit evaluation and changed-file reporting to rules whose bound nodes touch these file paths (repeatable or comma-separated)")
	flags.StringVar(&opts.rolloutReport, "rollout-report", "",
		"write the rollout report (canonical JSON, text summary on stderr) to this path, "+
			"default "+conformance.DefaultRolloutReportPath+"; give a path as --rollout-report=<path>")
	flags.Lookup("rollout-report").NoOptDefVal = conformance.DefaultRolloutReportPath

	return cmd
}

// checkEnv makes the environment of a pipeline run from the context.
func checkEnv(app *Context) conformance.Env {
	return conformance.Env{
		Logger:        app.Logger,
		RunID:         app.RunID,
		WorkspacePath: app.WorkspacePath,
		Cwd:           app.IO.Cwd,
		Profile:       app.Opts.Profile,
		ToolVersion:   app.Build.Version,
		FailOn:        diag.Severity(app.Opts.FailOn),
		Offline:       app.Opts.Offline,
	}
}

// checkDeps makes the pipeline dependencies from the context.
func checkDeps(app *Context) conformance.Deps {
	return conformance.Deps{
		CreateClient: func(wsp *workspace.Workspace, _ *logger.Logger) observation.Client { return app.NewClient(wsp) },
		CreateGit:    app.Deps.NewGit,
		RenderReport: reporting.Renderer(reporting.PrettyOptions{Color: app.UseColor, Verbose: app.Opts.Verbose}),
		Now:          app.Now,
		HTTPClient:   app.Deps.HTTPClient,

		ViewDiagnostics:   views.Diagnose,
		EvaluateViews:     views.Evaluate,
		EvaluateDecisions: adr.Evaluate,
		Getenv:            app.IO.Getenv,
	}
}

// runPipeline runs the check pipeline without writing any file.
func runPipeline(ctx context.Context, app *Context) (*conformance.Run, error) {
	return conformance.RunCheck(ctx, &conformance.CheckOptions{Env: checkEnv(app), Deps: checkDeps(app), SkipReports: true})
}

// writeRolloutReport writes the rollout report of a run as canonical JSON and prints its text summary on stderr.
func writeRolloutReport(app *Context, run *conformance.Run, path string) error {
	report := conformance.BuildRolloutReport(run)

	data, err := report.JSON()
	if err != nil {
		return fmt.Errorf("rollout report: %w", err)
	}

	if err := fsutil.WriteFileAtomic(app.Abs(path), data); err != nil {
		return diag.Fail(diag.REP001, diag.Params{keyPath: path, keyDetail: err.Error()})
	}

	app.Err(report.Text(path))

	return nil
}

func checkFormat(app *Context) (string, error) {
	if err := requireFormat(app, reporting.Formats...); err != nil {
		return "", err
	}

	if app.Opts.Format != "" {
		return app.Opts.Format, nil
	}

	return reporting.FormatPretty, nil
}

func writeCheckOutput(app *Context, run *conformance.Run, opts *checkOptions, format string) error {
	text, err := reporting.Render(format, run, reporting.PrettyOptions{Color: app.UseColor, Verbose: app.Opts.Verbose})
	if err != nil {
		return err
	}

	if err := app.WriteOutput(string(text), ""); err != nil {
		return err
	}

	if opts.rolloutReport == "" {
		return nil
	}

	return writeRolloutReport(app, run, opts.rolloutReport)
}

func checkHandler(ctx context.Context, app *Context, opts *checkOptions) (int, error) {
	format, err := checkFormat(app)
	if err != nil {
		return diag.InvalidInput, err
	}

	if err := verifyCheckPin(app, opts); err != nil {
		return diag.Toolchain, err
	}

	run, err := runCheckWithAutoIndex(ctx, app, opts)
	if err != nil {
		return diag.Internal, err
	}

	reportRedactions(app, uniqueRecords(run.DecisionRedactions))

	if err := writeCheckOutput(app, run, opts, format); err != nil {
		return diag.Internal, err
	}

	return run.Summary.ExitCode, nil
}

func runCheckWithAutoIndex(ctx context.Context, app *Context, opts *checkOptions) (*conformance.Run, error) {
	checkOpts := &conformance.CheckOptions{
		MinimumCoverage: opts.minimumCoverage,
		Deps:            checkDeps(app),
		Env:             checkEnv(app),
		Architecture:    opts.architecture,
		Projects:        opts.projects,
		UseBaseline:     opts.useBaseline,
		Waivers:         opts.waivers,
		Unknown:         policy.UnknownDisposition(opts.unknown),
		EvidenceDir:     opts.evidenceDir,
		Policies:        opts.policy,
		Rules:           opts.rule,
		Controls:        opts.control,
		Environments:    opts.environment,
		Changed:         opts.changed,
		ScopeFiles:      opts.scopeFiles,
		Incremental:     opts.incremental,
	}

	run, err := conformance.RunCheck(ctx, checkOpts)
	if !shouldRetryWithAutoIndex(app, opts, err) {
		return run, err
	}

	app.Err("info: graph is stale; auto-indexing workspace before retry\n")

	if indexErr := autoIndexWorkspace(ctx, app, opts.projects); indexErr != nil {
		app.Err(fmt.Sprintf("warning: auto-index failed (%v); preserving stale-graph result\n", indexErr))

		return run, err
	}

	return conformance.RunCheck(ctx, checkOpts)
}

func shouldRetryWithAutoIndex(app *Context, opts *checkOptions, err error) bool {
	if err == nil {
		return false
	}

	if !shouldAutoIndex(app, opts) {
		return false
	}

	return isStaleGraphErr(err)
}

// autoIndexWorkspace re-indexes the selected projects without writing to stdout
// so JSON, SARIF, JUnit, MCP, and hook streams remain clean.
func autoIndexWorkspace(ctx context.Context, app *Context, projects []string) error {
	wsp, err := app.LoadWorkspace()
	if err != nil {
		return err
	}

	return indexProjects(ctx, app, wsp, &indexOptions{projects: projects})
}

func verifyCheckPin(app *Context, opts *checkOptions) error {
	wsp := loadOptionalWorkspace(app)
	if !isStrictPinActive(wsp, opts) {
		app.strictPin = false

		return nil
	}

	app.strictPin = true

	return enforcePinnedExecutable(app, wsp)
}

func loadOptionalWorkspace(app *Context) *workspace.Workspace {
	wsp, err := app.LoadWorkspace()
	if err != nil {
		return nil
	}

	return wsp
}

func isStrictPinActive(wsp *workspace.Workspace, opts *checkOptions) bool {
	if opts.strict {
		return true
	}

	return wsp != nil && wsp.Observation.StrictPin
}

func enforcePinnedExecutable(app *Context, wsp *workspace.Workspace) error {
	pin := app.cbmPin()
	if pin == nil {
		return nil
	}

	asset, hasAsset := pin.Asset(runtime.GOOS, runtime.GOARCH)
	if !hasAsset {
		return nil
	}

	identity, err := observation.IdentifyExecutable(app.NewClient(wsp))
	if err != nil {
		return err
	}

	if identity.SHA256 == "" || identity.SHA256 == asset.BinarySHA256 {
		return nil
	}

	return diag.Fail(diag.OBS005, diag.Params{
		keyPath:    identity.Path,
		"found":    identity.SHA256,
		keyVersion: pin.Version(),
		"pinned":   asset.BinarySHA256,
	})
}

func shouldAutoIndex(app *Context, opts *checkOptions) bool {
	if opts.frozen || app.IO.Getenv("CI") != "" {
		return false
	}

	return opts.autoIndex || app.IO.Getenv("CONCORDIA_AUTO_INDEX") == "1"
}

func isStaleGraphErr(err error) bool {
	var diagErr *diag.Error

	return errors.As(err, &diagErr) && diagErr.Diagnostic.Code == diag.OBS008
}
