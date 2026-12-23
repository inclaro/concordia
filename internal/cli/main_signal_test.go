package cli_test

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/inclaro/concordia/internal/cli"
	"github.com/inclaro/concordia/internal/diag"
)

type terminateWriter struct{ once sync.Once }

func (w *terminateWriter) Write(data []byte) (int, error) {
	w.once.Do(func() {
		process, err := os.FindProcess(os.Getpid())
		if err == nil {
			_ = process.Signal(syscall.SIGTERM)
		}

		time.Sleep(100 * time.Millisecond)
	})

	return len(data), nil
}

func TestMainHandlesSIGTERM(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX signals")
	}

	if os.Getenv("CONCORDIA_TEST_SIGTERM") == "1" {
		os.Exit(cli.Main(context.Background(), &cli.MainInput{
			Args:   []string{"--help"},
			Stdout: &terminateWriter{},
			Stderr: io.Discard,
		}))
	}

	t.Parallel()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMainHandlesSIGTERM$")

	cmd.Env = append(os.Environ(), "CONCORDIA_TEST_SIGTERM=1")
	err := cmd.Run()

	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != diag.Interrupted {
		t.Fatalf("SIGTERM child = %v, want exit %d", err, diag.Interrupted)
	}
}
