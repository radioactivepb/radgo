package widget

import (
	"math"
	"slices"
	"sort"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// gridGroup is one run of tiles of a GridView laid out together: a
// section with its header, or the tiles before the first section (or
// all of them, without sections), which have none.
type gridGroup struct {
	start, end int     // tiles [start, end)
	sec        int     // the section's index, or -1 for no header
	top        float64 // the header's top, or the tiles' without one
	tilesTop   float64 // the first row's top
	rows       int     // rows shown: 0 when collapsed
}

// gridGeoKey is what the groups' layout depends on.
type gridGeoKey struct {
	cols, count, gen int
	th, gp, hh       float64
}

// SetSections groups the tiles into sections: starts holds the first
// tile of each, and section s runs from starts[s] to the next start
// (or the last tile). Each section starts on a new row under a header
// (SectionTitle, PaintSection) that stays at the top of the view while
// its tiles scroll under it, until the next header pushes it up. Tiles
// before the first start have no header. starts is copied, sorted, and
// stripped of repeats and of starts outside [0, Count); nil removes the
// sections. Sections are not collapsed after it; call it again after
// SetCount when the model's groups change. A drag over the pinned
// header drops into the gap before the first tile shown under it.
func (g *GridView) SetSections(starts []int) {
	s := slices.Clone(starts)
	slices.Sort(s)
	s = slices.Compact(s)
	s = slices.DeleteFunc(s, func(i int) bool { return i < 0 || i >= g.count })
	if len(s) == 0 {
		s = nil
	}
	g.secStarts = s
	g.secCollapsed = nil
	g.secHover, g.secPress = -1, -1
	g.secGen++
	g.s.content.H = g.contentH()
	g.Refresh()
	g.accessChanged()
}

// Sections returns the section starts SetSections kept, or nil.
func (g *GridView) Sections() []int { return slices.Clone(g.secStarts) }

// SectionOf returns the section tile i is in, or -1 for a tile before
// the first section or outside the tiles.
func (g *GridView) SectionOf(i int) int {
	if i < 0 || i >= g.count {
		return -1
	}
	return sort.SearchInts(g.secStarts, i+1) - 1
}

// SectionCollapsed reports whether section s is collapsed.
func (g *GridView) SectionCollapsed(s int) bool { return g.secCollapsed[s] }

// SetSectionCollapsed collapses section s (only its header shows) or
// expands it, without calling OnSectionToggle. It works whether or not
// Collapsible is set. A collapsed section's tiles keep their selection;
// the keyboard and the rubber band skip them.
func (g *GridView) SetSectionCollapsed(s int, collapsed bool) {
	if s < 0 || s >= len(g.secStarts) || g.secCollapsed[s] == collapsed {
		return
	}
	if g.secCollapsed == nil {
		g.secCollapsed = map[int]bool{}
	}
	if collapsed {
		g.secCollapsed[s] = true
	} else {
		delete(g.secCollapsed, s)
	}
	g.secGen++
	g.s.content.H = g.contentH()
	g.s.clampNow()
	if g.hidden(g.cursor) {
		g.cursor = g.shownFrom(g.cursor, 1)
	}
	g.syncTiles()
	g.Relayout()
	g.Invalidate()
	g.accessChanged()
}

// ScrollToSection scrolls so that section s's header is at the top of
// the view (or as near as the end of the content allows), and stops any
// scroll animation in progress.
func (g *GridView) ScrollToSection(s int) {
	if s < 0 || s >= len(g.secStarts) {
		return
	}
	for _, gr := range g.groups() {
		if gr.sec == s {
			g.s.content.H = g.contentH()
			if g.s.stopAnim != nil {
				g.s.stopAnim()
				g.s.stopAnim = nil
			}
			g.s.setOffset(gfx.Point{Y: gr.top - gridPad})
			g.s.target = g.s.off
			g.syncTiles()
			return
		}
	}
}

// TopSection returns the section shown at the top of the view: the
// one whose header is pinned there, or whose header or tiles are at the
// top edge. It returns -1 without sections, and while the top of the
// view is above the first section (over tiles that have no header). A
// short last section may never reach the top: after ScrollToSection to
// it, TopSection can report an earlier one.
//
// Experimental: new in 0.3; it may change in 0.4.
func (g *GridView) TopSection() int {
	if len(g.secStarts) == 0 {
		return -1
	}
	gs := g.groups()
	if len(gs) == 0 {
		return -1
	}
	// Half a pixel of slack: the offset ScrollToSection sets is snapped
	// to whole device pixels and may stop just short of the header.
	return gs[g.groupAtY(gs, g.s.off.Y+gridPad+0.5)].sec
}

// sectionH is a header's height.
func (g *GridView) sectionH() float64 {
	if g.SectionHeight > 0 {
		return g.SectionHeight
	}
	if t := g.Theme(); t != nil {
		return t.ControlHeight
	}
	return 32
}

// groups returns the tile groups laid out at the current width, from a
// cache.
func (g *GridView) groups() []gridGroup {
	k := gridGeoKey{cols: g.cols(), count: g.count, gen: g.secGen, th: g.tileH(), gp: g.gap(), hh: g.sectionH()}
	if g.geo != nil && k == g.geoKey {
		return g.geo
	}
	c := k.cols
	var gs []gridGroup
	if g.count > 0 {
		if len(g.secStarts) == 0 || g.secStarts[0] > 0 {
			end := g.count
			if len(g.secStarts) > 0 {
				end = g.secStarts[0]
			}
			gs = append(gs, gridGroup{start: 0, end: end, sec: -1})
		}
		for s, st := range g.secStarts {
			end := g.count
			if s+1 < len(g.secStarts) {
				end = g.secStarts[s+1]
			}
			gs = append(gs, gridGroup{start: st, end: end, sec: s})
		}
	}
	y := gridPad
	for n := range gs {
		gr := &gs[n]
		gr.top = y
		if gr.sec >= 0 {
			y += k.hh + k.gp
		}
		gr.tilesTop = y
		if gr.sec < 0 || !g.secCollapsed[gr.sec] {
			gr.rows = (gr.end - gr.start + c - 1) / c
		}
		y += float64(gr.rows) * (k.th + k.gp)
	}
	g.geo, g.geoKey, g.geoEnd = gs, k, y
	return gs
}

// groupOf returns the index of the group that holds tile i (0 <= i <
// count).
func (g *GridView) groupOf(gs []gridGroup, i int) int {
	return sort.Search(len(gs), func(n int) bool { return gs[n].end > i })
}

// groupAtY returns the index of the group whose band holds content y:
// the last one that starts at or above it (0 above the first).
func (g *GridView) groupAtY(gs []gridGroup, y float64) int {
	return max(0, sort.Search(len(gs), func(n int) bool { return gs[n].top > y })-1)
}

// hidden reports whether tile i is in a collapsed section.
func (g *GridView) hidden(i int) bool {
	if len(g.secCollapsed) == 0 {
		return false
	}
	return g.secCollapsed[g.SectionOf(i)]
}

// shownFrom returns the first tile from i in direction dir (1 or -1)
// that is not hidden, else the first one the other way, else i.
func (g *GridView) shownFrom(i, dir int) int {
	for _, d := range [2]int{dir, -dir} {
		for k := i; k >= 0 && k < g.count; {
			if !g.hidden(k) {
				return k
			}
			// Skip the rest of the collapsed section at once.
			s := g.SectionOf(k)
			if d > 0 {
				k = g.count
				if s+1 < len(g.secStarts) {
					k = g.secStarts[s+1]
				}
			} else {
				k = g.secStarts[s] - 1
			}
		}
	}
	return max(0, min(i, g.count-1))
}

// verticalFrom returns the tile n rows below (n > 0) or above tile i,
// in the same column where the row has one (else the row's last tile),
// passing headers and collapsed sections, and stopping at the first or
// last row.
func (g *GridView) verticalFrom(i, n int) int {
	gs := g.groups()
	if len(gs) == 0 {
		return i
	}
	c := g.cols()
	k := g.groupOf(gs, i)
	gr := gs[k]
	row, col := (i-gr.start)/c, (i-gr.start)%c
	if gr.rows == 0 { // a hidden cursor: start from the header
		row = -1
		if n < 0 {
			row = 0
		}
	}
	for ; n != 0; n -= sign(n) {
		row += sign(n)
		for row < 0 || row >= gs[k].rows {
			if n > 0 {
				if k+1 >= len(gs) {
					row = gs[k].rows - 1
					n = sign(n) // stop at the last row
					break
				}
				k, row = k+1, 0
			} else {
				if k == 0 {
					row = 0
					n = sign(n)
					break
				}
				k--
				row = gs[k].rows - 1
			}
		}
		if row < 0 { // only collapsed groups that way
			return i
		}
	}
	gr = gs[k]
	return min(gr.start+row*c+col, gr.end-1)
}

// stepTile returns the next shown tile after i in direction d (1 or
// -1), passing collapsed sections, or i at the end.
func (g *GridView) stepTile(i, d int) int {
	j := i + d
	if j < 0 || j >= g.count {
		return i
	}
	if k := g.shownFrom(j, d); (k-i)*d > 0 {
		return k
	}
	return i
}

func sign(n int) int {
	if n < 0 {
		return -1
	}
	return 1
}

// stickyHeader returns the section whose header is pinned to the top
// of the view and its rectangle in view coordinates, or -1 when no
// header is pinned (the top of the view is above the first header, or
// at a header's own place).
func (g *GridView) stickyHeader() (s int, r gfx.Rect) {
	if len(g.secStarts) == 0 {
		return -1, r
	}
	gs := g.groups()
	if len(gs) == 0 {
		return -1, r
	}
	y := g.s.off.Y + gridPad
	k := g.groupAtY(gs, y)
	gr := gs[k]
	if gr.sec < 0 || gr.top >= y {
		return -1, r
	}
	hh := g.sectionH()
	top := 0.0
	if k+1 < len(gs) {
		// The next header pushes this one up.
		top = min(0, gs[k+1].top-g.s.off.Y-gridPad-hh-g.gap())
	}
	return gr.sec, gfx.Rect{X: 0, Y: top + gridPad, W: g.rect.W, H: hh}
}

// headerRect returns section group gr's header in content coordinates.
func (g *GridView) headerRect(gr gridGroup) gfx.Rect {
	return gfx.Rect{X: 0, Y: gr.top, W: g.rect.W, H: g.sectionH()}
}

// headerAt returns the section whose header is at p (view
// coordinates), the pinned one first, or -1.
func (g *GridView) headerAt(p gfx.Point) int {
	if len(g.secStarts) == 0 || p.Y < 0 || p.Y >= g.rect.H {
		return -1
	}
	if s, r := g.stickyHeader(); s >= 0 && contains(r, p) {
		return s
	}
	gs := g.groups()
	if len(gs) == 0 {
		return -1
	}
	y := p.Y + g.s.off.Y
	gr := gs[g.groupAtY(gs, y)]
	if gr.sec >= 0 && y >= gr.top && y < gr.top+g.sectionH() {
		return gr.sec
	}
	return -1
}

// paintHeaders draws the headers in view, the pinned one over the
// tiles, in view coordinates. Called from PaintOver, after the tile
// widgets, so the pinned header covers them.
func (g *GridView) paintHeaders(p *Painter) {
	if len(g.secStarts) == 0 {
		return
	}
	gs := g.groups()
	if len(gs) == 0 {
		return
	}
	p.Save()
	p.Clip(g.Bounds().Inset(1))
	defer p.Restore()
	pin, pr := g.stickyHeader()
	y0, y1 := g.s.off.Y, g.s.off.Y+g.rect.H
	for k := g.groupAtY(gs, y0); k < len(gs) && gs[k].top < y1; k++ {
		gr := gs[k]
		if gr.sec < 0 || gr.sec == pin {
			continue
		}
		r := g.headerRect(gr)
		r.Y -= g.s.off.Y
		g.paintHeader(p, gr.sec, r, false)
	}
	if pin >= 0 {
		// Cover the padding above it too, so no tile shows there.
		p.Fill(gfx.Rect{X: pr.X, Y: pr.Y - gridPad, W: pr.W, H: gridPad}, p.Theme.Field)
		g.paintHeader(p, pin, pr, true)
	}
}

// paintHeader draws section s's header in r (view coordinates).
func (g *GridView) paintHeader(p *Painter, s int, r gfx.Rect, pinned bool) {
	t := p.Theme
	collapsed := g.secCollapsed[s]
	p.Fill(r, t.Field) // tiles scroll under a pinned header
	if pinned {
		p.Fill(gfx.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}, t.Border)
	}
	if s == g.secHover && g.Collapsible {
		p.Fill(r, t.Hover)
	}
	if g.PaintSection != nil {
		p.Save()
		p.Clip(r)
		g.PaintSection(p, s, r, collapsed)
		p.Restore()
		return
	}
	pad := gridPad + t.Padding/2
	x0, x1 := r.X+pad, r.X+r.W-g.endPad()
	rtl := g.rtl()
	if g.Collapsible {
		cs := r.H * 0.3
		dir := 1 // down: expanded
		if collapsed {
			dir = 0 // toward the end edge, as Tree's
			if rtl {
				dir = 2
			}
		}
		cx := x0 + cs/2
		if rtl {
			cx = x1 - cs/2
		}
		p.Chevron(cx, r.Y+r.H/2, cs, dir, 1.5, t.TextMuted)
		if rtl {
			x1 -= cs + t.Padding/2
		} else {
			x0 += cs + t.Padding/2
		}
	}
	if g.SectionTitle == nil {
		return
	}
	face := t.Font(TypeSmall)
	if f := t.Face(Bold, face.Size); f != nil {
		face = f
	}
	align := text.AlignLeft
	if rtl {
		align = text.AlignRight
	}
	lay := face.Layout(g.SectionTitle(s), text.Options{MaxWidth: max(1, x1-x0), Truncate: true, Align: align})
	p.DrawLayout(lay, x0, r.Y+(r.H-lay.Height)/2, t.TextMuted)
}

// sectionPointer handles the pointer over headers: hover, and a left
// click that toggles a Collapsible section. It reports whether it used
// the event.
func (g *GridView) sectionPointer(e *PointerEvent) bool {
	if len(g.secStarts) == 0 {
		return false
	}
	s := g.headerAt(e.Pos)
	switch e.Kind {
	case PointerMove, PointerEnter:
		if s != g.secHover {
			g.secHover = s
			g.Invalidate()
		}
		return s >= 0 && !g.bandPress
	case PointerLeave:
		if g.secHover >= 0 {
			g.secHover = -1
			g.Invalidate()
		}
	case PointerDown:
		if s < 0 {
			return false
		}
		if e.Button == window.ButtonLeft {
			g.secPress = s
		}
		return e.Button == window.ButtonLeft
	case PointerUp:
		p := g.secPress
		g.secPress = -1
		if p >= 0 && p == s && g.Collapsible {
			g.toggleSection(s)
		}
		return p >= 0
	case PointerCancel:
		g.secPress = -1
	}
	return false
}

// toggleSection collapses or expands section s for the user, keeping
// its header where it was on screen, and calls OnSectionToggle.
func (g *GridView) toggleSection(s int) {
	var before float64
	for _, gr := range g.groups() {
		if gr.sec == s {
			before = gr.top
		}
	}
	pin, _ := g.stickyHeader()
	c := !g.secCollapsed[s]
	g.SetSectionCollapsed(s, c)
	if pin == s {
		// Its pinned header was clicked: bring the header itself to
		// the top, where it was shown.
		g.s.setOffset(gfx.Point{Y: before - gridPad})
		g.syncTiles()
	}
	if g.OnSectionToggle != nil {
		g.OnSectionToggle(s, c)
	}
}

// accessSections adds the headers in view to the accessibility tree as
// headings, keyed after the tiles; a Collapsible one is expandable.
func (g *GridView) accessSections(c *AccessContext) {
	if len(g.secStarts) == 0 {
		return
	}
	gs := g.groups()
	pin, pr := g.stickyHeader()
	y0, y1 := g.s.off.Y, g.s.off.Y+g.rect.H
	for k := g.groupAtY(gs, y0); k < len(gs) && gs[k].top < y1; k++ {
		gr := gs[k]
		if gr.sec < 0 {
			continue
		}
		r := g.headerRect(gr)
		r.Y -= g.s.off.Y
		if gr.sec == pin {
			r = pr
		}
		n := c.Virtual(g.count+gr.sec, r)
		n.Role = a11y.RoleHeading
		n.Level = 2
		if g.SectionTitle != nil {
			n.Name = g.SectionTitle(gr.sec)
		}
		if g.Collapsible {
			n.States |= a11y.Expandable
			if !g.secCollapsed[gr.sec] {
				n.States |= a11y.Expanded
			}
			n.Actions = []a11y.Action{a11y.Click}
		}
	}
}

// sectionRequest carries out an assistive technology click on header
// key (count + section): it toggles a Collapsible section.
func (g *GridView) sectionRequest(key int, r a11y.Request) bool {
	s := key - g.count
	if s < 0 || s >= len(g.secStarts) || !g.Collapsible {
		return false
	}
	if r.Kind == a11y.DoAction && r.Action == a11y.Click {
		g.toggleSection(s)
		return true
	}
	return false
}

// gridRowsIn returns the rows of group gr that y0..y1 (content) touch.
func gridRowsIn(gr gridGroup, y0, y1, step float64) (r0, r1 int) {
	r0 = max(0, int(math.Floor((y0-gr.tilesTop)/step)))
	r1 = min(gr.rows-1, int(math.Floor((y1-gr.tilesTop)/step)))
	return
}
