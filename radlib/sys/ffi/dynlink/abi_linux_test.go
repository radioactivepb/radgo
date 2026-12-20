//go:build linux && (amd64 || arm64 || (386 && dynlink386))

package dynlink_test

import (
	"math"
	"runtime"
	"testing"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
)

// These tests call real libc and libm functions (32-bit shared objects
// under GOARCH=386) with each kind of argument and result the C ABIs
// distinguish: on 386 every argument is on the stack, doubles and 64-bit
// integers take two slots, and float results come back in x87 st0.

func libm(t *testing.T) ffi.Library {
	t.Helper()
	m, err := ffi.Open("libm.so.6", ffi.RTLD_NOW)
	if err != nil {
		t.Skip(err)
	}
	return m
}

func TestFloat32ArgsAndResult(t *testing.T) {
	m := libm(t)
	for _, c := range []struct {
		fn   string
		args []float32
		want float32
	}{
		{"powf", []float32{2, 10}, 1024},
		{"sqrtf", []float32{2.25}, 1.5},
		{"fmaf", []float32{2, 3, 0.25}, 6.25},
		{"fminf", []float32{-1.5, 3}, -1.5},
	} {
		var f ffi.Frame
		for _, a := range c.args {
			f.Float32(a)
		}
		if err := f.Call(m.MustSym(c.fn)); err != nil {
			t.Fatal(err)
		}
		if got := f.Float32Result(); got != c.want {
			t.Errorf("%s%v = %v, want %v", c.fn, c.args, got, c.want)
		}
	}
}

// A float and a negative C int in one call, and a C int result
// (radlib-go#118): float ldexpf(float, int) and int ilogbf(float).
func TestFloat32WithInt32(t *testing.T) {
	m := libm(t)
	var f ffi.Frame
	f.Float32(48).Int32(-4)
	if err := f.Call(m.MustSym("ldexpf")); err != nil {
		t.Fatal(err)
	}
	if got := f.Float32Result(); got != 3 {
		t.Errorf("ldexpf(48, -4) = %v, want 3", got)
	}
	f.Reset()
	f.Float32(0.125)
	if err := f.Call(m.MustSym("ilogbf")); err != nil {
		t.Fatal(err)
	}
	if got := f.Int32Result(); got != -3 {
		t.Errorf("ilogbf(0.125) = %d, want -3", got)
	}
	f.Reset()
	f.Float32(-0.5).Uint32(3)
	if err := f.Call(m.MustSym("scalbnf")); err != nil {
		t.Fatal(err)
	}
	if got := f.Float32Result(); got != -4 {
		t.Errorf("scalbnf(-0.5, 3) = %v, want -4", got)
	}
}

// A double and an int in one call, and a double result.
func TestDoubleAndIntArgs(t *testing.T) {
	var f ffi.Frame
	f.Float(1.5).Int(4)
	if err := f.Call(libm(t).MustSym("ldexp")); err != nil {
		t.Fatal(err)
	}
	if f.F[0] != 24 {
		t.Fatalf("ldexp(1.5, 4) = %v", f.F[0])
	}
}

// The x87 register stack stays balanced: a float result is popped, and
// a call that returns none leaves F[0] at 0 on 386. Eight unpopped
// results would overflow the x87 stack and turn later results into NaN.
func TestFloatResultsRepeated(t *testing.T) {
	pow := libm(t).MustSym("pow")
	getpid := libc(t).MustSym("getpid")
	for i := 0; i < 32; i++ {
		var f ffi.Frame
		f.Float(2).Float(float64(i))
		if err := f.Call(pow); err != nil {
			t.Fatal(err)
		}
		if want := math.Ldexp(1, i); f.F[0] != want {
			t.Fatalf("pow(2, %d) = %v, want %v", i, f.F[0], want)
		}
		f.Reset()
		f.F[0] = 7
		if err := f.Call(getpid); err != nil {
			t.Fatal(err)
		}
		if runtime.GOARCH == "386" && f.F[0] != 0 {
			t.Fatalf("F[0] after getpid = %v, want 0", f.F[0])
		}
	}
}

func TestInt64ArgsAndResult(t *testing.T) {
	l := libc(t)
	var f ffi.Frame
	f.Int64(-5_000_000_000_123)
	if err := f.Call(l.MustSym("llabs")); err != nil {
		t.Fatal(err)
	}
	if got := f.Int64Result(); got != 5_000_000_000_123 {
		t.Fatalf("llabs = %d", got)
	}
	s := ffi.CString("-9000000000")
	f.Reset()
	f.Ptr(unsafe.Pointer(&s[0]))
	if err := f.Call(l.MustSym("atoll")); err != nil {
		t.Fatal(err)
	}
	if got := f.Int64Result(); got != -9_000_000_000 {
		t.Fatalf("atoll = %d", got)
	}
}

// Variadic arguments of every kind; C promotes variadic floats to double.
func TestVariadicMixed(t *testing.T) {
	buf := make([]byte, 128)
	format := ffi.CString("%d %.2f %lld %s %d")
	word := ffi.CString("ok")
	var f ffi.Frame
	f.Ptr(unsafe.Pointer(&buf[0])).Int(uintptr(len(buf))).Ptr(unsafe.Pointer(&format[0]))
	f.Int(7).Float(1.25).Int64(-9_000_000_001).Ptr(unsafe.Pointer(&word[0])).Int(3)
	if err := f.Call(libc(t).MustSym("snprintf")); err != nil {
		t.Fatal(err)
	}
	if got := ffi.GoString(uintptr(unsafe.Pointer(&buf[0]))); got != "7 1.25 -9000000001 ok 3" {
		t.Fatalf("snprintf = %q", got)
	}
}

// A struct passed by pointer and filled in by C: gmtime_r(&t, &tm).
// time_t is a long on both (4 bytes on 386, 8 on amd64), and struct tm
// starts with nine ints.
func TestStructByPointer(t *testing.T) {
	tt := uintptr(86400*365 + 3*3600 + 4*60 + 5) // 1971-01-01 03:04:05 UTC
	var tm [16]int32
	var f ffi.Frame
	f.Ptr(unsafe.Pointer(&tt)).Ptr(unsafe.Pointer(&tm[0]))
	if err := f.Call(libc(t).MustSym("gmtime_r")); err != nil {
		t.Fatal(err)
	}
	if f.R0 != uintptr(unsafe.Pointer(&tm[0])) {
		t.Fatalf("gmtime_r returned %#x, want the tm pointer", f.R0)
	}
	// tm_sec, tm_min, tm_hour, tm_mday, tm_mon, tm_year
	if got := tm[:6]; got[0] != 5 || got[1] != 4 || got[2] != 3 || got[3] != 1 || got[4] != 0 || got[5] != 71 {
		t.Fatalf("struct tm = %v", got)
	}
}

// A struct result: div_t div(int, int). On 386 every struct comes back
// through a hidden pointer passed first, which the callee pops; on amd64
// and arm64 an 8-byte struct comes back in RAX or x0.
func TestStructResult(t *testing.T) {
	div := libc(t).MustSym("div")
	var f ffi.Frame
	var res [2]int32 // quot, rem
	if runtime.GOARCH == "386" {
		f.Ptr(unsafe.Pointer(&res))
	}
	f.Int(uintptr(^uint32(16))). /* -17 */ Int(5)
	if err := f.Call(div); err != nil {
		t.Fatal(err)
	}
	if runtime.GOARCH != "386" {
		res[0], res[1] = int32(f.R0), int32(f.R0>>32)
	}
	if res != [2]int32{-3, -2} {
		t.Fatalf("div(-17, 5) = %v", res)
	}
	// The call after one whose callee popped an argument still works.
	if pid := ffi.Call(libc(t).MustSym("getpid")); pid == 0 {
		t.Fatal("getpid = 0")
	}
}
