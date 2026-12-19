//go:build linux || darwin

package proc

import (
	"context"
	"errors"
	"fmt"
	"syscall"
)

type groupSys struct {
	// reaped is set, under Group.mu, once the snapshot taken right after
	// the head was reaped has been recorded. From then on the group ID
	// may be handed to an unrelated group as soon as the last member is
	// gone, so the group ID no longer tells who is a member (#548).
	reaped bool
	// seen holds the members (PID and start time) found in the process
	// group while the head was not yet reaped, and in the snapshot taken
	// right after. After that, only these count as members.
	seen map[ident]bool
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
// ID is the head's PID. Until the head has been reaped the ID cannot
// belong to anyone else, so every process with it is a member, and is
// recorded. After that the ID may be reused once the group empties, so
// only the recorded members still running are returned: an unrelated
// group that later gets the same ID is left alone. (Processes the
// recorded members start later are found as their descendants.)
func (g *Group) members(list []Process) []Process {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.sys.reaped {
		return g.record(list)
	}
	var out []Process
	live := map[ident]bool{}
	for _, p := range list {
		if g.sys.seen[identOf(p)] {
			live[identOf(p)] = true
			out = append(out, p)
		}
	}
	// Forget the members that have ended, so that a PID reused within
	// the same clock tick (same start time) is not taken for one.
	g.sys.seen = live
	return out
}

// record adds the processes in list that are in the head's process
// group to g.sys.seen and returns them. g.mu must be held.
func (g *Group) record(list []Process) []Process {
	if g.sys.seen == nil {
		g.sys.seen = map[ident]bool{}
	}
	var out []Process
	for _, p := range list {
		if p.PGID == g.head.PID && p.PID != g.head.PID {
			g.sys.seen[identOf(p)] = true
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

// reaped runs right after cmd.Wait has reaped the head, before Done is
// closed: it records the members left in the process group. The group
// ID cannot have been reused yet unless every member also ended in the
// few milliseconds since, so these are the group's own processes. From
// then on members returns only recorded ones.
func (g *Group) reaped() {
	l, err := list(context.Background())
	g.mu.Lock()
	defer g.mu.Unlock()
	if err == nil {
		g.record(l)
	}
	g.sys.reaped = true
}
