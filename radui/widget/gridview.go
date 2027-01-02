package widget

import (
	"maps"
	"math"
	"slices"
	"sort"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// TileState describes a GridView tile for painting.
type TileState struct {
	// Selected and Hovered say whether the tile is selected and under
	// the pointer.
	Selected bool
	Hovered  bool
	Cursor   bool // the keyboard cursor is on it and the grid has focus
}

// Default GridView geometry, in logical pixels.
const (
	gridTileSide = 96.0 // TileWidth and TileHeight when 0
	gridPad      = 4.0  // space around the tiles, inside the frame
	gridBandSlop = 4.0  // pointer travel before a press on empty space draws a band
)

// GridView is a virtualized, scrolling grid of equal-size tiles that
// wrap into as many columns as fit its width, as in a file manager's
// icon view, a photo gallery, an album grid or an emoji picker: only
// the tiles on screen are painted or built, so it handles millions of
// tiles. Tiles show Icon(i) over Text(i) by default; set PaintTile to
// draw them yourself, or Tile to use widgets (built only for visible
// tiles and recycled), such as an AsyncImage for a thumbnail.
//
// Selection works as in List: a click selects a tile, Shift extends a
// multiple selection from the anchor and Ctrl (Command) toggles a tile;
// with Multi, pressing on empty space and dragging draws a rubber band
// that selects the tiles it touches (with Ctrl or Shift held it adds
// to, or with Ctrl toggles against, the selection there was). A click
// on empty space clears the selection. A double click or Enter
// activates the cursor tile (OnActivate).
//
// Keyboard: Left and Right move the cursor to the previous and next
// tile, wrapping from row to row; Up and Down move it by a row; Page
// Up/Down by a screen of rows, in the same column, stopping at the
// first or last row (so Page Down near the end goes to the last row,
// not to the last tile as End does); Home and End to the first and
// last tile. Shift extends a multiple selection, Ctrl (Command) with an
// arrow moves the cursor without selecting, Ctrl (Command) + Space
// toggles the cursor tile and Ctrl (Command) + A selects every tile.
// Typing letters moves the selection to the next tile whose label
// (Text) starts with them (type-ahead, as in List; NoTypeAhead turns
// it off). Keys with Alt are left to the application's shortcuts, except
// that on macOS Option+Up and Option+Down go to the first and the last
// tile.
//
// With OnRename set, F2 or a slow second click on the selected tile
// renames it in place; see BeginEdit.
//
// With OnDragStart set, tiles can be dragged to other widgets and out
// to other applications; OnDragOver and OnDrop make the grid a drop
// target, between tiles or onto one (see Drag).
//
// Base.ContextMenu works on tiles: a right click on an unselected tile
// selects it first, and a right click on empty space clears the
// selection, so the menu can act on Selected.
//
// SetSections groups the tiles under headers, as a photo manager groups
// photos by month: each section starts a new row, its header stays at
// the top while its tiles scroll under it, and ScrollToSection jumps
// to one. With Collapsible set a click on a header collapses or expands
// its section (OnSectionToggle).
//
// In a right-to-left layout (Base.Direction) the first tile is at the
// top right, the rows fill towards the left, Left and Right follow what
// is on screen, and the scroll bar is at the left. Icons are not
// flipped. A PaintTile callback can ask Painter.Direction.
//
// Make one with NewGridView; the zero GridView is not usable.
type GridView struct {
	Base
	s     scrollState
	count int

	// TileWidth and TileHeight are each tile's size in logical pixels;
	// 0 means 96.
	TileWidth, TileHeight float64
	// Spacing is the gap between tiles, in logical pixels. NewGridView
	// sets 4.
	Spacing float64
	// Text returns tile i's label for the default painter and for
	// assistive technology; nil leaves the tiles unlabeled.
	Text func(i int) string
	// Icon, if set, returns the icon the default painter draws above
	// tile i's label (nil for none).
	Icon func(i int) Icon
	// PaintTile, if set, draws tile i inside r (grid content
	// coordinates), over the selection and hover background.
	PaintTile func(p *Painter, i int, r gfx.Rect, st TileState)
	// Tile, if set, returns the widget for tile i. reuse is a widget
	// made earlier for another tile (or nil): update and return it to
	// recycle. The tile that holds the keyboard focus is never passed
	// as reuse.
	Tile func(i int, reuse Widget) Widget
	// Multi allows selecting several tiles.
	Multi bool
	// OnSelect is called when the user changes the selection;
	// OnActivate on a double click or Enter.
	OnSelect   func()
	OnActivate func(i int)
	// OnDragStart, if set, lets the user drag tiles to other widgets and
	// applications (see Drag): dragging a selected tile drags the
	// selection, another tile drags that tile alone. It gets the tiles,
	// in order, and returns the drag to start, or nil to refuse; the
	// grid fills in Source, Items (the tiles), Count, Label and Icon
	// where they are unset. A press on a tile of a multiple selection
	// then picks only on release, so the whole selection can be dragged.
	OnDragStart func(tiles []int) *Drag
	// OnDragOver, if set, makes the grid a drop target: it returns what
	// dropping d at at would do (window.DragMove or DragCopy), or
	// DragNone to refuse. The grid asks for a drop onto the tile under
	// the pointer, or into the gap before or after it, whichever the
	// pointer is closer to first, then the other; over empty space, for
	// the nearest gap. OnDrop does the drop.
	OnDragOver func(d *Drag, at DropAt) window.DragAction
	OnDrop     func(d *Drag, at DropAt, action window.DragAction)
	// OnRename is called when an inline rename (BeginEdit) is committed
	// with a new label for tile i; the application renames its item and
	// calls Refresh, or leaves it as it was to reject the name. Setting
	// it turns on F2 and slow-click rename.
	OnRename func(i int, text string)
	// NoTypeAhead turns off type-ahead: letters typed in the grid then
	// do not move the selection.
	NoTypeAhead bool
	// ClickActivates makes a left click or a tap on a tile activate it
	// (OnActivate) when the button is let go over the same tile, as in a
	// picker or a launcher. The press moves the keyboard cursor to the
	// tile and leaves the selection as it was; it starts no drag and no
	// rubber band. Each click activates once, so a double click
	// activates twice. An assistive technology's click on a tile
	// activates it the same way. Keys work as without it.
	ClickActivates bool
	// OnHover, if set, is called when the tile under the pointer
	// changes, with the new tile, or -1 when the pointer leaves the
	// tiles.
	OnHover func(i int)
	// OnCursor, if set, is called after the user moves the keyboard
	// cursor to tile i: with the keys, a click or a rubber band.
	// Select, SetCount and other calls from the program do not call it.
	OnCursor func(i int)
	// OnScroll, if set, is called with the new offset whenever the view
	// scrolls, by the user or by the program (ScrollToTile,
	// ScrollToSection), as ScrollView.OnScroll is.
	OnScroll func(offset gfx.Point)

	// SectionTitle returns section s's header text for the default
	// header and for assistive technology (see SetSections).
	SectionTitle func(s int) string
	// PaintSection, if set, draws section s's header inside r (view
	// coordinates) in place of the default title and chevron, over an
	// opaque background the grid fills first.
	PaintSection func(p *Painter, s int, r gfx.Rect, collapsed bool)
	// SectionHeight is a header's height in logical pixels; 0 means
	// the theme's control height.
	SectionHeight float64
	// Collapsible lets the user collapse and expand a section by
	// clicking its header (or by an assistive technology's click).
	Collapsible bool
	// OnSectionToggle is called after the user collapses (collapsed
	// true) or expands section s. SetSectionCollapsed does not call it.
	OnSectionToggle func(s int, collapsed bool)

	// sections (gridsections.go)
	secStarts          []int
	secCollapsed       map[int]bool
	secHover, secPress int
	secGen             int
	geo                []gridGroup
	geoKey             gridGeoKey
	geoEnd             float64

	placeholder Widget // shown while there are no tiles (SetPlaceholder)

	selected  map[int]bool
	cursor    int
	clickTile int       // the tile a ClickActivates press is on, or -1
	clickLost int       // how many tiles SetCount took away on balance since a press
	pointerIn bool      // the pointer is over the grid
	pointerAt gfx.Point // where, in the grid's coordinates
	anchor    int
	hover     int
	tiles     map[int]Widget // visible tile widgets
	spare     []Widget
	textCache map[int]*text.Layout
	cacheRTL  bool
	cacheFace *text.Face
	cacheW    float64

	// rubber band
	bandPress  bool         // a left press on empty space is held
	band       bool         // the band is shown (the pointer moved far enough)
	bandFrom   gfx.Point    // where the press was, in content coordinates
	bandTo     gfx.Point    // where the pointer is, in view coordinates
	bandBase   map[int]bool // the selection the band adds to
	bandUndo   map[int]bool // the selection before the press, for a cancel
	bandIn     map[int]bool // the tiles the band touched at its last move
	bandToggle bool         // the band toggles against bandBase (Ctrl)
	stopAuto   func()

	dnd    gridDnd  // drag and drop (gridview_dnd.go)
	rename listEdit // inline rename and type-ahead (listedit.go)
}

// NewGridView returns a grid of n tiles labeled by label.
func NewGridView(n int, label func(i int) string) *GridView {
	g := &GridView{count: max(0, n), Text: label, Spacing: 4, selected: map[int]bool{}, hover: -1, clickTile: -1, tiles: map[int]Widget{}, secHover: -1, secPress: -1}
	g.dnd.press = -1
	g.rename.slowRow = -1
	g.s.owner = &g.Base
	g.s.area = g.scrollArea
	g.s.pinned = func() gfx.Rect { _, r := g.stickyHeader(); return r }
	g.s.v = true
	g.s.onScroll = func() {
		g.syncTiles()
		if g.pointerIn && !g.bandPress && !(g.pressed && g.dnd.press >= 0) {
			// The tiles moved under a still pointer.
			g.setHover(g.TileAt(g.pointerAt))
		}
		if g.OnScroll != nil {
			g.OnScroll(g.s.off)
		}
	}
	g.SetFocusable(true)
	g.SetClip(true)
	return g
}

// Count returns the number of tiles set by NewGridView or SetCount.
func (g *GridView) Count() int { return g.count }

// SetCount changes the number of tiles (the model changed). Selections
// past the end are dropped, without calling OnSelect, a rubber band
// being drawn ends, and visible tiles are rebuilt.
func (g *GridView) SetCount(n int) {
	g.endBand(false)
	if n = max(0, n); n != g.count {
		g.dnd.held.forget(g.count, n, len(g.secStarts) == 0)
	}
	g.clickLost += g.count - n
	g.count = n
	for i := range g.selected {
		if i >= g.count {
			delete(g.selected, i)
		}
	}
	g.cursor = min(g.cursor, max(0, g.count-1))
	g.anchor = min(g.anchor, max(0, g.count-1))
	if g.hover >= g.count {
		g.setHover(-1)
	}
	if g.clickTile >= g.count {
		g.clickTile = -1
	}
	if k := len(g.secStarts); k > 0 && g.secStarts[k-1] >= g.count {
		// Sections whose first tile is gone go, with their state.
		g.secStarts = g.secStarts[:sort.SearchInts(g.secStarts, g.count)]
		for s := range g.secCollapsed {
			if s >= len(g.secStarts) {
				delete(g.secCollapsed, s)
			}
		}
		if len(g.secStarts) == 0 {
			g.secStarts = nil
		}
	}
	g.secGen++
	if g.rename.field != nil && g.rename.row >= g.count {
		g.EndEdit(false) // its tile is gone
	}
	// Keep the scroll content in step so ScrollToTile before the next
	// layout reveals against the new height.
	g.s.content.H = g.contentH()
	g.Refresh()
}

// Refresh redraws tiles and rebuilds tile widgets after the data
// changed.
func (g *GridView) Refresh() {
	g.textCache = nil
	for i, w := range g.tiles {
		delete(g.tiles, i)
		if i < g.count {
			g.root.heir(w, g.self)
		}
		g.spare = append(g.spare, w)
	}
	g.Relayout()
	g.Invalidate()
}

// Selected returns the selected tiles in order.
func (g *GridView) Selected() []int {
	out := make([]int, 0, len(g.selected))
	for i := range g.selected {
		out = append(out, i)
	}
	sort.Ints(out)
	return out
}

// SelectedIndex returns the first selected tile, or -1.
func (g *GridView) SelectedIndex() int {
	first := -1
	for i := range g.selected {
		if first < 0 || i < first {
			first = i
		}
	}
	return first
}

// CursorTile returns the tile the keyboard cursor is on, or -1 when
// there are no tiles. The cursor is where Enter activates and the
// arrows move from; it is drawn while the grid has the focus.
func (g *GridView) CursorTile() int {
	if g.count == 0 {
		return -1
	}
	return g.cursor
}

// setHover sets the hovered tile, calling OnHover when it changes.
func (g *GridView) setHover(i int) {
	if i == g.hover {
		return
	}
	g.hover = i
	g.Invalidate()
	if g.OnHover != nil {
		g.OnHover(i)
	}
}

// cursorMoved calls OnCursor when the user moved the cursor from old.
func (g *GridView) cursorMoved(old int) {
	if g.cursor != old && g.OnCursor != nil && g.cursor < g.count {
		g.OnCursor(g.cursor)
	}
}

// IsSelected reports whether tile i is selected.
func (g *GridView) IsSelected(i int) bool { return g.selected[i] }

// Select selects only tile i and moves the cursor there, scrolling it
// into view, without calling OnSelect. An i outside the tiles (-1,
// say) clears the selection.
func (g *GridView) Select(i int) {
	clear(g.selected)
	if i >= 0 && i < g.count {
		g.selected[i] = true
		g.cursor, g.anchor = i, i
		g.ScrollToTile(i)
	}
	g.Invalidate()
}

// SetSelected selects the given tiles (only the first of them without
// Multi), without calling OnSelect, as List.SetSelected does for rows:
// numbers outside the tiles are passed over, and the cursor and the
// anchor of a Shift range move to the first of the tiles, which is
// scrolled into view. An empty list clears the selection. It is for
// keeping a selection of several tiles when the application sorts or
// reloads them.
func (g *GridView) SetSelected(tiles []int) {
	clear(g.selected)
	first := -1
	for _, i := range tiles {
		if i < 0 || i >= g.count {
			continue
		}
		g.selected[i] = true
		if first < 0 {
			first = i
		}
		if !g.Multi {
			break
		}
	}
	if first >= 0 {
		g.cursor, g.anchor = first, first
		g.ScrollToTile(first)
	}
	g.Invalidate()
}

// ScrollToTile scrolls the least distance that shows tile i's row
// completely, and stops any scroll animation in progress. It does not
// select the tile.
func (g *GridView) ScrollToTile(i int) {
	if i < 0 || i >= g.count {
		return
	}
	y := g.tileRect(i).Y
	above := gridPad
	if len(g.secStarts) > 0 {
		above += g.sectionH() + g.gap() // clear of a pinned header
	}
	g.s.reveal(gfx.Rect{Y: max(0, y-above), W: 1, H: g.tileH() + gridPad + above})
	g.syncTiles()
}

// TileAt returns the tile under p (in the grid's coordinates, as a
// PointerEvent's Pos), or -1 for empty space and the gaps between
// tiles.
func (g *GridView) TileAt(p gfx.Point) int {
	if p.X < 0 || p.Y < 0 || p.X >= g.rect.W || p.Y >= g.rect.H || g.headerAt(p) >= 0 {
		return -1
	}
	return g.tileAtContent(gfx.Point{X: p.X, Y: p.Y + g.s.off.Y})
}

// SetPlaceholder sets a widget shown over the whole grid while it has
// no tiles (Count is 0), such as an EmptyState; nil shows nothing. It
// is a child of the grid only while shown.
func (g *GridView) SetPlaceholder(w Widget) {
	if w == g.placeholder {
		return
	}
	if old := g.placeholder; old != nil && containsWidget(g.children, old) {
		g.leavePlaceholder()
		g.Remove(old)
	}
	g.placeholder = w
	g.Relayout()
	g.Invalidate()
}

// Placeholder returns the widget SetPlaceholder set, or nil.
func (g *GridView) Placeholder() Widget { return g.placeholder }

// leavePlaceholder moves the focus from the placeholder to the grid
// when tiles replace it.
func (g *GridView) leavePlaceholder() {
	ph, r, me := g.placeholder, g.root, g.self
	if ph != nil && r != nil && me != nil && containsWidget(g.children, ph) && r.focusWithin(ph) && canFocus(me, r) {
		r.setFocusReveal(me, false)
	}
}

// Geometry. Tiles are laid out in logical columns from the start edge
// (the left, or the right in a right-to-left layout); the end edge
// keeps room for the scroll bar so the column count does not change
// when it shows. Positions are in content coordinates: y grows down
// the whole grid, x is physical.

func (g *GridView) tileW() float64 {
	if g.TileWidth > 0 {
		return g.TileWidth
	}
	return gridTileSide
}

func (g *GridView) tileH() float64 {
	if g.TileHeight > 0 {
		return g.TileHeight
	}
	return gridTileSide
}

func (g *GridView) gap() float64 { return max(0, g.Spacing) }

// endPad is the space kept at the end edge: the padding and the scroll
// bar's strip.
func (*GridView) endPad() float64 { return gridPad + barWide + barGap }

// cols returns the number of columns at the current width, at least 1.
func (g *GridView) cols() int {
	w := g.rect.W - gridPad - g.endPad() + g.gap()
	return max(1, int(math.Floor(w/(g.tileW()+g.gap()))))
}

func (g *GridView) contentH() float64 {
	gs := g.groups()
	if len(gs) == 0 {
		return 0
	}
	return g.geoEnd - g.gap() + gridPad
}

// tileRect returns tile i's rectangle in content coordinates.
func (g *GridView) tileRect(i int) gfx.Rect {
	c := g.cols()
	tw, th, gp := g.tileW(), g.tileH(), g.gap()
	y := gridPad
	if gs := g.groups(); len(gs) > 0 {
		gr := gs[g.groupOf(gs, min(max(i, 0), g.count-1))]
		i -= gr.start
		y = gr.tilesTop
	}
	row, col := i/c, i%c
	x := gridPad + float64(col)*(tw+gp)
	if g.rtl() {
		x = g.rect.W - x - tw
	}
	return gfx.Rect{X: x, Y: y + float64(row)*(th+gp), W: tw, H: th}
}

// tileAtContent returns the tile at content point p, or -1.
func (g *GridView) tileAtContent(p gfx.Point) int {
	gs := g.groups()
	if len(gs) == 0 {
		return -1
	}
	tw, th, gp := g.tileW(), g.tileH(), g.gap()
	gr := gs[g.groupAtY(gs, p.Y)]
	if p.Y < gr.tilesTop {
		return -1
	}
	row := int(math.Floor((p.Y - gr.tilesTop) / (th + gp)))
	if row >= gr.rows || p.Y-gr.tilesTop-float64(row)*(th+gp) >= th {
		return -1
	}
	x := p.X
	if g.rtl() {
		x = g.rect.W - x
	}
	x -= gridPad
	if x < 0 {
		return -1
	}
	col := int(math.Floor(x / (tw + gp)))
	if col >= g.cols() || x-float64(col)*(tw+gp) >= tw {
		return -1
	}
	i := gr.start + row*g.cols() + col
	if i >= gr.end {
		return -1
	}
	return i
}

// shownTiles returns the tiles on screen, in order: those of the rows
// the view touches, in sections that are not collapsed.
func (g *GridView) shownTiles() []int {
	return g.tilesIn(g.s.off.Y, g.s.off.Y+g.rect.H)
}

// visible returns the span of the tiles on screen, first to last
// (exclusive).
func (g *GridView) visible() (first, last int) {
	s := g.shownTiles()
	if len(s) == 0 {
		return 0, 0
	}
	return s[0], s[len(s)-1] + 1
}

// tilesIn returns the shown tiles of the rows that content heights y0
// to y1 touch, in order.
func (g *GridView) tilesIn(y0, y1 float64) []int {
	gs := g.groups()
	if len(gs) == 0 {
		return nil
	}
	c := g.cols()
	step := g.tileH() + g.gap()
	var out []int
	for k := g.groupAtY(gs, y0); k < len(gs) && gs[k].top <= y1; k++ {
		gr := gs[k]
		r0, r1 := gridRowsIn(gr, y0, y1, step)
		for i := gr.start + r0*c; i < min(gr.end, gr.start+(r1+1)*c); i++ {
			out = append(out, i)
		}
	}
	return out
}

// pageRows is how many rows Page Up and Page Down move.
func (g *GridView) pageRows() int {
	return max(1, int(g.rect.H/(g.tileH()+g.gap()))-1)
}

// Measure returns the size the GridView wants within c (Widget): three
// columns and three rows of tiles.
func (g *GridView) Measure(c Constraints) Size {
	w := gridPad + g.endPad() + 3*g.tileW() + 2*g.gap()
	h := 2*gridPad + 3*g.tileH() + 2*g.gap()
	return c.Clamp(Size{max(c.MinW, w), min(max(c.MinH, h), c.MaxH)})
}

// Arrange places the GridView's children in its bounds (Widget).
func (g *GridView) Arrange() {
	g.s.view = g.Size()
	g.s.content = Size{g.rect.W, g.contentH()}
	g.s.clampNow()
	g.syncTiles()
	g.rename.place(g)
}

// ChildOffset returns the offset, in logical pixels, that moves the
// tile widgets with the scroll position (Widget).
func (g *GridView) ChildOffset() gfx.Point { return gfx.Point{X: 0, Y: -g.s.off.Y} }

// takeSpare returns a spare tile widget for Tile to rebind, or nil; never
// the one that holds the keyboard focus (see List.takeSpare).
func (g *GridView) takeSpare() Widget {
	for k := len(g.spare) - 1; k >= 0; k-- {
		w := g.spare[k]
		if g.root.focusWithin(w) {
			continue
		}
		g.spare = append(g.spare[:k], g.spare[k+1:]...)
		return w
	}
	return nil
}

// syncTiles builds, recycles and places tile widgets for the visible
// tiles, with the focus rules of List.syncRows.
func (g *GridView) syncTiles() {
	if g.Tile == nil && g.placeholder == nil && len(g.children) == 0 {
		return
	}
	r := g.root
	r.hold()
	defer r.release()
	shown := g.shownTiles()
	focusTile := -1
	for i, w := range g.tiles {
		if _, in := slices.BinarySearch(shown, i); !in {
			if r != nil && r.focusWithin(w) {
				focusTile = i
			}
			delete(g.tiles, i)
			r.heir(w, g.self)
			g.spare = append(g.spare, w)
		}
	}
	kids := make([]Widget, 0, len(shown)+1)
	for _, i := range shown {
		if g.Tile == nil {
			break
		}
		w, ok := g.tiles[i]
		if !ok {
			w = g.Tile(i, g.takeSpare())
			g.tiles[i] = w
		}
		kids = append(kids, w)
	}
	g.setTileKids(kids, focusTile)
	for _, i := range shown {
		if g.Tile == nil {
			break
		}
		w := g.tiles[i]
		w.WidgetBase().SetRect(g.tileRect(i))
		arrangeTree(w)
	}
}

// setTileKids makes kids the grid's children, adding the placeholder
// while there are no tiles. focusTile is a tile that held the focus and
// has left the view, or -1: the grid takes the focus and its cursor
// goes there, as in List.
func (g *GridView) setTileKids(kids []Widget, focusTile int) {
	r := g.root
	ph := g.placeholder
	if g.count > 0 {
		ph = nil
	}
	if ph != nil {
		kids = append(kids, ph)
	} else {
		g.leavePlaceholder()
	}
	if f := g.rename.field; f != nil {
		kids = append(kids, f) // the rename editor stays a child
	}
	if me := g.self; focusTile >= 0 && me != nil && canFocus(me, r) {
		g.cursor, g.anchor = focusTile, focusTile
		r.setFocusReveal(me, false)
	}
	changed := len(kids) != len(g.children)
	for k := 0; !changed && k < len(kids); k++ {
		changed = kids[k] != g.children[k]
	}
	if changed {
		for _, c := range g.children {
			if !containsWidget(kids, c) {
				g.detachChild(c)
			}
		}
		old := g.children
		g.children = kids
		g.accessChanged()
		for _, c := range kids {
			if !containsWidget(old, c) {
				g.attachChild(c)
			}
		}
	}
	if ph != nil {
		ph.WidgetBase().SetRect(gfx.Rect{Y: g.s.off.Y, W: g.rect.W, H: g.rect.H})
		arrangeTree(ph)
	}
}

// Paint draws the GridView (Widget).
func (g *GridView) Paint(p *Painter) {
	t := p.Theme
	focused := g.focused && g.Root().WindowFocused()
	p.FillRound(g.Bounds(), t.Radius, t.Field)
	p.Save()
	p.Clip(g.Bounds().Inset(1))
	p.Translate(0, -g.s.off.Y)
	defer p.Restore()
	view := p.view()
	for _, i := range g.shownTiles() {
		r := g.tileRect(i)
		if !touches(view, r, overflowMargin) {
			continue
		}
		st := TileState{Selected: g.selected[i], Hovered: i == g.hover, Cursor: focused && i == g.cursor}
		switch {
		case st.Selected && focused:
			p.FillRound(r, t.Radius, t.Selection)
		case st.Selected:
			p.FillRound(r, t.Radius, Mix(t.Selection, t.Field, 0.45))
		case st.Hovered:
			p.FillRound(r, t.Radius, t.Hover)
		}
		if st.Cursor && g.Multi {
			p.StrokeRound(r.Inset(0.5), t.Radius, 1, t.Accent.WithAlpha(150))
		}
		switch {
		case g.PaintTile != nil:
			p.Save()
			g.PaintTile(p, i, r, st)
			p.Restore()
		case g.Tile == nil:
			g.paintDefault(p, i, r, st)
		}
	}
}

// paintDefault draws Icon(i) centred above a one-line Text(i), or the
// text alone centred.
func (g *GridView) paintDefault(p *Painter, i int, r gfx.Rect, st TileState) {
	t := p.Theme
	pad := max(2, t.Padding/2)
	col := t.Text
	if st.Selected {
		col = t.SelectionText
	}
	var lay *text.Layout
	if g.Text != nil {
		lay = g.layoutTile(t.Body(), i, r.W-2*pad)
	}
	var ic Icon
	if g.Icon != nil {
		ic = g.Icon(i)
	}
	labelH := 0.0
	if lay != nil {
		labelH = lay.Height
	}
	if ic != nil {
		s := min(r.W-2*pad, r.H-labelH-3*pad)
		if s > 0 {
			top := r.Y + pad + (r.H-labelH-3*pad-s)/2
			ic(p, gfx.Rect{X: r.X + (r.W-s)/2, Y: top, W: s, H: s}, col)
		}
		if lay != nil {
			p.DrawLayout(lay, r.X+pad, r.Y+r.H-pad-labelH, col)
		}
		return
	}
	if lay != nil {
		p.DrawLayout(lay, r.X+pad, r.Y+(r.H-labelH)/2, col)
	}
}

func (g *GridView) layoutTile(face *text.Face, i int, w float64) *text.Layout {
	if rtl := g.rtl(); g.textCache == nil || len(g.textCache) > 512 || rtl != g.cacheRTL || face != g.cacheFace || w != g.cacheW {
		g.textCache, g.cacheRTL, g.cacheFace, g.cacheW = map[int]*text.Layout{}, rtl, face, w
	}
	if lay := g.textCache[i]; lay != nil {
		return lay
	}
	lay := face.Layout(g.Text(i), text.Options{MaxWidth: max(1, w), Truncate: true, Align: text.AlignCenter})
	g.textCache[i] = lay
	return lay
}

// PaintOver draws the rubber band, the scroll bar and the frame over
// the GridView's children (OverPainter).
func (g *GridView) PaintOver(p *Painter) {
	t := p.Theme
	g.paintHeaders(p)
	if g.band {
		b := g.bandRect()
		b.Y -= g.s.off.Y
		p.Save()
		p.Clip(g.Bounds().Inset(1))
		p.Fill(b, t.Accent.WithAlpha(40))
		p.StrokeRound(b, 0, 1, t.Accent.WithAlpha(180))
		p.Restore()
	}
	g.paintDrop(p)
	g.s.paintBars(p)
	p.StrokeRound(g.Bounds(), t.Radius, 1, t.Border)
}

// scrollArea is the part that moves rigidly when the tiles scroll: none
// while there is a rubber band, which ends at the pointer, or a mark for
// where a drop would go.
func (g *GridView) scrollArea() gfx.Rect {
	if _, drop := g.dnd.held.shown(g.root, g.dnd.at, g.dnd.show); drop || g.band {
		return gfx.Rect{}
	}
	return fieldScrollArea(&g.Base)
}

// Overflows reports that the GridView draws outside its rectangle
// (Overflower).
func (g *GridView) Overflows() bool { return false }

// Intercepts reports whether the GridView takes a press at p from its
// children (Interceptor): presses on the scroll bar and on section
// headers, which cover the tile widgets under them.
func (g *GridView) Intercepts(p gfx.Point) bool {
	return g.s.barAt(p) != 0 || g.s.dragBar != 0 || g.headerAt(p) >= 0
}

func (g *GridView) notify() {
	g.Invalidate()
	if g.OnSelect != nil {
		g.OnSelect()
	}
}

// pick applies a click or key move to tile i.
func (g *GridView) pick(i int, mods window.Mods, toggle bool) {
	if i < 0 || i >= g.count {
		return
	}
	switch {
	case g.Multi && mods.Has(window.ModShift):
		clear(g.selected)
		a, b := min(g.anchor, i), min(max(g.anchor, i), g.count-1)
		for k := a; k <= b; k++ {
			if !g.hidden(k) {
				g.selected[k] = true
			}
		}
	case g.Multi && toggle:
		if g.selected[i] {
			delete(g.selected, i)
		} else {
			g.selected[i] = true
		}
		g.anchor = i
	default:
		clear(g.selected)
		g.selected[i] = true
		g.anchor = i
	}
	old := g.cursor
	g.cursor = i
	g.ScrollToTile(i)
	g.notify()
	g.cursorMoved(old)
}

// clearSelection empties the selection, calling OnSelect if it had any.
func (g *GridView) clearSelection() {
	if len(g.selected) > 0 {
		clear(g.selected)
		g.notify()
	}
}

func (g *GridView) activate(i int) bool {
	if g.OnActivate == nil || i < 0 || i >= g.count {
		return false
	}
	g.OnActivate(i)
	return true
}

// Event handles an input event for the GridView and reports whether it
// used it (Widget).
func (g *GridView) Event(e Event) bool {
	if g.rename.event(g, e) {
		return true
	}
	switch e := e.(type) {
	case *PointerEvent:
		return g.pointerEvent(e)
	case *KeyEvent:
		return g.keyEvent(e)
	case *FocusEvent:
		g.Invalidate()
	}
	return false
}

func (g *GridView) pointerEvent(e *PointerEvent) bool {
	if e.Kind != PointerLeave && e.Kind != PointerCancel {
		// Where the pointer is, for the hover after a scroll.
		g.pointerAt = e.Pos
	}
	if g.s.event(e) || g.sectionPointer(e) {
		return true
	}
	switch e.Kind {
	case PointerMove, PointerEnter:
		if g.pressed && g.dnd.press >= 0 {
			g.pressMove(e.Pos)
			return true
		}
		if g.bandPress {
			g.bandMove(e.Pos)
			return true
		}
		g.pointerIn = true
		g.setHover(g.TileAt(e.Pos))
	case PointerLeave:
		g.pointerIn = false
		g.setHover(-1)
	case PointerDown:
		i := g.TileAt(e.Pos)
		cmd, shift := e.Mods.Has(window.ModPrimary), e.Mods.Has(window.ModShift)
		if e.Button == window.ButtonRight {
			// Pick for the context menu, then let it through so the
			// Root opens Base.ContextMenu.
			if i < 0 {
				g.clearSelection()
			} else if !g.selected[i] {
				g.pick(i, 0, false)
			}
			return false
		}
		if e.Button != window.ButtonLeft {
			return false
		}
		if i >= 0 && g.ClickActivates {
			// No scroll here: the release must land on the same tile.
			old := g.cursor
			g.clickTile, g.cursor = i, i
			g.Invalidate()
			g.cursorMoved(old)
			return true
		}
		if i >= 0 {
			g.clickLost = 0
			g.pressTile(i, e)
			// If OnSelect took tiles away, i may no longer name the
			// one that was clicked. Tiles added go after the last, as
			// when more are loaded (List has the same rule).
			if e.Clicks == 2 && g.clickLost <= 0 {
				n := g.count
				g.activate(i)
				if g.count != n {
					// OnActivate opened a folder, say: the press is
					// not on one of its tiles.
					g.dnd.press, g.dnd.deferred = -1, false
				}
			}
			return true
		}
		if !g.Multi {
			g.clearSelection()
			return true
		}
		// Keep the selection before the press, so a cancel can put it
		// back, then clear it unless the band adds to it.
		g.bandUndo = maps.Clone(g.selected)
		g.bandBase = g.bandUndo
		if !cmd && !shift {
			g.bandBase = nil
			g.clearSelection()
		}
		g.bandPress, g.band = true, false
		g.bandFrom = gfx.Point{X: e.Pos.X, Y: e.Pos.Y + g.s.off.Y}
		g.bandTo = e.Pos
		g.bandToggle = cmd
		g.bandIn = map[int]bool{}
		return true
	case PointerUp:
		if c := g.clickTile; c >= 0 {
			g.clickTile = -1
			if g.TileAt(e.Pos) == c {
				g.ScrollToTile(c)
				g.activate(c)
			}
			return true
		}
		g.pressUp()
		g.endBand(true)
		return true
	case PointerCancel:
		g.clickTile = -1
		g.dnd.press, g.dnd.deferred = -1, false
		g.endBand(false)
	}
	return false
}

// bandRect returns the rubber band in content coordinates.
func (g *GridView) bandRect() gfx.Rect {
	to := gfx.Point{X: clamp(g.bandTo.X, 0, g.rect.W), Y: g.bandTo.Y + g.s.off.Y}
	to.Y = clamp(to.Y, 0, max(g.contentH(), g.rect.H))
	x0, x1 := min(g.bandFrom.X, to.X), max(g.bandFrom.X, to.X)
	y0, y1 := min(g.bandFrom.Y, to.Y), max(g.bandFrom.Y, to.Y)
	return gfx.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

// bandMove follows the pointer while a band is drawn, scrolling when
// it is near or past the top or bottom edge.
func (g *GridView) bandMove(pos gfx.Point) {
	g.bandTo = pos
	if !g.band {
		d := gfx.Point{X: pos.X - g.bandFrom.X, Y: pos.Y + g.s.off.Y - g.bandFrom.Y}
		if math.Hypot(d.X, d.Y) < gridBandSlop {
			return
		}
		g.band = true
	}
	g.bandSelect()
	edge := min(g.tileH()/2, g.rect.H/4)
	if (pos.Y < edge || pos.Y > g.rect.H-edge) && g.stopAuto == nil && g.Root() != nil {
		last := time.Time{}
		g.stopAuto = g.Root().Animate(func(now time.Time) bool {
			if !g.band {
				g.stopAuto = nil
				return false
			}
			dt := 0.016
			if !last.IsZero() {
				dt = min(now.Sub(last).Seconds(), 0.1)
			}
			last = now
			p := g.bandTo
			var v float64
			switch {
			case p.Y < edge:
				v = -(edge - p.Y) * 12
			case p.Y > g.rect.H-edge:
				v = (p.Y - (g.rect.H - edge)) * 12
			default:
				g.stopAuto = nil
				return false
			}
			g.s.setOffset(gfx.Point{X: g.s.off.X, Y: g.s.off.Y + v*dt})
			g.syncTiles()
			g.bandSelect()
			return true
		})
	}
}

// bandTiles returns the tiles the band touches, in order.
func (g *GridView) bandTiles() []int {
	b := g.bandRect()
	if b.W <= 0 && b.H <= 0 {
		return nil
	}
	var out []int
	for _, i := range g.tilesIn(b.Y, b.Y+b.H) {
		if gridOverlaps(g.tileRect(i), b) {
			out = append(out, i)
		}
	}
	return out
}

func gridOverlaps(a, b gfx.Rect) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

// bandSelect sets the selection from the band: bandBase plus the tiles
// it touches (with Ctrl, bandBase with those tiles toggled), calling
// OnSelect when it changed. It changes only the tiles the band touches
// now or touched at its last move, so a move costs the band's size,
// not the selection's.
func (g *GridView) bandSelect() {
	in := g.bandTiles()
	now := make(map[int]bool, len(in))
	for _, i := range in {
		now[i] = true
	}
	changed := false
	set := func(i int, on bool) {
		if i >= g.count || g.selected[i] == on {
			return
		}
		if on {
			g.selected[i] = true
		} else {
			delete(g.selected, i)
		}
		changed = true
	}
	for i := range g.bandIn {
		if !now[i] {
			set(i, g.bandBase[i]) // left the band: back to the base
		}
	}
	for _, i := range in {
		if !g.bandIn[i] {
			set(i, !g.bandToggle || !g.bandBase[i])
		}
	}
	g.bandIn = now
	old := g.cursor
	if len(in) > 0 {
		g.cursor, g.anchor = in[0], in[0]
	}
	g.Invalidate()
	if changed {
		g.notify()
	}
	g.cursorMoved(old)
}

func gridSameSet(a, b map[int]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

// endBand ends a press on empty space. A press cancelled (keep false)
// puts back the selection from before it.
func (g *GridView) endBand(keep bool) {
	if !g.bandPress {
		return
	}
	g.bandPress, g.band = false, false
	if g.stopAuto != nil {
		g.stopAuto()
		g.stopAuto = nil
	}
	if !keep && !gridSameSet(g.bandUndo, g.selected) {
		// OnSelect may have removed tiles since (#324).
		maps.DeleteFunc(g.bandUndo, func(i int, _ bool) bool { return i >= g.count })
		g.selected = g.bandUndo
		g.notify()
	}
	g.bandBase, g.bandUndo, g.bandIn = nil, nil, nil
	g.Invalidate()
}

func (g *GridView) keyEvent(e *KeyEvent) bool {
	if !e.Pressed || g.count == 0 {
		return false
	}
	m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
	if g.band && e.Key == window.KeyEscape {
		g.endBand(false)
		return true
	}
	if m.Has(window.ModCtrl) && (e.Key == window.KeyPageUp || e.Key == window.KeyPageDown) {
		return false // next or previous tab (Tabs)
	}
	key, ok := altNav(e.Key, m, macKeys)
	if !ok {
		return false
	}
	cur := g.cursor
	forward := 1 // Right goes forward, Left back; mirrored right to left
	if g.rtl() {
		forward = -1
	}
	next := -1
	switch key {
	case window.KeyRight:
		next = g.stepTile(cur, forward)
	case window.KeyLeft:
		next = g.stepTile(cur, -forward)
	case window.KeyDown:
		next = g.verticalFrom(cur, 1)
	case window.KeyUp:
		next = g.verticalFrom(cur, -1)
	case window.KeyPageDown:
		next = g.verticalFrom(cur, g.pageRows())
	case window.KeyPageUp:
		next = g.verticalFrom(cur, -g.pageRows())
	case window.KeyHome:
		next = g.shownFrom(0, 1)
	case window.KeyEnd:
		next = g.shownFrom(g.count-1, -1)
	case window.KeySpace:
		if g.Multi && m.Has(window.ModPrimary) {
			g.pick(cur, 0, true)
			return true
		}
		return false
	case window.KeyA:
		if g.Multi && m == window.ModPrimary {
			for k := 0; k < g.count; k++ {
				g.selected[k] = true
			}
			g.notify()
			return true
		}
		return false
	case window.KeyEnter, window.KeyKPEnter:
		return g.activate(cur)
	default:
		return false
	}
	next = max(0, min(next, g.count-1))
	if m.Has(window.ModPrimary) && g.Multi {
		g.cursor = next // move the cursor without selecting
		g.ScrollToTile(next)
		g.Invalidate()
		g.cursorMoved(cur)
		return true
	}
	g.pick(next, m, false)
	return true
}

// Access describes the GridView to assistive technology (Accessible):
// a list whose visible tiles are list items, which say which are
// selected, where the cursor is and how many tiles there are. Tiles that
// are widgets (Tile) have those widgets under their items, named by Text,
// else by the names of what is in them.
func (g *GridView) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleList
	if g.Multi {
		c.Node.States |= a11y.MultiSelect
	}
	g.accessSections(c)
	c.Node.Scroll = g.s.access(g.tileH() + g.gap())
	shown := g.shownTiles()
	for _, i := range shown {
		r := g.tileRect(i)
		r.Y -= g.s.off.Y
		n := c.Virtual(i, r)
		n.Role = a11y.RoleListItem
		if g.Text != nil {
			n.Name = g.Text(i)
		}
		if !c.root.accMore {
			// The place in the set. Not on macOS (accMore): its adapter
			// makes a table of a list whose items say it, and a grid of
			// tiles stays a list there.
			n.Pos, n.SetSize = i+1, g.count
		}
		n.States |= a11y.Selectable
		if g.selected[i] {
			n.States |= a11y.Selected
		}
		n.Actions = []a11y.Action{a11y.Click}
		if w := g.tiles[i]; w != nil {
			if c.rowOf == nil {
				c.rowOf = map[Widget]*a11y.Node{}
			}
			c.rowOf[w] = n
		}
	}
	if _, in := slices.BinarySearch(shown, g.cursor); in {
		c.FocusVirtual(g.cursor)
	}
}

// AccessRequest carries out an assistive technology request on tile key
// of the GridView (AccessActor): Click and Focus select it.
func (g *GridView) AccessRequest(key int, r a11y.Request) bool {
	if key >= g.count && !g.Disabled() {
		return g.sectionRequest(key, r)
	}
	if key < 0 || key >= g.count || g.Disabled() {
		return false
	}
	if r.Kind == a11y.DoAction && r.Action == a11y.Click && g.ClickActivates {
		old := g.cursor
		g.cursor = key
		g.ScrollToTile(key)
		g.Invalidate()
		g.cursorMoved(old)
		g.activate(key)
		return true
	}
	if r.Kind == a11y.DoAction && (r.Action == a11y.Click || r.Action == a11y.Focus) {
		g.pick(key, 0, false)
		return true
	}
	return false
}

// BeginEdit starts an inline rename of tile i, as List.BeginEdit does
// for a row: a text field holding Text(i), all of it selected, covers
// the foot of the tile, where the default painter draws the label (its
// middle, for a tile with no icon), and takes the keyboard focus.
// Enter, or a click elsewhere, commits it and Escape cancels it; a
// commit that changed the text calls OnRename. BeginEdit scrolls the
// tile into view and puts the keyboard cursor on it, without changing
// the selection. An edit already open is committed first. It reports
// whether the edit is open: false when i is not a tile, or when the
// field could not take the focus (the grid is not in a window, or
// hidden or disabled).
//
// F2 on the cursor tile and a slow second click on the selected tile
// call BeginEdit when OnRename is set; call it yourself for a Rename
// menu item.
func (g *GridView) BeginEdit(i int) bool { return g.rename.begin(g, i) }

// EndEdit ends an inline rename started by BeginEdit, if one is open.
// With commit set, a text that differs from the tile's label is passed
// to OnRename; otherwise the edit is dropped. The grid takes back the
// keyboard focus if the editor had it.
func (g *GridView) EndEdit(commit bool) { g.rename.end(g, commit) }

// EditingTile returns the tile an inline rename is open on, or -1.
func (g *GridView) EditingTile() int { return g.rename.editing() }

// GridView's editHost (listedit.go).

func (g *GridView) editCount() int  { return g.count }
func (g *GridView) editCursor() int { return g.cursor }

func (g *GridView) editLabel(i int) string {
	if g.Text == nil {
		return ""
	}
	return g.Text(i)
}

func (g *GridView) editHasLabels() bool { return g.Text != nil }

func (g *GridView) editReveal(i int) {
	g.cursor = i
	g.ScrollToTile(i)
	g.Invalidate()
}

func (g *GridView) editSelect(i int) { g.pick(i, 0, false) }

func (g *GridView) editSole(i int) bool {
	return i == g.cursor && g.selected[i] && len(g.selected) == 1
}

// editRect returns where tile i's rename field goes: the tile's width,
// the field's own height, at the foot of the tile (over the label under
// an icon), or in its middle when the default painter draws a label
// alone there.
func (g *GridView) editRect(i int) gfx.Rect {
	r := g.tileRect(i)
	h := r.H
	if f := g.rename.field; f != nil && f.Theme() != nil {
		h = min(r.H, f.Measure(Constraints{MaxW: r.W, MaxH: r.H}).H)
	}
	y := r.Y + r.H - h
	if g.PaintTile == nil && g.Tile == nil && (g.Icon == nil || g.Icon(i) == nil) {
		y = r.Y + (r.H-h)/2
	}
	return gfx.Rect{X: r.X, Y: y, W: r.W, H: h}
}

func (g *GridView) editAt(p gfx.Point) int {
	if g.s.barAt(p) != 0 {
		return -1
	}
	return g.TileAt(p)
}

func (g *GridView) editDragging() bool                   { return g.bandPress }
func (g *GridView) editRename() func(i int, text string) { return g.OnRename }
func (g *GridView) editNoTypeAhead() bool                { return g.NoTypeAhead }
