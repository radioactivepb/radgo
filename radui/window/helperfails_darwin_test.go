//go:build arm64

package window

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// The process with the graphics driver is killed while the window rests, and
// stands still while it draws and is resized (#509). The window goes on each time, and the
// card comes back. It needs RADUI_E2E=1 and about 30 seconds.
func TestHelperFailsE2E(t *testing.T) {
	needE2E(t)
	if TestedRenderer == nil {
		t.Skip("no renderer to test")
	}
	onMain(func() { helperFails(t) })
}

// helpers returns this process's children that are helpers.
func helpers(t *testing.T) (pids []int) {
	out, _ := exec.Command("pgrep", "-P", strconv.Itoa(os.Getpid())).Output() // an error means none
	for _, s := range strings.Fields(string(out)) {
		pid, err := strconv.Atoi(s)
		if err != nil {
			t.Error(err)
		}
		pids = append(pids, pid)
	}
	return pids
}

// shownColor returns what the middle of the window's layer has, blue first.
func shownColor(cw *cocoaWindow) ([]byte, error) {
	ref := uintptr(cw.layer.Send("contents"))
	if ref == 0 {
		return nil, fmt.Errorf("the layer is empty")
	}
	get := func(what string) int { return int(ffi.Call(darwin.Func("IOSurfaceGet"+what), ref)) }
	s := darwin.Surface{Ref: ref, W: get("Width"), H: get("Height"), Stride: get("BytesPerRow")}
	pix, err := s.Lock()
	if err != nil {
		return nil, err
	}
	defer s.Unlock()
	return bytes.Clone(pix[s.H/2*s.Stride+s.W/2*4:][:4]), nil
}

// helperFails runs on the main thread, so it must not call t.Fatal.
func helperFails(t *testing.T) {
	a := NewApp()
	if a.Err() != nil {
		t.Error(a.Err())
		return
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Title: "helper fails", Width: 400, Height: 300, Renderer: TestedRenderer})
	if err != nil {
		t.Error(err)
		return
	}
	frames, last, gap := 0, time.Now(), time.Duration(0)
	var color [4]byte
	// run handles events until the condition holds, and reports whether it
	// did in time.
	resize := false
	run := func(limit time.Duration, animate bool, until func() bool) bool {
		last, gap = time.Now(), 0
		for end := time.Now().Add(limit); time.Now().Before(end); {
			if resize { // each frame needs new pictures
				if err := w.SetSize(400+frames%50, 300+frames%40); err != nil {
					t.Error(err)
				}
			}
			for range a.PollTimeout(4 * time.Millisecond) {
			}
			if (animate || w.NeedsFrame()) && !w.FramePending() {
				var c gfx.Canvas = w.BeginFrame()
				if c == nil {
					c = w.Framebuffer()
				}
				frames++
				color = [4]byte{byte(3 * frames), 100, byte(frames), 255}
				c.Clear(gfx.RGB(color[2], color[1], color[0]))
				if err := w.Present(); err != nil {
					t.Error(err)
				}
				gap, last = max(gap, time.Since(last)), time.Now()
			}
			if until() {
				return true
			}
		}
		return false
	}
	card := func() bool { return w.RendererInfo().GPU }
	cpu := func() bool { return !card() }
	never := func() bool { return false }
	check := func(when string) {
		t.Helper()
		if got, err := shownColor(w.be.(*cocoaWindow)); err != nil || !slices.Equal(got, color[:]) {
			t.Errorf("%s: the window shows %v, %v, want %v", when, got, err, color)
		}
	}
	back := func(when string) (helper int) {
		t.Helper()
		begin := time.Now()
		if !run(20*time.Second, true, card) {
			t.Errorf("%s: the card doesn't draw: %v", when, w.RendererInfo().Err)
			return 0
		}
		t.Logf("%s: the card draws after %v", when, time.Since(begin).Round(time.Millisecond))
		run(300*time.Millisecond, true, never)
		run(300*time.Millisecond, false, never)
		check(when)
		pids := helpers(t)
		if len(pids) != 1 {
			t.Errorf("%s: %d helpers", when, len(pids))
			return 0
		}
		return pids[0]
	}

	pid := back("at first")
	if pid == 0 {
		return
	}
	before, begin := frames, time.Now()
	_ = syscall.Kill(pid, syscall.SIGKILL)
	if !run(3*time.Second, false, func() bool { return cpu() && frames > before }) {
		t.Errorf("killed at rest: %d new frames, card %v", frames-before, card())
	}
	t.Logf("killed at rest: drawn anew after %v: %v", time.Since(begin).Round(time.Millisecond), w.RendererInfo().Err)
	check("killed at rest")

	after := "after the kill"
	for _, when := range []string{"standing still", "standing still while resized"} {
		if pid = back(after); pid == 0 {
			return
		}
		after = "after " + when
		if resize = when != "standing still"; resize {
			run(300*time.Millisecond, true, never)
		}
		begin = time.Now()
		_ = syscall.Kill(pid, syscall.SIGSTOP)
		if !run(4*time.Second, true, cpu) {
			t.Errorf("%s: the card still draws", when)
		}
		known := gap
		run(2*time.Second, true, never)
		resize = false
		known = max(known, gap)
		t.Logf("%s: the window stood for %v, then the CPU drew: %v", when, known.Round(time.Millisecond), w.RendererInfo().Err)
		if known > 1500*time.Millisecond {
			t.Errorf("%s: the window stood for %v", when, known)
		}
		run(300*time.Millisecond, true, never)
		run(300*time.Millisecond, false, never)
		check(when)
		if !run(10*time.Second-time.Since(begin), true, func() bool { return !slices.Contains(helpers(t), pid) }) {
			t.Errorf("%s: the helper is still there", when)
		}
	}
	back(after)
	a.Close()
	for end := time.Now().Add(5 * time.Second); len(helpers(t)) > 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Error("a helper is left when the app has closed")
			break
		}
	}
}
