package proc

import (
	"os/exec"
	"syscall"
	"unsafe"
)

const (
	detachedProcess        = 0x00000008
	createNewConsole       = 0x00000010
	createBreakawayFromJob = 0x01000000
	createNoWindow         = 0x08000000

	jobObjectExtendedLimitInformation = 9
	jobObjectLimitBreakawayOK         = 0x00000800
)

// detach gives cmd its own process group and console, and takes it out of
// this process's job where that is allowed.
func detach(cmd *exec.Cmd) error {
	var attr syscall.SysProcAttr
	if cmd.SysProcAttr != nil {
		attr = *cmd.SysProcAttr // the caller's stays as it was
	}
	attr.CreationFlags |= createNewProcessGroup
	if attr.CreationFlags&(detachedProcess|createNewConsole) == 0 {
		// A console of its own that is not shown: what it starts in turn
		// shares it instead of opening a window.
		attr.CreationFlags |= createNoWindow
	}
	if mayBreakAway() {
		attr.CreationFlags |= createBreakawayFromJob
	}
	cmd.SysProcAttr = &attr
	return nil
}

// mayBreakAway reports whether this process is in a job that lets a child
// leave it. Asking to leave one that does not fails the start.
func mayBreakAway() bool {
	// The flag is only documented for JOBOBJECT_EXTENDED_LIMIT_INFORMATION:
	// two 64-bit times, then LimitFlags; 144 bytes, or 112 in a 32-bit
	// program.
	var info [18]uint64
	size := uintptr(112)
	if ptrSize == 8 {
		size = 144
	}
	r, _, _ := procQueryInformationJobObject.Call(0, jobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info[0])), size, 0)
	return r != 0 && uint32(info[2])&jobObjectLimitBreakawayOK != 0
}
