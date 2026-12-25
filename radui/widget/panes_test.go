package widget

import (
	"math"
	"math/rand/v2"
	"reflect"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// panesEditor is a sidebar, an editor that fills and a right panel.
func panesEditor() (*Panes, [3]*Spacer) {
	ws := [3]*Spacer{box(10, 10), box(10, 10), box(10, 10)}
	p := NewPanes(Horizontal,
		Pane{Widget: ws[0], Size: 200, Min: 100, Collapsible: true},
		Pane{Widget: ws[1], Fill: true, Min: 50},
		Pane{Widget: ws[2], Size: 150, Min: 80},
	)
	return p, ws
}

func panesWidths(ws [3]*Spacer) [3]float64 {
	var out [3]float64
	for i, w := range ws {
		if !w.WidgetBase().parent.WidgetBase().Hidden() {
			out[i] = w.Rect().W
		}
	}
	return out
}

// panesDrag drags divider i of p by dx in a horizontal root.
func panesDrag(r *Root, p *Panes, i int, dx float64) {
	hr := p.handles[i].WindowRect()
	x, y := hr.X+3, hr.Y+hr.H/2
	down(r, x, y)
	move(r, x+dx, y)
	up(r, x+dx, y)
	r.Layout()
}

func TestPanesLayout(t *testing.T) {
	p, ws := panesEditor()
	r, host := newTestRoot(t, 600, 200, p)
	r.Layout()
	if got, want := panesWidths(ws), [3]float64{200, 600 - 200 - 150 - 2*splitBar, 150}; got != want {
		t.Fatalf("widths %v, want %v", got, want)
	}
	if x := p.handles[1].Rect().X; x != 200+splitBar+ws[1].Rect().W {
		t.Errorf("second divider at %v", x)
	}
	// Side panels keep their width as the window grows.
	host.w = 900
	r.Handle(window.ResizeEvent{Width: 900, Height: 200})
	r.Layout()
	if got := panesWidths(ws); got[0] != 200 || got[2] != 150 || got[1] != 900-350-2*splitBar {
		t.Errorf("wider: %v", got)
	}
	// Too narrow for everything: the editor stops at its Min, then the
	// last panel shrinks to its Min, then the first.
	for _, c := range []struct {
		w    int
		want [3]float64
	}{
		{414, [3]float64{200, 50, 150}},
		{350, [3]float64{200, 50, 86}},
		{300, [3]float64{156, 50, 80}},
	} {
		host.w = c.w
		r.Handle(window.ResizeEvent{Width: c.w, Height: 200})
		r.Layout()
		if got := panesWidths(ws); got != c.want {
			t.Errorf("at %d: %v, want %v", c.w, got, c.want)
		}
	}
	// Below every Min, all shrink alike and still fit.
	host.w = 100
	r.Handle(window.ResizeEvent{Width: 100, Height: 200})
	r.Layout()
	got := panesWidths(ws)
	if sum := got[0] + got[1] + got[2] + 2*splitBar; math.Abs(sum-100) > 1e-9 {
		t.Errorf("at 100: %v sums to %v", got, sum)
	}
	if !reflect.DeepEqual(p.Sizes(), []float64{200, 1, 150}) {
		t.Errorf("layout changed Sizes: %v", p.Sizes())
	}
}

func TestPanesCollapse(t *testing.T) {
	p, ws := panesEditor()
	r, _ := newTestRoot(t, 600, 200, p)
	r.Layout()
	p.ToggleCollapsed(0)
	r.Layout()
	if !p.Collapsed(0) || panesWidths(ws) != [3]float64{0, 600 - 150 - 2*splitBar, 150} {
		t.Fatalf("collapsed: %v %v", p.Collapsed(0), panesWidths(ws))
	}
	if p.handles[0].Rect().X != 0 {
		t.Errorf("divider of a collapsed first pane at %v", p.handles[0].Rect().X)
	}
	p.ToggleCollapsed(0)
	r.Layout()
	if p.Collapsed(0) || panesWidths(ws)[0] != 200 {
		t.Errorf("expanded: %v %v", p.Collapsed(0), panesWidths(ws))
	}
	// Collapsing the focused widget's pane moves the focus out.
	f := NewTextField("")
	q := NewPanes(Vertical, Pane{Widget: f, Size: 50, Collapsible: true}, Pane{Widget: box(1, 1), Fill: true})
	r2, _ := newTestRoot(t, 200, 200, q)
	f.Focus()
	q.SetCollapsed(0, true)
	if r2.Focus() == f {
		t.Error("focus stayed in a collapsed pane")
	}
	// Out of range is ignored.
	p.SetCollapsed(5, true)
	p.ToggleCollapsed(-1)
	if p.Collapsed(5) || p.Collapsed(-1) {
		t.Error("collapsed out of range")
	}
}

func TestPanesDrag(t *testing.T) {
	p, ws := panesEditor()
	r, _ := newTestRoot(t, 600, 200, p)
	r.Layout()
	changes := 0
	p.OnChange = func() { changes++ }
	panesDrag(r, p, 0, 40)
	if got := panesWidths(ws); got[0] != 240 || got[2] != 150 || changes == 0 {
		t.Fatalf("drag: %v, %d changes", got, changes)
	}
	// Past the editor's Min: it stops there.
	panesDrag(r, p, 0, 500)
	if got := panesWidths(ws); got[1] != 50 {
		t.Errorf("drag past Min: %v", got)
	}
	// Down to 60 (above half the Min of 100): held at the Min.
	panesDrag(r, p, 0, 60-panesWidths(ws)[0])
	if got := panesWidths(ws); got[0] != 100 || p.Collapsed(0) {
		t.Errorf("drag to 60: %v, collapsed %v", got, p.Collapsed(0))
	}
	// Below half the Min: it collapses and keeps its size from before.
	panesDrag(r, p, 0, -60)
	if !p.Collapsed(0) || p.Sizes()[0] != 100 {
		t.Errorf("drag to 40: collapsed %v, sizes %v", p.Collapsed(0), p.Sizes())
	}
	// Dragging out again expands it to where the pointer is.
	panesDrag(r, p, 0, 180)
	if got := panesWidths(ws); p.Collapsed(0) || got[0] != 180 {
		t.Errorf("drag open: collapsed %v, %v", p.Collapsed(0), got)
	}
	// The right panel is not Collapsible: it stops at its Min.
	panesDrag(r, p, 1, 1000)
	if got := panesWidths(ws); got[2] != 80 {
		t.Errorf("right panel: %v", got)
	}
	// A double click on a divider resets the panes beside it.
	n := changes
	hr := p.handles[0].WindowRect()
	click(r, hr.X+3, 50)
	click(r, hr.X+3, 50)
	r.Layout()
	if got := panesWidths(ws); got[0] != 200 || got[2] != 80 || changes == n {
		t.Errorf("double click: %v, %d changes", got, changes-n)
	}
}

// Dividers between Fill panes trade room; the shares follow the drag.
func TestPanesFillShares(t *testing.T) {
	ws := [3]*Spacer{box(1, 1), box(1, 1), box(1, 1)}
	p := NewPanes(Horizontal, Pane{Widget: ws[0]}, Pane{Widget: ws[1], Size: 2}, Pane{Widget: ws[2]})
	r, host := newTestRoot(t, 400+2*splitBar, 100, p)
	r.Layout()
	if got := panesWidths(ws); got != [3]float64{100, 200, 100} {
		t.Fatalf("shares: %v", got)
	}
	panesDrag(r, p, 0, 100)
	if got := panesWidths(ws); got != [3]float64{200, 100, 100} {
		t.Fatalf("drag: %v", got)
	}
	host.w = 800 + 2*splitBar
	r.Handle(window.ResizeEvent{Width: host.w, Height: 100})
	r.Layout()
	if got := panesWidths(ws); got != [3]float64{400, 200, 200} {
		t.Errorf("grown: %v", got)
	}
	p.handles[1].Focus()
	press(r, window.KeyEnter, 0)
	r.Layout()
	if got := panesWidths(ws); got != [3]float64{200, 400, 200} {
		t.Errorf("Enter reset: %v", got)
	}
}

func TestPanesKeys(t *testing.T) {
	p, ws := panesEditor()
	r, _ := newTestRoot(t, 600, 200, p)
	r.Layout()
	p.handles[0].Focus()
	press(r, window.KeyRight, 0)
	r.Layout()
	if got := panesWidths(ws)[0]; got != 210 {
		t.Errorf("Right: %v", got)
	}
	press(r, window.KeyLeft, window.ModShift)
	r.Layout()
	if got := panesWidths(ws)[0]; got != 160 {
		t.Errorf("Shift+Left: %v", got)
	}
	press(r, window.KeyHome, 0)
	r.Layout()
	if !p.Collapsed(0) || p.Sizes()[0] != 160 {
		t.Errorf("Home: collapsed %v, %v", p.Collapsed(0), p.Sizes())
	}
	press(r, window.KeyRight, 0) // opens at the Min
	r.Layout()
	if got := panesWidths(ws)[0]; p.Collapsed(0) || got != 100 {
		t.Errorf("Right on collapsed: %v %v", p.Collapsed(0), got)
	}
	press(r, window.KeyEnter, 0)
	r.Layout()
	if got := panesWidths(ws)[0]; got != 200 {
		t.Errorf("Enter: %v", got)
	}
	// Vertical panes take Up and Down.
	top, bottom := box(1, 1), box(1, 1)
	v := NewPanes(Vertical, Pane{Widget: top, Fill: true}, Pane{Widget: bottom, Size: 80, Collapsible: true, Min: 40})
	r2, _ := newTestRoot(t, 200, 300, v)
	r2.Layout()
	if top.Rect().H != 300-80-splitBar || bottom.WindowRect().Y != 300-80 {
		t.Fatalf("vertical: %v %v", top.Rect(), bottom.Rect())
	}
	v.handles[0].Focus()
	press(r2, window.KeyUp, 0)
	r2.Layout()
	if bottom.Rect().H != 90 {
		t.Errorf("Up: %v", bottom.Rect())
	}
	press(r2, window.KeyEnd, 0)
	r2.Layout()
	if !v.Collapsed(1) || top.Rect().H != 300-splitBar {
		t.Errorf("End: collapsed %v, top %v", v.Collapsed(1), top.Rect())
	}
}

func TestPanesRTL(t *testing.T) {
	p, ws := panesEditor()
	r, _ := newTestRoot(t, 600, 100, p)
	r.Layout()
	var ltr []gfx.Rect
	for _, w := range ws {
		ltr = append(ltr, w.WindowRect())
	}
	r.SetDirection(DirRTL)
	r.Layout()
	for i, w := range ws {
		if got, want := w.WindowRect(), mirrorX(ltr[i], 600); got != want {
			t.Errorf("rtl pane %d = %+v, want %+v", i, got, want)
		}
	}
	// Dragging the first divider left on screen widens the first pane.
	panesDrag(r, p, 0, -30)
	if got := panesWidths(ws)[0]; got != 230 {
		t.Errorf("rtl drag: %v", got)
	}
	p.handles[0].Focus()
	press(r, window.KeyLeft, 0)
	r.Layout()
	if got := panesWidths(ws)[0]; got != 240 {
		t.Errorf("rtl Left: %v", got)
	}
}

func TestPanesAccess(t *testing.T) {
	p, ws := panesEditor()
	r, _ := newTestRoot(t, 600, 200, p)
	r.Layout()
	var n *a11y.Node // the first divider's
	for _, c := range r.AccessTree("t").Nodes {
		if c.Role == a11y.RoleSplitPane && (n == nil || c.Bounds.X < n.Bounds.X) {
			n = c
		}
	}
	if n == nil || n.Value == nil {
		t.Fatalf("node %+v", n)
	}
	span := panesWidths(ws)[0] + panesWidths(ws)[1]
	if math.Abs(n.Value.Now-200/span) > 1e-9 {
		t.Errorf("value %v", n.Value.Now)
	}
	r.HandleAccess(a11y.Request{Node: n.ID, Kind: a11y.SetValue, Number: math.NaN()})
	r.HandleAccess(a11y.Request{Node: n.ID, Kind: a11y.SetValue, Number: 0.5})
	r.Layout()
	if got := panesWidths(ws); got[0] != span/2 {
		t.Errorf("SetValue 0.5: %v", got)
	}
}

func TestPanesSizes(t *testing.T) {
	p, _ := panesEditor()
	p.SetSizes([]float64{1, 2})                       // wrong length
	p.SetSizes([]float64{math.NaN(), 3, math.Inf(1)}) // NaN, Inf kept
	p.SetSizes([]float64{-1, math.Inf(-1), 120})      // negative kept
	if got := p.Sizes(); !reflect.DeepEqual(got, []float64{200, 3, 120}) {
		t.Errorf("Sizes %v", got)
	}
	if p.Len() != 3 {
		t.Errorf("Len %d", p.Len())
	}
	// Bad Size and Min in a Pane count as 0.
	q := NewPanes(Horizontal, Pane{Widget: box(1, 1), Size: math.NaN(), Min: -5}, Pane{Widget: box(1, 1), Size: -3, Fill: true})
	if got := q.Sizes(); !reflect.DeepEqual(got, []float64{0, 1}) {
		t.Errorf("bad Pane: %v", got)
	}
	var zero Panes
	if zero.Len() != 0 || zero.Collapsed(0) || len(zero.Sizes()) != 0 {
		t.Error("zero Panes")
	}
	zero.Arrange()
	zero.SetSizes(nil)
}

func TestPanesKeepState(t *testing.T) {
	p, _ := panesEditor()
	k := NewStateKeeper(SavedState{Panes: map[string]SavedPanes{
		"main": {Sizes: []float64{260, math.NaN(), 1e9}, Collapsed: []bool{true, false, false}},
		"gone": {Sizes: []float64{1}},
	}})
	k.Panes("main", p)
	if got := p.Sizes(); !reflect.DeepEqual(got, []float64{260, 1, 150}) || !p.Collapsed(0) {
		t.Errorf("restored %v, collapsed %v", got, p.Collapsed(0))
	}
	p.ToggleCollapsed(0)
	p.SetSizes([]float64{230, 1, 170})
	want := map[string]SavedPanes{
		"main": {Sizes: []float64{230, 1, 170}, Collapsed: []bool{false, false, false}},
		"gone": {Sizes: []float64{1}},
	}
	if got := k.State().Panes; !reflect.DeepEqual(got, want) {
		t.Errorf("State %+v", got)
	}
	// A saved layout for a different number of panes is ignored.
	q, _ := panesEditor()
	NewStateKeeper(SavedState{Panes: map[string]SavedPanes{"x": {Sizes: []float64{9, 9}, Collapsed: []bool{true}}}}).Panes("x", q)
	if !reflect.DeepEqual(q.Sizes(), []float64{200, 1, 150}) || q.Collapsed(0) {
		t.Errorf("mismatched restore: %v", q.Sizes())
	}
}

// Random drags, keys, collapses and sizes never give a pane a negative
// or NaN size or lay the panes out past the Panes' end.
func TestPanesRandom(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 229))
	for round := range 40 {
		n := 2 + rng.IntN(4)
		var specs []Pane
		for range n {
			specs = append(specs, Pane{Widget: box(1, 1), Size: float64(rng.IntN(300)), Min: float64(rng.IntN(120)),
				Fill: rng.IntN(3) == 0, Collapsible: rng.IntN(2) == 0, Collapsed: rng.IntN(5) == 0})
		}
		axis := Horizontal
		if round%2 == 1 {
			axis = Vertical
		}
		p := NewPanes(axis, specs...)
		w := 50 + rng.IntN(900)
		r, host := newTestRoot(t, w, w, p)
		if rng.IntN(2) == 0 {
			r.SetDirection(DirRTL)
		}
		for range 60 {
			i := rng.IntN(n - 1)
			switch rng.IntN(6) {
			case 0:
				p.snapshot()
				p.moveDivider(i, rng.Float64()*800-400, rng.IntN(2) == 0)
			case 1:
				p.ToggleCollapsed(rng.IntN(n))
			case 2:
				p.resetDivider(i)
			case 3:
				w = 10 + rng.IntN(1000)
				host.w, host.h = w, w
				r.Handle(window.ResizeEvent{Width: w, Height: w})
			case 4:
				p.handles[i].Focus()
				keys := []window.Key{window.KeyLeft, window.KeyRight, window.KeyUp, window.KeyDown, window.KeyHome, window.KeyEnd}
				press(r, keys[rng.IntN(len(keys))], 0)
			case 5:
				s := p.Sizes()
				s[rng.IntN(n)] = rng.Float64() * 500
				p.SetSizes(s)
			}
			r.Layout()
			var sum float64
			for j, st := range p.panes {
				if math.IsNaN(st.laid) || st.laid < 0 || math.IsNaN(st.want) || st.want < 0 {
					t.Fatalf("round %d: pane %d laid %v want %v", round, j, st.laid, st.want)
				}
				sum += st.laid
			}
			if sum+float64(n-1)*splitBar > max(float64(w), float64(n-1)*splitBar)+1e-6 {
				t.Fatalf("round %d: panes %v long in %d", round, sum, w)
			}
		}
	}
}

// A drag while a Fill pane is collapsed scales that pane's share into
// pixels like the others', so it expands to its share, not about 1 px.
func TestPanesDragKeepsCollapsedFillShare(t *testing.T) {
	ws := [3]*Spacer{box(1, 1), box(1, 1), box(1, 1)}
	p := NewPanes(Horizontal, Pane{Widget: ws[0], Collapsible: true}, Pane{Widget: ws[1]}, Pane{Widget: ws[2]})
	r, _ := newTestRoot(t, 600+2*splitBar, 100, p)
	r.Layout()
	p.SetCollapsed(0, true)
	r.Layout()
	if got := panesWidths(ws); got != [3]float64{0, 300, 300} {
		t.Fatalf("collapsed: %v", got)
	}
	panesDrag(r, p, 1, 20)
	if got := panesWidths(ws); got != [3]float64{0, 320, 280} {
		t.Fatalf("drag: %v", got)
	}
	// Sizes, which StateKeeper saves, are all in the same units.
	if got := p.Sizes(); !reflect.DeepEqual(got, []float64{300, 320, 280}) {
		t.Errorf("Sizes %v", got)
	}
	p.SetCollapsed(0, false)
	r.Layout()
	got := panesWidths(ws)
	for i, w := range [3]float64{200, 600.0 * 320 / 900, 600.0 * 280 / 900} {
		if math.Abs(got[i]-w) > 1e-6 {
			t.Fatalf("expanded: %v", got)
		}
	}
}

// Two key presses or access requests before the next layout both count.
func TestPanesMovesBeforeLayout(t *testing.T) {
	p, ws := panesEditor()
	r, _ := newTestRoot(t, 600, 200, p)
	r.Layout()
	p.handles[0].Focus()
	press(r, window.KeyRight, 0)
	press(r, window.KeyRight, 0)
	r.Layout()
	if got := panesWidths(ws)[0]; got != 220 {
		t.Errorf("two Right presses: %v", got)
	}
	h := p.handles[0]
	span := h.span()
	h.AccessRequest(-1, a11y.Request{Kind: a11y.DoAction, Action: a11y.Increment})
	h.AccessRequest(-1, a11y.Request{Kind: a11y.DoAction, Action: a11y.Increment})
	r.Layout()
	if got, want := panesWidths(ws)[0], 220+2*span*0.05; math.Abs(got-want) > 1e-9 {
		t.Errorf("two increments: %v, want %v", got, want)
	}
}

// A divider's value changes when its neighbour moves, though it stays
// where it is.
func TestAccessDividerValueFollows(t *testing.T) {
	values := func(r *Root) (out []float64) {
		tr := r.AccessTree("x")
		var walk func(id uint64)
		walk = func(id uint64) {
			n := tr.Nodes[id]
			if n.Role == a11y.RoleSplitPane {
				out = append(out, n.Value.Now)
			}
			for _, c := range n.Children {
				walk(c)
			}
		}
		walk(tr.Root)
		return
	}
	p := NewPanes(Horizontal, Pane{Widget: NewLabel("a")}, Pane{Widget: NewLabel("b")}, Pane{Widget: NewLabel("c")})
	r, _ := newTestRoot(t, 900, 300, p)
	r.Frame()
	before := values(r)
	p.SetSizes([]float64{p.Sizes()[0], p.Sizes()[1] + 200, p.Sizes()[2] - 200})
	r.Frame()
	if got := values(r); got[0] == before[0] {
		t.Errorf("first divider still reads %.3f", got[0])
	}

	s := NewSplitView(Horizontal, NewLabel("a"), NewLabel("b"))
	s.SetRatio(0)
	r, _ = newTestRoot(t, 900, 300, s)
	r.Frame()
	values(r)
	s.SetRatio(0.01) // MinFirst holds the divider where it was
	r.Frame()
	if got := values(r); got[0] != 0.01 {
		t.Errorf("split divider reads %v, want 0.01", got[0])
	}
}
