//go:build linux || darwin

package proc

import (
	"context"
	"errors"
	"fmt"
	"syscall"
)

type groupSys struct {
	// seen holds the members (PID and start time) found in the process
	// group until the head exited, plus the snapshot taken then. After
	// that, only these count.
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
// ID is the head's PID. Until the head has exited the ID cannot belong to
// anyone else, so every process with it is a member, and is recorded.
// After that the ID may be reused once the head is reaped and the group
// empties, so only the recorded members still running are returned: an
// unrelated group that later gets the same ID is left alone. (Processes
// the recorded members start later are found as their descendants.)
func (g *Group) members(list []Process) []Process {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.exited {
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

// record sets g.sys.seen to the processes in list that are in the head's
// process group, plus those recorded before that are still in list (a
// member may have moved to another group; its PID and start time still
// name it), and returns the ones in the group. g.mu must be held.
func (g *Group) record(list []Process) []Process {
	seen := map[ident]bool{}
	var out []Process
	for _, p := range list {
		id := identOf(p)
		if p.PGID == g.head.PID && p.PID != g.head.PID {
			seen[id] = true
			out = append(out, p)
		} else if g.sys.seen[id] {
			seen[id] = true
		}
	}
	g.sys.seen = seen
	return out
}

// signalGroup signals the whole process group while the head has not
// exited. g.mu is held across the check and the kill, and headExited
// sets g.exited under it before the head can be reaped, so the
// group ID cannot belong to anyone else when it is signalled. After
// that the members are signalled one by one from a snapshot.
func (g *Group) signalGroup(force bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.exited {
		return
	}
	sig := syscall.SIGTERM
	if force {
		sig = syscall.SIGKILL
	}
	syscall.Kill(-g.head.PID, sig)
}

// headExited runs once the head has exited, and normally before it is
// reaped (see waitHead): the zombie head still holds its PID and so the
// group ID, which therefore cannot belong to anyone else. It records the
// members left in the process group; from then on members returns only
// recorded ones. If waitHead could not wait without reaping, it runs
// right after cmd.Wait instead, which may be much later (cmd.Wait also
// waits for the output copying), so an unrelated group that took the
// group ID in between would be recorded.
func (g *Group) headExited() {
	l, err := list(context.Background())
	g.mu.Lock()
	defer g.mu.Unlock()
	if err == nil {
		g.record(l)
	}
	g.exited = true
}
