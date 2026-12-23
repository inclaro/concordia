//go:build windows

package procexec

import (
	"os/exec"
	"sync"
	"syscall"
	"unsafe"
)

const (
	createNewProcessGroup             = 0x00000200
	jobObjectExtendedLimitInformation = 9
	jobObjectLimitKillOnJobClose      = 0x2000
	processTerminate                  = 0x0001
	processSetQuota                   = 0x0100
)

var (
	kernel32                 = syscall.NewLazyDLL("kernel32.dll")
	createJobObject          = kernel32.NewProc("CreateJobObjectW")
	setInformationJobObject  = kernel32.NewProc("SetInformationJobObject")
	assignProcessToJobObject = kernel32.NewProc("AssignProcessToJobObject")
	terminateJobObject       = kernel32.NewProc("TerminateJobObject")
)

// These structures follow the Windows JOBOBJECT_EXTENDED_LIMIT_INFORMATION ABI.
// Field order and native pointer sizes must not change.
type jobBasicLimits struct { //nolint:govet // fieldalignment: Windows requires this exact ABI field order.
	processUserTime    int64
	jobUserTime        int64
	flags              uint32
	minimumWorkingSet  uintptr
	maximumWorkingSet  uintptr
	activeProcessLimit uint32
	affinity           uintptr
	priorityClass      uint32
	schedulingClass    uint32
}

type jobExtendedLimits struct {
	basic                 jobBasicLimits
	ioCounters            [6]uint64
	processMemoryLimit    uintptr
	jobMemoryLimit        uintptr
	peakProcessMemoryUsed uintptr
	peakJobMemoryUsed     uintptr
}

type group struct {
	mu  sync.Mutex
	job syscall.Handle
}

func isolate(cmd *exec.Cmd) *group {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewProcessGroup}
	grp := &group{job: newJob()}
	cmd.Cancel = func() error {
		grp.kill(cmd.Process.Pid)

		return cmd.Process.Kill()
	}

	return grp
}

func newJob() syscall.Handle {
	handle, _, _ := createJobObject.Call(0, 0)
	if handle == 0 {
		return 0
	}

	limits := jobExtendedLimits{basic: jobBasicLimits{flags: jobObjectLimitKillOnJobClose}}

	ok, _, _ := setInformationJobObject.Call(handle, jobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), unsafe.Sizeof(limits)) //nolint:gosec // G103: the synchronous Windows call requires a pointer to this ABI-compatible structure.
	if ok == 0 {
		_ = syscall.CloseHandle(syscall.Handle(handle))

		return 0
	}

	return syscall.Handle(handle)
}

// Attachment is best effort: restricted hosts can prohibit job assignment.
func (g *group) attach(cmd *exec.Cmd) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.job == 0 {
		return nil
	}

	process, err := syscall.OpenProcess(processTerminate|processSetQuota, false, uint32(cmd.Process.Pid)) //nolint:gosec // G115: Windows PIDs are DWORDs, exposed by os.Process as int.
	if err != nil {
		g.closeJob()

		return err
	}
	defer func() { _ = syscall.CloseHandle(process) }()

	ok, _, err := assignProcessToJobObject.Call(uintptr(g.job), uintptr(process))
	if ok == 0 {
		g.closeJob()

		return err
	}

	return nil
}

func (g *group) kill(_ int) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.job != 0 {
		_, _, _ = terminateJobObject.Call(uintptr(g.job), 1)
	}
}

func (g *group) close() {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.closeJob()
}

func (g *group) closeJob() {
	if g.job != 0 {
		_ = syscall.CloseHandle(g.job)
		g.job = 0
	}
}
