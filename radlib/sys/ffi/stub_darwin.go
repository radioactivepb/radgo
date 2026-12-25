package ffi

import (
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"
)

// Method stubs: answering calls from C without running Go.
//
// C cannot run Go code directly: that needs the runtime's cgo
// machinery. NewCallback hands each call to a goroutine and makes the
// calling thread wait, at the cost of two thread switches. Many
// callbacks don't need Go code at all, though. Objective-C asks an object questions whose answers can be set
// ahead of time (hasMarkedText, selectedRange, acceptsFirstResponder) and
// tells it things that can be handled later (insertText:,
// performDragOperation:). Stub is a C function, written in assembly, for
// both: installed as the implementation (IMP) of such methods with
// class_addMethod, it looks up the selector it was called with, returns
// the reply set for it with SetStubReply, and, if asked to, records the
// call's arguments for the program to read with StubCalls once control is
// back in Go (for example after -[NSApplication sendEvent:] returns).
//
// The selector is the second argument of every Objective-C method, so a
// single stub serves every method of every class. On amd64 a method that
// returns a struct larger than 16 bytes (NSRect) receives a hidden result
// pointer first, which shifts the selector to the third argument; replies
// set with Stret handle that. On arm64 such results come back in
// registers like any other.
//
// The stub is safe to call from any thread, but replies and recorded calls
// are process-wide: there is one table of each.

// StubCall is one recorded call: the integer and floating-point argument
// registers as the stub received them. For an Objective-C method Ints[0]
// is self and Ints[1] the selector. On amd64 only the first six integer
// registers exist; for a Stret method they start with the result pointer.
//
// Experimental: the stub serves radui's macOS backend and may change with it.
type StubCall struct {
	Ints   [8]uintptr
	Floats [8]float64
}

// StubReply is what the stub returns for one selector.
//
// Experimental: the stub serves radui's macOS backend and may change with it.
type StubReply struct {
	// R0 and R1 are the integer results (x0/x1, rax/rdx): an object, a
	// BOOL, an NSUInteger, or the two words of an NSRange.
	R0, R1 uintptr
	// F holds floating-point results: a CGFloat, NSPoint, NSSize or NSRect.
	F [4]float64
	// Stret marks a method returning NSRect (or another struct of more
	// than 16 bytes). On amd64 the stub then writes F[0:4] through the
	// hidden result pointer.
	Stret bool
	// Record keeps a copy of the call's arguments for StubCalls.
	Record bool
	// Retain lists, as a bit mask, integer arguments that are objects to
	// retain (objc_retain) before the call returns, so that a recorded
	// call's objects outlive their caller's autorelease pool. Bit n is
	// argument n, counting self as 0; bits 2 to 7 are honoured. Release
	// them when done.
	Retain uint8
	// Copy is like Retain but sends the argument -copy and records the
	// copy in its place: for strings a caller may change after the call
	// returns, such as the NSMutableString an input method passes to
	// insertText:. Only for objects that adopt NSCopying. Release the copy
	// when done. A bit set in both Copy and Retain copies.
	Copy uint8
}

// The tables the assembly reads. They hold no Go pointers, and are only
// changed under stubMu with the stub's readers in mind: an entry is fully
// written before stubN grows to include it.
const (
	maxStubReplies = 128
	maxStubCalls   = 1024
)

type stubEntry struct {
	sel    uintptr    // 0
	r0, r1 uintptr    // 8, 16
	f      [4]float64 // 24
	flags  uintptr    // 56: 1 record, 2 stret
	retain uintptr    // 64: bit mask of integer arguments to retain
	copy   uintptr    // 72: bit mask of integer arguments to copy
}

const stubEntrySize = 80

var (
	stubMu      sync.Mutex
	stubEntries [maxStubReplies]stubEntry
	stubN       uintptr // entries in use

	// Recorded calls go to one of two buffers, which StubCalls swaps: the
	// one it reads gets no new calls, whatever thread they come from.
	stubCalls [2][maxStubCalls]StubCall
	stubReady [2][maxStubCalls]uintptr // 1 once the call is written
	// stubCount is the buffer in use (the upper 32 bits) and the calls
	// recorded since the last StubCalls, which may pass maxStubCalls.
	stubCount uintptr

	stubRetain  uintptr // objc_retain, looked up on first use
	stubMsgSend uintptr // objc_msgSend
	stubCopySel uintptr // @selector(copy)

	stubNotifyFn   uintptr    // C function called once a call is recorded, or 0
	stubNotifyArgs [4]uintptr // its arguments
	stubNotified   uintptr    // 1 once it was called, until StubCalls

	stubTriggerSel  uintptr    // the selector that calls stubTriggerCall, or 0
	stubTriggerCall [5]uintptr // a C function and its arguments

	stubABI0 uintptr // set in assembly
)

func stub()

// Stub returns the address of the stub, to pass as an IMP to
// class_addMethod or class_replaceMethod.
//
// Experimental: the stub serves radui's macOS backend and may change with it.
func Stub() (uintptr, error) {
	stubMu.Lock()
	defer stubMu.Unlock()
	if stubRetain == 0 {
		objc, err := Open("/usr/lib/libobjc.A.dylib", RTLD_NOW|RTLD_GLOBAL)
		if err != nil {
			return 0, err
		}
		p, err := objc.Sym("objc_retain")
		if err != nil {
			return 0, err
		}
		send, err := objc.Sym("objc_msgSend")
		if err != nil {
			return 0, err
		}
		reg, err := objc.Sym("sel_registerName")
		if err != nil {
			return 0, err
		}
		name := CString("copy")
		stubCopySel = Call(reg, uintptr(unsafe.Pointer(&name[0])))
		runtime.KeepAlive(name)
		stubMsgSend = send
		atomic.StoreUintptr(&stubRetain, p)
	}
	return stubABI0, nil
}

// SetStubReply sets what the stub returns when called with selector sel
// (a SEL from sel_registerName), replacing any earlier reply for it.
//
// Experimental: the stub serves radui's macOS backend and may change with it.
func SetStubReply(sel uintptr, r StubReply) error {
	if sel == 0 {
		return errors.New("ffi: nil selector")
	}
	stubMu.Lock()
	defer stubMu.Unlock()
	e := stubEntry{sel: sel, r0: r.R0, r1: r.R1, f: r.F, retain: uintptr(r.Retain|r.Copy) &^ 3, copy: uintptr(r.Copy) &^ 3}
	if r.Record {
		e.flags |= 1
	}
	if r.Stret {
		e.flags |= 2
	}
	n := atomic.LoadUintptr(&stubN)
	for i := range n {
		if stubEntries[i].sel == sel {
			// Replace in place. A call racing with this may see a mix of
			// old and new words; replies are meant to be set from the
			// thread that runs the C code that calls back.
			stubEntries[i] = e
			return nil
		}
	}
	if n == maxStubReplies {
		return errors.New("ffi: too many stub replies")
	}
	stubEntries[n] = e
	atomic.StoreUintptr(&stubN, n+1)
	return nil
}

// SetStubNotify makes the stub call the C function fn(a0, a1, a2, a3)
// when it records a call, once until StubCalls is next called: a way to
// wake the thread that reads the calls. A typical fn is objc_msgSend
// posting an application-defined event to NSApp (a0 NSApp, a1
// @selector(postEvent:atStart:), a2 the event, a3 NO), which ends a wait
// in -[NSApplication nextEventMatchingMask:...]. The function runs on
// whatever thread called the stub, while the caller waits, so it must be
// quick and safe there. A zero fn turns notification off.
//
// Experimental: the stub serves radui's macOS backend and may change with it.
func SetStubNotify(fn, a0, a1, a2, a3 uintptr) {
	stubMu.Lock()
	defer stubMu.Unlock()
	atomic.StoreUintptr(&stubNotifyFn, 0)
	stubNotifyArgs = [4]uintptr{a0, a1, a2, a3}
	atomic.StoreUintptr(&stubNotifyFn, fn)
}

// SetStubTrigger makes the stub call the C function fn(a0, a1, a2, a3)
// the next time it records a call with selector sel, once, whatever other
// calls it records before that. It is for answering a call that comes
// while the C code that makes it holds up the thread, such as ending a
// drag session of AppKit's that has come back to the app's window. The
// function runs before that of SetStubNotify, under the same rules. A zero
// sel or fn takes the trigger away. sel needs a reply with Record set. Set
// it on the thread whose C calls produce the callbacks.
//
// Experimental: the stub serves radui's macOS backend and may change with it.
func SetStubTrigger(sel, fn, a0, a1, a2, a3 uintptr) {
	stubMu.Lock()
	defer stubMu.Unlock()
	atomic.StoreUintptr(&stubTriggerSel, 0)
	if fn == 0 {
		return
	}
	stubTriggerCall = [5]uintptr{fn, a0, a1, a2, a3}
	atomic.StoreUintptr(&stubTriggerSel, sel)
}

// StubCalls returns the calls recorded since the last call to StubCalls,
// oldest first, and how many were lost because more than 1024 arrived in
// between. Call it from one thread, such as the one whose C calls produce
// the callbacks, between those calls. The callbacks may come on others.
//
// Experimental: the stub serves radui's macOS backend and may change with it.
func StubCalls() (calls []StubCall, lost int) {
	atomic.StoreUintptr(&stubNotified, 0)
	buf := atomic.LoadUintptr(&stubCount) >> 32 // only changed here
	n := atomic.SwapUintptr(&stubCount, (buf^1)<<32) & (1<<32 - 1)
	if n > maxStubCalls {
		lost = int(n - maxStubCalls)
		n = maxStubCalls
	}
	calls = make([]StubCall, n)
	for i := range calls {
		// Another thread may be writing it still.
		for atomic.LoadUintptr(&stubReady[buf][i]) == 0 {
			runtime.Gosched()
		}
		calls[i] = stubCalls[buf][i]
		atomic.StoreUintptr(&stubReady[buf][i], 0)
	}
	return calls, lost
}
