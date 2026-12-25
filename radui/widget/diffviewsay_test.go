package widget

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/text/diff"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Stepping through a DiffView's changes tells a screen reader which
// change it went to.
func TestDiffStepAnnounced(t *testing.T) {
	ad := &announceFake{fakeAdapter: &fakeAdapter{active: true}}
	r := announceRoot(t, ad)
	d := NewDiffView()
	d.SetTexts("a\nb\nc\nd\ne\nf\ng\n", "a\nB\nc\nd\ne\nF\ng\n", nil)
	r.SetContent(d)
	r.Layout()
	r.SetFocus(d)
	r.Step(nil)
	ad.take()
	say := func(key window.Key, mods window.Mods, want string) {
		t.Helper()
		d.Event(&KeyEvent{Key: key, Mods: mods, Pressed: true})
		r.Step(nil)
		if want != "" {
			want = strconv.Itoa(int(r.accessWin)) + ":" + want + ":0"
		}
		if got := ad.take(); want == "" && len(got) != 0 || want != "" && (len(got) != 1 || got[0] != want) {
			t.Errorf("announced %q, want %q", got, want)
		}
	}
	say(window.KeyF7, 0, "1 of 2. Removed: b. Added: B")
	say(window.KeyF7, 0, "2 of 2. Removed: f. Added: F")
	say(window.KeyF7, 0, "") // there is no third
	say(window.KeyF7, window.ModShift, "1 of 2. Removed: b. Added: B")
}

// SetCurrentChange scrolls to the change also right after SetTexts, and
// before the view was ever laid out.
func TestDiffCurrentChangeBeforeLayout(t *testing.T) {
	var a, b strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&a, "line %d\n", i)
		if i%200 == 100 {
			fmt.Fprintf(&b, "changed %d\n", i)
		} else {
			fmt.Fprintf(&b, "line %d\n", i)
		}
	}
	check := func(what string, r *Root, h *testHost, d *DiffView) {
		t.Helper()
		r.Frame()
		r.Paint(h.Framebuffer())
		if d.s.off.Y == 0 || !d.changeShown(5) {
			t.Errorf("%s: change 5 is not in view: offset %v", what, d.s.off.Y)
		}
	}
	d := NewDiffView()
	d.SetTexts("x\n", "y\n", nil)
	r, h := newTestRoot(t, 600, 200, d)
	r.Paint(h.Framebuffer())
	d.SetTexts(a.String(), b.String(), nil)
	d.SetCurrentChange(5)
	check("after SetTexts", r, h, d)

	d = NewDiffView()
	d.SetTexts(a.String(), b.String(), nil)
	d.SetCurrentChange(5)
	r, h = newTestRoot(t, 600, 200, d)
	check("before the first layout", r, h, d)
}

// A font change keeps the same row at the top.
func TestDiffKeepsTopRowOnFontChange(t *testing.T) {
	var a strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&a, "line %d\n", i)
	}
	d := NewDiffView()
	d.SetTexts(a.String(), strings.Replace(a.String(), "line 1\n", "one\n", 1), &diff.UnifiedOptions{Context: 3000})
	r, h := newTestRoot(t, 600, 200, d)
	r.Paint(h.Framebuffer())
	d.s.setOffset(gfx.Point{Y: d.pad() + 500*d.lineH()}) // row 500 at the top
	was := d.rowAtY(1)
	th := *r.Theme()
	th.FontSize = 22
	r.SetTheme(&th)
	r.Frame()
	r.Paint(h.Framebuffer())
	if got := d.rowAtY(1); got != was {
		t.Errorf("row %d at the top after a font change, was %d", got, was)
	}
}
