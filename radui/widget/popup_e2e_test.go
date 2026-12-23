//go:build linux

package widget

import (
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/wltest"
	"git.radon.win/radon/radgo/radui/platform/wayland"
	"git.radon.win/radon/radgo/radui/window"
)

// TestPopupMenusE2E drives menus shown in popup windows with a virtual
// pointer under sway: a click opens a menu bar menu in a grabbing popup
// that shows the menu's pixels, hovering opens a submenu in a popup of
// that popup, a click there runs the action and closes both, a click
// outside dismisses, and press, drag and release picks an item.
func TestPopupMenusE2E(t *testing.T) {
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
	w, err := app.NewWindow(window.Options{Title: "popups", AppID: "radui-popup-e2e", Width: 420, Height: 300})
	if err != nil {
		t.Fatal(err)
	}
	r := NewRoot(w, testTheme(t, Light))
	var got []string
	act := func(s string) func() { return func() { got = append(got, s) } }
	bar := NewMenuBar().AddMenu("File",
		&MenuItem{Label: "Open", Action: act("open")},
		&MenuItem{Label: "Recent", Submenu: []*MenuItem{
			{Label: "a.txt", Action: act("a")},
			{Label: "b.txt", Action: act("b")},
		}},
		&MenuItem{Label: "Quit", Action: act("quit")},
	)
	r.SetContent(Column(bar, NewLabel("content")))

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
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
		for ev := range app.PollTimeout(10 * time.Millisecond) {
			r.Handle(ev)
		}
		r.Frame()
	}
	pump()
	at, err := swayContentRect("radui-popup-e2e")
	if err != nil {
		t.Skip(err)
	}
	if fw, _ := w.FramebufferSize(); int(at.W) != fw {
		t.Skipf("scaled output: content %v, framebuffer width %d", at, fw)
	}
	ptr, err := wltest.NewPointer(4096, 4096)
	if err != nil {
		t.Skip(err)
	}
	defer ptr.Close()
	// Map window coordinates to the virtual pointer's 4096² space over
	// the output.
	out, err := scr.Capture()
	if err != nil {
		t.Fatal(err)
	}
	to := func(p gfx.Point) (uint32, uint32) {
		return uint32((at.X + p.X) * 4096 / float64(out.W)), uint32((at.Y + p.Y) * 4096 / float64(out.H))
	}
	move := func(p gfx.Point) {
		x, y := to(p)
		ptr.MoveTo(x, y)
		pump()
	}
	// await runs the loop until a button event with this state arrives.
	await := func(pressed bool) {
		end := time.Now().Add(2 * time.Second)
		for time.Now().Before(end) {
			for ev := range app.PollTimeout(10 * time.Millisecond) {
				r.Handle(ev)
				if b, ok := ev.(window.ButtonEvent); ok && b.Pressed == pressed {
					pump()
					return
				}
			}
			r.Frame()
		}
		t.Fatalf("no button event (pressed %v)", pressed)
	}
	click := func(p gfx.Point) {
		x, y := to(p)
		ptr.MoveTo(x, y)
		pump()
		ptr.Button(wayland.BtnLeft, true)
		await(true)
		ptr.Button(wayland.BtnLeft, false)
		await(false)
	}
	popups := func() []*Layer {
		var ls []*Layer
		for _, l := range r.layers {
			if l.win != nil {
				ls = append(ls, l)
			}
		}
		return ls
	}
	// itemAt returns the middle of a menu row, in window coordinates.
	itemAt := func(l *Layer, i int) gfx.Point {
		m := l.Widget.(*menu)
		wr := m.WindowRect()
		return gfx.Point{X: wr.X + wr.W/2, Y: wr.Y + (m.rowY[i]+m.rowY[i+1])/2}
	}

	barRect := bar.WindowRect()
	file := gfx.Point{X: barRect.X + (bar.x[0]+bar.x[1])/2, Y: barRect.Y + barRect.H/2}
	click(file)
	ls := popups()
	if len(ls) != 1 {
		t.Fatalf("%d popup menus after clicking File, want 1", len(ls))
	}
	if !ls[0].grab {
		t.Error("menu popup did not grab")
	}
	// The screen shows the menu where the popup is (once the compositor
	// has shown the last frame).
	move(gfx.Point{X: 400, Y: 280}) // the cursor out of the way
	pw, ph := ls[0].win.Size()
	want := gfx.NewSurface(pw, ph)
	r.screen = want // with the subpixel text of the real framebuffer
	r.paintPopup(ls[0], want)
	inner := ls[0].Widget.WidgetBase().WindowRect().Inset(6) // skip the rounded corners
	bad := -1
	for try := 0; try < 10 && bad != 0; try++ {
		if try > 0 {
			pump()
		}
		shot, err := scr.Capture()
		if err != nil {
			t.Fatal(err)
		}
		bad = 0
		for y := int(inner.Y); y < int(inner.Y+inner.H); y++ {
			for x := int(inner.X); x < int(inner.X+inner.W); x++ {
				sx, sy := int(at.X)+x, int(at.Y)+y
				px, py := x-int(ls[0].origin.X), y-int(ls[0].origin.Y)
				i, j := sy*shot.Stride+sx*4, py*want.Stride+px*4
				if shot.Pix[i] != want.Pix[j] || shot.Pix[i+1] != want.Pix[j+1] || shot.Pix[i+2] != want.Pix[j+2] {
					bad++
				}
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d menu pixels on screen differ from the popup's content", bad)
	}

	// Hover Recent: its submenu opens in a popup of the menu's popup.
	move(itemAt(ls[0], 1))
	ls = popups()
	if len(ls) != 2 {
		t.Fatalf("%d popups after hovering Recent, want 2", len(ls))
	}
	if p := ls[1].win.(*window.Window).Parent(); p != ls[0].win.(*window.Window) {
		t.Error("submenu popup does not belong to the menu's popup")
	}
	sub := itemAt(ls[1], 1)
	move(gfx.Point{X: sub.X, Y: itemAt(ls[1], 0).Y}) // straight across first
	click(sub)
	if len(got) != 1 || got[0] != "b" {
		t.Errorf("actions %q after clicking b.txt", got)
	}
	if n := len(r.layers); n != 0 {
		t.Errorf("%d layers left after choosing an item", n)
	}

	// A click on the window outside the menu dismisses it.
	click(file)
	if len(popups()) != 1 {
		t.Fatal("File did not open again")
	}
	click(gfx.Point{X: 300, Y: 200})
	if n := len(r.layers); n != 0 {
		t.Errorf("%d layers left after clicking outside", n)
	}

	// Press on File, drag to Quit, release.
	got = nil
	fx, fy := to(file)
	ptr.MoveTo(fx, fy)
	ptr.Button(wayland.BtnLeft, true)
	await(true)
	ls = popups()
	if len(ls) != 1 {
		t.Fatalf("%d popups while File is held, want 1", len(ls))
	}
	move(itemAt(ls[0], 0))
	move(itemAt(ls[0], 2))
	ptr.Button(wayland.BtnLeft, false)
	await(false)
	if len(got) != 1 || got[0] != "quit" {
		t.Errorf("actions %q after dragging to Quit", got)
	}
	w.Close()
}
