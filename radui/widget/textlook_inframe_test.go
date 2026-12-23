package widget

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

// A theme set by a posted function or a timer, which run inside Frame,
// has its text switches in the frame it paints, not first in the next
// one, which nothing asks for.
func TestTextLookSetInFrame(t *testing.T) {
	for _, c := range []struct {
		name string
		run  func(r *Root, f func())
	}{
		{"event", func(r *Root, f func()) { f() }},
		{"posted", func(r *Root, f func()) { r.Post(f) }},
		{"timer", func(r *Root, f func()) { r.After(0, f) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := &lookHost{agedHost: newAgedHost(120, 60, 1)}
			h.look = textLook{hinting: text.HintingSlight, subpixel: text.SubpixelRGB}
			th := testTheme(t, Light)
			th.Window, th.Text = gfx.RGB(255, 255, 255), gfx.RGB(0, 0, 0)
			r := NewRoot(h, th)
			r.SetContent(Column(NewLabel("Illumine"), NewLabel("exact")).WithPadding(Pad(8)))
			if err := r.Frame(); err != nil {
				t.Fatal(err)
			}
			if !coloured(h.shown) {
				t.Fatal("no subpixel text to switch off")
			}
			grey := *th
			grey.NoSubpixelText, grey.NoTextHinting = true, true
			c.run(r, func() { r.SetTheme(&grey) })
			time.Sleep(time.Millisecond) // the timer is due
			if err := r.Frame(); err != nil {
				t.Fatal(err)
			}
			if coloured(h.shown) {
				t.Errorf("the frame that applied NoSubpixelText is still coloured, and the next is due in %v", r.Deadline())
			}
			n := h.presents
			want := gfx.NewSurface(h.w, h.h)
			r.Paint(want)
			if n, at := diffPixels(want, h.shown); n > 0 {
				t.Errorf("the frame differs from a new one in %d pixels, first %s", n, at)
			}
			if err := r.Frame(); err != nil || h.presents != n {
				t.Errorf("another frame was painted (%d), %v", h.presents-n, err)
			}
		})
	}
}
