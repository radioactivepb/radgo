# sys/ffi callbacks: design (issue #346)

Callbacks are part of sys/ffi. On macOS they are inside the compatibility
promise. On Linux the whole backend is outside it (see sys/ffi/dynlink) and
documented as not ready for use in applications.

## Decision

Josh, 2026-12-16 8:40 PM CT (issue #346): option (a), the *hand-off*
callback. No Go runtime internals: C never runs Go code. A call from C
lands in an assembly entry point that copies the argument registers to
a request on its own (C) stack, queues the request, wakes a Go
dispatcher goroutine and sleeps until a Go goroutine has written the
results. Option (b), real re-entry through the fake-cgo shim, is not
built.

## API

```go
const MaxCallbacks = 1024

type CallbackArgs struct {
    Ints   [8]uintptr  // integer argument registers as received
    Floats [8]float64  // float argument registers, raw 64 bits
    R0, R1 uintptr     // integer results (set by the handler)
    F      [4]float64  // float results (set by the handler)
}
func (a *CallbackArgs) Int(i int) uintptr      // i-th integer argument, registers then stack
func (a *CallbackArgs) Ptr(i int) unsafe.Pointer // Int(i) as a pointer
func (a *CallbackArgs) Stack(i int) uintptr    // i-th 8-byte stack slot of the caller
func (a *CallbackArgs) Float32(i int) float32  // C float in float register i
func (a *CallbackArgs) SetFloat32Result(v float32)

type Callback struct{ ... }
func NewCallback(fn func(*CallbackArgs)) (*Callback, error)
func (c *Callback) Addr() uintptr  // the C function pointer
func (c *Callback) Free()
func (c *Callback) Err() error     // first recovered panic, a *CallbackPanic

type CallbackPanic struct{ Value any; Stack []byte }
var ErrTooManyCallbacks error
```

The issue sketched `NewCallback(fn any, sig *Signature)`. That needs a
type system for C signatures (float vs double, structs, variadics, the
darwin/arm64 stack packing) which sys/ffi does not have; Frame passes
raw registers instead. The callback side mirrors Frame and StubCall:
the handler sees the argument registers and sets the result registers,
with the same helpers (Int, Ptr, Float32). A typed layer can be added on top
later without changing this one.

## Mechanism

- **Slots.** A table of MaxCallbacks entry points in assembly
  (`cbslots`), each a fixed-size instruction sequence that calls the
  shared body `cbcommon`, which works out the slot number from the
  return address: `CALL cbcommon` (5 bytes) on amd64, `MOVD R30, R12;
  BL cbcommon` (8 bytes) on arm64. Callback i is at `cbslots + i*size`.
- **Request.** `cbcommon` saves the callee-saved registers it uses,
  stores the integer and float argument registers, the address of the
  caller's stack arguments and the slot number in a 208-byte request on
  its own stack, and pushes it on a lock-free list (`cbQueue`, a
  compare-and-swap stack).
- **Wake and wait.** It increments `cbSeq` and wakes the dispatcher,
  then sleeps until the request's state word is non-zero, loads the
  results into the return registers and returns. Linux:
  `futex(FUTEX_WAKE_PRIVATE)` on `cbSeq` and `FUTEX_WAIT_PRIVATE` on
  the state word, by raw system call, so errno is not touched. macOS:
  public libSystem API only, one pthread mutex and condition variable
  (`cbPMu`, `cbPCond`) shared by the dispatcher and every waiting C
  thread; under the mutex it broadcasts, then waits until its state
  word is set, and it saves and restores errno (`__error`) around the
  pthread calls. Both loop on spurious or interrupted wakes.
- **Dispatcher.** One goroutine, started by the first NewCallback,
  takes the whole list, and starts one goroutine per request (so a
  handler that blocks, or calls C that calls back again, does not hold
  up other callbacks). That goroutine runs the handler with panics
  recovered, writes the results, stores the state word and wakes the C
  thread. Completion is in a deferred call, so `runtime.Goexit` in a
  handler still releases the C thread (with zero results).

Cost: two thread switches per call (tens of microseconds), which
matters only for callbacks made many thousands of times a second. On
macOS every wake is a broadcast that wakes every waiting C thread to
check its word, so N concurrent callbacks cost O(N) wake-ups each.
After the first NewCallback the dispatcher keeps one OS thread blocked
in its wait (futex or pthread_cond_wait) for the life of the process.

## Thread rules

- The handler runs on a goroutine, **not** on the thread that called
  it. C thread-local state of the caller (errno, TLS, a current GL
  context, an Objective-C autorelease pool) is not the handler's.
- The calling thread is blocked until the handler returns. The handler
  must not wait for anything that needs that thread: on macOS, when
  AppKit calls back on the main thread, the handler must not wait for
  the main goroutine or do work that has to run on the main thread
  (dispatch_sync to the main queue). Answer from state and queue work.
- **Locks held by the caller.** The handler must not call into a
  library that is still holding a lock while it calls back. With real
  re-entry (cgo) the handler runs on the calling thread, so a recursive
  mutex lets it in; here it runs on another thread, so any lock the
  caller holds, recursive or not, deadlocks as soon as the handler
  calls an API of the same library that takes it. Examples:
  CoreFoundation and AppKit internals, GLib main-context dispatch on
  some paths, and libraries that serialize every call with one
  (recursive) mutex. Read such state from the callback's arguments and
  defer the calls until the outer call has returned.
- Callbacks may come from any thread, Go-made or C-made (pthreads a
  library starts), and concurrently; each call gets its own goroutine.
- Calls from C made inside an ffi call from Go work: that thread is in
  a system call as far as the scheduler is concerned, so its P goes to
  other goroutines while it waits (with GOMAXPROCS=1 the P comes back
  through sysmon, which adds latency but does not deadlock).
- Calls from signal handlers or async-signal contexts are not
  supported.

## Lifetime and limits

- At most MaxCallbacks (1024) live at once; NewCallback returns
  ErrTooManyCallbacks beyond that. Free releases the slot; freed slots
  are reused oldest first, so a stale pointer is less likely to reach
  a new callback, but calling a freed callback is a bug: until the slot
  is reused it returns zero results; after that it reaches the new
  callback.
- Free does not wait for calls in progress; free a callback only once C
  can no longer call it.
- A handler that never returns blocks its C thread forever.
- `CallbackArgs.Stack` reads the caller's stack: only valid for slots
  the C function's signature actually has.

## Panics

A panic in a handler is recovered on the handler's goroutine. C gets
zero results (R0, R1 and F cleared), and the first panic is kept as a
`*CallbackPanic` (value and stack) that `Callback.Err` returns. A panic
never crosses into C and does not stop the program.

## Platforms

| GOOS/GOARCH | callbacks | notes |
|---|---|---|
| darwin/arm64, darwin/amd64 | yes | public libSystem API only (pthread mutex and condition variable, `__error`); no private symbols, so nothing for Mac App Store review to flag |
| linux/amd64, linux/arm64 | yes | needs C in the process: sys/ffi/dynlink (fake cgo or real cgo) |
| linux/386 | no | NewCallback returns an error matching errors.ErrUnsupported (cdecl float results in x87 st0 and callee-popped struct pointers need a signature; no 32-bit loader to test on here) |
| windows | no sys/ffi | use `syscall.NewCallback`: real re-entry on the calling thread, but at most 2000 per process, never freed, uintptr-sized arguments only (no float arguments) and one uintptr result |

Go's darwin runtime has no callback path without cgo (`cgocallback`
needs runtime/cgo's extra M, which only Windows sets up without cgo),
so the hand-off is the only way there that uses no runtime internals.

Results returned in memory are not supported: the arm64 slots do not
capture x8 (the indirect-result register), so a callback whose C
signature returns a struct over 16 bytes cannot be written on arm64,
and an x87 `long double` result cannot be returned on amd64. Narrow
integer arguments (int, bool, char) have undefined upper bits
(darwin/arm64 extends them to 32 bits only); handlers convert them
(`int32(a.Int(i))`).

The slots start with no ENDBR64 (x86 IBT) or BTI landing pad. Go
binaries do not opt in to user-space indirect-branch enforcement, so
nothing checks for one today; a binary that did opt in would need them.

## Tests

Linux (sys/ffi/dynlink, fake cgo and CGO_ENABLED=1): qsort with a Go
comparator; qsort with GOMAXPROCS=1; nested qsort inside a handler;
pthread_create with a callback as the thread start routine (many C
threads at once); float/double and stack arguments through Frame; a
panicking handler; NewCallback until ErrTooManyCallbacks, the last slot
called live, Free and reuse. sys/ffi (no C): slot bookkeeping.
Run on linux/amd64 (fake cgo, real cgo, -race with real cgo) and on
linux/arm64 under qemu-aarch64 user-mode emulation (fake cgo; not an
arm64 machine). darwin (callback_darwin_test.go, ExampleNewCallback;
TestLiveCallbackKeepsErrno checks the errno save around the pthread
wait) runs on GitHub's Macs and has passed on a real Mac (Apple silicon,
macOS 27); Intel Macs are compiled and vetted only. go tool nm shows no
__ulock import. The real-machine list is on issue #346.
