package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/workspace"
)

const (
	envArchitectMode = "CONCORDIA_ARCHITECT_MODE"
	envHookSkip      = "CONCORDIA_HOOK_SKIP"

	hookDecisionAllow = "allow"
	hookDecisionBlock = "block"
	hookDecisionWarn  = "warn"
	hookMaxStdinBytes = 1024 * 1024

	// hookBlockExitCode is the standard PreToolUse/PostToolUse blocking exit code used by coding agent harnesses.
	hookBlockExitCode = 2
)

func newHookCmd(host *Host) *cobra.Command {
	group := &cobra.Command{
		Use:   "hook",
		Short: "Executable runtime hooks (pre-edit / post-edit) for AI coding agent harnesses",
	}

	var preFiles []string

	preEdit := &cobra.Command{
		Use:   "pre-edit",
		Short: "PreToolUse hook that blocks coding-agent edits to protected governance paths unless CONCORDIA_ARCHITECT_MODE=1",
		Args:  cobra.NoArgs,
		RunE: host.Action(func(_ context.Context, app *Context, _ []string) (int, error) {
			return hookPreEdit(app, preFiles)
		}),
	}
	preEdit.Flags().StringSliceVar(&preFiles, "file", nil, "target file path (overrides or supplements stdin JSON hook payload)")

	var (
		postFiles []string
		postBlock bool
	)

	postEdit := &cobra.Command{
		Use:   "post-edit",
		Short: "PostToolUse hook that runs a fast scoped check on edited files and returns remediation feedback",
		Args:  cobra.NoArgs,
		RunE: host.Action(func(ctx context.Context, app *Context, _ []string) (int, error) {
			return hookPostEdit(ctx, app, postFiles, postBlock)
		}),
	}
	postEdit.Flags().StringSliceVar(&postFiles, "file", nil, "edited file path (overrides or supplements stdin JSON hook payload)")
	postEdit.Flags().BoolVar(&postBlock, "block", false, "exit 2 when an active architectural violation is introduced (unknowns and adapter errors always fail open)")

	group.AddCommand(preEdit, postEdit)

	return group
}

type hookDecisionOutput struct {
	Decision         string                   `json:"decision"`
	Code             string                   `json:"code,omitempty"`
	Reason           string                   `json:"reason,omitempty"`
	ProtectedMatches []string                 `json:"protectedMatches,omitempty"`
	Violations       []scopedViolationSummary `json:"violations,omitempty"`
}

func hookPreEdit(app *Context, flagFiles []string) (int, error) {
	if isTruthyEnv(app.IO.Getenv(envHookSkip)) {
		return writeHookDecision(app, diag.OK, &hookDecisionOutput{Decision: hookDecisionAllow, Reason: "hook skipped"})
	}

	paths := extractHookPaths(app, flagFiles)
	if len(paths) == 0 {
		return writeHookDecision(app, diag.OK, &hookDecisionOutput{Decision: hookDecisionAllow})
	}

	if isTruthyEnv(app.IO.Getenv(envArchitectMode)) {
		return writeHookDecision(app, diag.OK, &hookDecisionOutput{Decision: hookDecisionAllow, Reason: "architect mode enabled"})
	}

	wsp := loadWorkspaceBestEffort(app)

	var blocked []string

	for _, candidate := range paths {
		if conformance.IsProtectedPath(wsp, candidate) {
			blocked = append(blocked, candidate)
		}
	}

	if len(blocked) > 0 {
		reason := fmt.Sprintf(
			"PERM-PATH-001: blocked write to protected governance path(s): %s; set %s=1 only when explicitly performing architect-mode updates",
			strings.Join(blocked, ", "), envArchitectMode,
		)
		app.Err(reason + "\n")

		return writeHookDecision(app, hookBlockExitCode, &hookDecisionOutput{
			Decision:         hookDecisionBlock,
			Code:             "PERM-PATH-001",
			Reason:           reason,
			ProtectedMatches: blocked,
		})
	}

	return writeHookDecision(app, diag.OK, &hookDecisionOutput{Decision: hookDecisionAllow})
}

func hookPostEdit(ctx context.Context, app *Context, flagFiles []string, blockOnViolation bool) (int, error) {
	if isTruthyEnv(app.IO.Getenv(envHookSkip)) {
		return writeHookDecision(app, diag.OK, &hookDecisionOutput{Decision: hookDecisionAllow, Reason: "hook skipped"})
	}

	paths := extractHookPaths(app, flagFiles)
	if len(paths) == 0 {
		return writeHookDecision(app, diag.OK, &hookDecisionOutput{Decision: hookDecisionAllow})
	}

	wsp := loadWorkspaceBestEffort(app)
	if wsp == nil {
		return writeHookDecision(app, diag.OK, &hookDecisionOutput{Decision: hookDecisionAllow, Reason: "no concordia workspace"})
	}

	// Only evaluate non-protected source files so editing docs/governance does not trigger unnecessary checks.
	codePaths := filterUnprotectedPaths(wsp, paths)
	if len(codePaths) == 0 {
		return writeHookDecision(app, diag.OK, &hookDecisionOutput{Decision: hookDecisionAllow})
	}

	summary, err := runScopedCheck(ctx, app, &scopedCheckParams{
		paths:     codePaths,
		scopeOnly: true,
		autoIndex: app.IO.Getenv("CI") == "",
	})
	if err != nil {
		// Fail open on adapter/environment issues so a missing CBM daemon never blocks the developer.
		app.Err(fmt.Sprintf("concordia post-edit warning (fail-open): %v\n", err))

		return writeHookDecision(app, diag.OK, &hookDecisionOutput{Decision: hookDecisionAllow, Reason: "check unavailable (fail-open)"})
	}

	if summary.ActiveViolations == 0 {
		return writeHookDecision(app, diag.OK, &hookDecisionOutput{Decision: hookDecisionAllow})
	}

	return writePostEditViolations(app, summary.Violations, blockOnViolation)
}

func filterUnprotectedPaths(wsp *workspace.Workspace, paths []string) []string {
	codePaths := make([]string, 0, len(paths))
	for _, candidate := range paths {
		if !conformance.IsProtectedPath(wsp, candidate) {
			codePaths = append(codePaths, candidate)
		}
	}

	return codePaths
}

func writePostEditViolations(app *Context, violations []scopedViolationSummary, blockOnViolation bool) (int, error) {
	decision := hookDecisionWarn
	exitCode := diag.OK

	if blockOnViolation {
		decision = hookDecisionBlock
		exitCode = hookBlockExitCode
	}

	reason := formatHookViolationSummary(violations)
	app.Err(reason + "\n")

	return writeHookDecision(app, exitCode, &hookDecisionOutput{
		Decision:   decision,
		Reason:     reason,
		Violations: violations,
	})
}

func formatHookViolationSummary(violations []scopedViolationSummary) string {
	lines := make([]string, 0, len(violations)+1)
	lines = append(lines, fmt.Sprintf("concordia post-edit found %d active architectural violation(s):", len(violations)))

	for i := range violations {
		item := &violations[i]
		line := fmt.Sprintf("  - [%s] %s: %s", item.Severity, item.RuleID, item.Message)

		if item.Remediation != "" {
			line += " | fix: " + item.Remediation
		}

		lines = append(lines, line)
	}

	return strings.Join(lines, "\n")
}

func writeHookDecision(app *Context, exitCode int, out *hookDecisionOutput) (int, error) {
	raw, err := canonjson.Marshal(out)
	if err != nil {
		return diag.Internal, fmt.Errorf("encode hook decision: %w", err)
	}

	app.Out(string(raw))

	return exitCode, nil
}

func loadWorkspaceBestEffort(app *Context) *workspace.Workspace {
	wsp, err := app.LoadWorkspace()
	if err != nil {
		return nil
	}

	return wsp
}

func isTruthyEnv(value string) bool {
	trimmed := strings.TrimSpace(value)

	return trimmed == "1" || strings.EqualFold(trimmed, "true") || strings.EqualFold(trimmed, "yes")
}

func extractHookPaths(app *Context, flagFiles []string) []string {
	paths := make([]string, 0, len(flagFiles))
	for _, item := range flagFiles {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			paths = append(paths, trimmed)
		}
	}

	if len(paths) > 0 || !canReadHookStdin(app) {
		return paths
	}

	raw, err := io.ReadAll(io.LimitReader(app.IO.Stdin, hookMaxStdinBytes))
	if err != nil || strings.TrimSpace(string(raw)) == "" {
		return paths
	}

	return parseHookPayloadPaths(raw)
}

func canReadHookStdin(app *Context) bool {
	return app.IO.Stdin != nil && !app.IO.StdinIsTTY
}

func parseHookPayloadPaths(raw []byte) []string {
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil
	}

	var out []string

	collectPathFields(&out, payload)

	if toolInput, ok := payload["tool_input"].(map[string]any); ok {
		collectPathFields(&out, toolInput)
	}

	if inputMap, ok := payload["input"].(map[string]any); ok {
		collectPathFields(&out, inputMap)
	}

	return out
}

func collectPathFields(dst *[]string, obj map[string]any) {
	for _, key := range []string{"file_path", "filePath", "path", "Path", "target_file", "TargetFile", "file"} {
		appendTrimmedString(dst, obj[key])
	}

	collectPathList(dst, obj["files"])
}

func collectPathList(dst *[]string, raw any) {
	list, ok := raw.([]any)
	if !ok {
		return
	}

	for _, item := range list {
		appendTrimmedString(dst, item)
	}
}

func appendTrimmedString(dst *[]string, raw any) {
	val, ok := raw.(string)
	if !ok {
		return
	}

	if trimmed := strings.TrimSpace(val); trimmed != "" {
		*dst = append(*dst, trimmed)
	}
}
