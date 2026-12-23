//go:build unix

package procexec_test

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/inclaro/concordia/internal/procexec"
)

// TestDescendantHelper starts a child that inherits the output pipes.
func TestDescendantHelper(t *testing.T) {
	if os.Getenv(helperEnv) != "descendant" {
		t.Skip("helper process only")
	}

	child := exec.CommandContext(t.Context(), "sleep", "60")
	child.Stdout = os.Stdout

	child.Stderr = os.Stderr
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}

	pid := strconv.Itoa(child.Process.Pid)
	if err := os.WriteFile(os.Getenv("PROCEXEC_CHILD_PID"), []byte(pid), 0o600); err != nil {
		_ = child.Process.Kill()
		_ = child.Wait()

		t.Fatal(err)
	}

	_, _ = fmt.Fprintln(os.Stdout, pid)
	_ = child.Wait()

	os.Exit(0)
}

func descendantHelper(t *testing.T) (name string, args []string, opts procexec.Options) {
	t.Helper()

	pidFile := filepath.Join(t.TempDir(), "child.pid")
	name, args, opts = helper(t, "descendant", "PROCEXEC_CHILD_PID="+pidFile)
	args[0] = "-test.run=^TestDescendantHelper$"

	t.Cleanup(func() {
		data, err := os.ReadFile(pidFile)
		if err == nil {
			pid, parseErr := strconv.Atoi(string(data))
			if parseErr == nil && pid > 0 {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})

	return name, args, opts
}

func requireChildGone(t *testing.T, text string) {
	t.Helper()

	pid, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil || pid <= 0 {
		t.Fatalf("invalid child PID %q: %v", text, err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return
		}

		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("child %d still exists after two seconds", pid)
}

func TestRunTimeoutKillsDescendants(t *testing.T) {
	name, args, opts := descendantHelper(t)
	opts.Timeout = 200 * time.Millisecond

	start := time.Now()

	res, err := procexec.Run(t.Context(), name, args, opts)
	if err != nil || !res.TimedOut {
		t.Fatalf("Run = %+v, %v; want timeout", res, err)
	}

	if elapsed := time.Since(start); elapsed >= 2*time.Second {
		t.Errorf("Run took %s; want less than two seconds", elapsed)
	}

	requireChildGone(t, res.Stdout)
}

func TestStreamKillKillsDescendantsAndClosesStdin(t *testing.T) {
	name, args, opts := descendantHelper(t)

	stream, err := procexec.Start(t.Context(), name, args, opts)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { stream.Stop(0) })

	if err := stream.Stdout.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}

	pid, err := bufio.NewReader(stream.Stdout).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}

	stream.Kill()

	if _, err := stream.Stdin.WriteString("still open"); !errors.Is(err, os.ErrClosed) {
		t.Errorf("Stdin.Write after Kill = %v; want closed file", err)
	}

	requireChildGone(t, pid)
}
