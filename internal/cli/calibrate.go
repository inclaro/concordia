package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/calibrate"
	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/clock"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/summarize"
	"github.com/inclaro/concordia/internal/workspace"
)

const (
	defaultCalibratePolicyOut      = "policies/calibrated.policy.yaml"
	defaultCalibrateAttestationOut = "governance/attestations/ATT-001.yaml"
	defaultCalibrateMaxQuestions   = 10
	calibrateDirMode               = 0o750
)

type calibrateOptions struct {
	fromSummary     string
	planFile        string
	applyFile       string
	ratifiedBy      string
	attestationID   string
	policyOut       string
	attestationOut  string
	maxQuestions    int
	vigilanceRate   float64
	planOnly        bool
	patchCALM       bool
	writeBaseline   bool
	vigilanceProbes bool
}

func newCalibrateCmd(host *Host) *cobra.Command {
	opts := calibrateOptions{
		maxQuestions:   defaultCalibrateMaxQuestions,
		attestationID:  "ATT-001",
		policyOut:      defaultCalibratePolicyOut,
		attestationOut: defaultCalibrateAttestationOut,
	}

	cmd := &cobra.Command{
		Use:   "calibrate",
		Short: "Active oracle specification synthesis: generate Predict-Then-Reveal MCQs and compile architect answers",
		Long: "Conduct an interactive Predict-Then-Reveal calibration session, generate a question plan (--plan), " +
			"or compile architect answers (--apply <answers.json>) into a PolicyPack and ScenarioAttestation.",
		Args: cobra.NoArgs,
		RunE: host.Action(func(ctx context.Context, app *Context, _ []string) (int, error) {
			return diag.OK, calibrateHandler(ctx, app, &opts)
		}),
	}

	cmd.Flags().BoolVar(&opts.planOnly, "plan", false, "generate a calibration question plan without applying answers")
	cmd.Flags().StringVar(&opts.fromSummary, "from-summary", "", "load a pre-generated `concordia summarize --format json` file instead of querying CBM")
	cmd.Flags().StringVar(&opts.planFile, "plan-file", "", "plan JSON file to pair with --apply")
	cmd.Flags().StringVar(&opts.applyFile, "apply", "", "JSON file of calibration answers to compile into policies and an attestation")
	cmd.Flags().BoolVar(&opts.patchCALM, "patch-calm", false, "patch workspace CALM architecture with concordia.provenance and ratified relationships")
	cmd.Flags().BoolVar(&opts.writeBaseline, "write-baseline", false, "write baseline entries for accepted drift answers")
	cmd.Flags().StringVar(&opts.ratifiedBy, "ratified-by", "architect", "identity recorded on the ScenarioAttestation")
	cmd.Flags().StringVar(&opts.attestationID, "attestation-id", "ATT-001", "identifier for the emitted ScenarioAttestation")
	cmd.Flags().StringVar(&opts.policyOut, "policy-out", defaultCalibratePolicyOut, "output path for the compiled PolicyPack YAML")
	cmd.Flags().StringVar(&opts.attestationOut, "attestation-out", defaultCalibrateAttestationOut, "output path for the ScenarioAttestation YAML")
	cmd.Flags().IntVar(&opts.maxQuestions, "max-questions", defaultCalibrateMaxQuestions, "maximum number of calibration questions to generate")
	cmd.Flags().BoolVar(&opts.vigilanceProbes, "vigilance-probes", false, "inject opt-in synthetic breach vigilance probes into the calibration plan")
	cmd.Flags().Float64Var(&opts.vigilanceRate, "vigilance-rate", 0, "opt-in vigilance probe injection rate (0.20..1.0; defaults to workspace rate or 0.20)")

	return cmd
}

func calibrateHandler(ctx context.Context, app *Context, opts *calibrateOptions) error {
	if err := requireFormat(app, modelFormatPretty, modelFormatJSON); err != nil {
		return err
	}

	if opts.applyFile != "" {
		return calibrateApply(app, opts)
	}

	if opts.planOnly {
		return calibratePlan(ctx, app, opts)
	}

	return calibrateInteractive(ctx, app, opts)
}

func buildCalibratePlan(ctx context.Context, app *Context, opts *calibrateOptions) (*calibrate.Plan, error) {
	var (
		summary *summarize.Summary
		err     error
	)

	if opts.fromSummary != "" {
		summary, err = readJSONFile[summarize.Summary](app.Abs(opts.fromSummary), "summary")
	} else {
		summary, err = buildWorkspaceSummary(ctx, app, &summarizeOptions{gitCommits: defaultSummaryGitCommits, maxStrata: defaultSummaryMaxStrata})
	}

	if err != nil {
		return nil, err
	}

	plan := calibrate.BuildPlan(summary, opts.maxQuestions)
	if cfg := resolveVigilanceConfig(app, opts); cfg.Enabled {
		calibrate.InjectVigilanceProbes(plan, cfg)
	}

	return plan, nil
}

func resolveVigilanceConfig(app *Context, opts *calibrateOptions) calibrate.VigilanceConfig {
	cfg := calibrate.VigilanceConfig{
		Enabled:   opts.vigilanceProbes,
		ProbeRate: opts.vigilanceRate,
	}

	wsp, err := app.LoadWorkspace()
	if err != nil {
		return cfg
	}

	if wsp.Calibrate == nil || wsp.Calibrate.VigilanceProbes == nil {
		return cfg
	}

	wsCfg := wsp.Calibrate.VigilanceProbes
	if !cfg.Enabled {
		cfg.Enabled = wsCfg.Enabled
	}

	if cfg.ProbeRate <= 0 {
		cfg.ProbeRate = wsCfg.Rate
	}

	return cfg
}

func calibratePlan(ctx context.Context, app *Context, opts *calibrateOptions) error {
	plan, err := buildCalibratePlan(ctx, app, opts)
	if err != nil {
		return err
	}

	if app.Opts.Format == modelFormatJSON {
		raw, err := canonjson.Marshal(plan)
		if err != nil {
			return fmt.Errorf("encode calibration plan: %w", err)
		}

		return app.WriteOutput(string(raw), "")
	}

	return app.WriteOutput(calibrate.FormatPlanPretty(plan), "")
}

func calibrateInteractive(ctx context.Context, app *Context, opts *calibrateOptions) error {
	plan, err := buildCalibratePlan(ctx, app, opts)
	if err != nil {
		return err
	}

	answers, err := calibrate.RunInteractive(app.IO.Stdin, app.IO.Stdout, plan)
	if err != nil {
		return diag.Fail(diag.WRK010, diag.Detail(err.Error()))
	}

	return compileAndWriteCalibration(app, opts, plan, answers)
}

func calibrateApply(app *Context, opts *calibrateOptions) error {
	if opts.planFile == "" {
		return diag.Fail(diag.WRK010, diag.Detail("--apply requires --plan-file <plan.json>"))
	}

	plan, err := readJSONFile[calibrate.Plan](app.Abs(opts.planFile), "plan")
	if err != nil {
		return err
	}

	answers, err := readAnswersFile(app.Abs(opts.applyFile))
	if err != nil {
		return err
	}

	return compileAndWriteCalibration(app, opts, plan, answers)
}

type calibrationSideEffects struct {
	calmChanges   int
	baselineAdded int
}

type calibrationSession struct {
	app     *Context
	opts    *calibrateOptions
	plan    *calibrate.Plan
	att     *calibrate.ScenarioAttestation
	nowISO  string
	answers []calibrate.Answer
}

func compileAndWriteCalibration(app *Context, opts *calibrateOptions, plan *calibrate.Plan, answers []calibrate.Answer) error {
	knownNodes, nodeSourceRoots := loadKnownCALMContext(app)
	nowISO := clock.ISO(app.Now())

	compiled, err := calibrate.Compile(plan, answers, &calibrate.CompileOptions{
		KnownCALMNodes:  knownNodes,
		NodeSourceRoots: nodeSourceRoots,
		AttestationID:   opts.attestationID,
		RatifiedBy:      opts.ratifiedBy,
		CreatedAt:       nowISO,
	})
	if err != nil {
		return diag.Fail(diag.WRK010, diag.Detail(err.Error()))
	}

	if err := writeCalibrationArtifacts(app, opts, compiled); err != nil {
		return err
	}

	session := &calibrationSession{
		app:     app,
		opts:    opts,
		plan:    plan,
		att:     &compiled.Attestation,
		nowISO:  nowISO,
		answers: answers,
	}

	effects, err := session.applySideEffects()
	if err != nil {
		return err
	}

	return session.writeResult(effects)
}

func writeCalibrationArtifacts(app *Context, opts *calibrateOptions, compiled *calibrate.CompiledOutput) error {
	if err := writeCalibrationFile(app.Abs(opts.policyOut), []byte(compiled.PolicyYAML)); err != nil {
		return err
	}

	return writeCalibrationFile(app.Abs(opts.attestationOut), []byte(compiled.AttestationYAML))
}

func (s *calibrationSession) writeResult(effects calibrationSideEffects) error {
	if s.app.Opts.Format == modelFormatJSON {
		payload := map[string]any{
			"attestationPath":      s.opts.attestationOut,
			"policyPath":           s.opts.policyOut,
			"generatedRules":       s.att.GeneratedRules,
			"baselinePendingRules": s.att.BaselinePendingRules,
			"consistencyWarnings":  s.att.ConsistencyWarnings,
			"calmChanges":          effects.calmChanges,
			"baselineAdded":        effects.baselineAdded,
		}
		if s.att.Vigilance != nil {
			payload["vigilance"] = s.att.Vigilance
		}

		raw, err := canonjson.Marshal(payload)
		if err != nil {
			return fmt.Errorf("encode calibration apply result: %w", err)
		}

		return s.app.WriteOutput(string(raw), "")
	}

	for _, warn := range s.att.ConsistencyWarnings {
		s.app.Err("warning: " + warn + "\n")
	}

	return s.app.WriteOutput(s.formatPrettyResult(effects), "")
}

func (s *calibrationSession) formatPrettyResult(effects calibrationSideEffects) string {
	var msg strings.Builder

	fmt.Fprintf(&msg, "calibrated %d rule(s) -> %s\nattestation written -> %s\n",
		len(s.att.GeneratedRules), s.opts.policyOut, s.opts.attestationOut)

	if effects.calmChanges > 0 {
		fmt.Fprintf(&msg, "patched %d CALM element(s) with human-ratified provenance\n", effects.calmChanges)
	}

	if effects.baselineAdded > 0 {
		fmt.Fprintf(&msg, "wrote %d baseline entry/entries\n", effects.baselineAdded)
	}

	if len(s.att.BaselinePendingRules) > 0 {
		fmt.Fprintf(&msg, "baseline pending for [%s] (warning severity): run `concordia baseline update --accept` then promote to error\n",
			strings.Join(s.att.BaselinePendingRules, ", "))
	}

	return msg.String()
}

func (s *calibrationSession) applySideEffects() (calibrationSideEffects, error) {
	if !s.opts.patchCALM && !s.opts.writeBaseline {
		return calibrationSideEffects{}, nil
	}

	wsp, err := s.app.LoadWorkspace()
	if err != nil {
		return calibrationSideEffects{}, err
	}

	calmChanges, err := s.patchWorkspaceCALM(wsp)
	if err != nil {
		return calibrationSideEffects{}, err
	}

	baselineAdded, err := s.writeWorkspaceBaseline(wsp)
	if err != nil {
		return calibrationSideEffects{calmChanges: calmChanges}, err
	}

	return calibrationSideEffects{calmChanges: calmChanges, baselineAdded: baselineAdded}, nil
}

func (s *calibrationSession) patchWorkspaceCALM(wsp *workspace.Workspace) (int, error) {
	if !s.opts.patchCALM {
		return 0, nil
	}

	if wsp.Architecture.Source == "" {
		return 0, diag.Fail(diag.WRK010, diag.Detail("--patch-calm requires workspace architecture.source"))
	}

	archPath := wsp.ResolveInRoot(wsp.Architecture.Source)

	raw, err := os.ReadFile(filepath.Clean(archPath))
	if err != nil {
		return 0, diag.Fail(diag.REP001, diag.Params{keyPath: archPath, keyDetail: err.Error()})
	}

	patched, changes, err := calibrate.PatchCALM(raw, s.plan, s.answers, s.att)
	if err != nil {
		return 0, diag.Fail(diag.WRK010, diag.Detail(err.Error()))
	}

	if err := writeCalibrationFile(archPath, patched); err != nil {
		return 0, err
	}

	return changes, nil
}

func (s *calibrationSession) writeWorkspaceBaseline(wsp *workspace.Workspace) (int, error) {
	if !s.opts.writeBaseline {
		return 0, nil
	}

	basePath := wsp.ResolveInRoot(cmp.Or(wsp.Exceptions.Baseline, "exceptions/concordia.baseline.json"))

	var existing []byte
	if data, err := os.ReadFile(filepath.Clean(basePath)); err == nil {
		existing = data
	}

	updated, added, err := calibrate.WriteBaselineEntries(&calibrate.BaselineWriteInput{
		Existing:    existing,
		Plan:        s.plan,
		Answers:     s.answers,
		Attestation: s.att,
		Now:         s.nowISO,
	})
	if err != nil {
		return 0, diag.Fail(diag.WRK010, diag.Detail(err.Error()))
	}

	if err := writeCalibrationFile(basePath, updated); err != nil {
		return 0, err
	}

	return added, nil
}

func loadKnownCALMContext(app *Context) (known map[string]struct{}, roots map[string][]string) {
	wsp, err := app.LoadWorkspace()
	if err != nil || wsp.Architecture.Source == "" {
		return nil, nil
	}

	local := wsp.ResolveInRoot(wsp.Architecture.Source)
	urlMapping, _ := intent.LoadURLMapping(wsp)
	loaded := intent.LoadArchitecture(local, *modelLoadContext(wsp, urlMapping))

	if loaded.Model == nil || len(loaded.Model.Nodes) == 0 {
		return nil, nil
	}

	known = make(map[string]struct{}, len(loaded.Model.Nodes))
	for i := range loaded.Model.Nodes {
		known[loaded.Model.Nodes[i].ID] = struct{}{}
	}

	if bndLoaded, bndErr := binding.Load(wsp, loaded.Model); bndErr == nil && len(bndLoaded.Bindings) > 0 {
		roots = map[string][]string{}
		for i := range bndLoaded.Bindings {
			addCalibrateBindingSourceRoots(roots, &bndLoaded.Bindings[i])
		}
	}

	return known, roots
}

func addCalibrateBindingSourceRoots(rootsByNode map[string][]string, bnd *binding.Binding) {
	for j := range bnd.Match {
		match := &bnd.Match[j]
		if match.Kind != binding.MatchSourceRoot || match.Value == "" {
			continue
		}

		list := rootsByNode[bnd.ArchitectureRef]
		if !slices.Contains(list, match.Value) {
			list = append(list, match.Value)
		}

		slices.SortFunc(list, canonjson.CompareUTF16)
		rootsByNode[bnd.ArchitectureRef] = list
	}
}

func writeCalibrationFile(target string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(target), calibrateDirMode); err != nil {
		return diag.Fail(diag.REP001, diag.Params{keyPath: target, keyDetail: err.Error()})
	}

	if err := fsutil.WriteFileAtomic(target, data); err != nil {
		return diag.Fail(diag.REP001, diag.Params{keyPath: target, keyDetail: err.Error()})
	}

	return nil
}

func readJSONFile[T any](path, kind string) (*T, error) {
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil, diag.Fail(diag.WRK010, diag.Detail("cannot read "+kind+" file: "+err.Error()))
	}

	var out T
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, diag.Fail(diag.WRK010, diag.Detail("invalid "+kind+" JSON: "+err.Error()))
	}

	return &out, nil
}

func readAnswersFile(path string) ([]calibrate.Answer, error) {
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil, diag.Fail(diag.WRK010, diag.Detail("cannot read answers file: "+err.Error()))
	}

	var wrapped struct {
		Answers []calibrate.Answer `json:"answers"`
	}
	if err := json.Unmarshal(data, &wrapped); err == nil && len(wrapped.Answers) > 0 {
		return wrapped.Answers, nil
	}

	var list []calibrate.Answer
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, diag.Fail(diag.WRK010, diag.Detail("invalid answers JSON: "+err.Error()))
	}

	return list, nil
}
