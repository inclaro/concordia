package renderer

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"

	"github.com/inclaro/concordia/internal/digest"
	"github.com/inclaro/concordia/internal/procexec"
)

// Runner starts a program. The default is procexec.Run; tests can record starts.
type Runner func(ctx context.Context, name string, args []string, opts procexec.Options) (procexec.Result, error)

// Locator finds a program by name.
type Locator func(name string) (string, error)

// Identity is the identity of a renderer executable recorded by manifests and lockfiles.
type Identity struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	// SHA256 is the executable digest in the repository form `sha256:<hex>`.
	SHA256 string `json:"sha256"`
}

// Executable identifies a renderer file whose digest has already been read.
type Executable struct {
	Tool   string
	Path   string
	SHA256 string
}

const (
	probeTimeout   = 30 * time.Second
	probeMaxBuffer = 1 << 20
)

// LocatorWith finds renderers by their environment overrides, and other programs on PATH.
func LocatorWith(getenv func(string) string) Locator {
	return func(name string) (string, error) {
		for _, tool := range Tools() {
			if tool == name {
				return Path(name, getenv)
			}
		}

		return exec.LookPath(name)
	}
}

// Identify reads the executable digest and probes its version with a scrubbed environment and no input.
func Identify(ctx context.Context, run Runner, tool, executable string) (Identity, error) {
	sum, err := digest.OfFile(executable)
	if err != nil {
		return Identity{}, fmt.Errorf("read %s: %w", tool, err)
	}

	return IdentifyWithDigest(ctx, run, Executable{Tool: tool, Path: executable, SHA256: sum})
}

// IdentifyWithDigest probes the version using a digest already checked against a trusted pin.
func IdentifyWithDigest(ctx context.Context, run Runner, executable Executable) (Identity, error) {
	version, err := probeVersion(ctx, run, executable.Tool, executable.Path)
	if err != nil {
		return Identity{}, err
	}

	return Identity{Name: executable.Tool, Version: version, SHA256: executable.SHA256}, nil
}

func probeVersion(ctx context.Context, run Runner, tool, executable string) (string, error) {
	if run == nil {
		run = procexec.Run
	}

	args, supported := versionArgs(tool)
	if !supported {
		return "", fmt.Errorf("probe %s: not a renderer that needs a pin", tool)
	}

	home, err := os.MkdirTemp("", "concordia-probe-")
	if err != nil {
		return "", fmt.Errorf("probe %s: %w", tool, err)
	}

	defer func() { _ = os.RemoveAll(home) }()

	res, err := run(ctx, executable, args, procexec.Options{
		Dir: home, Env: ChildEnv(home), Timeout: probeTimeout, MaxBuffer: probeMaxBuffer,
	})
	if err != nil {
		return "", fmt.Errorf("probe %s: %w", tool, err)
	}

	if res.Code != 0 || res.TimedOut {
		return "", fmt.Errorf("probe %s: `version` did not finish with exit code 0", tool)
	}

	version, ok := ParseVersion(res.Stdout + "\n" + res.Stderr)
	if !ok {
		return "", fmt.Errorf("probe %s: no version in the output of `version`", tool)
	}

	return version, nil
}
