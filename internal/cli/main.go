package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/inclaro/concordia/internal/diag"
)

// MainInput holds the process arguments, streams and build metadata for Main.
type MainInput struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	Build  BuildInfo
	Args   []string
}

// Main runs the CLI with the process streams and gives the exit code for
// os.Exit. An interrupt (Ctrl+C) or SIGTERM gives exit code 130.
func Main(ctx context.Context, input *MainInput) int {
	sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	cwd, err := os.Getwd()
	if err != nil {
		report := diag.New(diag.WRK099, diag.Detail("cannot read the working directory: "+err.Error()))
		_, _ = fmt.Fprintln(input.Stderr, diag.FormatDiagnostic(report))

		return diag.Internal
	}

	stdio := IO{
		Stdin:       input.Stdin,
		Stdout:      input.Stdout,
		Stderr:      input.Stderr,
		Env:         environ(),
		Cwd:         cwd,
		StdoutIsTTY: isTerminal(input.Stdout),
		StdinIsTTY:  isTerminal(input.Stdin),
	}

	code := Run(sigCtx, input.Args, &RunOptions{
		IO:    &stdio,
		Deps:  Deps{ReviewFacts: loadReviewFacts},
		Build: input.Build,
	})
	if sigCtx.Err() != nil {
		return diag.Interrupted
	}

	return code
}

// environ gives the process environment as a map.
func environ() map[string]string {
	env := map[string]string{}

	for _, entry := range os.Environ() {
		// Windows keeps entries like "=C:=C:\" that have an empty name.
		if key, value, ok := strings.Cut(entry, "="); ok && key != "" {
			env[key] = value
		}
	}

	return env
}

// isTerminal says whether a stream is a terminal: a character device that is
// not the null device.
func isTerminal(stream any) bool {
	file, ok := stream.(*os.File)
	if !ok {
		return false
	}

	info, err := file.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return false
	}

	if null, nullErr := os.Stat(os.DevNull); nullErr == nil && os.SameFile(info, null) {
		return false
	}

	return true
}
