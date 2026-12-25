//go:build (darwin || linux) && (amd64 || arm64)

package droparea

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/gfx"
)

// The method's answer for drags at and around the edges of areas on top of
// each other, with callbacks in the place of the implementation it asks
// first and of objc_msgSend.
func TestMethod(t *testing.T) {
	const (
		view, cmd, info = 0x1000, 0x2000, 0x3000
		loc             = 0x4000
		copyOp          = 1
	)
	var (
		first  uintptr // what the implementation asked first answers
		x, y   float64
		asked  int
		placed int
	)
	next, err := ffi.NewCallback(func(a *ffi.CallbackArgs) {
		asked++
		if a.Ints[1] != cmd || a.Ints[2] != info {
			t.Errorf("the first implementation was called with %#x", a.Ints)
		}
		a.R0 = first
	})
	if err != nil {
		t.Fatal(err)
	}
	defer next.Free()
	send, err := ffi.NewCallback(func(a *ffi.CallbackArgs) {
		placed++
		if a.Ints[0] != info || a.Ints[1] != loc {
			t.Errorf("asked %#x for its place with %#x", a.Ints[0], a.Ints[1])
		}
		a.F[0], a.F[1] = x, y
	})
	if err != nil {
		t.Fatal(err)
	}
	defer send.Free()
	imp := Method(next.Addr(), send.Addr(), loc)
	defer Clear()
	call := func(self uintptr) uintptr {
		f := new(ffi.Frame)
		f.Int(self).Int(cmd).Int(info)
		if err := f.Call(imp); err != nil {
			t.Fatal(err)
		}
		return f.R0
	}

	// The content's top left is at 5, 200 in the window's coordinates.
	const ox, oy = 5, 200
	areas := []Area{
		{Rect: gfx.Rect{X: 100, Y: 50, W: 100, H: 100}, Takes: true},
		{Rect: gfx.Rect{X: 120, Y: 60, W: 20, H: 20}}, // covers a part of it
		{Rect: gfx.Rect{X: 10, Y: 10, W: 5, H: 5}, Takes: true},
	}
	Show(view, ox, oy, areas, copyOp)
	for _, tc := range []struct {
		x, y float64 // from the top left of the content
		want uintptr
	}{
		{100, 50, copyOp}, {199.9, 149.9, copyOp}, {150, 100, copyOp},
		{99.9, 100, 0}, {200, 100, 0}, {150, 49.9, 0}, {150, 150, 0},
		{120, 60, 0}, {139.9, 79.9, 0}, {119.9, 70, copyOp}, {140, 70, copyOp}, {130, 59.9, copyOp}, {130, 80, copyOp},
		{12, 12, copyOp}, {0, 0, 0}, {-1e9, 1e9, 0},
		{math.NaN(), 100, 0}, {150, math.NaN(), 0},
	} {
		x, y = ox+tc.x, oy-tc.y
		if got := call(view); got != tc.want {
			t.Errorf("at %v, %v: %d, want %d", tc.x, tc.y, got, tc.want)
		}
	}
	x, y = ox+150, oy-100
	asked, placed = 0, 0
	first = 16
	if got := call(view); got != 16 || asked != 1 || placed != 0 {
		t.Errorf("%d after an answer that is not none, asked %d and %d times", got, asked, placed)
	}
	first = 0
	if got := call(view + 8); got != 0 || placed != 0 {
		t.Errorf("%d for another view", got)
	}
	Clear()
	if got := call(view); got != 0 || placed != 0 {
		t.Errorf("%d without areas", got)
	}
	Show(view, ox, oy, make([]Area, MaxAreas+1), copyOp)
	if got := call(view); got != 0 || placed != 0 {
		t.Errorf("%d with too many areas", got)
	}
	many := make([]Area, MaxAreas)
	many[0] = areas[0]
	Show(view, ox, oy, many, copyOp)
	if got := call(view); got != copyOp {
		t.Errorf("%d in the first of %d areas", got, MaxAreas)
	}
}

// AppKit calls the method, so it must not change a register that a C
// function has to keep, other than those it saves. With -dynlink Go's
// assembler takes one of its own.
func TestMethodKeepsRegisters(t *testing.T) {
	if testing.Short() {
		t.Skip("assembles with the go command")
	}
	root, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		t.Skip("no go command:", err)
	}
	inc := filepath.Join(strings.TrimSpace(string(root)), "pkg", "include")
	for arch, c := range map[string]struct{ kept, saved string }{
		"amd64": {`\b(BX|R12|R13|R14|R15)\b`, "R15"},
		"arm64": {`\b(R18|R19|R2[0-8]|F8|F9|F1[0-5])\b`, "R27"},
	} {
		re := regexp.MustCompile(c.kept)
		for _, mode := range []string{"-shared", "-dynlink"} {
			obj := filepath.Join(t.TempDir(), "out.o")
			asm := exec.Command("go", "tool", "asm", "-p", "droparea", "-I", inc, mode, "-o", obj, "reply_"+arch+".s")
			asm.Env = append(os.Environ(), "GOOS=darwin", "GOARCH="+arch)
			if out, err := asm.CombinedOutput(); err != nil {
				t.Fatalf("%s %s: %v\n%s", arch, mode, err, out)
			}
			out, err := exec.Command("go", "tool", "objdump", obj).CombinedOutput()
			if err != nil {
				t.Fatalf("%s %s: %v\n%s", arch, mode, err, out)
			}
			var uses []string // of the saved register
			for _, line := range strings.Split(string(out), "\n") {
				for _, reg := range re.FindAllString(line, -1) {
					if reg != c.saved {
						t.Errorf("%s %s uses %s: %s", arch, mode, reg, line)
					}
				}
				if regexp.MustCompile(`\b` + c.saved + `\b`).MatchString(line) {
					uses = append(uses, line)
				}
			}
			if len(uses) < 2 || !strings.Contains(uses[0], "SP)") || !strings.Contains(uses[len(uses)-1], "SP)") {
				t.Errorf("%s %s: %s is not saved first and restored last:\n%s", arch, mode, c.saved, strings.Join(uses, "\n"))
			}
		}
	}
}
