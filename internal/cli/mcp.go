package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/redact"
)

const (
	mcpProtocolVersion = "2024-11-05"
	mcpScannerMaxBytes = 4 * 1024 * 1024

	jsonRPCVersion        = "2.0"
	jsonRPCParseError     = -32700
	jsonRPCInvalidParams  = -32602
	jsonRPCMethodNotFound = -32601

	schemaKeyType     = "type"
	schemaTypeObject  = "object"
	schemaTypeString  = "string"
	schemaKeyProps    = "properties"
	schemaKeyDesc     = "description"
	schemaParamPaths  = "paths"
	schemaParamRuleID = "ruleId"
)

func newMcpCmd(host *Host) *cobra.Command {
	return &cobra.Command{
		Use:   "mcp",
		Short: "Run Concordia's stdio MCP server for AI coding agents",
		Long: "Start a stdio JSON-RPC 2.0 Model Context Protocol (MCP) server exposing read and check tools " +
			"(get_architecture_card, check_changed, explain_finding, list_protected_paths) for AI coding agents.",
		Args: cobra.NoArgs,
		RunE: host.Action(func(ctx context.Context, app *Context, _ []string) (int, error) {
			return diag.OK, serveMCP(ctx, app)
		}),
	}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
}

type rpcError struct {
	Message string `json:"message"`
	Code    int    `json:"code"`
}

type mcpToolSpec struct {
	InputSchema map[string]any `json:"inputSchema"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
}

type mcpToolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

type mcpTextContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type mcpToolResult struct {
	Content []mcpTextContent `json:"content"`
	IsError bool             `json:"isError,omitempty"`
}

func serveMCP(ctx context.Context, app *Context) error {
	scanner := bufio.NewScanner(app.IO.Stdin)
	scanner.Buffer(make([]byte, 0, 64*1024), mcpScannerMaxBytes)

	for scanner.Scan() && ctx.Err() == nil {
		if err := processMCPLine(ctx, app, scanner.Text()); err != nil {
			return err
		}
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read MCP stdin: %w", err)
	}

	return nil
}

func processMCPLine(ctx context.Context, app *Context, rawLine string) error {
	line := strings.TrimSpace(rawLine)
	if line == "" {
		return nil
	}

	resp := handleMCPMessage(ctx, app, []byte(line))
	if resp == nil {
		return nil
	}

	encoded, err := json.Marshal(resp)
	if err != nil {
		return fmt.Errorf("encode MCP response: %w", err)
	}

	app.Out(string(encoded) + "\n")

	return nil
}

func handleMCPMessage(ctx context.Context, app *Context, raw []byte) *rpcResponse {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return &rpcResponse{
			JSONRPC: jsonRPCVersion,
			Error:   &rpcError{Code: jsonRPCParseError, Message: "invalid JSON-RPC request: " + err.Error()},
		}
	}

	return dispatchMCPRequest(ctx, app, &req)
}

func dispatchMCPRequest(ctx context.Context, app *Context, req *rpcRequest) *rpcResponse {
	switch req.Method {
	case "initialize":
		return rpcOK(req.ID, mcpInitializeResult(app))
	case "notifications/initialized":
		return nil
	case "ping":
		return rpcOK(req.ID, map[string]any{})
	case "tools/list":
		return rpcOK(req.ID, map[string]any{"tools": mcpToolSpecs()})
	case "tools/call":
		return handleMCPToolCall(ctx, app, req.ID, req.Params)
	default:
		return mcpMethodNotFound(req)
	}
}

func mcpInitializeResult(app *Context) map[string]any {
	return map[string]any{
		"protocolVersion": mcpProtocolVersion,
		"capabilities":    map[string]any{"tools": map[string]any{}},
		"serverInfo":      map[string]any{"name": "concordia", keyVersion: app.Build.Version},
	}
}

func mcpMethodNotFound(req *rpcRequest) *rpcResponse {
	// JSON-RPC notifications have no id and expect no reply.
	if !hasJSONPayload(req.ID) {
		return nil
	}

	return &rpcResponse{
		JSONRPC: jsonRPCVersion,
		ID:      req.ID,
		Error:   &rpcError{Code: jsonRPCMethodNotFound, Message: "method not found: " + req.Method},
	}
}

func hasJSONPayload(raw json.RawMessage) bool {
	return len(raw) > 0 && string(raw) != "null"
}

func rpcOK(id json.RawMessage, result any) *rpcResponse {
	return &rpcResponse{JSONRPC: jsonRPCVersion, ID: id, Result: result}
}

func mcpToolSpecs() []mcpToolSpec {
	return []mcpToolSpec{
		{
			Name:        "get_architecture_card",
			Description: "Return a compact Architecture Card (bound CALM nodes, allowed outbound relationships, constraints, public API boundaries, governing ADRs, watched assessments, and protected paths) for the given file paths or CALM node IDs.",
			InputSchema: map[string]any{
				schemaKeyType: schemaTypeObject,
				"required":    []string{schemaParamPaths},
				schemaKeyProps: map[string]any{
					schemaParamPaths: map[string]any{schemaKeyType: "array", "items": map[string]any{schemaKeyType: schemaTypeString}, schemaKeyDesc: "Repository-relative file paths, directory prefixes, or CALM node IDs."},
				},
			},
		},
		{
			Name:        "check_changed",
			Description: "Run a fast changed-scope conformance check for the edited paths and return active violations and remediation guidance.",
			InputSchema: map[string]any{
				schemaKeyType: schemaTypeObject,
				schemaKeyProps: map[string]any{
					schemaParamPaths: map[string]any{schemaKeyType: "array", "items": map[string]any{schemaKeyType: schemaTypeString}, schemaKeyDesc: "Edited repository-relative file paths."},
					"scopeOnly":      map[string]any{schemaKeyType: "boolean", schemaKeyDesc: "When true, restrict evaluation to rules whose bound nodes touch paths."},
					"autoIndex":      map[string]any{schemaKeyType: "boolean", schemaKeyDesc: "When true (default locally), automatically re-index on CO-OBS-008."},
				},
			},
		},
		{
			Name:        "explain_finding",
			Description: "Explain a Concordia rule or specific finding fingerprint with rationale, remediation, and evidence path.",
			InputSchema: map[string]any{
				schemaKeyType: schemaTypeObject,
				"required":    []string{schemaParamRuleID},
				schemaKeyProps: map[string]any{
					schemaParamRuleID: map[string]any{schemaKeyType: schemaTypeString, schemaKeyDesc: "Rule identifier, e.g. CO-BND-001."},
					"fingerprint":     map[string]any{schemaKeyType: schemaTypeString, schemaKeyDesc: "Optional full fingerprint or unique hex prefix."},
				},
			},
		},
		{
			Name:        "list_protected_paths",
			Description: "List repository-relative governance file paths and globs that AI coding agents must not edit without architect mode.",
			InputSchema: map[string]any{
				schemaKeyType:  schemaTypeObject,
				schemaKeyProps: map[string]any{},
			},
		},
	}
}

func handleMCPToolCall(ctx context.Context, app *Context, reqID, rawParams json.RawMessage) *rpcResponse {
	var params mcpToolCallParams
	if err := json.Unmarshal(rawParams, &params); err != nil {
		return &rpcResponse{
			JSONRPC: jsonRPCVersion,
			ID:      reqID,
			Error:   &rpcError{Code: jsonRPCInvalidParams, Message: "invalid tools/call params: " + err.Error()},
		}
	}

	var result mcpToolResult

	switch params.Name {
	case "get_architecture_card":
		result = mcpGetArchitectureCard(ctx, app, params.Arguments)
	case "check_changed":
		result = mcpCheckChanged(ctx, app, params.Arguments)
	case "explain_finding":
		result = mcpExplainFinding(ctx, app, params.Arguments)
	case "list_protected_paths":
		result = mcpListProtectedPaths(app)
	default:
		result = mcpToolError("unknown tool: " + params.Name)
	}

	return rpcOK(reqID, result)
}

func mcpToolText(text string) mcpToolResult {
	return mcpToolResult{Content: []mcpTextContent{{Type: "text", Text: text}}}
}

func mcpToolError(msg string) mcpToolResult {
	return mcpToolResult{Content: []mcpTextContent{{Type: "text", Text: msg}}, IsError: true}
}

func mcpGetArchitectureCard(ctx context.Context, app *Context, rawArgs json.RawMessage) mcpToolResult {
	var args struct {
		Paths []string `json:"paths"`
	}

	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return mcpToolError("invalid arguments: " + err.Error())
	}

	if len(args.Paths) == 0 {
		return mcpToolError("paths must contain at least one path or CALM node ID")
	}

	card, err := buildContextCard(ctx, app, args.Paths)
	if err != nil {
		return mcpToolError(err.Error())
	}

	raw, err := canonjson.Marshal(card)
	if err != nil {
		return mcpToolError("encode card: " + err.Error())
	}

	return mcpToolText(conformance.FormatArchitectureCard(card) + "\n" + string(raw))
}

func mcpListProtectedPaths(app *Context) mcpToolResult {
	wsp, err := app.LoadWorkspace()
	if err != nil {
		return mcpToolError(err.Error())
	}

	raw, err := canonjson.Marshal(map[string]any{"protectedPaths": conformance.ProtectedPaths(wsp)})
	if err != nil {
		return mcpToolError("encode protected paths: " + err.Error())
	}

	return mcpToolText(string(raw))
}

func mcpExplainFinding(ctx context.Context, app *Context, rawArgs json.RawMessage) mcpToolResult {
	var args struct {
		RuleID      string `json:"ruleId"`
		Fingerprint string `json:"fingerprint"`
	}

	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return mcpToolError("invalid arguments: " + err.Error())
	}

	if strings.TrimSpace(args.RuleID) == "" {
		return mcpToolError("ruleId is required")
	}

	run, root, err := explainRun(ctx, app, "")
	if err != nil {
		return mcpToolError(err.Error())
	}

	rule, selected, err := pickRuleAndFindings(run, args.RuleID, args.Fingerprint)
	if err != nil {
		return mcpToolError(err.Error())
	}

	decisions, contexts, _ := explainParts(run, root, selected, false)
	report := &explainReport{run: run, rule: rule, selected: selected, decisions: decisions, contexts: contexts}

	lines, err := report.prettyLines(false)
	if err != nil {
		return mcpToolError(err.Error())
	}

	for i, line := range lines {
		lines[i] = redact.SanitizeLine(line)
	}

	return mcpToolText(strings.Join(lines, "\n"))
}

// scopedViolationSummary is a compact active violation returned to coding agents by MCP and post-edit hooks.
type scopedViolationSummary struct {
	RuleID      string `json:"ruleId"`
	Fingerprint string `json:"fingerprint"`
	Severity    string `json:"severity"`
	Message     string `json:"message"`
	Path        string `json:"path,omitempty"`
	Remediation string `json:"remediation,omitempty"`
	Confidence  string `json:"confidence,omitempty"`
	Line        int    `json:"line,omitempty"`
}

// scopedCheckSummary is the structured summary returned by check_changed and hook post-edit.
type scopedCheckSummary struct {
	Verdict          string                   `json:"verdict"`
	Violations       []scopedViolationSummary `json:"violations"`
	ExitCode         int                      `json:"exitCode"`
	ActiveViolations int                      `json:"activeViolations"`
	UnknownRules     int                      `json:"unknownRules"`
}

type scopedCheckParams struct {
	paths     []string
	scopeOnly bool
	autoIndex bool
}

func mcpCheckChanged(ctx context.Context, app *Context, rawArgs json.RawMessage) mcpToolResult {
	params, err := parseMCPCheckChangedParams(app, rawArgs)
	if err != nil {
		return mcpToolError(err.Error())
	}

	summary, err := runScopedCheck(ctx, app, params)
	if err != nil {
		return mcpToolError(err.Error())
	}

	raw, err := canonjson.Marshal(summary)
	if err != nil {
		return mcpToolError("encode check summary: " + err.Error())
	}

	return mcpToolText(string(raw))
}

func parseMCPCheckChangedParams(app *Context, rawArgs json.RawMessage) (*scopedCheckParams, error) {
	var args struct {
		AutoIndex *bool    `json:"autoIndex"`
		ScopeOnly *bool    `json:"scopeOnly"`
		Paths     []string `json:"paths"`
	}

	if hasJSONPayload(rawArgs) {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
	}

	return &scopedCheckParams{
		paths:     args.Paths,
		scopeOnly: boolDefaultTrue(args.ScopeOnly),
		autoIndex: resolveAutoIndex(app, args.AutoIndex),
	}, nil
}

func boolDefaultTrue(flag *bool) bool {
	if flag != nil {
		return *flag
	}

	return true
}

func resolveAutoIndex(app *Context, requested *bool) bool {
	if app.IO.Getenv("CI") != "" {
		return false
	}

	return boolDefaultTrue(requested)
}

func runScopedCheck(ctx context.Context, app *Context, params *scopedCheckParams) (*scopedCheckSummary, error) {
	checkOpts := &conformance.CheckOptions{
		Env:         checkEnv(app),
		Deps:        checkDeps(app),
		Changed:     refHead,
		Unknown:     policy.UnknownWarn,
		SkipReports: true,
	}

	if len(params.paths) > 0 && params.scopeOnly {
		checkOpts.ScopeFiles = params.paths
	}

	run, err := conformance.RunCheck(ctx, checkOpts)
	if shouldAutoIndexScopedCheck(err, params.autoIndex) {
		if indexErr := autoIndexWorkspace(ctx, app, nil); indexErr != nil {
			return nil, indexErr
		}

		run, err = conformance.RunCheck(ctx, checkOpts)
	}

	if err != nil {
		return nil, err
	}

	return summarizeScopedRun(run), nil
}

func shouldAutoIndexScopedCheck(err error, autoIndex bool) bool {
	if err == nil || !autoIndex {
		return false
	}

	return isStaleGraphErr(err)
}

func isActiveViolation(finding *conformance.Finding) bool {
	if !conformance.IsLive(finding) {
		return false
	}

	return finding.Result == "" || finding.Result == conformance.VerdictViolation
}

func summarizeScopedRun(run *conformance.Run) *scopedCheckSummary {
	remediationByRule := make(map[string]string, len(run.Rules))
	for i := range run.Rules {
		remediationByRule[run.Rules[i].RuleID] = run.Rules[i].Plan.Remediation
	}

	violations := make([]scopedViolationSummary, 0)

	for i := range run.Findings {
		finding := &run.Findings[i]
		if !isActiveViolation(finding) {
			continue
		}

		item := scopedViolationSummary{
			RuleID:      finding.RuleID,
			Fingerprint: finding.Fingerprint,
			Severity:    string(finding.Severity),
			Message:     finding.Message,
			Remediation: remediationByRule[finding.RuleID],
		}

		if finding.Location != nil {
			item.Path = finding.Location.Path
			item.Line = finding.Location.Line
		}

		if finding.Edge != nil {
			item.Confidence = string(finding.Edge.Confidence)
		}

		violations = append(violations, item)
	}

	return &scopedCheckSummary{
		Verdict:          string(run.Summary.Verdict),
		ExitCode:         run.Summary.ExitCode,
		ActiveViolations: len(violations),
		UnknownRules:     run.Summary.UnknownRules,
		Violations:       violations,
	}
}
