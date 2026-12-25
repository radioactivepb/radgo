package widget

import (
	"context"
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// An animation that changes nothing on the screen must not keep the loop
// spinning: with no frame shown there is no next frame to wait for.
func TestAnimateNothingToPaint(t *testing.T) {
	sp := NewSpinner()
	col := Column(sp)
	for range 100 {
		col.Add(NewLabel("x"))
	}
	sv := NewScrollView(col)
	r, _ := newTestRoot(t, 200, 200, sv)
	defer r.SetContent(nil)
	now := time.Unix(1000, 0)
	r.clock = func() time.Time { return now }
	spinStep(r, &now, 3)
	sv.ScrollTo(gfx.Pt(0, 1000))
	spinStep(r, &now, 3)
	paints := r.paints
	calls := 0
	stop := r.Animate(func(time.Time) bool { calls++; return true })
	turns := 0
	for end := now.Add(time.Second); now.Before(end) && turns < 10000; turns++ {
		r.Frame()
		if d := r.Deadline(); d > 0 {
			now = now.Add(d)
		}
	}
	if turns > 200 || calls < 40 || calls > 200 {
		t.Errorf("%d turns of the loop and %d calls in a second", turns, calls)
	}
	if n := r.paints - paints; n > 0 {
		t.Errorf("%d paints with nothing to show", n)
	}
	stop()
	sv.ScrollTo(gfx.Pt(0, 0))
	spinStep(r, &now, 1)
	p := sp.phase
	spinStep(r, &now, 2)
	if sp.phase == p {
		t.Error("the spinner stays still when it is back in view")
	}
}

// Changes at random, many of them out of view, always show the picture that
// painting everything gives.
func TestOffscreenChangesRandom(t *testing.T) {
	rnd := rand.New(rand.NewPCG(5, 95))
	h := newAgedHost(300, 240, 1)
	r := NewRoot(h, testTheme(t, Light))
	var labels []*Label
	some := func(n int) []Widget {
		var ws []Widget
		for range n {
			l := NewLabel(fmt.Sprint("label ", len(labels)))
			labels = append(labels, l)
			ws = append(ws, l)
		}
		return ws
	}
	inner := NewScrollView(Column(some(30)...))
	WithSize(inner, 200, 90)
	outer := NewScrollView(Column(append(append(some(6), inner), some(30)...)...))
	r.SetContent(Column(Row(some(3)...), Grow(outer, 1), Row(some(3)...)))
	defer r.SetContent(nil)
	r.Frame()
	quiet, all := 0, 0
	for i := range 1500 {
		for range 1 + rnd.IntN(4) {
			l := labels[rnd.IntN(len(labels))]
			switch rnd.IntN(12) {
			case 0:
				outer.ScrollTo(gfx.Pt(0, float64(rnd.IntN(700))))
			case 1:
				inner.ScrollTo(gfx.Pt(0, float64(rnd.IntN(500))))
			case 2:
				outer.ScrollTo(outer.Offset().Add(gfx.Pt(0, float64(rnd.IntN(60)-30))))
			case 3:
				inner.ScrollTo(inner.Offset().Add(gfx.Pt(0, float64(rnd.IntN(60)-30))))
			case 4:
				l.SetHidden(rnd.IntN(3) == 0)
			case 5:
				l.SetText(fmt.Sprint("text ", i, " ", l.Text()[:3]))
			default:
				l.Color = gfx.RGB(uint8(rnd.IntN(200)), uint8(rnd.IntN(200)), 0)
				l.Invalidate()
			}
		}
		n := r.paints
		r.Frame()
		all++
		if r.paints == n {
			quiet++
		}
		checkShown(t, r, h, fmt.Sprint("step ", i))
		if t.Failed() {
			return
		}
	}
	if quiet < 20 {
		t.Errorf("%d of %d steps needed no frame", quiet, all)
	}
	t.Logf("%d of %d steps needed no frame", quiet, all)
}

// A change below the edge of a ScrollView doesn't repaint what is there.
func TestOffscreenChangeUnderEdge(t *testing.T) {
	var ws []Widget
	for range 40 {
		ws = append(ws, NewLabel("x"))
	}
	sv := NewScrollView(Column(ws...))
	WithSize(sv, 200, 100)
	r, _ := newTestRoot(t, 200, 300, Column(sv, Grow(NewLabel("under"), 1)))
	defer r.SetContent(nil)
	r.Frame()
	var hidden *Label
	for _, w := range ws {
		if y := w.WidgetBase().WindowRect().Y; y > 150 && y < 200 {
			hidden = w.(*Label)
		}
	}
	n := r.paints
	hidden.SetText("y")
	r.Frame()
	hidden.Invalidate()
	r.Frame()
	if r.paints > n+1 || r.dirty {
		t.Errorf("%d paints for a widget nobody sees", r.paints-n)
	}
}

// A change out of view reaches a screen reader (#595).
func TestAccessOffscreenChange(t *testing.T) {
	ad := &lastTreeAdapter{fakeAdapter: fakeAdapter{active: true}}
	useAdapter(t, func(context.Context, *a11y.Options) (accessAdapter, error) { return ad, nil })
	a, err := openAccess(t.Context(), func(window.Event) {}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	var ws []Widget
	for range 40 {
		ws = append(ws, NewLabel("old"))
	}
	r, _ := newTestRoot(t, 200, 100, NewScrollView(Column(ws...)))
	a.Add(r)
	r.Step(nil)
	ws[39].(*Label).SetText("new")
	ws[38].WidgetBase().Label = "named"
	ws[38].WidgetBase().Invalidate()
	for range 5 {
		r.Step(nil)
	}
	found := map[string]bool{}
	for _, n := range ad.last.Nodes {
		found[n.Name] = true
	}
	if !found["new"] || !found["named"] {
		t.Errorf("tree sent to the screen reader is stale: new %v, named %v", found["new"], found["named"])
	}
}

// fixedBox puts its children where rects says.
type fixedBox struct {
	Base
	rects []gfx.Rect
}

func (b *fixedBox) Measure(c Constraints) Size { return c.Clamp(Size{c.MaxW, c.MaxH}) }
func (b *fixedBox) Arrange() {
	for i, c := range b.children {
		c.WidgetBase().SetRect(b.rects[i])
	}
}

// A box begins or ends to clip in the frame of a change in it (#595).
func TestSetClipSameFrame(t *testing.T) {
	for _, on := range []bool{true, false} {
		t.Run(fmt.Sprint(on), func(t *testing.T) {
			h := newAgedHost(200, 200, 1)
			r := NewRoot(h, testTheme(t, Light))
			box, c := &fixedBox{}, &swatch{c: gfx.RGB(255, 0, 0)}
			box.rects = []gfx.Rect{{X: 10, Y: 10, W: 20, H: 90}}
			box.Add(c)
			box.SetClip(!on)
			root := &fixedBox{rects: []gfx.Rect{{X: 20, Y: 20, W: 50, H: 50}}}
			root.Add(box)
			r.SetContent(root)
			r.Frame()
			if on {
				box.SetClip(true)
				c.Invalidate()
			} else {
				c.Invalidate()
				box.SetClip(false)
			}
			r.Frame()
			checkShown(t, r, h, "clip")
		})
	}
}
