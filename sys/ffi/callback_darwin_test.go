package ffi

import (
	"errors"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"unsafe"
)

// Live callback tests for macOS (the Linux ones are in sys/ffi/dynlink).

func newTestCallback(t *testing.T, fn func(*CallbackArgs)) *Callback {
	t.Helper()
	cb, err := NewCallback(fn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cb.Free)
	return cb
}

func compareInt32(a *CallbackArgs) {
	x, y := *(*int32)(a.Ptr(0)), *(*int32)(a.Ptr(1))
	switch {
	case x < y:
		a.R0 = ^uintptr(0)
	case x > y:
		a.R0 = 1
	}
}

func testQsort(t *testing.T, n int) {
	qsort := libSystem(t).MustSym("qsort")
	var calls atomic.Int64
	cmp := newTestCallback(t, func(a *CallbackArgs) { calls.Add(1); compareInt32(a) })
	v := make([]int32, n)
	seed := uint32(n)
	for i := range v {
		seed = seed*1664525 + 1013904223
		v[i] = int32(seed >> 8)
	}
	var f Frame
	f.Ptr(unsafe.Pointer(&v[0])).Int(uintptr(len(v))).Int(4).Int(cmp.Addr())
	if err := f.Call(qsort); err != nil {
		t.Fatal(err)
	}
	if !slices.IsSorted(v) || calls.Load() < int64(n) || cmp.Err() != nil {
		t.Fatalf("sorted %v, %d calls, Err %v", slices.IsSorted(v), calls.Load(), cmp.Err())
	}
}

func TestLiveCallbackQsort(t *testing.T) { testQsort(t, 500) }

func TestLiveCallbackQsortOneProc(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	testQsort(t, 200)
}

// Threads C creates call a callback as their start routine.
func TestLiveCallbackForeignThreads(t *testing.T) {
	l := libSystem(t)
	create, join := l.MustSym("pthread_create"), l.MustSym("pthread_join")
	start := newTestCallback(t, func(a *CallbackArgs) { a.R0 = a.Int(0) * 3 })
	tids := make([]uintptr, 32)
	for i := range tids {
		var f Frame
		f.Ptr(unsafe.Pointer(&tids[i])).Int(0).Int(start.Addr()).Int(uintptr(i + 1))
		if err := f.Call(create); err != nil || f.Int32Result() != 0 {
			t.Fatalf("pthread_create: %v %d", err, f.Int32Result())
		}
	}
	for i, tid := range tids {
		var ret uintptr
		var f Frame
		f.Int(tid).Ptr(unsafe.Pointer(&ret))
		if err := f.Call(join); err != nil || f.Int32Result() != 0 || ret != uintptr(i+1)*3 {
			t.Fatalf("pthread_join %d: %v %d, returned %d", i, err, f.Int32Result(), ret)
		}
	}
}

// Integer, stack, double and float arguments, and results.
func TestLiveCallbackArgs(t *testing.T) {
	sum := newTestCallback(t, func(a *CallbackArgs) {
		var s uintptr
		for i := range 11 {
			s += a.Int(i)
		}
		a.R0 = s
		a.F[0] = a.Floats[0] + float64(a.Float32(1))
	})
	var f Frame
	for i := range 11 {
		f.Int(uintptr(i + 1))
	}
	f.Float(1.5).Float32(0.25)
	if err := f.Call(sum.Addr()); err != nil {
		t.Fatal(err)
	}
	if f.R0 != 66 || f.F[0] != 1.75 {
		t.Fatalf("R0 %d F[0] %v", f.R0, f.F[0])
	}
}

func TestLiveCallbackPanic(t *testing.T) {
	cb := newTestCallback(t, func(a *CallbackArgs) {
		a.R0 = 7
		if a.Int(0) == 1 {
			panic("boom")
		}
	})
	if r := Call(cb.Addr(), 1); r != 0 {
		t.Fatalf("result after panic %d", r)
	}
	var p *CallbackPanic
	if !errors.As(cb.Err(), &p) || p.Value != "boom" {
		t.Fatalf("Err() = %v", cb.Err())
	}
	if r := Call(cb.Addr(), 0); r != 7 {
		t.Fatalf("result %d", r)
	}
}

// The wait uses pthread calls that may set errno; the C caller's errno
// must come back unchanged.
func TestLiveCallbackKeepsErrno(t *testing.T) {
	errnoAddr := libSystem(t).MustSym("__error")
	cb := newTestCallback(t, func(a *CallbackArgs) { a.R0 = 5 })
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ep := Call(errnoAddr) // libSystem's per-thread errno, not Go memory
	p := *(**int32)(unsafe.Pointer(&ep))
	*p = 1234
	if r := Call(cb.Addr()); r != 5 {
		t.Fatalf("result %d", r)
	}
	if *p != 1234 {
		t.Fatalf("errno %d after a callback, want 1234", *p)
	}
}
