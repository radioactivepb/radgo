//go:build linux

package terminal

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/term"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// fakeShellEnv makes the test binary the program of fakeShell.
const fakeShellEnv = "RADGO_TEST_FAKE_SHELL"

func init() {
	if os.Getenv(fakeShellEnv) != "" {
		runtime.LockOSThread() // the thread whose number is the process's
		fakeShell()
	}
}

// fakeShell stands in for a shell at its prompt, run under the name "bash",
// that misses the signal for a new size, which a real one does only now and
// then. It sleeps for a key as readline does, and answers each SIGWINCH by
// drawing its prompt with the number of columns and of its drawings. After
// the key "l" it misses the next signal, after "w" it does so with a time
// limit on its sleep, as a shell that is still at something has. After "x" it
// sends an "x" for it and no more, and after "e" it erases its prompt and draws
// none.
func fakeShell() {
	if _, err := term.MakeRaw(os.Stdin); err != nil {
		panic(err)
	}
	winch := make(chan os.Signal, 16)
	signal.Notify(winch, syscall.SIGWINCH)
	pr, pw, err := os.Pipe()
	if err != nil {
		panic(err)
	}
	got, seen := make(chan bool, 16), make(chan bool)
	go func() { // wakes the sleep below for a signal
		for range winch {
			got <- true
			pw.Write([]byte{0})
			<-seen
		}
	}()
	wake := int(pr.Fd())
	mode, draws, b := byte(0), 0, make([]byte, 1)
	fmt.Print("ready$ ")
	for {
		var limit *syscall.Timespec
		if mode == 'W' {
			limit = &syscall.Timespec{Sec: 60}
		}
		var set syscall.FdSet
		bits := 8 * int(unsafe.Sizeof(set.Bits[0]))
		set.Bits[0] |= 1
		set.Bits[wake/bits] |= 1 << (wake % bits)
		_, _, e := syscall.Syscall6(uintptr(pselects[0]), uintptr(wake+1), uintptr(unsafe.Pointer(&set)), 0, 0, uintptr(unsafe.Pointer(limit)), 0)
		if e != 0 {
			continue
		}
		if set.Bits[0]&1 != 0 {
			if _, err := os.Stdin.Read(b); err != nil {
				os.Exit(0)
			}
			mode = b[0]
			fmt.Printf("\r\x1b[Kmode %c$ ", mode)
			continue
		}
		pr.Read(b)
		<-got
		seen <- true
		switch mode {
		case 'l':
			mode = 0
		case 'w':
			mode = 'W'
		case 'x':
			mode = 'X'
			fmt.Print("x")
		case 'e':
			mode = 0
			fmt.Print("\r\x1b[K\r\r")
		default:
			draws++
			ws, _ := term.Size(os.Stdin)
			fmt.Printf("\r\x1b[Kcols %d draw %d$ ", ws.Col, draws)
		}
	}
}

func newFakeShellRig(t *testing.T, mode string) *shellRig {
	t.Helper()
	needPty(t)
	if _, err := os.Stat("/proc/self/syscall"); err != nil || pselects == nil {
		t.Skip("the system doesn't say what a process waits for")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "bash")
	if err := os.Symlink(self, path); err != nil {
		t.Fatal(err)
	}
	v := NewView(nil)
	th, _ := widgettest.Theme(widget.Dark)
	h := widgettest.New(t, v, &widgettest.Options{Width: rigW, Height: rigH, Theme: th})
	h.Frame()
	cmd := exec.Command(path)
	cmd.Env = append(os.Environ(), fakeShellEnv+"=1")
	if err := v.Start(cmd); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	r := &shellRig{t: t, v: v, h: h}
	r.waitFor("ready$")
	r.v.Send([]byte(mode))
	r.waitFor("mode " + mode + "$")
	r.settle()
	return r
}

// TestViewResizeShellMissesSignal: a shell that sleeps and has missed a new
// size is told again long before the View gives up on it, once, and also when
// the window has another size by then (#160).
func TestViewResizeShellMissesSignal(t *testing.T) {
	for _, more := range []bool{false, true} {
		r := newFakeShellRig(t, "l")
		start := time.Now()
		r.h.Resize(400, 300)
		r.h.Frame()
		if more {
			r.h.Resize(300, 200)
			r.h.Frame()
		}
		want := fmt.Sprintf("cols %d draw 1$", r.v.c.want[0])
		for (r.v.sz.awaiting || !strings.Contains(r.text(), want)) && time.Since(start) < 2*sizeWait {
			r.frames(2 * time.Millisecond)
		}
		if d := time.Since(start); d > sizeWait*3/4 {
			t.Errorf("more sizes %v: the grid took %v to show %q:\n%s", more, d, want, r.text())
		}
		r.frames(300 * time.Millisecond)
		if !strings.Contains(r.text(), want) {
			t.Errorf("more sizes %v: drawn again:\n%s", more, r.text())
		}
	}
}

// TestViewResizeShellNotToldAgain: a shell that may still be at work, or has
// sent something, is not told again: a second drawing could go up into the
// output above.
func TestViewResizeShellNotToldAgain(t *testing.T) {
	for _, mode := range []string{"w", "x"} {
		r := newFakeShellRig(t, mode)
		r.h.Resize(400, 300)
		r.frames(sizeWait + 500*time.Millisecond)
		if r.v.sz.awaiting || strings.Contains(r.text(), "draw") {
			t.Errorf("mode %s: awaiting %v, told again:\n%s", mode, r.v.sz.awaiting, r.text())
		}
	}
}

// TestViewResizeShellDrawsNothing: with no room for its prompt a shell erases
// it and draws nothing. The View does not wait for more (#160).
func TestViewResizeShellDrawsNothing(t *testing.T) {
	r := newFakeShellRig(t, "e")
	start := time.Now()
	r.h.Resize(4, 10)
	r.h.Frame()
	for r.v.sz.awaiting && time.Since(start) < 2*sizeWait {
		r.frames(2 * time.Millisecond)
	}
	if d := time.Since(start); d > sizeWait*3/4 || [2]int{r.v.c.cols, r.v.c.rows} != r.v.c.want {
		t.Errorf("after %v the grid has %d columns and %d rows, want %v", d, r.v.c.cols, r.v.c.rows, r.v.c.want)
	}
	r.h.Resize(400, 300)
	r.settle()
	if want := fmt.Sprintf("cols %d draw 1$", r.v.c.cols); !strings.Contains(r.text(), want) {
		t.Errorf("no %q:\n%s", want, r.text())
	}
}
