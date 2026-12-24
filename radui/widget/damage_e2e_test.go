//go:build linux

package widget

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/wltest"
	"git.radon.win/radon/radgo/radui/window"
)

// swayContentRect asks sway over its IPC socket where the window with
// appID shows its content, in output pixels.
func swayContentRect(appID string) (gfx.Rect, error) {
	sock, err := wltest.SwaySocket()
	if err != nil {
		return gfx.Rect{}, err
	}
	c, err := net.Dial("unix", sock)
	if err != nil {
		return gfx.Rect{}, err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	hdr := make([]byte, 14)
	copy(hdr, "i3-ipc")
	binary.LittleEndian.PutUint32(hdr[10:], 4) // GET_TREE
	if _, err := c.Write(hdr); err != nil {
		return gfx.Rect{}, err
	}
	if _, err := io.ReadFull(c, hdr); err != nil {
		return gfx.Rect{}, err
	}
	body := make([]byte, binary.LittleEndian.Uint32(hdr[6:]))
	if _, err := io.ReadFull(c, body); err != nil {
		return gfx.Rect{}, err
	}
	type rect struct{ X, Y, Width, Height float64 }
	type node struct {
		AppID      string `json:"app_id"`
		Rect       rect   `json:"rect"`
		WindowRect rect   `json:"window_rect"`
		Nodes      []node `json:"nodes"`
		Floating   []node `json:"floating_nodes"`
	}
	var root node
	if err := json.Unmarshal(body, &root); err != nil {
		return gfx.Rect{}, err
	}
	var find func(n node) (gfx.Rect, bool)
	find = func(n node) (gfx.Rect, bool) {
		if n.AppID == appID {
			return gfx.Rect{X: n.Rect.X + n.WindowRect.X, Y: n.Rect.Y + n.WindowRect.Y, W: n.WindowRect.Width, H: n.WindowRect.Height}, true
		}
		for _, k := range append(n.Nodes, n.Floating...) {
			if r, ok := find(k); ok {
				return r, true
			}
		}
		return gfx.Rect{}, false
	}
	if r, ok := find(root); ok {
		return r, nil
	}
	return gfx.Rect{}, fmt.Errorf("no window %q in the sway tree", appID)
}

// TestDamageE2E checks partial repaints against what a real compositor
// shows: after each frame, the screen holds the same pixels as a full
// repaint. This checks the damage sent with real wl_shm buffers (see
// window.TestClipboardE2E for the sway setup). wlroots uploads only the
// damaged part of a shm buffer, so stale pixels outside it never reach
// the screen; TestDamageRepaint covers buffer age.
func TestDamageE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 and WAYLAND_DISPLAY to a sway headless session")
	}
	scr, err := wltest.NewScreen()
	if err != nil {
		t.Skip(err)
	}
	defer scr.Close()
	app := window.NewApp()
	if app.Err() != nil {
		t.Fatal(app.Err())
	}
	defer app.Close()
	w, err := app.NewWindow(window.Options{Title: "damage", AppID: "radui-damage-e2e", Width: 420, Height: 300})
	if err != nil {
		t.Fatal(err)
	}
	r := NewRoot(w, testTheme(t, Light))
	field := NewTextField("Name")
	check := NewCheckbox("Check", nil)
	slider := NewSlider(0, 100, 30, nil)
	list := NewList(80, func(i int) string { return fmt.Sprint("row ", i) })
	list.Grow = 1
	btnA, btnB := NewButton("A", nil), NewButton("B", nil)
	r.SetContent(Column(Row(btnA, btnB, check), field, slider, list).WithPadding(Pad(10)))

	// pump runs the loop until the root is idle and the compositor has
	// shown the last frame.
	pump := func() {
		end := time.Now().Add(3 * time.Second)
		for time.Now().Before(end) {
			for ev := range app.PollTimeout(10 * time.Millisecond) {
				r.Handle(ev)
			}
			if err := r.Frame(); err != nil {
				t.Fatal(err)
			}
			if r.Deadline() != 0 && !w.FramePending() {
				return
			}
		}
	}
	pump()
	time.Sleep(100 * time.Millisecond)
	pump()
	at, err := swayContentRect("radui-damage-e2e")
	if err != nil {
		t.Skip(err)
	}
	partial := 0
	steps := []func(){
		func() {},
		func() { field.Focus() },
		func() { typeText(r, "hello") },
		func() { typeText(r, " world") },
		func() { press(r, window.KeyLeft, window.ModShift) },
		func() { check.SetChecked(true) },
		func() { slider.SetValue(70) },
		func() { list.Select(3) },
		func() { list.Select(4) },
		func() { typeText(r, "!") },
		func() { slider.SetValue(10) },
		func() { r.Handle(window.ScrollEvent{X: 100, Y: 250, DY: 3}) },
		func() { list.Select(9) },
		// One frame each, in separate places.
		func() { btnA.SetText("A1") },
		func() { btnB.SetText("B1") },
		func() { btnA.SetText("A2") },
		func() { list.Select(1) },
		func() { btnB.SetText("B2") },
	}
	for i, step := range steps {
		before := r.paints
		step()
		pump()
		if r.paints != before {
			if ww, wh := w.Size(); r.lastRects.area() < float64(ww*wh)*0.9 {
				partial++
			}
		}
		shot, err := scr.Capture()
		if err != nil {
			t.Fatal(err)
		}
		fw, fh := w.FramebufferSize()
		if int(at.W) != fw || int(at.H) != fh {
			t.Skipf("window content %v does not match framebuffer %dx%d (scaled output?)", at, fw, fh)
		}
		want := gfx.NewSurface(fw, fh)
		r.screen = want // with the subpixel text of the real framebuffer
		r.Paint(want)
		got := gfx.NewSurfaceFrom(shot.Pix[int(at.Y)*shot.Stride+int(at.X)*4:], fw, fh, shot.Stride)
		n, first := diffPixels(got, want)
		// Before the first step the compositor may not show the window
		// yet, as after another test's window closed: capture until it
		// does.
		for end := time.Now().Add(3 * time.Second); i == 0 && n > 0 && time.Now().Before(end); {
			time.Sleep(50 * time.Millisecond)
			pump()
			if shot, err = scr.Capture(); err != nil {
				t.Fatal(err)
			}
			got = gfx.NewSurfaceFrom(shot.Pix[int(at.Y)*shot.Stride+int(at.X)*4:], fw, fh, shot.Stride)
			n, first = diffPixels(got, want)
		}
		if n > 0 {
			t.Fatalf("step %d: %d pixels on screen differ from a full repaint, first at %s (last region %v)", i, n, first, r.lastRegion)
		}
	}
	if partial < 6 {
		t.Errorf("only %d partial repaints", partial)
	}
}
