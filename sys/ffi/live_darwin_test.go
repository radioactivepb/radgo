package ffi

import (
	"bytes"
	"math"
	"runtime"
	"strings"
	"testing"
	"unsafe"
)

func libSystem(t *testing.T) Library {
	t.Helper()
	l, err := Open("/usr/lib/libSystem.B.dylib", RTLD_NOW)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestLiveIntCall(t *testing.T) {
	l := libSystem(t)
	s := CString("hello, ffi")
	if n := Call(l.MustSym("strlen"), uintptr(unsafe.Pointer(&s[0]))); n != 10 {
		t.Fatalf("strlen = %d, want 10", n)
	}
	if got := Call(l.MustSym("abs"), uintptr(^uint64(41))); int32(got) != 42 {
		t.Fatalf("abs(-42) = %d", int32(got))
	}
}

func TestLiveFloatCall(t *testing.T) {
	l := libSystem(t)
	var f Frame
	f.Float(2)
	if err := f.Call(l.MustSym("sqrt")); err != nil {
		t.Fatal(err)
	}
	if f.F[0] != math.Sqrt2 {
		t.Fatalf("sqrt(2) = %v", f.F[0])
	}
	f.Reset()
	f.Float(3).Float(4)
	f.Call(l.MustSym("hypot"))
	if f.F[0] != 5 {
		t.Fatalf("hypot(3,4) = %v", f.F[0])
	}
	f.Reset()
	f.Float(1.5).Int(3)
	f.Call(l.MustSym("ldexp"))
	if f.F[0] != 12 {
		t.Fatalf("ldexp(1.5,3) = %v", f.F[0])
	}
}

// C float arguments and results (radlib-go#118). Not yet run on a Mac.
func TestLiveFloat32Call(t *testing.T) {
	l := libSystem(t)
	call := func(f *Frame, name string) {
		t.Helper()
		if err := f.Call(l.MustSym(name)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	var f Frame
	f.Float32(2).Float32(10)
	call(&f, "powf")
	if got := f.Float32Result(); got != 1024 {
		t.Fatalf("powf(2, 10) = %v", got)
	}
	f.Reset()
	f.Float32(-3.5).Float32(1.25)
	call(&f, "fmaxf")
	if got := f.Float32Result(); got != 1.25 {
		t.Fatalf("fmaxf(-3.5, 1.25) = %v", got)
	}
	f.Reset()
	f.Float32(48).Int32(-4)
	call(&f, "ldexpf")
	if got := f.Float32Result(); got != 3 {
		t.Fatalf("ldexpf(48, -4) = %v", got)
	}
	f.Reset()
	f.Float32(0.125)
	call(&f, "ilogbf")
	if got := f.Int32Result(); got != -3 {
		t.Fatalf("ilogbf(0.125) = %d", got)
	}
}

func TestLiveStructHFA(t *testing.T) {
	cg, err := Open("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", RTLD_NOW)
	if err != nil {
		t.Fatal(err)
	}
	// CGRect CGRectInset(CGRect r, CGFloat dx, CGFloat dy): r in d0-d3,
	// dx, dy in d4, d5, result in d0-d3.
	// On amd64 a 32-byte struct is MEMORY class: the argument goes on the
	// stack and the result through a hidden pointer in the first integer
	// register.
	var f Frame
	var out [4]float64
	if runtimeArm64 {
		f.Float(10).Float(20).Float(100).Float(50)
	} else {
		f.Ptr(unsafe.Pointer(&out))
		for _, v := range []float64{10, 20, 100, 50} {
			f.Stack(uintptr(math.Float64bits(v)))
		}
	}
	f.Float(5).Float(2)
	if err := f.Call(cg.MustSym("CGRectInset")); err != nil {
		t.Fatal(err)
	}
	if runtimeArm64 {
		out = f.F
	}
	if out != [4]float64{15, 22, 90, 46} {
		t.Fatalf("CGRectInset = %v", out)
	}
	// Two-register integer result: lldiv_t lldiv(long long, long long).
	l := libSystem(t)
	f.Reset()
	f.Int(uintptr(17)).Int(5)
	f.Call(l.MustSym("lldiv"))
	if f.R0 != 3 || f.R1 != 2 {
		t.Fatalf("lldiv(17,5) = %d, %d", f.R0, f.R1)
	}
}

func TestLiveStackArgs(t *testing.T) {
	// Variadic arguments on darwin/arm64 all go on the stack; on amd64
	// they go in registers, with AL holding the vector count (0 here,
	// left over from the zeroed frame would not be guaranteed, so only
	// integer varargs are used).
	l := libSystem(t)
	buf := make([]byte, 64)
	fmtS := CString("%d-%d-%d-%d-%d-%d-%d-%d-%d-%d")
	var f Frame
	f.Ptr(unsafe.Pointer(&buf[0])).Int(uintptr(len(buf))).Ptr(unsafe.Pointer(&fmtS[0]))
	args := []uintptr{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	for _, a := range args {
		if runtimeArm64 {
			f.Stack(a)
		} else {
			f.Int(a)
		}
	}
	if err := f.Call(l.MustSym("snprintf")); err != nil {
		t.Fatal(err)
	}
	if got := string(buf[:bytes.IndexByte(buf, 0)]); got != "1-2-3-4-5-6-7-8-9-10" {
		t.Fatalf("snprintf = %q", got)
	}
}

func TestLiveSymErrors(t *testing.T) {
	if _, err := Open("/nonexistent/lib.dylib", RTLD_NOW); err == nil {
		t.Fatal("Open of missing library succeeded")
	}
	if _, err := libSystem(t).Sym("no_such_symbol_xyz"); err == nil {
		t.Fatal("Sym of missing symbol succeeded")
	}
	// A NUL would cut the name short in C: "malloc\x00x" must not find
	// malloc, nor a path with a NUL load the library before it.
	if _, err := Library(RTLD_DEFAULT).Sym("malloc\x00x"); err == nil {
		t.Fatal("Sym of a name with NUL succeeded")
	}
	if _, err := Open("/usr/lib/libSystem.B.dylib\x00/nonexistent", RTLD_NOW); err == nil {
		t.Fatal("Open of a path with NUL succeeded")
	}
	// RTLD_DEFAULT finds symbols in already-loaded images.
	if _, err := Library(RTLD_DEFAULT).Sym("malloc"); err != nil {
		t.Fatal(err)
	}
}

var runtimeArm64 = runtime.GOARCH == "arm64"

// growStack uses far more than a new goroutine's initial stack (even
// with the runtime's adaptive initial size), so that the stack is copied
// somewhere else while it runs.
//
//go:noinline
func growStack(n int) byte {
	var pad [256]byte
	pad[n%len(pad)] = byte(n)
	if n == 0 {
		return pad[0]
	}
	return growStack(n-1) + pad[n%len(pad)]
}

// stackMoved reports whether the stack holding mark was copied since
// its address was before.
func stackMoved(mark *byte, before uintptr) bool { return uintptr(unsafe.Pointer(mark)) != before }

func TestLivePtrSurvivesStackGrowth(t *testing.T) {
	// buf's address reaches C only as a uintptr. If buf stayed on the
	// goroutine stack, the copy made when the stack grows would leave the
	// frame pointing at the old stack, and memset would write there.
	memset := libSystem(t).MustSym("memset")
	got := make(chan string)
	moved := make(chan bool, 1)
	go func() {
		var mark byte
		before := uintptr(unsafe.Pointer(&mark))
		var buf [32]byte
		var f Frame
		f.Ptr(unsafe.Pointer(&buf[0])).Int('x').Int(uintptr(len(buf)))
		growStack(1024)
		moved <- stackMoved(&mark, before)
		if err := f.Call(memset); err != nil {
			t.Error(err)
		}
		got <- string(buf[:])
	}()
	s := <-got
	if !<-moved {
		t.Fatal("the stack did not move: the test checks nothing")
	}
	if s != strings.Repeat("x", 32) {
		t.Fatalf("memset through Ptr wrote %q", s)
	}
}

func TestLiveCallPointerSurvivesStackGrowth(t *testing.T) {
	// The same for Call: the uintptr(unsafe.Pointer(...)) argument is made
	// before Call runs, and the stack may grow inside Call. testHookCall
	// makes it grow there every time.
	//
	// The goroutine that makes the call sets the hook just before Call and
	// clears it just after, before it sends on got, so the hook is gone
	// before the test returns and the next test cannot see it. The send on
	// moved does not block: if the hook fires more than once, only the
	// first answer is kept.
	memset := libSystem(t).MustSym("memset")
	got := make(chan string)
	moved := make(chan bool, 1)
	go func() {
		var buf [32]byte
		testHookCall = func() {
			var mark byte
			before := uintptr(unsafe.Pointer(&mark))
			growStack(1024)
			select {
			case moved <- stackMoved(&mark, before):
			default:
			}
		}
		Call(memset, uintptr(unsafe.Pointer(&buf[0])), 'x', uintptr(len(buf)))
		testHookCall = nil
		got <- string(buf[:])
	}()
	s := <-got
	if !<-moved {
		t.Fatal("the stack did not move inside Call: the test checks nothing")
	}
	if s != strings.Repeat("x", 32) {
		t.Fatalf("memset through Call wrote %q", s)
	}
}
