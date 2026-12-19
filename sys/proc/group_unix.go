//go:build linux || darwin

package proc

import (
	"errors"
	"fmt"
	"syscall"
)

type groupSys struct{}

func (groupSys) close() error { return nil }

func (g *Group) start() error {
	a := g.cmd.SysProcAttr
	if a == nil {
		a = &syscall.SysProcAttr{}
		g.cmd.SysProcAttr = a
	}
	if !a.Setsid {
		if a.Setpgid && a.Pgid != 0 {
			return errors.New("proc: start: SysProcAttr joins an existing process group")
		}
		a.Setpgid = true
		a.Pgid = 0
	}
	if err := g.cmd.Start(); err != nil {
		return fmt.Errorf("proc: start: %w", err)
	}
	return nil
}

// members returns the processes in the head's process group. The group
// ID is the head's PID.
func (g *Group) members(list []Process) []Process {
	var out []Process
	for _, p := range list {
		if p.PGID == g.head.PID && p.PID != g.head.PID {
			out = append(out, p)
		}
	}
	return out
}

// signalGroup signals the whole process group while the head has not
// been reaped, so that the group ID cannot yet belong to anyone else.
// After that the members are signalled one by one from a snapshot.
func (g *Group) signalGroup(force bool) {
	select {
	case <-g.done:
		return
	default:
	}
	sig := syscall.SIGTERM
	if force {
		sig = syscall.SIGKILL
	}
	syscall.Kill(-g.head.PID, sig)
}
