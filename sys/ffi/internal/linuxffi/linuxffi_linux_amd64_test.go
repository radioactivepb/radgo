//go:build linux && amd64 && !cgo

package linuxffi

import (
	"debug/elf"
	"os"
	"runtime"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func libc(t *testing.T) Library {
	t.Helper()
	l, err := Open("libc.so.6", RTLD_NOW)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func sym(t *testing.T, l Library, name string) uintptr {
	t.Helper()
	a, err := l.Sym(name)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// The test binary must be dynamically linked against libc with ld.so as
// its interpreter, or nothing else here can work.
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
	t.Logf("PT_INTERP %v, DT_NEEDED %v", interp, libs)
	if !interp || len(libs) == 0 {
		t.Fatal("not dynamically linked")
	}
}

func TestLibcCalls(t *testing.T) {
	l := libc(t)
	s := cstr("hello, vulkan")
	if n := Call(sym(t, l, "strlen"), uintptr(unsafe.Pointer(&s[0]))); n != 13 {
		t.Fatalf("strlen = %d", n)
	}
	if pid := Call(sym(t, l, "getpid")); int(pid) != os.Getpid() {
		t.Fatalf("getpid = %d, want %d", pid, os.Getpid())
	}
	// errno lives in glibc TLS: a failing call must not corrupt the Go
	// runtime's TLS slot, and errno must read back on the same thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	bad := cstr("/nonexistent/x")
	if r := Call(sym(t, l, "open"), uintptr(unsafe.Pointer(&bad[0])), 0); int32(r) != -1 {
		t.Fatalf("open = %d", int32(r))
	}
	if e := *(*int32)(unsafe.Add(unsafe.Pointer(nil), Call(sym(t, l, "__errno_location")))); e != int32(syscall.ENOENT) {
		t.Fatalf("errno = %d", e)
	}
}

func TestFloatArgs(t *testing.T) {
	m, err := Open("libm.so.6", RTLD_NOW)
	if err != nil {
		t.Skip(err)
	}
	var f Frame
	f.Float(2).Float(10)
	if err := f.Call(sym(t, m, "pow")); err != nil {
		t.Fatal(err)
	}
	if f.F[0] != 1024 {
		t.Fatalf("pow(2, 10) = %v", f.F[0])
	}
}

// Setenv goes through the runtime's _cgo_setenv hook into libc.
func TestSetenvReachesC(t *testing.T) {
	os.Setenv("LINUXFFI_PROBE", "yes")
	defer os.Unsetenv("LINUXFFI_PROBE")
	k := cstr("LINUXFFI_PROBE")
	if v := GoString(Call(sym(t, libc(t), "getenv"), uintptr(unsafe.Pointer(&k[0])))); v != "yes" {
		t.Fatalf("C getenv = %q", v)
	}
}

// Many goroutines on many locked threads (each a new pthread made by
// x_cgo_thread_start) call C while the GC runs.
func TestThreadsAndGC(t *testing.T) {
	strlen := sym(t, libc(t), "strlen")
	pthreadSelf := sym(t, libc(t), "pthread_self")
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			runtime.LockOSThread() // forces extra Ms
			s := cstr("abcdef")
			for j := 0; j < 2000; j++ {
				if Call(strlen, uintptr(unsafe.Pointer(&s[0]))) != 6 {
					t.Error("strlen")
					return
				}
				if Call(pthreadSelf) == 0 {
					t.Error("pthread_self")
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
	usleep := sym(t, libc(t), "usleep")
	done := make(chan struct{})
	go func() { Call(usleep, 500_000); close(done) }()
	time.Sleep(20 * time.Millisecond)
	start := time.Now()
	runtime.GC()
	if d := time.Since(start); d > 300*time.Millisecond {
		t.Fatalf("GC took %v while a goroutine was in C", d)
	}
	<-done
}

// BenchmarkCall measures one C call through cgocall (entersyscall and
// exitsyscall included). The renderer batches work so that it makes a
// few hundred calls per frame, not one per display-list item.
func BenchmarkCall(b *testing.B) {
	l, err := Open("libc.so.6", RTLD_NOW)
	if err != nil {
		b.Fatal(err)
	}
	getpid, _ := l.Sym("getpid")
	var f Frame
	for i := 0; i < b.N; i++ {
		f.Call(getpid)
	}
}
