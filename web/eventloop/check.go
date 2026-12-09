package eventloop

import (
	"bytes"
	"fmt"
	"runtime"
	"strconv"
	"sync/atomic"
)

// goroutineID returns the calling goroutine's ID by parsing the first line
// of its stack ("goroutine 123 [running]:"). It is slow and used only for
// the full owner check, which is on in -race builds and with
// Options.CheckOwner. It panics if the stack header cannot be parsed, so
// a runtime change can never turn the check off silently.
func goroutineID() uint64 {
	var buf [64]byte
	id, ok := parseGoroutineID(buf[:runtime.Stack(buf[:], false)])
	if !ok {
		panic(fmt.Errorf("%w: cannot read goroutine id", ErrWrongGoroutine))
	}
	return id
}

// parseGoroutineID parses the "goroutine N " header of a stack trace.
func parseGoroutineID(b []byte) (uint64, bool) {
	rest, ok := bytes.CutPrefix(b, []byte("goroutine "))
	if !ok {
		return 0, false
	}
	i := bytes.IndexByte(rest, ' ')
	if i <= 0 {
		return 0, false
	}
	id, err := strconv.ParseUint(string(rest[:i]), 10, 64)
	if err != nil || id == 0 {
		return 0, false
	}
	return id, true
}

// ownerCheck panics, wrapping ErrWrongGoroutine, when the full check is
// on and the caller is not the owner goroutine. owner zero means not yet
// bound.
func ownerCheck(on bool, owner uint64, method string) {
	if !on && !raceEnabled || owner == 0 {
		return
	}
	if id := goroutineID(); id != owner {
		panic(fmt.Errorf("%w: %s from goroutine %d, owner %d", ErrWrongGoroutine, method, id, owner))
	}
}

// turnFlag is the always-on, cheap part of the check: a driver method
// (Run, Step, RunUntilIdle, Advance) enters a turn with enter and leaves
// with leave. Entering while a turn is in progress (re-entry from a task,
// or a second goroutine driving the loop) panics.
type turnFlag struct{ busy atomic.Bool }

func (t *turnFlag) enter(method string) {
	if !t.busy.CompareAndSwap(false, true) {
		panic(fmt.Errorf("%w: %s called during a turn", ErrWrongGoroutine, method))
	}
}

func (t *turnFlag) leave() { t.busy.Store(false) }
