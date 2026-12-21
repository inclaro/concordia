package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/inclaro/concordia/internal/calibrate"
	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/diffs"
	"github.com/inclaro/concordia/internal/digest"
	"github.com/inclaro/concordia/internal/exceptions"
	"github.com/inclaro/concordia/internal/fsutil"
)

const (
	ratifyKindArchitecture  = "architecture"
	ratifyKindWaiver        = "waiver"
	ratifyKindAttestation   = "attestation"
	ratifySchemaVersion     = 1
	defaultRatifyWaiverDays = 90
)

var ratifyFingerprintPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

type ratifyOptions struct {
	witnessID string
	kind      string
	from      string
	to        string
	by        string
	reason    string
	output    string
	expires   string
}

// witnessRatificationProvenance records who ratified a behavioral witness.
type witnessRatificationProvenance struct {
	Origin     string `json:"origin" yaml:"origin"`
	RatifiedBy string `json:"ratifiedBy" yaml:"ratifiedBy"`
	RatifiedAt string `json:"ratifiedAt" yaml:"ratifiedAt"`
}

// witnessRatificationDoc is the persistent YAML artifact written by `concordia ratify`.
type witnessRatificationDoc struct {
	Provenance    witnessRatificationProvenance `json:"provenance" yaml:"provenance"`
	Kind          string                        `json:"kind" yaml:"kind"`
	DecisionKind  string                        `json:"decisionKind" yaml:"decisionKind"`
	Reason        string                        `json:"reason,omitempty" yaml:"reason,omitempty"`
	FromRef       string                        `json:"fromRef" yaml:"fromRef"`
	ToRef         string                        `json:"toRef" yaml:"toRef"`
	OutputPath    string                        `json:"outputPath" yaml:"-"`
	Witness       diffs.BehavioralWitness       `json:"witness" yaml:"witness"`
	SchemaVersion int                           `json:"schemaVersion" yaml:"schemaVersion"`
}

type ratifyInput struct {
	opts    *ratifyOptions
	witness *diffs.BehavioralWitness
	actor   string
	outPath string
}

type plannedRatifyWrite struct {
	path string
	data []byte
}

type waiverRegisterFile struct {
	APIVersion string              `yaml:"apiVersion"`
	Kind       string              `yaml:"kind"`
	Waivers    []exceptions.Waiver `yaml:"waivers"`
}

func newRatifyCmd(host *Host) *cobra.Command {
	opts := ratifyOptions{
		kind: ratifyKindAttestation,
		from: refHead,
		to:   sideWorktree,
	}

	cmd := &cobra.Command{
		Use:   "ratify",
		Short: "Record an explicit human ratification for a semantic behavioral witness",
		Args:  cobra.NoArgs,
		RunE: host.Action(func(ctx context.Context, app *Context, _ []string) (int, error) {
			return diag.OK, ratifyHandler(ctx, app, &opts)
		}),
	}

	cmd.Flags().StringVar(&opts.witnessID, "witness", "", "witness ID emitted by `concordia diff --witnesses` (required)")
	addChoiceFlag(cmd, choiceFlag{
		target:  &opts.kind,
		name:    "kind",
		usage:   "ratification artifact kind",
		choices: []string{ratifyKindAttestation, ratifyKindArchitecture, ratifyKindWaiver},
	})
	cmd.Flags().StringVar(&opts.from, "from", opts.from, "base side (worktree, git ref, results file, or bundle)")
	cmd.Flags().StringVar(&opts.to, "to", opts.to, "head side (worktree, git ref, results file, or bundle)")
	cmd.Flags().StringVar(&opts.by, "by", "", "actor recording the ratification (defaults to $USER or architect)")
	cmd.Flags().StringVar(&opts.reason, "reason", "", "architectural justification for ratifying this witness")
	cmd.Flags().StringVar(&opts.output, "output", "", "destination YAML file (defaults to .concordia/ratifications/<witness-id>.yaml)")
	cmd.Flags().StringVar(&opts.expires, "expires", "", "expiry date YYYY-MM-DD when --kind=waiver (defaults to 90 days from now)")

	return cmd
}

func ratifyHandler(ctx context.Context, app *Context, opts *ratifyOptions) error {
	format, err := validateRatifyInputs(app, opts)
	if err != nil {
		return err
	}

	witness, err := resolveTargetWitness(ctx, app, opts)
	if err != nil {
		return err
	}

	actor := resolveRatifyActor(app, opts)

	outPath := opts.output
	if outPath == "" {
		outPath = filepath.Join(".concordia", "ratifications", witness.ID+".yaml")
	}

	req := &ratifyInput{
		opts:    opts,
		witness: &witness,
		actor:   actor,
		outPath: outPath,
	}

	doc := buildRatificationDoc(app, req)

	encoded, err := yaml.Marshal(&doc)
	if err != nil {
		return fmt.Errorf("encode ratification: %w", err)
	}

	effectWrite, err := prepareRatifyKindEffect(app, req)
	if err != nil {
		return err
	}

	if err := writeRatifyFiles(app.Abs(outPath), encoded, effectWrite); err != nil {
		return err
	}

	return renderRatifyOutput(app, format, &doc)
}

func validateRatifyInputs(app *Context, opts *ratifyOptions) (string, error) {
	if strings.TrimSpace(opts.witnessID) == "" {
		return "", diag.Fail(diag.WRK010, diag.Detail("--witness is required"))
	}

	format := app.Opts.Format
	if format == "" {
		format = modelFormatPretty
	}

	if err := requireFormat(app, modelFormatPretty, modelFormatJSON); err != nil {
		return "", err
	}

	if opts.kind == ratifyKindWaiver && strings.TrimSpace(opts.expires) != "" {
		if _, ok := exceptions.ParseDay(strings.TrimSpace(opts.expires)); !ok {
			return "", diag.Fail(diag.EXC002, diag.Detail("--expires must be YYYY-MM-DD"))
		}
	}

	return format, nil
}

func resolveTargetWitness(ctx context.Context, app *Context, opts *ratifyOptions) (diffs.BehavioralWitness, error) {
	loader := &diffLoader{app: app}
	defer loader.cleanup()

	report, err := buildDiffReport(ctx, loader, &diffOptions{
		from:      opts.from,
		to:        opts.to,
		kind:      diffKindAll,
		witnesses: true,
	})
	if err != nil {
		return diffs.BehavioralWitness{}, err
	}

	witness, found := findWitness(report.Witnesses, opts.witnessID)
	if !found {
		return diffs.BehavioralWitness{}, diag.Fail(diag.WRK010, diag.Detail(fmt.Sprintf("witness %q not found in diff %s -> %s", opts.witnessID, opts.from, opts.to)))
	}

	return witness, nil
}

func resolveRatifyActor(app *Context, opts *ratifyOptions) string {
	if actor := strings.TrimSpace(opts.by); actor != "" {
		return actor
	}

	if actor := strings.TrimSpace(app.IO.Getenv("USER")); actor != "" {
		return actor
	}

	return "architect"
}

func buildRatificationDoc(app *Context, req *ratifyInput) witnessRatificationDoc {
	return witnessRatificationDoc{
		SchemaVersion: ratifySchemaVersion,
		Kind:          "WitnessRatification",
		DecisionKind:  req.opts.kind,
		Reason:        strings.TrimSpace(req.opts.reason),
		FromRef:       req.opts.from,
		ToRef:         req.opts.to,
		Witness:       *req.witness,
		OutputPath:    filepath.ToSlash(req.outPath),
		Provenance: witnessRatificationProvenance{
			Origin:     "human-ratified",
			RatifiedBy: req.actor,
			RatifiedAt: app.Now().UTC().Format(time.RFC3339),
		},
	}
}

func writeRatifyFiles(absOut string, encoded []byte, effectWrite plannedRatifyWrite) error {
	if effectWrite.path != "" {
		if err := writeCalibrationFile(effectWrite.path, effectWrite.data); err != nil {
			return err
		}
	}

	if err := fsutil.WriteFileAtomic(absOut, encoded); err != nil {
		return fmt.Errorf("write ratification %s: %w", absOut, err)
	}

	return nil
}

func renderRatifyOutput(app *Context, format string, doc *witnessRatificationDoc) error {
	if format == modelFormatJSON {
		raw, err := canonjson.Marshal(doc)
		if err != nil {
			return fmt.Errorf("encode ratification json: %w", err)
		}

		app.Out(string(raw) + "\n")

		return nil
	}

	app.Out(fmt.Sprintf("Ratified witness %s (%s) by %s -> %s\n", doc.Witness.ID, doc.DecisionKind, doc.Provenance.RatifiedBy, doc.OutputPath))

	return nil
}

func prepareRatifyKindEffect(app *Context, req *ratifyInput) (plannedRatifyWrite, error) {
	switch req.opts.kind {
	case ratifyKindArchitecture:
		return prepareRatifyArchitecture(app, req.witness, req.actor)
	case ratifyKindWaiver:
		return prepareRatifyWaiver(app, req)
	default:
		return plannedRatifyWrite{}, nil
	}
}

func prepareRatifyArchitecture(app *Context, witness *diffs.BehavioralWitness, actor string) (plannedRatifyWrite, error) {
	if witness.FromNode == "" || witness.ToNode == "" {
		return plannedRatifyWrite{}, nil
	}

	wsp, err := app.LoadWorkspace()
	if err != nil {
		return plannedRatifyWrite{}, err
	}

	if wsp.Architecture.Source == "" {
		return plannedRatifyWrite{}, diag.Fail(diag.WRK010, diag.Detail("--kind architecture requires workspace architecture.source"))
	}

	archPath := wsp.ResolveInRoot(wsp.Architecture.Source)

	raw, err := os.ReadFile(filepath.Clean(archPath))
	if err != nil {
		return plannedRatifyWrite{}, diag.Fail(diag.REP001, diag.Params{keyPath: archPath, keyDetail: err.Error()})
	}

	synthPlan := &calibrate.Plan{
		SchemaVersion: calibrate.PlanSchemaVersion,
		Questions: []calibrate.Question{{
			ID:       witness.ID,
			Kind:     calibrate.QuestionBoundaryForbid,
			Subjects: []string{witness.FromNode},
			Targets:  []string{witness.ToNode},
			Options: []calibrate.Option{{
				Key:        "A",
				Label:      "Allow",
				RuleIntent: calibrate.IntentAllowDeclared,
			}},
		}},
	}
	att := &calibrate.ScenarioAttestation{ID: witness.ID, RatifiedBy: actor}

	patched, _, err := calibrate.PatchCALM(raw, synthPlan, []calibrate.Answer{{QuestionID: witness.ID, Choice: "A"}}, att)
	if err != nil {
		return plannedRatifyWrite{}, diag.Fail(diag.WRK010, diag.Detail(err.Error()))
	}

	// Ensure valid formatted JSON even if nothing changed.
	var checkDoc map[string]any
	if err := json.Unmarshal(patched, &checkDoc); err != nil {
		return plannedRatifyWrite{}, diag.Fail(diag.WRK010, diag.Detail(err.Error()))
	}

	return plannedRatifyWrite{path: archPath, data: patched}, nil
}

func prepareRatifyWaiver(app *Context, req *ratifyInput) (plannedRatifyWrite, error) {
	expires, err := resolveWaiverExpiry(app, req.opts.expires)
	if err != nil {
		return plannedRatifyWrite{}, err
	}

	waiverPath, err := resolveWaiverPath(app)
	if err != nil {
		return plannedRatifyWrite{}, err
	}

	existing, err := loadExistingWaivers(waiverPath)
	if err != nil {
		return plannedRatifyWrite{}, err
	}

	waiverID := "waive-" + req.witness.ID
	if hasWaiverID(existing, waiverID) {
		return plannedRatifyWrite{}, nil
	}

	existing = append(existing, buildRatifyWaiver(req, waiverID, expires))

	encoded, err := encodeWaiverRegister(existing, waiverPath)
	if err != nil {
		return plannedRatifyWrite{}, err
	}

	return plannedRatifyWrite{path: waiverPath, data: encoded}, nil
}

func resolveWaiverExpiry(app *Context, rawExpires string) (string, error) {
	expires := strings.TrimSpace(rawExpires)
	if expires == "" {
		expires = app.Now().AddDate(0, 0, defaultRatifyWaiverDays).UTC().Format("2006-01-02")
	}

	if _, ok := exceptions.ParseDay(expires); !ok {
		return "", diag.Fail(diag.EXC002, diag.Detail("--expires must be YYYY-MM-DD"))
	}

	return expires, nil
}

func resolveWaiverPath(app *Context) (string, error) {
	wsp, err := app.LoadWorkspace()
	if err != nil {
		return "", err
	}

	waiverRel := wsp.Exceptions.Waivers
	if waiverRel == "" {
		waiverRel = "exceptions/waivers.yaml"
	}

	return wsp.ResolveInRoot(waiverRel), nil
}

func loadExistingWaivers(waiverPath string) ([]exceptions.Waiver, error) {
	_, statErr := os.Stat(waiverPath)
	if errors.Is(statErr, fs.ErrNotExist) {
		return nil, nil
	}

	if statErr != nil {
		return nil, diag.Fail(diag.REP001, diag.Params{keyPath: waiverPath, keyDetail: statErr.Error()})
	}

	return exceptions.ReadWaivers(waiverPath)
}

func hasWaiverID(waivers []exceptions.Waiver, waiverID string) bool {
	for i := range waivers {
		if waivers[i].ID == waiverID {
			return true
		}
	}

	return false
}

func buildRatifyWaiver(req *ratifyInput, waiverID, expires string) exceptions.Waiver {
	ruleID := req.witness.RuleID
	if ruleID == "" {
		ruleID = "*"
	}

	reason := strings.TrimSpace(req.opts.reason)
	if reason == "" {
		reason = req.witness.Summary
	}

	findingFP := req.witness.Fingerprint
	if !ratifyFingerprintPattern.MatchString(findingFP) {
		findingFP = digest.OfBytes([]byte(req.witness.ID))
	}

	return exceptions.Waiver{
		ID:      waiverID,
		Finding: findingFP,
		Rule:    ruleID,
		Owner:   req.actor,
		Reason:  reason,
		Expires: expires,
	}
}

func encodeWaiverRegister(waivers []exceptions.Waiver, waiverPath string) ([]byte, error) {
	doc := waiverRegisterFile{
		APIVersion: calibrate.AttestationAPIVersion,
		Kind:       "WaiverRegister",
		Waivers:    waivers,
	}

	encoded, err := yaml.Marshal(&doc)
	if err != nil {
		return nil, fmt.Errorf("encode waivers: %w", err)
	}

	if _, err := exceptions.ParseWaivers(string(encoded), waiverPath); err != nil {
		return nil, err
	}

	return encoded, nil
}

func findWitness(list []diffs.BehavioralWitness, id string) (diffs.BehavioralWitness, bool) {
	for i := range list {
		if list[i].ID == id {
			return list[i], true
		}
	}

	return diffs.BehavioralWitness{}, false
}
