//go:build unix

package procexec

import (
	"os/exec"
	"syscall"
)

type group struct{}

func isolate(cmd *exec.Cmd) *group {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}

	return &group{}
}

func (g *group) attach(_ *exec.Cmd) error { return nil }

func (g *group) kill(pid int) {
	_ = syscall.Kill(-pid, syscall.SIGKILL)
}

func (g *group) close() {}
