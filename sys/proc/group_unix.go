//go:build linux || darwin

package proc

import (
	"context"
	"errors"
	"fmt"
	"syscall"
)

type groupSys struct {
	// gone is set, under Group.mu, once a snapshot taken after the head
	// was reaped shows the process group empty. The group ID is free
	// for reuse from then on, so nothing with that group ID is a member
	// any more (#548).
	gone bool
}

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
// ID is the head's PID. Once the group has ended for good it returns
// nil, so an unrelated group that later gets the same ID is left alone.
func (g *Group) members(list []Process) []Process {
	if g.groupGone(list) {
		return nil
	}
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

// groupGone reports whether the head's process group has ended for good,
// judging by list, and remembers it. While the head has not been reaped
// the group cannot have ended. After that the group lives as long as a
// process (a zombie too) has its ID, and the kernel does not hand the ID
// out as a PID meanwhile; so a list with no process in the group, or
// with a new process holding the head's PID, shows the group is gone.
func (g *Group) groupGone(list []Process) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.sys.gone {
		return true
	}
	select {
	case <-g.done:
	default:
		return false
	}
	pgid := g.head.PID
	inGroup := false
	for _, p := range list {
		if p.PID == pgid && !g.head.Start.IsZero() && !sameStart(p, g.head) {
			g.sys.gone = true // the head's PID was reused
			return true
		}
		if p.PGID == pgid {
			inGroup = true
		}
	}
	if !inGroup {
		g.sys.gone = true
	}
	return g.sys.gone
}

// reaped runs right after the head has been reaped: it takes a snapshot
// so the group is marked gone at once if it is already empty, before its
// ID can be reused.
func (g *Group) reaped() {
	if l, err := list(context.Background()); err == nil {
		g.groupGone(l)
	}
}
