package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/fsutil"
)

const (
	receiptActionApprove = "approve"
	receiptActionRatify  = "ratify"
	receiptActionAttest  = "attest"
	receiptSchemaVersion = 1
	receiptMinParts      = 3
	defaultReceiptsDir   = ".concordia/receipts"
)

var safeReceiptSlug = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

type receiptApplyOptions struct {
	comment   string
	actor     string
	commitSHA string
	outputDir string
	prNumber  int
}

// ForgeReceiptProvenance captures the forge identity and OIDC/Cosign signing context.
type ForgeReceiptProvenance struct {
	Origin          string `json:"origin" yaml:"origin"`
	Actor           string `json:"actor" yaml:"actor"`
	CommitSHA       string `json:"commitSha,omitempty" yaml:"commitSha,omitempty"`
	SignedAt        string `json:"signedAt" yaml:"signedAt"`
	SignatureMethod string `json:"signatureMethod" yaml:"signatureMethod"`
	PullRequest     int    `json:"pullRequest,omitempty" yaml:"pullRequest,omitempty"`
}

// DecisionReceipt is the structured YAML decision receipt emitted from a forge PR comment.
type DecisionReceipt struct {
	Kind          string                 `json:"kind" yaml:"kind"`
	Action        string                 `json:"action" yaml:"action"`
	TargetID      string                 `json:"targetId" yaml:"targetId"`
	Reason        string                 `json:"reason,omitempty" yaml:"reason,omitempty"`
	SourceComment string                 `json:"sourceComment" yaml:"sourceComment"`
	OutputPath    string                 `json:"outputPath" yaml:"-"`
	Provenance    ForgeReceiptProvenance `json:"provenance" yaml:"provenance"`
	SchemaVersion int                    `json:"schemaVersion" yaml:"schemaVersion"`
}

func newReceiptCmd(host *Host) *cobra.Command {
	root := &cobra.Command{
		Use:   "receipt",
		Short: "Create forge-native signed decision receipts from PR slash commands",
	}

	opts := receiptApplyOptions{outputDir: defaultReceiptsDir}

	applyCmd := &cobra.Command{
		Use:   "apply",
		Short: "Parse a `/concordia approve|ratify|attest` PR comment and write a decision receipt YAML",
		Args:  cobra.NoArgs,
		RunE: host.Action(func(_ context.Context, app *Context, _ []string) (int, error) {
			return diag.OK, receiptApplyHandler(app, &opts)
		}),
	}

	applyCmd.Flags().StringVar(&opts.comment, "comment", "", "PR comment text beginning with `/concordia approve|ratify|attest <id> [reason]`")
	applyCmd.Flags().StringVar(&opts.actor, "actor", "", "forge username of the approving architect")
	applyCmd.Flags().IntVar(&opts.prNumber, "pr", 0, "pull request number")
	applyCmd.Flags().StringVar(&opts.commitSHA, "commit", "", "head commit SHA covered by this decision receipt")
	applyCmd.Flags().StringVar(&opts.outputDir, "output-dir", opts.outputDir, "directory where receipt YAML files are written")

	root.AddCommand(applyCmd)

	return root
}

func receiptApplyHandler(app *Context, opts *receiptApplyOptions) error {
	if err := requireFormat(app, modelFormatPretty, modelFormatJSON); err != nil {
		return err
	}

	receipt, err := buildDecisionReceipt(app, opts)
	if err != nil {
		return err
	}

	if err := persistDecisionReceipt(app, receipt); err != nil {
		return err
	}

	return writeReceiptOutput(app, receipt)
}

func buildDecisionReceipt(app *Context, opts *receiptApplyOptions) (*DecisionReceipt, error) {
	action, targetID, reason, err := parseReceiptComment(opts.comment)
	if err != nil {
		return nil, diag.Fail(diag.WRK010, diag.Detail(err.Error()))
	}

	actor := strings.TrimSpace(opts.actor)
	if actor == "" {
		return nil, diag.Fail(diag.WRK010, diag.Detail("--actor is required"))
	}

	receipt := &DecisionReceipt{
		SchemaVersion: receiptSchemaVersion,
		Kind:          receiptKindForAction(action),
		Action:        action,
		TargetID:      targetID,
		Reason:        reason,
		SourceComment: strings.TrimSpace(opts.comment),
		Provenance: ForgeReceiptProvenance{
			Origin:          "human-ratified",
			Actor:           actor,
			PullRequest:     opts.prNumber,
			CommitSHA:       strings.TrimSpace(opts.commitSHA),
			SignedAt:        app.Now().UTC().Format(time.RFC3339),
			SignatureMethod: "github-oidc-cosign",
		},
	}

	relOut := filepath.Join(opts.outputDir, receipt.fileName())
	receipt.OutputPath = filepath.ToSlash(relOut)

	return receipt, nil
}

func (r *DecisionReceipt) fileName() string {
	slug := sanitizeReceiptSlug(r.TargetID)
	if r.Provenance.PullRequest > 0 {
		return fmt.Sprintf("%s-%s-pr%d.yaml", r.Action, slug, r.Provenance.PullRequest)
	}

	return fmt.Sprintf("%s-%s.yaml", r.Action, slug)
}

func persistDecisionReceipt(app *Context, receipt *DecisionReceipt) error {
	absOut := app.Abs(filepath.FromSlash(receipt.OutputPath))

	encoded, err := yaml.Marshal(receipt)
	if err != nil {
		return fmt.Errorf("encode decision receipt: %w", err)
	}

	if err := fsutil.WriteFileAtomic(absOut, encoded); err != nil {
		return fmt.Errorf("write decision receipt %s: %w", absOut, err)
	}

	return nil
}

func writeReceiptOutput(app *Context, receipt *DecisionReceipt) error {
	format := cmp.Or(app.Opts.Format, modelFormatPretty)
	if format == modelFormatJSON {
		raw, err := canonjson.Marshal(receipt)
		if err != nil {
			return fmt.Errorf("encode receipt json: %w", err)
		}

		app.Out(string(raw) + "\n")

		return nil
	}

	app.Out(fmt.Sprintf("Wrote %s for %s (%s) -> %s\n", receipt.Kind, receipt.TargetID, receipt.Provenance.Actor, receipt.OutputPath))

	return nil
}

func parseReceiptComment(comment string) (action, targetID, reason string, err error) {
	firstLine := strings.TrimSpace(strings.Split(strings.TrimSpace(comment), "\n")[0])
	fields := strings.Fields(firstLine)

	if len(fields) < receiptMinParts || fields[0] != "/concordia" {
		return "", "", "", errors.New("comment must start with `/concordia approve|ratify|attest <id> [reason]`")
	}

	action = strings.ToLower(fields[1])
	switch action {
	case receiptActionApprove, receiptActionRatify, receiptActionAttest:
	default:
		return "", "", "", fmt.Errorf("unsupported /concordia action %q (expected approve, ratify, or attest)", fields[1])
	}

	targetID = fields[2]
	if len(fields) > receiptMinParts {
		reason = strings.Join(fields[receiptMinParts:], " ")
	}

	return action, targetID, reason, nil
}

func receiptKindForAction(action string) string {
	switch action {
	case receiptActionApprove:
		return "AssessmentApprovalReceipt"
	case receiptActionRatify:
		return "WitnessRatificationReceipt"
	default:
		return "ScenarioAttestationReceipt"
	}
}

func sanitizeReceiptSlug(id string) string {
	clean := safeReceiptSlug.ReplaceAllString(strings.ToLower(id), "-")
	clean = strings.Trim(clean, "-")

	if clean == "" {
		return "item"
	}

	return clean
}
