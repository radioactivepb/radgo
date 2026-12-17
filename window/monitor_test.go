package window

import (
	"errors"
	"image"
	"image/color"
	"testing"

	"git.radon.win/radon/radui-go/v2/gfx"
)

func TestSetSizeClampsAndReports(t *testing.T) {
	a, _ := newFakeApp()
	w, err := a.NewWindow(Options{MinWidth: 200, MinHeight: 100, MaxWidth: 1000})
	if err != nil {
		t.Fatal(err)
	}
	for range a.PollTimeout(0) {
	}
	for _, c := range []struct{ w, h, ww, wh int }{
		{800, 600, 800, 600},
		{50, 50, 200, 100},     // min
		{5000, 700, 1000, 700}, // max width; no max height
		{-3, 0, 200, 100},
	} {
		if err := w.SetSize(c.w, c.h); err != nil {
			t.Fatal(err)
		}
		if gw, gh := w.Size(); gw != c.ww || gh != c.wh {
			t.Errorf("SetSize(%d, %d): size %dx%d, want %dx%d", c.w, c.h, gw, gh, c.ww, c.wh)
		}
		var got []ResizeEvent
		for ev := range a.PollTimeout(0) {
			if r, ok := ev.(ResizeEvent); ok {
				got = append(got, r)
			}
		}
		if len(got) != 1 || got[0].Width != c.ww || got[0].Height != c.wh {
			t.Errorf("SetSize(%d, %d): events %+v", c.w, c.h, got)
		}
	}
	// New limits apply to the next SetSize and reach the backend.
	if err := w.SetMaxSize(300, 300); err != nil {
		t.Fatal(err)
	}
	if err := w.SetMinSize(0, 0); err != nil {
		t.Fatal(err)
	}
	if got := w.be.(*fakeWindow).limits; got != [4]int{0, 0, 300, 300} {
		t.Errorf("backend limits %v", got)
	}
	w.SetSize(10, 900)
	if gw, gh := w.Size(); gw != 10 || gh != 300 {
		t.Errorf("size %dx%d after new limits, want 10x300", gw, gh)
	}
	// Negative limits mean none.
	w.SetMaxSize(-1, -1)
	if got := w.be.(*fakeWindow).limits; got != [4]int{} {
		t.Errorf("backend limits %v", got)
	}
}

func TestTopLevelCallErrors(t *testing.T) {
	a, _ := newFakeApp()
	w, _ := a.NewWindow(Options{})
	p, err := w.NewPopup(PopupOptions{Width: 10, Height: 10})
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for name, f := range map[string]func(*Window) error{
		"SetSize":    func(w *Window) error { return w.SetSize(10, 10) },
		"SetMinSize": func(w *Window) error { return w.SetMinSize(10, 10) },
		"SetMaxSize": func(w *Window) error { return w.SetMaxSize(10, 10) },
		"SetIcon":    func(w *Window) error { return w.SetIcon(img) },
	} {
		if err := f(p); !errors.Is(err, errPopup) {
			t.Errorf("%s on a popup: %v", name, err)
		}
	}
	// A popup's monitor is its top-level's.
	m := Monitor{Name: "M", Scale: 2}
	w.be.(*fakeWindow).mon = &m
	if got, ok := p.Monitor(); !ok || got != m {
		t.Errorf("popup monitor %+v %v", got, ok)
	}
	w.Close()
	if err := w.SetSize(10, 10); !errors.Is(err, errWindowClosed) {
		t.Errorf("SetSize on a closed window: %v", err)
	}
	if err := w.SetIcon(); !errors.Is(err, errWindowClosed) {
		t.Errorf("SetIcon on a closed window: %v", err)
	}
	if _, ok := w.Monitor(); ok {
		t.Error("closed window has a monitor")
	}
}

func TestSetIconImages(t *testing.T) {
	a, _ := newFakeApp()
	w, _ := a.NewWindow(Options{})
	fw := w.be.(*fakeWindow)

	// A 4x2 red image becomes a 4x4 square with the red rows centred;
	// a 16x16 one sorts first.
	wide := image.NewRGBA(image.Rect(10, 10, 14, 12))
	for y := 10; y < 12; y++ {
		for x := 10; x < 14; x++ {
			wide.Set(x, y, color.RGBA{255, 0, 0, 255})
		}
	}
	big := image.NewGray(image.Rect(0, 0, 16, 16))
	if err := w.SetIcon(wide, big); err != nil {
		t.Fatal(err)
	}
	if len(fw.icons) != 2 || fw.icons[0].Rect.Dx() != 16 || fw.icons[1].Rect != image.Rect(0, 0, 4, 4) {
		t.Fatalf("icons %v", fw.icons)
	}
	sq := fw.icons[1]
	for y := range 4 {
		want := color.NRGBA{}
		if y == 1 || y == 2 {
			want = color.NRGBA{255, 0, 0, 255}
		}
		if got := sq.NRGBAAt(0, y); got != want {
			t.Errorf("row %d: %v, want %v", y, got, want)
		}
	}
	if err := w.SetIcon(); err != nil || len(fw.icons) != 0 {
		t.Errorf("no images: %v, %d icons", err, len(fw.icons))
	}

	many := make([]image.Image, maxIconImages+1)
	for i := range many {
		many[i] = big
	}
	for name, imgs := range map[string][]image.Image{
		"too many": many,
		"too big":  {image.NewNRGBA(image.Rect(0, 0, maxIconSide+1, 1))},
		"empty":    {image.NewNRGBA(image.Rect(0, 0, 0, 5))},
		"nil":      {nil},
	} {
		if err := w.SetIcon(imgs...); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if err := w.SetIcon(many[:maxIconImages]...); err != nil {
		t.Errorf("%d images: %v", maxIconImages, err)
	}
	if !errors.Is(ErrIconUnsupported, errors.ErrUnsupported) {
		t.Error("ErrIconUnsupported does not match errors.ErrUnsupported")
	}
}

func TestMonitorsPrimaryFirst(t *testing.T) {
	a, fb := newFakeApp()
	if ms, err := a.Monitors(); err != nil || len(ms) != 0 {
		t.Errorf("no monitors: %v %v", ms, err)
	}
	fb.mons = []Monitor{
		{Name: "A", Bounds: gfx.Rect{W: 100, H: 100}},
		{Name: "B", Primary: true},
		{Name: "C"},
	}
	ms, err := a.Monitors()
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 3 || ms[0].Name != "B" || ms[1].Name != "A" || ms[2].Name != "C" {
		t.Errorf("order %+v", ms)
	}
	// None primary: the first is marked.
	fb.mons = []Monitor{{Name: "X"}, {Name: "Y"}}
	if ms, _ := a.Monitors(); !ms[0].Primary || ms[1].Primary {
		t.Errorf("primary %+v", ms)
	}
	a.Close()
	if _, err := a.Monitors(); err == nil {
		t.Error("Monitors after Close")
	}
	var none App // no backend
	if _, err := none.Monitors(); !errors.Is(err, ErrUnsupported) {
		t.Errorf("no backend: %v", err)
	}
	if (MonitorEvent{}).Target() != nil {
		t.Error("list MonitorEvent has a target")
	}
}
