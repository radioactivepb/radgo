package main

import (
	"fmt"
	"runtime"
	"sync"
	"time"
)

// quitLimit is how long one step of shutting down may take once the
// window has closed before Notes ends the process itself (#326).
const quitLimit = 3 * time.Second

// quitDebugEnv, when set to anything, makes the quit guard log each
// shutdown step as it starts and, when a step overruns, the stacks of
// all goroutines.
const quitDebugEnv = "RADUI_NOTES_DEBUG_QUIT"

// maxStackDump bounds the goroutine dump the guard logs.
const maxStackDump = 1 << 20

// quitGuard bounds how long Notes takes to end once the user has quit
// (#326: on macOS the process stayed alive after Quit from the menu-bar
// icon although the window and the icon were gone). main names each
// shutdown step with enter. A timed step that is still running after
// the limit is logged by name and the process is ended with exit(1);
// an untimed step (one that writes the user's files) is waited for as
// long as it takes. finish ends the guard.
//
// A step is only timed when nothing the user could lose is left in
// memory: the open note was saved before the window closed (mayClose)
// and is saved again in an untimed step after the loop.
type quitGuard struct {
	limit time.Duration
	exit  func(code int)
	logf  func(format string, args ...any)
	debug bool

	mu    sync.Mutex
	step  string
	gen   int // counts enter calls, so a stale timer finds it changed
	timer *time.Timer
	done  bool
}

func newQuitGuard(limit time.Duration, exit func(int), logf func(string, ...any), debug bool) *quitGuard {
	return &quitGuard{limit: limit, exit: exit, logf: logf, debug: debug}
}

// enter starts step; the previous step has ended. A timed step must end
// within the limit.
func (g *quitGuard) enter(step string, timed bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.done {
		return
	}
	if g.timer != nil {
		g.timer.Stop()
		g.timer = nil
	}
	g.gen++
	g.step = step
	if g.debug {
		g.logf("notes: quit: %s", step)
	}
	if timed {
		gen := g.gen
		g.timer = time.AfterFunc(g.limit, func() { g.expire(gen) })
	}
}

// finish ends the guard: shutdown is done, and main returns.
func (g *quitGuard) finish() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.timer != nil {
		g.timer.Stop()
		g.timer = nil
	}
	if g.debug && !g.done {
		g.logf("notes: quit: done")
	}
	g.done = true
}

// expire runs when step gen overran the limit.
func (g *quitGuard) expire(gen int) {
	g.mu.Lock()
	if g.done || gen != g.gen {
		g.mu.Unlock()
		return
	}
	g.done = true
	step := g.step
	g.mu.Unlock()
	g.logf("notes: quit: still %s after %v; ending the process (#326)", step, g.limit)
	if g.debug {
		g.logf("notes: quit: goroutines:\n%s", stackDump(maxStackDump))
	}
	g.exit(1)
}

// stackDump returns the stacks of all goroutines, cut to at most limit
// bytes.
func stackDump(limit int) string {
	buf := make([]byte, min(64<<10, limit))
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			return string(buf[:n])
		}
		if len(buf) >= limit {
			return string(buf[:n]) + fmt.Sprintf("\n... cut at %d bytes", n)
		}
		buf = make([]byte, min(2*len(buf), limit))
	}
}
