//go:build linux

package window

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/x11"
)

// needX11E2E skips t unless RADUI_E2E and DISPLAY are set, and pins the
// window package to the X11 backend.
func needX11E2E(t *testing.T) {
	t.Helper()
	if os.Getenv("RADUI_E2E") == "" || os.Getenv("DISPLAY") == "" {
		t.Skip("set RADUI_E2E=1 and DISPLAY to an Xvfb server")
	}
	t.Setenv("RADUI_BACKEND", "x11")
}

// serving runs a's event loop on another goroutine while f runs, so a
// can answer selection requests.
func serving(a *App, f func()) {
	stop, done := make(chan bool), make(chan bool)
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			for range a.PollTimeout(10 * time.Millisecond) {
			}
		}
	}()
	defer func() { close(stop); <-done }()
	f()
}

// TestX11ClipboardE2E copies text between two App connections, both
// ways, small and large enough for INCR, and with xclip when it is
// installed:
//
//	Xvfb :99 & RADUI_E2E=1 DISPLAY=:99 go test -run X11Clipboard ./window
func TestX11ClipboardE2E(t *testing.T) {
	needX11E2E(t)
	a, b := NewApp(), NewApp()
	defer a.Close()
	defer b.Close()
	if a.Err() != nil || b.Err() != nil {
		t.Fatal(a.Err(), b.Err())
	}
	if _, ok := a.be.(*x11Backend); !ok {
		t.Fatal("not the X11 backend")
	}

	a.SetClipboard("hello ✓ clipboard")
	a.SetPrimarySelection("primary ✓")
	if s, ok := a.Clipboard(); !ok || s != "hello ✓ clipboard" {
		t.Fatalf("own clipboard = %q, %v", s, ok)
	}
	serving(a, func() {
		if s, ok := b.Clipboard(); !ok || s != "hello ✓ clipboard" {
			t.Errorf("B reads A's clipboard = %q, %v", s, ok)
		}
		if s, ok := b.PrimarySelection(); !ok || s != "primary ✓" {
			t.Errorf("B reads A's primary = %q, %v", s, ok)
		}
	})

	// Large text goes with INCR, both ways.
	big := strings.Repeat("0123456789abcdef✓", 70000) // about 1.3 MB
	a.SetClipboard(big)
	serving(a, func() {
		if s, ok := b.Clipboard(); !ok || s != big {
			t.Errorf("INCR A to B: %d bytes, %v", len(s), ok)
		}
	})
	big2 := strings.Repeat("ß", 400000)
	b.SetClipboard(big2) // A loses the clipboard to B
	for range a.PollTimeout(50 * time.Millisecond) {
	}
	serving(b, func() {
		if s, ok := a.Clipboard(); !ok || s != big2 {
			t.Errorf("INCR B to A: %d bytes, %v", len(s), ok)
		}
	})

	// A client that owns the clipboard and never answers.
	ctl, err := x11.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer ctl.Close()
	clip, _ := ctl.InternAtom("CLIPBOARD", false)
	win, _ := ctl.NewID()
	ctl.CreateWindow(win, ctl.Screen().Root, 0, 0, 1, 1, 0, 0, nil)
	ctl.SetSelectionOwner(win, clip, 0)
	ctl.Sync()
	for range b.PollTimeout(50 * time.Millisecond) {
	}
	start := time.Now()
	if s, ok := b.Clipboard(); ok {
		t.Errorf("silent owner: got %q", s)
	}
	if d := time.Since(start); d < time.Second || d > 5*time.Second {
		t.Errorf("silent owner: gave up after %v", d)
	}
	ctl.DestroyWindow(win) // gives up the selection
	ctl.Sync()

	if _, err := exec.LookPath("xclip"); err != nil {
		t.Log("xclip not installed; skipping the xclip checks")
		return
	}
	// xclip reads ours, small and large (INCR).
	for _, text := range []string{"to xclip ✓", big} {
		a.SetClipboard(text)
		var out []byte
		var err error
		serving(a, func() {
			out, err = exec.Command("xclip", "-selection", "clipboard", "-o").Output()
		})
		if err != nil || string(out) != text {
			t.Errorf("xclip -o: %d bytes (want %d), %v", len(out), len(text), err)
		}
	}
	a.SetPrimarySelection("primary to xclip")
	var out []byte
	serving(a, func() { out, err = exec.Command("xclip", "-selection", "primary", "-o").Output() })
	if string(out) != "primary to xclip" {
		t.Errorf("xclip -o primary: %q %v", out, err)
	}
	// We read xclip's, small and large.
	for _, text := range []string{"from xclip ✓", big} {
		cmd := exec.Command("xclip", "-selection", "clipboard", "-i", "-quiet", "-loops", "2")
		cmd.Stdin = bytes.NewReader([]byte(text))
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		// Wait until xclip owns the clipboard.
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			o, _ := ctl.GetSelectionOwner(clip)
			if o != 0 && o != a.be.(*x11Backend).sel.Window() && o != b.be.(*x11Backend).sel.Window() {
				break
			}
		}
		for range b.PollTimeout(50 * time.Millisecond) { // B takes its SelectionClear
		}
		s, ok := b.Clipboard()
		if !ok || s != text {
			t.Errorf("from xclip: %d bytes (want %d), %v", len(s), len(text), ok)
		}
		cmd.Process.Kill()
		cmd.Wait()
	}
}

// x11E2EWindow opens an App with one window at (100, 100) and a second
// connection to play other clients. poll gathers the App's events for d.
func x11E2EWindow(t *testing.T) (a *App, w *Window, ctl *x11.Conn, poll func(d time.Duration) []Event) {
	t.Helper()
	needX11E2E(t)
	a = NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	t.Cleanup(a.Close)
	ctl, err := x11.Dial()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ctl.Close() })
	poll = func(d time.Duration) []Event {
		var got []Event
		for end := time.Now().Add(d); time.Now().Before(end); {
			for e := range a.PollTimeout(10 * time.Millisecond) {
				got = append(got, e)
			}
		}
		return got
	}
	w, err = a.NewWindow(Options{Title: "x11 e2e", Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	ctl.ConfigureWindow(uint32(w.Native()), x11.Values{{Bit: x11.ConfigX, Val: 100}, {Bit: x11.ConfigY, Val: 100}})
	ctl.Sync()
	poll(200 * time.Millisecond)
	return a, w, ctl, poll
}

// clicks counts the button presses w got.
func clicks(evs []Event, w *Window) int {
	n := 0
	for _, e := range evs {
		if b, ok := e.(ButtonEvent); ok && b.Window == w && b.Pressed {
			n++
		}
	}
	return n
}

// TestX11SelectionRequestorE2E: another client names the app's own
// top-level as the requestor of an INCR-sized conversion. The app must
// refuse, and the window must keep getting input.
func TestX11SelectionRequestorE2E(t *testing.T) {
	a, w, ctl, poll := x11E2EWindow(t)
	id := uint32(w.Native())
	click := func() int {
		ctl.FakeInput(x11.EvButtonPress, 1, 0, 0)
		ctl.FakeInput(x11.EvButtonRelease, 1, 0, 0)
		ctl.Sync()
		return clicks(poll(300*time.Millisecond), w)
	}
	ctl.FakeInput(x11.EvMotionNotify, 0, 150, 150)
	if n := click(); n != 1 {
		t.Fatalf("before: %d clicks", n)
	}
	a.SetClipboard(strings.Repeat("x", 600000))
	clip, _ := ctl.InternAtom("CLIPBOARD", false)
	utf8, _ := ctl.InternAtom("UTF8_STRING", false)
	prop, _ := ctl.InternAtom("_RADUI_E2E_PROP", false)
	if err := ctl.ConvertSelection(id, clip, utf8, prop, 0); err != nil {
		t.Fatal(err)
	}
	ctl.Sync()
	poll(300 * time.Millisecond)
	if n := click(); n != 1 {
		t.Errorf("after a ConvertSelection naming the top-level: %d clicks, want 1", n)
	}
}

// TestX11SelectionRetryE2E: a requestor that abandons an INCR transfer
// and asks again on the same window and property is served again.
func TestX11SelectionRetryE2E(t *testing.T) {
	a, _, ctl, poll := x11E2EWindow(t)
	a.SetClipboard(strings.Repeat("x", 600000))
	clip, _ := ctl.InternAtom("CLIPBOARD", false)
	utf8, _ := ctl.InternAtom("UTF8_STRING", false)
	incr, _ := ctl.InternAtom("INCR", false)
	prop, _ := ctl.InternAtom("_RADUI_E2E_PROP", false)
	win, err := ctl.NewID()
	if err != nil {
		t.Fatal(err)
	}
	ctl.CreateWindow(win, ctl.Screen().Root, 0, 0, 1, 1, 0, 0, nil)
	ask := func(what string) {
		t.Helper()
		ctl.DeleteProperty(win, prop)
		ctl.ConvertSelection(win, clip, utf8, prop, 0)
		for end := time.Now().Add(2 * time.Second); time.Now().Before(end); {
			poll(50 * time.Millisecond)
			ctl.Sync()
			for _, ev := range ctl.Events() {
				if x11.Code(ev) != x11.EvSelectionNotify {
					continue
				}
				if n := x11.DecodeSelectionNotify(ev); n.Property != prop {
					t.Fatalf("%s: refused (%+v)", what, n)
				}
				p, err := ctl.GetProperty(win, prop, 16)
				if err != nil || p.Type != incr {
					t.Fatalf("%s: property type %d, %v; want INCR", what, p.Type, err)
				}
				return
			}
		}
		t.Fatalf("%s: no SelectionNotify", what)
	}
	ask("first request")
	ask("retry on the same window and property") // the first is abandoned
}

// TestX11SelectionRootE2E: another client names the root window as the
// requestor of an INCR-sized conversion, then asks for TARGETS on the
// same property (which ended a running transfer and cleared its mask).
// The app must refuse both and keep getting Xft.dpi changes (#69).
func TestX11SelectionRootE2E(t *testing.T) {
	a, w, ctl, poll := x11E2EWindow(t)
	root := ctl.Screen().Root
	a.SetClipboard(strings.Repeat("x", 600000))
	clip, _ := ctl.InternAtom("CLIPBOARD", false)
	utf8, _ := ctl.InternAtom("UTF8_STRING", false)
	targets, _ := ctl.InternAtom("TARGETS", false)
	prop, _ := ctl.InternAtom("_RADUI_E2E_PROP", false)
	for _, target := range []uint32{utf8, targets} {
		if err := ctl.ConvertSelection(root, clip, target, prop, 0); err != nil {
			t.Fatal(err)
		}
		ctl.Sync()
		poll(200 * time.Millisecond)
	}
	if p, err := ctl.GetProperty(root, prop, 16); err == nil && p.Type != 0 {
		t.Errorf("property written on the root window (type %d)", p.Type)
	}
	ctl.DeleteProperty(root, prop)
	ctl.ChangeProperty(root, x11.AtomResourceManager, x11.AtomString, 8, []byte("Xft.dpi:\t192\n"))
	ctl.Sync()
	defer func() { ctl.DeleteProperty(root, x11.AtomResourceManager); ctl.Sync() }()
	for _, e := range poll(500 * time.Millisecond) {
		if s, ok := e.(ScaleEvent); ok && s.Window == w && s.Scale == 2 {
			return
		}
	}
	t.Fatal("no ScaleEvent after Xft.dpi 192: the root window's event mask was changed")
}

// TestX11ClipboardHungOwnerE2E: another client owns the clipboard and
// never answers. While App.Clipboard waits for it, the backend must keep
// answering the window manager's _NET_WM_PING and repaint an uncovered
// part of the window from the last frame, and Clipboard must give up
// within Selections.Timeout (#60 item 6).
func TestX11ClipboardHungOwnerE2E(t *testing.T) {
	a, w, ctl, poll := x11E2EWindow(t)
	id := uint32(w.Native())
	w.Framebuffer().Clear(gfx.RGB(255, 0, 0))
	if err := w.Present(); err != nil {
		t.Fatal(err)
	}
	poll(200 * time.Millisecond)
	red := [3]byte{255, 0, 0}
	pixel := func() [3]byte {
		b, err := ctl.GetImage(id, 150, 100, 1, 1)
		if err != nil || len(b) < 3 {
			return [3]byte{}
		}
		return [3]byte{b[2], b[1], b[0]}
	}
	if p := pixel(); p != red {
		t.Fatalf("pixel before = %v, want red", p)
	}

	root := ctl.Screen().Root
	clip, _ := ctl.InternAtom("CLIPBOARD", false)
	protocols, _ := ctl.InternAtom("WM_PROTOCOLS", false)
	ping, _ := ctl.InternAtom("_NET_WM_PING", false)
	owner, _ := ctl.NewID()
	cover, _ := ctl.NewID()
	ctl.CreateWindow(owner, root, 0, 0, 1, 1, 0, 0, nil)
	ctl.CreateWindow(cover, root, 0, 0, 600, 500, 0, 0,
		x11.Values{{Bit: x11.CWBackPixel, Val: 0}, {Bit: x11.CWOverrideRedirect, Val: 1}})
	ctl.SetSelectionOwner(owner, clip, 0) // and never answer
	// The ping reply goes to the root window.
	ctl.ChangeWindowAttributes(root, x11.Values{{Bit: x11.CWEventMask, Val: x11.SubstructureNotify}})
	ctl.Sync()
	ctl.Events()

	type result struct {
		request, ping, repainted, early bool
	}
	res := make(chan result, 1)
	returned := make(chan struct{})
	go func() {
		var r result
		defer func() { res <- r }()
		if ctl.WaitEvent(time.Now().Add(500*time.Millisecond), func(ev []byte) (bool, bool) {
			return true, x11.Code(ev) == x11.EvSelectionRequest
		}) != nil {
			return
		}
		r.request = true // the app is waiting in Clipboard now
		ctl.MapWindow(cover)
		ctl.Sync()
		ctl.UnmapWindow(cover) // exposes the app's window
		ctl.SendEvent(false, id, 0, x11.ClientMessage(id, protocols, ping, 0, id))
		r.ping = ctl.WaitEvent(time.Now().Add(500*time.Millisecond), func(ev []byte) (bool, bool) {
			if x11.Code(ev) != x11.EvClientMessage {
				return true, false
			}
			cm := x11.DecodeClientMessage(ev)
			return true, cm.Window == root && cm.Data[0] == ping && cm.Data[2] == id
		}) == nil
		for end := time.Now().Add(500 * time.Millisecond); time.Now().Before(end) && !r.repainted; {
			r.repainted = pixel() == red
			time.Sleep(10 * time.Millisecond)
		}
		select {
		case <-returned:
			r.early = true
		default:
		}
	}()
	start := time.Now()
	text, ok := a.Clipboard()
	took := time.Since(start)
	close(returned)
	r := <-res
	if ok {
		t.Errorf("Clipboard = %q, true from an owner that never answers", text)
	}
	timeout := a.be.(*x11Backend).sel.Timeout
	if took > timeout+time.Second {
		t.Errorf("Clipboard took %v, want at most about %v", took, timeout)
	}
	switch {
	case !r.request:
		t.Fatal("the owner got no SelectionRequest")
	case r.early:
		t.Fatalf("Clipboard returned after %v, before the checks ended", took)
	}
	if !r.ping {
		t.Error("_NET_WM_PING not answered while Clipboard waited")
	}
	if !r.repainted {
		t.Errorf("uncovered area not repainted while Clipboard waited: pixel %v", pixel())
	}
}

// hungClipboardOwner makes another client the owner of the clipboard
// that never answers. waiting waits until the app has asked it, which
// means the app is inside Clipboard.
func hungClipboardOwner(t *testing.T, ctl *x11.Conn) (waiting func() bool) {
	t.Helper()
	clip, _ := ctl.InternAtom("CLIPBOARD", false)
	owner, _ := ctl.NewID()
	ctl.CreateWindow(owner, ctl.Screen().Root, 0, 0, 1, 1, 0, 0, nil)
	ctl.SetSelectionOwner(owner, clip, 0)
	ctl.Sync()
	ctl.Events()
	t.Cleanup(func() { ctl.DestroyWindow(owner); ctl.Sync() })
	return func() bool {
		return ctl.WaitEvent(time.Now().Add(time.Second), func(ev []byte) (bool, bool) {
			return true, x11.Code(ev) == x11.EvSelectionRequest
		}) == nil
	}
}

// TestX11ClipboardMidFrameE2E (#60 comment 6412 N3): Clipboard is
// called between Framebuffer and Present, while another client covers
// and uncovers the window. The pump inside Clipboard must not send the
// half-drawn frame, and Present must show all of it afterwards.
func TestX11ClipboardMidFrameE2E(t *testing.T) {
	a, w, ctl, poll := x11E2EWindow(t)
	id := uint32(w.Native())
	a.be.(*x11Backend).sel.Timeout = 700 * time.Millisecond
	w.Framebuffer().Clear(gfx.RGB(255, 0, 0))
	if err := w.Present(); err != nil {
		t.Fatal(err)
	}
	poll(200 * time.Millisecond)
	pixel := func(x, y int16) [3]byte {
		b, err := ctl.GetImage(id, x, y, 1, 1)
		if err != nil || len(b) < 3 {
			return [3]byte{}
		}
		return [3]byte{b[2], b[1], b[0]}
	}
	red, blue := [3]byte{255, 0, 0}, [3]byte{0, 0, 255}
	if p := pixel(150, 100); p != red {
		t.Fatalf("pixel before = %v, want red", p)
	}
	waiting := hungClipboardOwner(t, ctl)
	cover, _ := ctl.NewID()
	ctl.CreateWindow(cover, ctl.Screen().Root, 0, 0, 600, 500, 0, 0,
		x11.Values{{Bit: x11.CWBackPixel, Val: 0}, {Bit: x11.CWOverrideRedirect, Val: 1}})
	t.Cleanup(func() { ctl.DestroyWindow(cover); ctl.Sync() })
	ctl.Sync()

	fb := w.Framebuffer()
	fb.Clear(gfx.RGB(0, 0, 255))
	type result struct {
		asked    bool
		midFrame [3]byte // a blue pixel here was sent before Present
	}
	res := make(chan result, 1)
	go func() {
		var r result
		defer func() { res <- r }()
		if r.asked = waiting(); !r.asked {
			return
		}
		ctl.MapWindow(cover)
		ctl.Sync()
		ctl.UnmapWindow(cover)
		ctl.Sync()
		for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			if p := pixel(150, 100); p == blue {
				r.midFrame = p
				return
			}
		}
	}()
	if text, ok := a.Clipboard(); ok {
		t.Errorf("Clipboard = %q, true from an owner that never answers", text)
	}
	r := <-res
	if !r.asked {
		t.Fatal("the owner got no SelectionRequest")
	}
	if r.midFrame == blue {
		t.Error("the frame being drawn was shown before Present")
	}
	if err := w.Present(); err != nil {
		t.Fatal(err)
	}
	poll(200 * time.Millisecond)
	for _, xy := range [][2]int16{{5, 5}, {150, 100}, {290, 190}} {
		if p := pixel(xy[0], xy[1]); p != blue {
			t.Errorf("pixel %v after Present = %v, want blue", xy, p)
		}
	}
}

// TestX11ClipboardQueuedOrderE2E (#60 comment 6412 N3): another client
// resizes the window 20 times, with exposures between, during one
// Clipboard call. The window's size must not change inside Clipboard;
// the next Poll gives the 20 ResizeEvents in order, and the next frame
// has the last size.
func TestX11ClipboardQueuedOrderE2E(t *testing.T) {
	a, w, ctl, poll := x11E2EWindow(t)
	id := uint32(w.Native())
	a.be.(*x11Backend).sel.Timeout = 700 * time.Millisecond
	waiting := hungClipboardOwner(t, ctl)
	cover, _ := ctl.NewID()
	ctl.CreateWindow(cover, ctl.Screen().Root, 0, 0, 700, 600, 0, 0,
		x11.Values{{Bit: x11.CWBackPixel, Val: 0}, {Bit: x11.CWOverrideRedirect, Val: 1}})
	t.Cleanup(func() { ctl.DestroyWindow(cover); ctl.Sync() })
	ctl.Sync()
	scale := w.Scale()
	w0, h0 := w.Size()

	asked := make(chan bool, 1)
	go func() {
		ok := waiting()
		defer func() { asked <- ok }()
		if !ok {
			return
		}
		for i := 1; i <= 20; i++ {
			ctl.ConfigureWindow(id, x11.Values{{Bit: x11.ConfigWidth, Val: uint32(300 + 10*i)}, {Bit: x11.ConfigHeight, Val: uint32(200 + 10*i)}})
			ctl.MapWindow(cover)
			ctl.UnmapWindow(cover)
			ctl.Sync()
		}
	}()
	if text, ok := a.Clipboard(); ok {
		t.Errorf("Clipboard = %q, true from an owner that never answers", text)
	}
	if !<-asked {
		t.Fatal("the owner got no SelectionRequest")
	}
	if gw, gh := w.Size(); gw != w0 || gh != h0 {
		t.Errorf("Size() = %dx%d when Clipboard returned, want %dx%d", gw, gh, w0, h0)
	}
	var sizes [][2]int
	for _, e := range poll(300 * time.Millisecond) {
		if re, ok := e.(ResizeEvent); ok && re.Window == w {
			sizes = append(sizes, [2]int{re.FramebufferWidth, re.FramebufferHeight})
		}
	}
	if len(sizes) != 20 {
		t.Fatalf("%d ResizeEvents, want 20: %v", len(sizes), sizes)
	}
	for i, s := range sizes {
		if want := [2]int{300 + 10*(i+1), 200 + 10*(i+1)}; s != want {
			t.Errorf("ResizeEvent %d: framebuffer %v, want %v (scale %v)", i, s, want, scale)
		}
	}
	fb := w.Framebuffer()
	if fb.W != 500 || fb.H != 400 {
		t.Fatalf("framebuffer %dx%d after the resizes, want 500x400", fb.W, fb.H)
	}
	fb.Clear(gfx.RGB(0, 255, 0))
	if err := w.Present(); err != nil {
		t.Fatal(err)
	}
	poll(200 * time.Millisecond)
	for _, xy := range [][2]int16{{5, 5}, {495, 395}} {
		b, err := ctl.GetImage(id, xy[0], xy[1], 1, 1)
		if err != nil || len(b) < 3 || b[2] != 0 || b[1] != 255 || b[0] != 0 {
			t.Errorf("pixel %v after the frame = % x, %v, want green", xy, b, err)
		}
	}
}
