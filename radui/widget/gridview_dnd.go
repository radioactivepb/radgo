package widget

import (
	"math"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Drag and drop of GridView tiles: the grid as a drag source
// (OnDragStart) and as a DragTarget (OnDragOver, OnDrop). See Drag.

// gridDnd is a GridView's drag and drop state.
type gridDnd struct {
	press    int       // the tile a left press went down on, or -1
	pressAt  gfx.Point // where, in content coordinates
	deferred bool      // the press picks on release (a multiple selection)
	mods     window.Mods
	show     bool // a drop indicator is shown
	at       DropAt
	held     heldDrop
	stopAuto func()
}

// pressTile handles a left press on tile i: it picks the tile, unless
// the tile is part of a multiple selection that a drag may take along,
// in which case it picks on release, as List does.
func (g *GridView) pressTile(i int, e *PointerEvent) {
	g.dnd.press, g.dnd.deferred = -1, false
	if g.OnDragStart != nil {
		g.dnd.press = i
		g.dnd.pressAt = gfx.Point{X: e.Pos.X, Y: e.Pos.Y + g.s.off.Y}
		g.dnd.mods = e.Mods
		g.dnd.deferred = g.selected[i] && len(g.selected) > 1 && !e.Mods.Has(window.ModShift)
	}
	if !g.dnd.deferred {
		n := g.count
		g.pick(i, e.Mods, e.Mods.Has(window.ModPrimary))
		if g.count != n {
			g.dnd.press = -1 // OnSelect changed the tiles: no drag (#324)
		}
	}
}

// pressMove follows the pointer after a press on a tile, starting a
// drag once it has moved far enough.
func (g *GridView) pressMove(pos gfx.Point) {
	if math.Hypot(pos.X-g.dnd.pressAt.X, pos.Y+g.s.off.Y-g.dnd.pressAt.Y) < g.Root().slop() {
		return
	}
	i := g.dnd.press
	g.dnd.press, g.dnd.deferred = -1, false
	if i >= g.count {
		return
	}
	if !g.selected[i] {
		n := g.count
		g.pick(i, 0, false)
		if g.count != n {
			return // OnSelect changed the tiles
		}
	}
	tiles := []int{i}
	if g.selected[i] {
		tiles = g.Selected()
	}
	// Read before OnDragStart, which may remove tiles (#324).
	var label string
	var icon Icon
	if g.Text != nil {
		label = g.Text(tiles[0])
	}
	if g.Icon != nil {
		icon = g.Icon(tiles[0])
	}
	d := g.OnDragStart(tiles)
	r := g.Root()
	if d == nil || r == nil {
		return
	}
	if d.Source == nil {
		d.Source = g.self
	}
	if d.Items == nil {
		d.Items = tiles
	}
	if d.Count == 0 {
		d.Count = len(tiles)
	}
	if d.Label == "" {
		d.Label = label
	}
	if d.Icon == nil {
		d.Icon = icon
	}
	r.BeginDrag(d)
}

// pressUp ends a press on a tile: a deferred pick happens now.
func (g *GridView) pressUp() {
	if g.dnd.deferred && g.dnd.press >= 0 && g.dnd.press < g.count {
		g.pick(g.dnd.press, g.dnd.mods, g.dnd.mods.Has(window.ModPrimary))
	}
	g.dnd.press, g.dnd.deferred = -1, false
}

// gapAt returns the gap nearest content point p: the index of the tile
// it comes before, or Count for after the last.
func (g *GridView) gapAt(p gfx.Point) int {
	if g.count == 0 {
		return 0
	}
	gs := g.groups()
	gr := gs[g.groupAtY(gs, p.Y)]
	if p.Y < gr.tilesTop {
		return gr.start // above the first row, or on a section header
	}
	row := int(math.Floor((p.Y - gr.tilesTop) / (g.tileH() + g.gap())))
	if row >= gr.rows {
		return gr.end // below the section's last row, or in a collapsed one
	}
	x := p.X
	if g.rtl() {
		x = g.rect.W - x
	}
	// The number of tiles in the row whose middle the pointer is past.
	tw, gp := g.tileW(), g.gap()
	col := int(math.Floor((x-gridPad-tw/2)/(tw+gp))) + 1
	col = max(0, min(col, g.cols()))
	return min(gr.start+row*g.cols()+col, gr.end)
}

// underPinned returns the content point gapAt takes for the gap before
// the first tile shown under the pinned header r (view coordinates):
// the start of the first tile row whose tiles reach below r.
func (g *GridView) underPinned(r gfx.Rect) gfx.Point {
	y := r.Y + r.H + g.s.off.Y
	gs := g.groups()
	if len(gs) > 0 {
		gr := gs[g.groupAtY(gs, y)]
		if y >= gr.tilesTop {
			step := g.tileH() + g.gap()
			row := math.Floor((y - gr.tilesTop) / step)
			if y-gr.tilesTop-row*step >= g.tileH() {
				row++ // in the gap under a hidden row: the next row
			}
			y = gr.tilesTop + row*step
		}
	}
	x := 0.0 // the row's first tile
	if g.rtl() {
		x = g.rect.W
	}
	return gfx.Point{X: x, Y: y}
}

// dropAt returns where d dropped at pos (view coordinates) would go,
// and what it would do.
func (g *GridView) dropAt(d *Drag, pos gfx.Point) (DropAt, window.DragAction) {
	if g.OnDragOver == nil {
		return DropAt{}, window.DragNone
	}
	if h := g.dnd.held; d != nil && h.d == d {
		// Let go earlier: where it was let go, not what is at pos now.
		if !h.gone {
			if act := g.OnDragOver(d, h.at); act != window.DragNone {
				return h.at, act
			}
		}
		return DropAt{}, window.DragNone
	}
	cp := gfx.Point{X: pos.X, Y: pos.Y + g.s.off.Y}
	if s, r := g.stickyHeader(); s >= 0 && contains(r, pos) {
		// On the pinned header: the gap before the first tile shown
		// under it, not one among the tiles it hides (#328).
		cp = g.underPinned(r)
	}
	try := []DropAt{{Index: g.gapAt(cp)}}
	if i := g.TileAt(pos); i >= 0 {
		r := g.tileRect(i)
		f := (cp.X - r.X) / max(r.W, 1)
		if g.rtl() {
			f = 1 - f
		}
		gap := DropAt{Index: i}
		if f >= 0.5 {
			gap.Index = i + 1
		}
		try = []DropAt{{Index: i, On: true}, gap}
		if f < 0.25 || f > 0.75 {
			try[0], try[1] = gap, try[0]
		}
	}
	for _, a := range try {
		if act := g.OnDragOver(d, a); act != window.DragNone {
			return a, act
		}
	}
	return DropAt{}, window.DragNone
}

// DragOver shows where d would drop and returns what it would do
// (DragTarget). The grid takes drags when OnDragOver is set.
func (g *GridView) DragOver(d *Drag, pos gfx.Point) window.DragAction {
	g.dragAutoScroll(pos)
	at, act := g.dropAt(d, pos)
	if act == window.DragNone {
		g.hideDrop()
		return act
	}
	if !g.dnd.show || g.dnd.at != at {
		g.dnd.show, g.dnd.at = true, at
		g.Invalidate()
	}
	return act
}

// DragLeave hides the drop indicator (DragTarget).
func (g *GridView) DragLeave(*Drag) { g.hideDrop() }

// DragDrop drops d through OnDrop (DragTarget).
func (g *GridView) DragDrop(d *Drag, pos gfx.Point, action window.DragAction) {
	g.hideDrop()
	if at, act := g.dropAt(d, pos); act != window.DragNone && g.OnDrop != nil {
		g.OnDrop(d, at, action)
	}
}

func (g *GridView) hideDrop() {
	if g.dnd.show {
		g.dnd.show = false
		g.Invalidate()
	}
}

// paintDrop draws the drop indicator: a ring around the tile a drop
// goes onto, or an upright line in the gap before the tile it goes in
// front of (after the last tile for the end).
func (g *GridView) paintDrop(p *Painter) {
	at, show := g.dnd.held.shown(g.root, g.dnd.at, g.dnd.show)
	if !show || g.count == 0 {
		return
	}
	t := p.Theme
	if at.On && at.Index < g.count {
		r := g.tileRect(at.Index)
		r.Y -= g.s.off.Y
		p.FillRound(r, t.Radius, t.Accent.WithAlpha(40))
		p.StrokeRound(r, t.Radius, 2, t.Accent)
		return
	}
	i, after := at.Index, false
	if i >= g.count {
		i, after = g.count-1, true
	}
	r := g.tileRect(i)
	r.Y -= g.s.off.Y
	x := r.X - g.gap()/2 // before the tile
	if after != g.rtl() {
		x = r.X + r.W + g.gap()/2
	}
	p.Fill(gfx.Rect{X: x - 1, Y: r.Y, W: 2, H: r.H}, t.Accent)
	p.FillCircle(x, r.Y+2, 3, t.Accent)
}

// dragAutoScroll scrolls the grid while a drag hovers near its top or
// bottom edge.
func (g *GridView) dragAutoScroll(pos gfx.Point) {
	r := g.Root()
	if r == nil || g.dnd.stopAuto != nil || !g.dragNearEdge(pos) {
		return
	}
	last := time.Time{}
	g.dnd.stopAuto = r.Animate(func(now time.Time) bool {
		p := g.ToLocal(r.pointer)
		if r.Dragging() == nil || !g.dragNearEdge(p) || g.Root() != r {
			g.dnd.stopAuto = nil
			return false
		}
		dt := 0.016
		if !last.IsZero() {
			dt = min(now.Sub(last).Seconds(), 0.1)
		}
		last = now
		edge := g.dragEdge()
		v := (p.Y - (g.rect.H - edge)) * 12
		if p.Y < edge {
			v = -(edge - p.Y) * 12
		}
		g.s.setOffset(gfx.Point{X: g.s.off.X, Y: g.s.off.Y + v*dt})
		g.syncTiles()
		r.refreshDrag()
		return true
	})
}

func (g *GridView) dragEdge() float64 { return min(g.tileH()/2, g.rect.H/4) }

func (g *GridView) dragNearEdge(pos gfx.Point) bool {
	edge := g.dragEdge()
	return pos.X >= 0 && pos.X < g.rect.W && pos.Y >= 0 && pos.Y < g.rect.H &&
		(pos.Y < edge || pos.Y > g.rect.H-edge)
}
