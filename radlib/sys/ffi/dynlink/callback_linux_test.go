//go:build linux && (amd64 || arm64)

package dynlink_test

import (
	"errors"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
)

func newCallback(t testing.TB, fn func(*ffi.CallbackArgs)) *ffi.Callback {
	t.Helper()
	cb, err := ffi.NewCallback(fn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cb.Free)
	return cb
}

// int cmp(const void *a, const void *b) for int32 elements.
func int32Compare(a *ffi.CallbackArgs) {
	x, y := *(*int32)(a.Ptr(0)), *(*int32)(a.Ptr(1))
	switch {
	case x < y:
		a.R0 = ^uintptr(0) // -1
	case x > y:
		a.R0 = 1
	}
}

func qsortInt32(t testing.TB, qsort uintptr, cmp *ffi.Callback, v []int32) {
	t.Helper()
	var f ffi.Frame
	f.Ptr(unsafe.Pointer(&v[0])).Int(uintptr(len(v))).Int(4).Int(cmp.Addr())
	if err := f.Call(qsort); err != nil {
		t.Error(err) // may run in a handler: not Fatal
	}
}

func shuffled(n int, seed uint32) []int32 {
	v := make([]int32, n)
	for i := range v {
		seed = seed*1664525 + 1013904223
		v[i] = int32(seed >> 8)
	}
	return v
}

func checkSorted(t testing.TB, v []int32) {
	t.Helper()
	if !sort.SliceIsSorted(v, func(i, j int) bool { return v[i] < v[j] }) {
		t.Fatalf("not sorted: %v", v[:min(len(v), 16)])
	}
}

// libc's qsort calls a Go comparator.
func TestCallbackQsort(t *testing.T) {
	qsort := libc(t).MustSym("qsort")
	var calls atomic.Int64
	cmp := newCallback(t, func(a *ffi.CallbackArgs) {
		calls.Add(1)
		int32Compare(a)
	})
	v := shuffled(500, 1)
	qsortInt32(t, qsort, cmp, v)
	checkSorted(t, v)
	if calls.Load() < 500 {
		t.Fatalf("comparator called %d times", calls.Load())
	}
	if cmp.Err() != nil {
		t.Fatal(cmp.Err())
	}
}

// With one P the C thread waiting in the callback is in a system call,
// so the handler still gets to run.
func TestCallbackQsortOneProc(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	qsort := libc(t).MustSym("qsort")
	cmp := newCallback(t, int32Compare)
	v := shuffled(200, 2)
	qsortInt32(t, qsort, cmp, v)
	checkSorted(t, v)
}

// A handler can call C that calls back again.
func TestCallbackNested(t *testing.T) {
	qsort := libc(t).MustSym("qsort")
	inner := newCallback(t, int32Compare)
	var innerSorted atomic.Int64
	outer := newCallback(t, func(a *ffi.CallbackArgs) {
		v := shuffled(20, uint32(innerSorted.Add(1)))
		qsortInt32(t, qsort, inner, v)
		if sort.SliceIsSorted(v, func(i, j int) bool { return v[i] < v[j] }) {
			innerSorted.Add(1 << 32)
		}
		int32Compare(a)
	})
	v := shuffled(30, 3)
	qsortInt32(t, qsort, outer, v)
	checkSorted(t, v)
	n := innerSorted.Load()
	if n>>32 == 0 || n>>32 != n&(1<<32-1) {
		t.Fatalf("inner sorts: %d of %d sorted", n>>32, n&(1<<32-1))
	}
}

// Callbacks as the start routine of threads C creates: Go never saw
// these threads, and many call at once.
func TestCallbackForeignThreads(t *testing.T) {
	l := libc(t)
	create, join := l.MustSym("pthread_create"), l.MustSym("pthread_join")
	var running, peak atomic.Int64
	start := newCallback(t, func(a *ffi.CallbackArgs) {
		n := running.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		runtime.Gosched()
		running.Add(-1)
		a.R0 = a.Int(0) * 3
	})
	const threads = 32
	tids := make([]uintptr, threads)
	for i := range tids {
		var f ffi.Frame
		f.Ptr(unsafe.Pointer(&tids[i])).Int(0).Int(start.Addr()).Int(uintptr(i + 1))
		if err := f.Call(create); err != nil || f.Int32Result() != 0 {
			t.Fatalf("pthread_create: %v %d", err, f.Int32Result())
		}
	}
	var wg sync.WaitGroup
	for i, tid := range tids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var ret uintptr
			var f ffi.Frame
			f.Int(tid).Ptr(unsafe.Pointer(&ret))
			if err := f.Call(join); err != nil || f.Int32Result() != 0 {
				t.Errorf("pthread_join: %v %d", err, f.Int32Result())
			}
			if ret != uintptr(i+1)*3 {
				t.Errorf("thread %d returned %d", i, ret)
			}
		}()
	}
	wg.Wait()
	t.Logf("peak concurrent handlers: %d", peak.Load())
}

// Float, float32 and stack arguments, and float results, through Frame.
func TestCallbackArgsAndResults(t *testing.T) {
	var got ffi.CallbackArgs
	sum := newCallback(t, func(a *ffi.CallbackArgs) {
		got = *a
		var s uintptr
		for i := range 11 {
			s += a.Int(i)
		}
		a.R0 = s
		a.F[0] = a.Floats[0] + float64(a.Float32(1))
	})
	var f ffi.Frame
	for i := range 11 {
		f.Int(uintptr(i + 1))
	}
	f.Float(1.5).Float32(0.25)
	if err := f.Call(sum.Addr()); err != nil {
		t.Fatal(err)
	}
	if f.R0 != 66 || f.F[0] != 1.75 {
		t.Fatalf("R0 %d F[0] %v; args %+v", f.R0, f.F[0], got)
	}

	half := newCallback(t, func(a *ffi.CallbackArgs) { a.SetFloat32Result(a.Float32(0) / 2) })
	f.Reset()
	if err := f.Float32(3).Call(half.Addr()); err != nil {
		t.Fatal(err)
	}
	if r := f.Float32Result(); r != 1.5 {
		t.Fatalf("float result %v", r)
	}
}

// A panic in a handler is recovered and kept; C gets zero results.
func TestCallbackPanic(t *testing.T) {
	cb := newCallback(t, func(a *ffi.CallbackArgs) {
		a.R0 = 7
		if a.Int(0) == 1 {
			panic("boom")
		}
		if a.Int(0) == 2 {
			runtime.Goexit()
		}
	})
	if r := ffi.Call(cb.Addr(), 0); r != 7 {
		t.Fatalf("result %d", r)
	}
	if r := ffi.Call(cb.Addr(), 1); r != 0 {
		t.Fatalf("result after panic %d", r)
	}
	var p *ffi.CallbackPanic
	if !errors.As(cb.Err(), &p) || p.Value != "boom" || len(p.Stack) == 0 {
		t.Fatalf("Err() = %v", cb.Err())
	}
	if r := ffi.Call(cb.Addr(), 2); r != 0 {
		t.Fatalf("result after Goexit %d", r)
	}
	if r := ffi.Call(cb.Addr(), 0); r != 7 {
		t.Fatalf("result after recovery %d", r)
	}
}

// Every slot can be taken and called, the limit holds, and freed slots
// are reused oldest first.
func TestCallbackLimit(t *testing.T) {
	var cbs []*ffi.Callback
	defer func() {
		for _, c := range cbs {
			c.Free()
		}
	}()
	for {
		i := len(cbs)
		c, err := ffi.NewCallback(func(a *ffi.CallbackArgs) { a.R0 = uintptr(i) + a.Int(0) })
		if errors.Is(err, ffi.ErrTooManyCallbacks) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		cbs = append(cbs, c)
	}
	if len(cbs) > ffi.MaxCallbacks || len(cbs) < ffi.MaxCallbacks-8 {
		t.Fatalf("%d callbacks before the limit", len(cbs))
	}
	for _, i := range []int{0, 1, len(cbs) / 2, len(cbs) - 2, len(cbs) - 1} {
		if r := ffi.Call(cbs[i].Addr(), 1000); r != uintptr(i)+1000 {
			t.Fatalf("callback %d returned %d", i, r)
		}
	}
	stale := cbs[3].Addr()
	cbs[3].Free()
	if cbs[3].Addr() != 0 {
		t.Fatal("Addr after Free")
	}
	if r := ffi.Call(stale, 1); r != 0 {
		t.Fatalf("freed callback returned %d", r)
	}
	cbs[5].Free()
	c, err := ffi.NewCallback(func(a *ffi.CallbackArgs) { a.R0 = 42 })
	if err != nil {
		t.Fatal(err)
	}
	cbs = append(cbs, c)
	if c.Addr() != stale {
		t.Fatal("the oldest freed slot was not reused first")
	}
}

// Many calls leave no goroutines behind.
func TestCallbackNoLeak(t *testing.T) {
	cb := newCallback(t, func(a *ffi.CallbackArgs) { a.R0 = a.Int(0) + 1 })
	ffi.Call(cb.Addr(), 0) // start the dispatcher
	before := runtime.NumGoroutine()
	n := 20000
	if testing.Short() {
		n = 2000
	}
	for i := range n {
		if r := ffi.Call(cb.Addr(), uintptr(i)); r != uintptr(i)+1 {
			t.Fatalf("call %d returned %d", i, r)
		}
	}
	for range 100 {
		if runtime.NumGoroutine() <= before {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("goroutines: %d before, %d after", before, runtime.NumGoroutine())
}
