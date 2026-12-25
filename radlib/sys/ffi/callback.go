//go:build darwin || (linux && (amd64 || arm64 || 386))

package ffi

import (
	"errors"
	"fmt"
	"math"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"unsafe"
)

// Callbacks from C into Go (design in CALLBACKS.md).
//
// C never runs Go code. A callback's address is an assembly entry point
// that copies the argument registers into a request on the calling
// thread's stack, queues it, wakes a Go dispatcher goroutine and sleeps
// until a goroutine has run the handler and written the results. The
// handler therefore runs on a goroutine, not on the calling thread, and
// that thread waits until it returns: a handler must not wait for
// anything that needs the calling thread (on macOS, the main thread
// when AppKit calls back there). For the same reason it must not call
// into a library that still holds a lock while it calls back: re-entry
// happens on a different thread, so even a recursive lock deadlocks.

// MaxCallbacks is the number of callbacks that can be live at once.
const MaxCallbacks = 1024

// ErrTooManyCallbacks is returned by NewCallback when MaxCallbacks
// callbacks are live.
var ErrTooManyCallbacks = errors.New("ffi: too many callbacks")

// CallbackArgs is one call from C: the argument registers as the
// callback received them, and the results the handler sets.
//
// Ints holds the integer argument registers: rdi, rsi, rdx, rcx, r8 and
// r9 on amd64 (Ints[6] and Ints[7] are zero), x0-x7 on arm64. Floats
// holds the floating-point argument registers xmm0-xmm7 or d0-d7, whole:
// a C double is Floats[i], a C float the low 32 bits (Float32). Further
// arguments are on the caller's stack (Int, Stack).
//
// The handler sets R0 and R1 (rax and rdx, x0 and x1) for integer and
// pointer results and F (xmm0-xmm1, d0-d3) for floating-point ones; they
// start at zero. A C float result goes in F[0] with SetFloat32Result.
// Results returned in memory are not supported: on arm64 the
// indirect-result register x8 is not captured, so a callback whose C
// signature returns a struct over 16 bytes cannot be written there; nor
// can one returning an x87 long double on amd64.
type CallbackArgs struct {
	Ints   [8]uintptr
	Floats [8]float64
	R0, R1 uintptr
	F      [4]float64

	stack uintptr // address of the caller's first stack argument
}

// Int returns the i-th integer argument, counting only integer and
// pointer arguments: a register for the first six (amd64) or eight
// (arm64), then the stack slots in order. Like Frame.Int it assumes
// that every stack argument before it is an 8-byte integer slot.
//
// A C argument narrower than 64 bits (int, unsigned, bool, char, short)
// leaves the upper bits of its register or slot undefined (darwin/arm64
// extends it to 32 bits only), so convert to the C type before use:
// int32(a.Int(i)), uint8(a.Int(i)) != 0.
func (a *CallbackArgs) Int(i int) uintptr {
	if i < 0 {
		panic("ffi: negative argument index")
	}
	if i < intRegs {
		return a.Ints[i]
	}
	return a.Stack(i - intRegs)
}

// Ptr returns the i-th integer argument (as Int counts them) as a
// pointer, for reading what C passed: memory C owns, or Go memory that
// the caller of the C function keeps alive (such as a slice given to
// qsort with Frame.Ptr). It is valid only while the handler runs unless
// C says otherwise.
func (a *CallbackArgs) Ptr(i int) unsafe.Pointer { return addr(a.Int(i)) }

// Stack returns the i-th 8-byte slot of the caller's stack arguments.
// It reads the calling thread's stack, which stays put while the
// handler runs; reading a slot the C function's signature does not have
// reads whatever is there. On darwin/arm64 two consecutive 4-byte stack
// arguments share a slot (low half first).
func (a *CallbackArgs) Stack(i int) uintptr {
	if i < 0 {
		panic("ffi: negative argument index")
	}
	return *(*uintptr)(addr(a.stack + uintptr(i)*unsafe.Sizeof(uintptr(0))))
}

// Float32 returns the C float argument in floating-point register i.
func (a *CallbackArgs) Float32(i int) float32 {
	return math.Float32frombits(uint32(math.Float64bits(a.Floats[i])))
}

// SetFloat32Result sets a C float result: the low 32 bits of F[0].
func (a *CallbackArgs) SetFloat32Result(v float32) {
	a.F[0] = math.Float64frombits(uint64(math.Float32bits(v)))
}

// CallbackPanic is a panic recovered from a callback's handler.
type CallbackPanic struct {
	Value any    // the value passed to panic
	Stack []byte // the handler goroutine's stack when it panicked
}

// Error returns "ffi: callback panicked: " and Value, without the stack.
func (p *CallbackPanic) Error() string { return fmt.Sprintf("ffi: callback panicked: %v", p.Value) }

// Callback is a Go function that C can call through Addr.
type Callback struct {
	fn   func(*CallbackArgs)
	slot int
	addr uintptr

	freed atomic.Bool
	err   atomic.Pointer[CallbackPanic]
}

// NewCallback returns a C function pointer that calls fn. fn runs on a
// new goroutine for every call, so calls from several C threads run
// concurrently, and the calling thread waits until fn returns, then
// returns R0, R1 and F to C.
//
// A panic in fn is recovered: C gets zero results, and the first such
// panic is kept for Err. Call Free when C can no longer call the
// function; at most MaxCallbacks can be live at once.
//
// On Linux C exists in the process only when sys/ffi/dynlink is linked
// (fake cgo or real cgo). On linux/386 NewCallback returns an error
// that matches errors.ErrUnsupported.
func NewCallback(fn func(*CallbackArgs)) (*Callback, error) {
	if fn == nil {
		return nil, errors.New("ffi: nil callback function")
	}
	if !callbacksSupported {
		return nil, errCallbackUnsupported
	}
	cbMu.Lock()
	defer cbMu.Unlock()
	if !cbInit {
		cbFree = make([]int, MaxCallbacks)
		for i := range cbFree {
			cbFree[i] = i
		}
		cbInit = true
		cbStart()
		go cbDispatch()
	}
	if len(cbFree) == 0 {
		return nil, ErrTooManyCallbacks
	}
	i := cbFree[0]
	cbFree = cbFree[1:]
	c := &Callback{fn: fn, slot: i, addr: cbSlotAddr(i)}
	cbSlots[i].Store(c)
	return c, nil
}

// Addr returns the C function pointer, or 0 after Free.
func (c *Callback) Addr() uintptr {
	if c.freed.Load() {
		return 0
	}
	return c.addr
}

// Free releases the callback's slot for reuse. It does not wait for
// calls in progress. A call through the old pointer returns zero
// results until the slot is reused, and reaches the new callback after
// that: free a callback only once C can no longer call it. Freed slots
// are reused oldest first. Free is idempotent.
func (c *Callback) Free() {
	cbMu.Lock()
	defer cbMu.Unlock()
	if c.freed.Swap(true) {
		return
	}
	cbSlots[c.slot].Store(nil)
	cbFree = append(cbFree, c.slot)
}

// Err returns the first panic recovered from the handler, as a
// *CallbackPanic, or nil.
func (c *Callback) Err() error {
	if p := c.err.Load(); p != nil {
		return p
	}
	return nil
}

func (c *Callback) run(a *CallbackArgs) {
	defer func() {
		if v := recover(); v != nil {
			a.R0, a.R1, a.F = 0, 0, [4]float64{}
			c.err.CompareAndSwap(nil, &CallbackPanic{Value: v, Stack: debug.Stack()})
		}
	}()
	c.fn(a)
}

var (
	cbMu    sync.Mutex
	cbInit  bool
	cbFree  []int // free slots, oldest first
	cbSlots [MaxCallbacks]atomic.Pointer[Callback]
)

// The queue the assembly pushes requests on, and the word the
// dispatcher sleeps on; see callback_*_*.s.
var (
	cbQueue uintptr // *cbRequest, a compare-and-swap stack linked by next
	cbSeq   uint32  // incremented after every push
)

// cbRequest is a call in progress, on the calling thread's stack. Its
// layout is shared with the assembly.
type cbRequest struct {
	next   uintptr    // 0
	slot   uintptr    // 8
	state  uint32     // 16: set to 1 once the results are written
	_      uint32     // 20
	ints   [8]uintptr // 24
	floats [8]float64 // 88
	stack  uintptr    // 152: address of the first stack argument
	r0, r1 uintptr    // 160, 168
	f      [4]float64 // 176
} // 208

// cbRaceSync tells the race detector about the order the C side gives:
// a goroutine's writes before a C call happen before a handler that the
// C call reaches, and the handler's writes happen before the C call
// returns. The detector cannot see the atomics in the assembly. Every
// ffi call and every handler adds to it, under -race only.
var cbRaceSync uintptr

func raceSync() {
	if raceEnabled {
		atomic.AddUintptr(&cbRaceSync, 1)
	}
}

// cbDispatch takes queued requests and serves each on its own goroutine.
func cbDispatch() {
	for {
		seq := atomic.LoadUint32(&cbSeq)
		head := atomic.SwapUintptr(&cbQueue, 0)
		if head == 0 {
			cbWait(&cbSeq, seq)
			continue
		}
		// The list is newest first; serve in arrival order.
		var reqs []uintptr
		for p := head; p != 0; p = (*cbRequest)(addr(p)).next {
			reqs = append(reqs, p)
		}
		for i := len(reqs) - 1; i >= 0; i-- {
			go cbServe(reqs[i])
		}
	}
}

func cbServe(p uintptr) {
	r := (*cbRequest)(addr(p))
	a := &CallbackArgs{Ints: r.ints, Floats: r.floats, stack: r.stack}
	raceSync()
	returned := false
	// Release the C thread whatever happens, runtime.Goexit included
	// (which returns zero results, as a panic does).
	defer func() {
		if returned {
			r.r0, r.r1, r.f = a.R0, a.R1, a.F
		} else {
			r.r0, r.r1, r.f = 0, 0, [4]float64{}
		}
		state := uintptr(unsafe.Pointer(&r.state))
		raceSync()
		atomic.StoreUint32(&r.state, 1)
		// r may be gone now: the C thread can return as soon as it
		// sees the store. Waking a stale address is harmless.
		cbWake(state)
	}()
	if r.slot < MaxCallbacks {
		if c := cbSlots[r.slot].Load(); c != nil {
			c.run(a)
		}
	}
	returned = true
}
