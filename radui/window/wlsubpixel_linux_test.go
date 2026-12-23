//go:build linux

package window

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

func TestWlOutputSubpixel(t *testing.T) {
	const unk, none, rgb, bgr = SubpixelUnknown, SubpixelNone, SubpixelRGB, SubpixelBGR
	// By wl_output.subpixel (unknown, none, rgb, bgr, vrgb, vbgr) and
	// transform (normal, 90, 180, 270, flipped, flipped 90, 180, 270).
	want := [6][8]Subpixel{
		{unk, none, unk, none, unk, none, unk, none},
		{none, none, none, none, none, none, none, none},
		{rgb, none, bgr, none, bgr, none, rgb, none},
		{bgr, none, rgb, none, rgb, none, bgr, none},
		{none, none, none, none, none, none, none, none},
		{none, none, none, none, none, none, none, none},
	}
	for sp, row := range want {
		for tr, w := range row {
			if got := wlOutputSubpixel(wayland.OutputInfo{Subpixel: int32(sp), Transform: int32(tr)}); got != w {
				t.Errorf("subpixel %d transform %d: %d, want %d", sp, tr, got, w)
			}
		}
	}
}

func TestWlSubpixelOutputs(t *testing.T) {
	b := &wlBackend{outputs: map[uint32]*wayland.Output{}}
	out := func(id uint32, sp, tr int32) {
		b.outputs[id] = &wayland.Output{Info: wayland.OutputInfo{Subpixel: sp, Transform: tr, Scale: 1}}
	}
	out(1, wlSubpixelHorizontalRGB, wayland.TransformNormal)
	out(2, wlSubpixelHorizontalRGB, wayland.TransformNormal)
	out(3, wlSubpixelHorizontalBGR, wayland.TransformNormal)
	out(4, wlSubpixelHorizontalBGR, wayland.Transform180) // seen as RGB
	out(5, wlSubpixelUnknown, wayland.TransformNormal)
	w := &Window{scale: 1}
	ww := &wlWindow{b: b, w: w, entered: map[uint32]bool{}}
	for _, tc := range []struct {
		name string
		on   []uint32
		want Subpixel
	}{
		{"on no output", nil, SubpixelUnknown},
		{"one", []uint32{3}, SubpixelBGR},
		{"agreeing", []uint32{1, 2}, SubpixelRGB},
		{"agreeing after the transform", []uint32{1, 4}, SubpixelRGB},
		{"disagreeing", []uint32{1, 3}, SubpixelNone},
		{"known and unknown", []uint32{1, 5}, SubpixelNone},
		{"an output that is gone", []uint32{1, 9}, SubpixelRGB},
	} {
		ww.entered = map[uint32]bool{}
		for _, id := range tc.on {
			ww.entered[id] = true
		}
		if got := ww.subpixel(); got != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, got, tc.want)
		}
	}

	// A popup on no output yet takes its parent's.
	ww.entered = map[uint32]bool{1: true}
	pop := &wlWindow{b: b, w: &Window{scale: 1}, entered: map[uint32]bool{}, parent: ww}
	if got := pop.subpixel(); got != SubpixelRGB {
		t.Errorf("new popup: %d", got)
	}
	pop.entered[3] = true
	if got := pop.subpixel(); got != SubpixelBGR {
		t.Errorf("popup on its own output: %d", got)
	}

	// Outputs whose scales differ: the compositor resamples on one.
	b.outputs[2].Info.Scale = 2
	ww.entered = map[uint32]bool{1: true, 2: true}
	if got := ww.subpixel(); got != SubpixelNone {
		t.Errorf("outputs of different scale: %d", got)
	}
	ww.entered = map[uint32]bool{1: true}

	// Without fractional scale, only a buffer at scale 1 is shown 1:1.
	for _, tc := range []struct {
		name     string
		scale    float64
		viewport bool
		scale120 uint32
		want     Subpixel
	}{
		{"scale 1", 1, false, 0, SubpixelRGB},
		{"whole scale", 2, false, 0, SubpixelNone},
		{"whole scale, no preferred scale yet", 2, true, 0, SubpixelNone},
		{"fractional scale", 1.25, true, 150, SubpixelRGB},
		{"fractional protocol, scale 2", 2, true, 240, SubpixelRGB},
	} {
		w.scale, ww.scale120, ww.viewport = tc.scale, tc.scale120, nil
		if tc.viewport {
			ww.viewport = &wayland.Viewport{}
		}
		if got := ww.subpixel(); got != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestWaylandFakeSubpixel(t *testing.T) {
	t.Setenv("RADUI_BACKEND", "wayland")
	s := newWlFake(t, wlFakeOptions{Outputs: []wlFakeOutput{
		{name: 20, w: 1920, h: 1080, scale: 1, output: "DP-1", subpixel: wlSubpixelHorizontalRGB},
		{name: 21, w: 1920, h: 1080, scale: 1, output: "DP-2", subpixel: wlSubpixelHorizontalBGR},
	}})
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	if got := w.Subpixel(); got != SubpixelUnknown {
		t.Errorf("before enter: %d", got)
	}
	ww := w.be.(*wlWindow)
	// step sends an event and waits for the answer to be want; a Poll
	// that waits for the change must end, asking for a redraw.
	step := func(name string, send func(), want Subpixel) {
		t.Helper()
		for range a.PollTimeout(0) {
		}
		send()
		wlPump(t, a, name, func() bool { return w.Subpixel() == want })
		if ww.subpix != want {
			t.Errorf("%s: change not noticed, %d", name, ww.subpix)
		}
	}
	enter := func(name uint32) func() {
		return func() { s.send(ww.surface.ID(), 0, s.boundOutput(name)) }
	}
	step("first output", enter(20), SubpixelRGB)
	// Entering a second output of the same scale changes no monitor and
	// no scale, so only the new answer can end a waiting Poll.
	for range a.PollTimeout(0) {
	}
	enter(21)()
	start := time.Now()
	for range a.PollTimeout(5 * time.Second) {
	}
	if got := w.Subpixel(); got != SubpixelNone || time.Since(start) >= 5*time.Second {
		t.Errorf("a second that disagrees: %d after %v", got, time.Since(start))
	}
	step("leaving the first", func() { s.send(ww.surface.ID(), 1, s.boundOutput(20)) }, SubpixelBGR)
	step("the output turns around", func() {
		id := s.boundOutput(21)
		s.send(id, 0, int32(0), int32(0), int32(600), int32(340), int32(wlSubpixelHorizontalBGR), "Fake", "m", int32(wayland.Transform180))
		s.send(id, 2)
	}, SubpixelRGB)
	step("no subpixels", func() {
		id := s.boundOutput(21)
		s.send(id, 0, int32(0), int32(0), int32(600), int32(340), int32(wlSubpixelNone), "Fake", "m", int32(0))
		s.send(id, 2)
	}, SubpixelNone)

	step("back to RGB", func() {
		id := s.boundOutput(21)
		s.send(id, 0, int32(0), int32(0), int32(600), int32(340), int32(wlSubpixelHorizontalRGB), "Fake", "m", int32(0))
		s.send(id, 2)
	}, SubpixelRGB)
	// A window that leaves all outputs (minimized) keeps the answer, so
	// it is not drawn again in grey, and not again when it is back.
	s.send(ww.surface.ID(), 1, s.boundOutput(21))
	wlPump(t, a, "leaving all outputs", func() bool { return len(ww.entered) == 0 })
	if got := w.Subpixel(); got != SubpixelRGB {
		t.Errorf("on no output any more: %d", got)
	}

	w.Close()
	if got := w.Subpixel(); got != SubpixelUnknown {
		t.Errorf("closed: %d", got)
	}
}
