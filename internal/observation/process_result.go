package observation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/procexec"
)

const (
	tailMaxChars   = 500
	notJSONChars   = 200
	admissionChars = 300
)

var (
	missingProject = regexp.MustCompile(`(?i)project not found|not indexed`)
	// admissionFailure is the stderr text of a CBM that refuses to run next to a CBM daemon of another build.
	admissionFailure = regexp.MustCompile(`(?is)exact-build admission|\bbuild\b.*\bActive daemon:`)
	// errCallTimeout is the cause of a call context that ran out of time.
	errCallTimeout = errors.New("call timed out")
)

// callInfo says which call a failure belongs to.
type callInfo struct {
	tool    string
	timeout time.Duration
}

// finalError is a failure that is not retried.
type finalError struct {
	err error
}

func (f *finalError) Error() string {
	return f.err.Error()
}

func (f *finalError) Unwrap() error {
	return f.err
}

// callFailure bundles the context of a session failure.
type callFailure struct {
	cause      error
	executable string
	stderr     processOutput
	info       callInfo
}

// toolCall identifies an MCP tool invocation for error formatting.
type toolCall struct {
	args map[string]any
	tool string
}

// processOutput is raw text produced by a CBM process on stdout or stderr.
type processOutput string

// failureOf describes why a session could not finish a call. A stop by the
// caller gives the error of the context, not a diagnostic.
func failureOf(callCtx context.Context, failure *callFailure) error {
	if err := callCtx.Err(); err != nil && !errors.Is(context.Cause(callCtx), errCallTimeout) {
		return fmt.Errorf("%s: %w", failure.info.tool, err)
	}

	if admissionFailure.MatchString(string(failure.stderr)) {
		text := fmt.Sprintf("%s: the CBM executable '%s' is a different build than the running CBM daemon; point every CBM client at one binary (%s)",
			failure.info.tool, failure.executable, failure.stderr.tail(admissionChars))

		return &finalError{err: diag.Fail(diag.OBS001, diag.Detail(text))}
	}

	tail := failure.stderr.tail(tailMaxChars)
	if tail != "" {
		tail = ": " + tail
	}

	switch {
	case errors.Is(context.Cause(callCtx), errCallTimeout):
		return diag.Fail(diag.OBS001, diag.Detail(fmt.Sprintf("%s timed out after %ds%s", failure.info.tool, int(math.Round(failure.info.timeout.Seconds())), tail)))
	case errors.Is(failure.cause, procexec.ErrOutputTooLarge):
		return diag.Fail(diag.OBS001, diag.Detail(failure.cause.Error()))
	case errors.Is(failure.cause, io.EOF):
		return diag.Fail(diag.OBS001, diag.Detail(fmt.Sprintf("%s: CBM ended the session%s", failure.info.tool, tail)))
	default:
		return diag.Fail(diag.OBS001, diag.Detail(fmt.Sprintf("%s: %v%s", failure.info.tool, failure.cause, tail)))
	}
}

// resultBody reads the JSON body of a tool result, or the failure it reports.
// The body is the text that the `cli` form of the tool prints.
func (c toolCall) resultBody(res *toolResult) (json.RawMessage, error) {
	out := processOutput(res.text())
	body := out.parseJSON()

	if message, ok := errorField(body); ok {
		return nil, c.errorBodyFailure(message)
	}

	if res.IsError {
		return nil, diag.Fail(diag.OBS001, diag.Detail(fmt.Sprintf("%s: %s", c.tool, out.tail(tailMaxChars))))
	}

	if body == nil {
		return nil, diag.Fail(diag.OBS001, diag.Detail(fmt.Sprintf("%s gave output that is not JSON: %s", c.tool, out.tail(notJSONChars))))
	}

	return body, nil
}

func (c toolCall) errorBodyFailure(text string) error {
	if missingProject.MatchString(text) {
		project, _ := c.args["project"].(string)
		if project != "" {
			text = text + ": " + project
		}

		return diag.Fail(diag.OBS002, diag.Detail(text))
	}

	return diag.Fail(diag.OBS001, diag.Detail(c.tool+": "+text))
}

// tail gives the end of the text of a CBM process, without the lines
// that are noise for error messages.
func (o processOutput) tail(maxChars int) string {
	var lines []string

	for _, l := range strings.Split(string(o), "\n") {
		l = strings.TrimSpace(l)
		if isStderrNoise(l) {
			continue
		}

		lines = append(lines, l)
	}

	joined := strings.Join(lines, " | ")
	if runes := []rune(joined); len(runes) > maxChars {
		return "…" + string(runes[len(runes)-maxChars:])
	}

	return joined
}

// isStderrNoise reports whether a trimmed line says nothing for an error message.
func isStderrNoise(line string) bool {
	if line == "" {
		return true
	}

	return strings.HasPrefix(line, "level=info") || strings.HasPrefix(line, "warning: passing raw JSON")
}

// parseJSON gives the text as JSON, or nil when it is empty or not JSON.
func (o processOutput) parseJSON() json.RawMessage {
	body := bytes.TrimSpace([]byte(o))
	if len(body) == 0 || !json.Valid(body) {
		return nil
	}

	return body
}

// errorField gives the "error" string field of a JSON object body.
func errorField(body json.RawMessage) (string, bool) {
	if body == nil {
		return "", false
	}

	var obj map[string]json.RawMessage
	if err := json.Unmarshal(body, &obj); err != nil {
		return "", false
	}

	raw := obj["error"]
	if len(raw) == 0 || raw[0] != '"' {
		return "", false
	}

	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}

	return s, true
}
