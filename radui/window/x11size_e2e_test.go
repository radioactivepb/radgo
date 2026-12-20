//go:build linux

package window

import (
	"image"
	"image/color"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/internal/x11"
)

// TestX11SizeIconMonitorsE2E checks SetSize, SetMaxSize, SetIcon and
// Monitors against Xvfb (no window manager, so a ConfigureWindow takes
// effect as asked):
//
//	Xvfb :99 & RADUI_E2E=1 DISPLAY=:99 go test -run X11SizeIcon ./window
func TestX11SizeIconMonitorsE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" || os.Getenv("DISPLAY") == "" {
		t.Skip("set RADUI_E2E=1 and DISPLAY to an Xvfb server")
	}
	t.Setenv("RADUI_BACKEND", "x11")
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	ctl, err := x11.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer ctl.Close()
	w, err := a.NewWindow(Options{Title: "radui size", Width: 200, Height: 150})
	if err != nil {
		t.Fatal(err)
	}
	id := uint32(w.Native())
	waitSize := func(ww, wh int) {
		t.Helper()
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
			for range a.PollTimeout(20 * time.Millisecond) {
			}
			if gw, gh := w.Size(); gw == ww && gh == wh {
				return
			}
		}
		gw, gh := w.Size()
		t.Fatalf("size %dx%d, want %dx%d", gw, gh, ww, wh)
	}

	if err := w.SetSize(320, 240); err != nil {
		t.Fatal(err)
	}
	waitSize(320, 240)

	if err := w.SetMaxSize(300, 0); err != nil {
		t.Fatal(err)
	}
	p, err := ctl.GetProperty(id, x11.AtomWMNormalHints, 18*4)
	if err != nil {
		t.Fatal(err)
	}
	h := p.Uint32s()
	if len(h) != 18 || h[0]&32 == 0 || h[7] != 300 || h[8] != 32767 {
		t.Errorf("WM_NORMAL_HINTS %v", h)
	}
	if err := w.SetSize(1000, 100); err != nil { // clamped to the new maximum
		t.Fatal(err)
	}
	waitSize(300, 100)

	// The icon: largest first, ARGB.
	big := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	big.SetNRGBA(0, 0, color.NRGBA{0x10, 0x20, 0x30, 0x40})
	small := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	if err := w.SetIcon(small, big); err != nil {
		t.Fatal(err)
	}
	icon, err := ctl.InternAtom("_NET_WM_ICON", false)
	if err != nil {
		t.Fatal(err)
	}
	p, err = ctl.GetProperty(id, icon, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	v := p.Uint32s()
	if p.Type != x11.AtomCardinal || len(v) != 2+32*32+2+16*16 || v[0] != 32 || v[1] != 32 || v[2] != 0x40102030 || v[2+32*32] != 16 {
		t.Errorf("_NET_WM_ICON type %d, %d values, head %x", p.Type, len(v), v[:min(len(v), 3)])
	}
	if err := w.SetIcon(); err != nil {
		t.Fatal(err)
	}
	if p, err = ctl.GetProperty(id, icon, 64); err != nil || p.Type != 0 {
		t.Errorf("_NET_WM_ICON after SetIcon(): type %d, %v", p.Type, err)
	}

	// Monitors match RandR's (or the root window without RandR).
	ms, err := a.Monitors()
	if err != nil || len(ms) == 0 {
		t.Fatalf("Monitors %v %v", ms, err)
	}
	xb := a.be.(*x11Backend)
	if len(ms) != len(xb.monitors) || !ms[0].Primary || ms[0].Bounds.W <= 0 || ms[0].Scale != w.Scale() {
		t.Errorf("monitors %+v, backend %+v", ms, xb.monitors)
	}
	if ms[0].WorkArea.W <= 0 || ms[0].WorkArea.W > ms[0].Bounds.W {
		t.Errorf("work area %+v of %+v", ms[0].WorkArea, ms[0].Bounds)
	}
	m, ok := w.Monitor()
	if !ok || m.Bounds.W <= 0 {
		t.Errorf("window monitor %+v %v", m, ok)
	}

	// A window manager's work area is cut to the monitor.
	wa, err := ctl.InternAtom("_NET_WORKAREA", false)
	if err != nil {
		t.Fatal(err)
	}
	b := m.Bounds
	ctl.ChangeProperty32(ctl.Screen().Root, wa, x11.AtomCardinal, uint32(b.X), uint32(b.Y)+25, uint32(b.W), uint32(b.H)-25)
	defer ctl.DeleteProperty(ctl.Screen().Root, wa)
	if err := ctl.Sync(); err != nil {
		t.Fatal(err)
	}
	if m, _ := w.Monitor(); m.WorkArea.Y != b.Y+25 || m.WorkArea.H != b.H-25 {
		t.Errorf("work area %+v with _NET_WORKAREA set, bounds %+v", m.WorkArea, b)
	}
}
