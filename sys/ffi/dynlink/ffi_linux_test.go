//go:build linux && (amd64 || arm64 || (386 && dynlink386))

package dynlink_test

import (
	"debug/elf"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
	"git.radon.win/radon/radlib-go/v2/sys/ffi"
	_ "git.radon.win/radon/radlib-go/v2/sys/ffi/dynlink"
	"git.radon.win/radon/radlib-go/v2/sys/ffi/internal/dl"
)

func libc(t testing.TB) ffi.Library {
	t.Helper()
	l, err := ffi.Open("libc.so.6", ffi.RTLD_NOW)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// A program that links dynlink is dynamically linked against libc with
// ld.so as its interpreter.
func TestDynamicallyLinked(t *testing.T) {
	f, err := elf.Open("/proc/self/exe")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	libs, _ := f.ImportedLibraries()
	interp := false
	for _, p := range f.Progs {
		interp = interp || p.Type == elf.PT_INTERP
	}
	t.Logf("loader %q, PT_INTERP %v, DT_NEEDED %v", dl.Loader, interp, libs)
	if !interp || len(libs) == 0 {
		t.Fatal("not dynamically linked")
	}
}

func TestLibcCalls(t *testing.T) {
	l := libc(t)
	s := ffi.CString("hello, vulkan")
	if n := ffi.Call(l.MustSym("strlen"), uintptr(unsafe.Pointer(&s[0]))); n != 13 {
		t.Fatalf("strlen = %d", n)
	}
	if pid := ffi.Call(l.MustSym("getpid")); int(pid) != os.Getpid() {
		t.Fatalf("getpid = %d, want %d", pid, os.Getpid())
	}
	// A C global through Deref: environ is non-nil.
	if ffi.Deref(l.MustSym("environ")) == 0 {
		t.Fatal("environ is NULL")
	}
	if _, err := l.Sym("no_such_symbol_here"); err == nil {
		t.Fatal("Sym of a missing symbol succeeded")
	}
	if _, err := ffi.Open("bad\x00name", ffi.RTLD_NOW); err == nil {
		t.Fatal("Open accepted a NUL")
	}
}

// errno is captured inside the trampoline, on the thread that made the
// call, and cleared first so a successful call reads 0.
func TestErrno(t *testing.T) {
	l := libc(t)
	open := l.MustSym("open")
	bad := ffi.CString("/nonexistent/x")
	var f ffi.Frame
	f.Ptr(unsafe.Pointer(&bad[0])).Int(0)
	if err := f.Call(open); err != nil {
		t.Fatal(err)
	}
	if int32(f.R0) != -1 || f.Errno() != syscall.ENOENT {
		t.Fatalf("open = %d, errno %v", int32(f.R0), f.Errno())
	}
	f.Reset()
	if f.Call(l.MustSym("getpid")); f.Errno() != 0 {
		t.Fatalf("errno after getpid = %v", f.Errno())
	}
}

func TestFloatArgs(t *testing.T) {
	m, err := ffi.Open("libm.so.6", ffi.RTLD_NOW)
	if err != nil {
		t.Skip(err)
	}
	var f ffi.Frame
	f.Float(2).Float(10)
	if err := f.Call(m.MustSym("pow")); err != nil {
		t.Fatal(err)
	}
	if f.F[0] != 1024 {
		t.Fatalf("pow(2, 10) = %v", f.F[0])
	}
}

func TestBoolAndStackArgs(t *testing.T) {
	// snprintf(buf, n, fmt, a..h): eight variadic integers, two on the stack.
	l := libc(t)
	buf := make([]byte, 64)
	format := ffi.CString("%d%d%d%d%d%d%d%d")
	var f ffi.Frame
	f.Ptr(unsafe.Pointer(&buf[0])).Int(64).Ptr(unsafe.Pointer(&format[0]))
	for i := 1; i <= 8; i++ {
		f.Int(uintptr(i))
	}
	f.Bool(true)
	if err := f.Call(l.MustSym("snprintf")); err != nil {
		t.Fatal(err)
	}
	if got := ffi.GoString(uintptr(unsafe.Pointer(&buf[0]))); got != "12345678" {
		t.Fatalf("snprintf = %q", got)
	}
}

// Setenv goes through the runtime's _cgo_setenv hook into libc.
func TestSetenvReachesC(t *testing.T) {
	os.Setenv("DYNLINK_PROBE", "yes")
	defer os.Unsetenv("DYNLINK_PROBE")
	k := ffi.CString("DYNLINK_PROBE")
	if v := ffi.GoString(ffi.Call(libc(t).MustSym("getenv"), uintptr(unsafe.Pointer(&k[0])))); v != "yes" {
		t.Fatalf("C getenv = %q", v)
	}
}

// Many goroutines on many locked threads (each a pthread made by
// x_cgo_thread_start) call C while the GC runs.
func TestThreadsAndGC(t *testing.T) {
	l := libc(t)
	strlen, self := l.MustSym("strlen"), l.MustSym("pthread_self")
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			runtime.LockOSThread()
			s := ffi.CString("abcdef")
			for j := 0; j < 2000; j++ {
				if ffi.Call(strlen, uintptr(unsafe.Pointer(&s[0]))) != 6 || ffi.Call(self) == 0 {
					t.Error("bad result")
					return
				}
				if j%500 == 0 {
					runtime.GC()
				}
			}
		}()
	}
	wg.Wait()
}

// A C call that blocks releases its P: a stop-the-world GC finishes while
// another goroutine sleeps in usleep.
func TestBlockingCallReleasesP(t *testing.T) {
	usleep := libc(t).MustSym("usleep")
	done := make(chan struct{})
	// The call outlasts the bound, so a GC that waits for it fails.
	go func() { ffi.Call(usleep, uintptr(testutil.Scale(500*time.Millisecond).Microseconds())); close(done) }()
	time.Sleep(20 * time.Millisecond)
	start := time.Now()
	runtime.GC()
	if d := time.Since(start); d > testutil.Scale(300*time.Millisecond) {
		t.Fatalf("GC took %v while a goroutine was in C", d)
	}
	<-done
}

// Reviewer probe (adopted): a uintptr to a stack variable passed in
// Call's arguments must not dangle if the stack grows (is copied) inside
// Call. //go:uintptrescapes moves t to the heap.
//
//go:noinline
func probeAt(depth int, timeFn uintptr) bool {
	if depth > 0 {
		var pad [64]byte
		r := probeAt(depth-1, timeFn)
		_ = pad
		return r
	}
	var t int64
	ffi.Call(timeFn, uintptr(unsafe.Pointer(&t)))
	return t != 0
}

// The same through Frame.Ptr.
//
//go:noinline
func probePtrAt(depth int, timeFn uintptr) bool {
	if depth > 0 {
		var pad [64]byte
		r := probePtrAt(depth-1, timeFn)
		_ = pad
		return r
	}
	var t int64
	var f ffi.Frame
	f.Ptr(unsafe.Pointer(&t))
	f.Call(timeFn)
	return t != 0
}

func TestStackMove(t *testing.T) {
	timeFn := libc(t).MustSym("time")
	for _, p := range []struct {
		name string
		fn   func(int, uintptr) bool
	}{{"Call", probeAt}, {"Frame.Ptr", probePtrAt}} {
		bad := 0
		for d := 0; d < 400; d++ {
			ch := make(chan bool)
			go func(d int) { ch <- p.fn(d, timeFn) }(d)
			if !<-ch {
				bad++
			}
		}
		if bad > 0 {
			t.Errorf("%s: C wrote through a stale stack pointer at %d of 400 depths", p.name, bad)
		}
	}
}

// Reviewer probe (adopted): a thread-directed signal to a thread that C
// created is delivered through the runtime's extra M.
func TestSignalOnCThread(t *testing.T) {
	before := map[string]bool{}
	ents, _ := os.ReadDir("/proc/self/task")
	for _, e := range ents {
		before[e.Name()] = true
	}
	l := libc(t)
	var th uintptr
	if r := ffi.Call(l.MustSym("pthread_create"), uintptr(unsafe.Pointer(&th)), 0, l.MustSym("sleep"), 3); r != 0 {
		t.Fatal("pthread_create", r)
	}
	time.Sleep(50 * time.Millisecond)
	ents, _ = os.ReadDir("/proc/self/task")
	tid := 0
	for _, e := range ents {
		if !before[e.Name()] {
			tid, _ = strconv.Atoi(e.Name())
		}
	}
	if tid == 0 {
		t.Skip("no new thread found")
	}
	ch := make(chan os.Signal, 4)
	signal.Notify(ch, syscall.SIGUSR2)
	defer signal.Stop(ch)
	if err := syscall.Tgkill(os.Getpid(), tid, syscall.SIGUSR2); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch:
	case <-time.After(testutil.Scale(2 * time.Second)):
		t.Fatal("signal to a C thread not delivered")
	}
}

// BenchmarkCall measures one C call through cgocall.
func BenchmarkCall(b *testing.B) {
	getpid := libc(b).MustSym("getpid")
	var f ffi.Frame
	for i := 0; i < b.N; i++ {
		f.Call(getpid)
	}
}
