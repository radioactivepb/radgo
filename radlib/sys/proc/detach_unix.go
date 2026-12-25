//go:build linux || darwin

package proc

import (
	"os/exec"
	"syscall"
)

// detach makes cmd lead a new session.
func detach(cmd *exec.Cmd) error {
	var attr syscall.SysProcAttr
	if cmd.SysProcAttr != nil {
		attr = *cmd.SysProcAttr // the caller's stays as it was
	}
	attr.Setsid = true
	attr.Setpgid = false // the leader of a session cannot also change group
	cmd.SysProcAttr = &attr
	return nil
}
