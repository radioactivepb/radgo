package terminal

import (
	"math"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/text/vt"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/internal/fonthook"
	"git.radon.win/radon/radgo/radui/widget/internal/termhook"
	"git.radon.win/radon/radgo/radui/widget/internal/treehook"
	"git.radon.win/radon/radgo/radui/window"
)

// pad is the space, in logical pixels, between the widget's edge and
// the cell grid.
const pad = 4

// Feeding limits: how much of the queued output one frame writes to the
// screen, so a flood keeps the window responsive.
const (
	feedBudget = 1 << 20
	feedTime   = 8 * time.Millisecond
	// feedPiece is small because a few bytes can touch the whole grid
	// (DECALN, ED): the time budget is checked after each piece.
	feedPiece = 4 << 10
)

// core is the part Output and View share: the screen, its metrics and
// palette, scrolling, selection, links, painting and feeding.
type core struct {
	base *widget.Base
	self widget.Widget
	scr  *vt.Screen
	opt  Options
	bar  termhook.ScrollBar

	// Cell metrics, for the theme and scale they were made for.
	face, bold     *text.Face
	cw, ch, ascent float64
	mTheme         *widget.Theme
	mScale         float64
	runs           map[runKey]textRun
	boxes          map[boxKey]*gfx.Mask
	blocks         map[sizedID]*sizedRun
	blockBytes     int // about what blocks holds

	cols, rows int

	// Scrolling: follow keeps the newest lines in view; otherwise top
	// is the stable line number (vt.Pos) at the top of the view and
	// frac how many pixels of it are scrolled off.
	follow   bool
	top      vt.Pos
	frac     float64
	syncing  bool
	onFollow func(bool)

	sel  selection
	drag bool // a selection drag is under way

	hoverLink uint16 // the link under the pointer while Primary is held

	pal      Palette
	colors   [256]gfx.Color // the palette's 256 colours, overrides applied
	ovVer    uint64
	ovSet    bool
	selFG    gfx.Color
	selBG    gfx.Color
	findMark findMarks

	queue    []chunk
	stopFeed func()
	resumes  resumes
	feedOn   *widget.Root // whose frames stopFeed's feeding runs on
	watch    func()       // the FindBar's watch, called after the text changes

	ver       uint64  // changes with the text
	tmap      textMap // the text for find, for ver
	sendsKeys bool    // the widget sends Primary+F to a program

	afterWrite func() // called after output reached the screen
	onWrote    func() // called first after output reached the screen

	// onResize is called after the grid changes size.
	onResize func(cols, rows int)
	// hold is asked before the grid changes to the size the widget now
	// has room for (want). When it returns true the grid keeps its size
	// for now, and whoever held it calls fit later.
	hold func() bool
	want [2]int
	// onPixels is called after the cells change size in device pixels
	// (a zoom) when the grid keeps its columns and rows. cellPx is the
	// size given to the screen, and pxMoved marks it changed since the
	// last onResize or onPixels.
	onPixels func()
	cellPx   [2]int
	pxMoved  bool

	// The text cursor: showCursor is set by a widget that has one, and
	// blinkOff while a blinking one is off. preedit is the text an input
	// method is composing at it.
	showCursor bool
	blinkOff   bool
	blinkAt    [2]int // where the cursor was, and whether it moved since the last blink
	blinkMoved bool
	blinkRoot  *widget.Root // whose timer stopBlink stops
	stopBlink  func()
	preedit    string
	typed      a11y.TypedKeys // what went to the program

	// Repainting what changed; see dirty.go. lookGen changes with the
	// fonts and the palette, textIDs are the texts of the screen's rows.
	shown     shown
	shownNext []rowKey // storage for the next shown.rows
	lookGen   uint64
	textIDs   []uint64
	lastID    uint64
	oldRow    map[uint64]int // storage for movedRows
	votes     []int

	pics        pictures
	promptMarks promptMarks

	ps    paintState // of the paint under way
	looks []cellLook // storage for paintRow
}

// chunk is output waiting to be written to the screen; done is called
// once all of it is.
type chunk struct {
	b    []byte
	done func()
}

// resumes carries vt's OnResume, which comes on any goroutine, to the UI
// goroutine: a picture that the screen waited for is decoded.
type resumes struct {
	mu   sync.Mutex
	root *widget.Root
	due  bool
}

// runKey keys the shaped-text cache.
type runKey struct {
	s    string
	bold bool
	form uint8 // see drawRTL
}

// newCore makes the shared part for self, whose Base is base.
func newCore(self widget.Widget, base *widget.Base, opt *Options, vopt *vt.Options) *core {
	c := &core{base: base, self: self, follow: true, cols: 80, rows: 24}
	if opt != nil {
		c.opt = *opt
	}
	o := vt.Options{}
	if vopt != nil {
		o = *vopt
	}
	switch {
	case c.opt.Scrollback == 0:
		o.Scrollback = DefaultScrollback
	case c.opt.Scrollback > 0:
		o.Scrollback = c.opt.Scrollback
	default:
		o.Scrollback = 0
	}
	o.FileMedia = false
	o.TextSizing = c.opt.TextSizing
	o.LineSizes = !c.opt.NoLineSizes
	o.NoPictures = c.opt.NoPictures
	o.OnResume = c.resumeDue
	c.scr = vt.NewScreen(c.cols, c.rows, &o)
	c.scr.SetWordSeparators(c.opt.WordSeparators)
	c.scr.SetBidi(c.opt.Bidi)
	c.bar = termhook.NewScrollBar(base)
	c.bar.OnScroll(c.userScrolled)
	c.bar.OnRepaint(func() {
		if !c.syncing { // syncBar's callers refresh
			c.refresh()
		}
	})
	base.Grow = 1
	base.SetFocusable(true)
	base.SetClip(true)
	fonthook.OnRelease(self, c.release)
	return c
}

// root is the Root the widget works on: its own, or, while a dock holds
// it out of the tree (a background or auto-hidden tab), the dock's. nil
// for a widget out of its window for any other reason.
func (c *core) root() *widget.Root {
	r, _ := treehook.WorkRoot(c.self).(*widget.Root)
	return r
}

// release lets go of the theme's fonts once the widget is out of its
// window, which tells it of no more themes; metrics makes the faces
// again when it is shown. A widget in a window has them follow the theme
// (ThemeChanged), also while it is hidden.
func (c *core) release() {
	if c.base.Theme() == nil {
		c.face, c.bold, c.mTheme, c.runs = nil, nil, nil, nil
		c.dropPictures()
	}
}

// metrics makes the faces and cell size for the current theme and
// scale: the scale the Root paints at, its UI scale included, so cells
// fall on whole device pixels at any zoom, and the cell size given to
// the screen (and to programs) is in device pixels.
func (c *core) metrics() {
	th := c.base.Theme()
	scale := 1.0
	if r := c.base.Root(); r != nil && r.Host() != nil {
		scale = termhook.Scale(r)
	}
	if th == nil || (th == c.mTheme && scale == c.mScale && c.face != nil) {
		return
	}
	c.mTheme, c.mScale = th, scale
	size := c.opt.FontSize
	if size <= 0 {
		size = th.FontSize
	}
	if c.opt.Fonts != nil {
		c.face = text.NewFace(size, c.opt.Fonts...)
	} else {
		c.face = th.Face(widget.Mono, size)
	}
	c.bold = c.face
	if c.opt.BoldFonts != nil {
		c.bold = text.NewFace(size, c.opt.BoldFonts...)
	}
	m := c.face.Metrics()
	dev := func(v float64) float64 { return math.Max(1, math.Round(v*scale)) / scale }
	c.cw = dev(c.face.Advance("M"))
	c.ch = math.Max(1, math.Ceil(m.LineHeight()*scale)) / scale
	c.ascent = math.Round((m.Ascent+(c.ch-m.Ascent-m.Descent)/2)*scale) / scale
	c.runs = map[runKey]textRun{}
	c.boxes = map[boxKey]*gfx.Mask{}
	c.blocks, c.blockBytes = map[sizedID]*sizedRun{}, 0
	c.palette()
	px := [2]int{int(math.Round(c.cw * scale)), int(math.Round(c.ch * scale))}
	if px != c.cellPx {
		c.pxMoved = true
		c.cellPx = px
		c.scr.SetCellPixels(px[0], px[1])
	}
}

// palette picks the palette for the theme and tells the screen, so it
// answers colour queries with it.
func (c *core) palette() {
	th := c.base.Theme()
	switch {
	case c.opt.Palette != nil:
		c.pal = *c.opt.Palette
	case th != nil && th.Scheme == widget.Dark:
		c.pal = DarkPalette
	default:
		c.pal = LightPalette
	}
	c.selBG, c.selFG = c.pal.Selection, c.pal.SelectionText
	if th != nil {
		if c.selBG == (gfx.Color{}) {
			c.selBG = th.Selection
		}
		if c.selFG == (gfx.Color{}) {
			c.selFG = th.SelectionText
		}
	}
	col := &vt.Colors{
		Foreground: rgb24(c.pal.Foreground), Background: rgb24(c.pal.Background),
		Cursor: rgb24(c.pal.Cursor), Selection: rgb24(c.selBG), SelectionFG: rgb24(c.selFG),
	}
	for i := range 256 {
		if i < 16 {
			col.Palette[i] = rgb24(c.pal.ANSI[i])
		} else {
			col.Palette[i] = rgb24(color256(uint8(i)))
		}
	}
	c.scr.SetColors(col)
	c.ovSet = false
	c.lookGen++
	c.shown.ok = false
	c.base.Invalidate()
}

// themeColors applies the colours programs set (OSC 4, 10, 11, 12, 17,
// 19) over the palette, when they changed.
func (c *core) themeColors() (fg, bg, cur, selFG, selBG gfx.Color) {
	ov, ver := c.scr.ColorOverrides()
	if !c.ovSet || ver != c.ovVer {
		c.ovSet, c.ovVer = true, ver
		for i := range 256 {
			switch {
			case ov != nil && ov.HasPalette[i]:
				c.colors[i] = fromRGB24(ov.Palette[i])
			case i < 16:
				c.colors[i] = c.pal.ANSI[i]
			default:
				c.colors[i] = color256(uint8(i))
			}
		}
	}
	fg, bg, cur, selFG, selBG = c.pal.Foreground, c.pal.Background, c.pal.Cursor, c.selFG, c.selBG
	if ov != nil {
		if ov.HasForeground {
			fg = fromRGB24(ov.Foreground)
		}
		if ov.HasBackground {
			bg = fromRGB24(ov.Background)
		}
		if ov.HasCursor {
			cur = fromRGB24(ov.Cursor)
		}
		if ov.HasSelection {
			selBG = fromRGB24(ov.Selection)
		}
		if ov.HasSelectionFG {
			selFG = fromRGB24(ov.SelectionFG)
		}
	}
	return
}

// measure is the widget's Measure: whatever it is given, at least a
// few cells.
func (c *core) measure(cs widget.Constraints) widget.Size {
	c.metrics()
	w := math.Max(cs.MinW, math.Min(cs.MaxW, 20*c.cw+2*pad))
	h := math.Max(cs.MinH, math.Min(cs.MaxH, 4*c.ch+2*pad))
	if !math.IsInf(cs.MaxW, 1) {
		w = math.Max(w, cs.MaxW)
	}
	if !math.IsInf(cs.MaxH, 1) {
		h = math.Max(h, cs.MaxH)
	}
	return widget.Size{W: w, H: h}
}

// arrange fits the grid to the widget's size.
func (c *core) arrange() {
	c.metrics()
	if c.cw <= 0 {
		return
	}
	sz := c.base.Size()
	cols := max(1, int((sz.W-2*pad)/c.cw))
	rows := max(1, int((sz.H-2*pad)/c.ch))
	c.want = [2]int{cols, rows}
	if (cols != c.cols || rows != c.rows) && c.hold != nil && c.hold() {
		return
	}
	c.resize(cols, rows)
	if c.pxMoved { // same grid, new pixel sizes
		c.pxMoved = false
		if c.onPixels != nil {
			c.onPixels()
		}
	}
	c.refresh()
}

// fit gives the grid the size the widget has room for, after hold kept
// it from changing.
func (c *core) fit() {
	if c.want[0] > 0 {
		c.resize(c.want[0], c.want[1])
	}
}

// resize changes the grid's size, keeping the top line and the
// selection on the text they showed.
func (c *core) resize(cols, rows int) {
	if cols == c.cols && rows == c.rows {
		c.syncBar()
		return
	}
	c.scr.Resize(cols, rows, c.tracked()...)
	c.sized()
}

// tracked returns the positions the screen keeps on their text when it
// resizes: the top line and the selection.
func (c *core) tracked() []*vt.Pos {
	c.top.Col = 0
	track := []*vt.Pos{&c.top}
	return append(track, c.sel.track()...)
}

// sized brings the view up to date with the size the screen has now.
func (c *core) sized() {
	cols, rows := c.scr.Size()
	c.cols, c.rows = cols, rows
	c.sel.resized(cols)
	c.syncBar()
	c.changed()
	c.refresh()
	c.pxMoved = false // onResize reports the pixel sizes too
	if c.onResize != nil {
		c.onResize(cols, rows)
	}
}

// lines is how many lines the history and screen hold.
func (c *core) lines() int { return int(c.scr.LastLine()-c.scr.FirstLine()) + 1 }

// firstShown is the stable number of the line at the top of the view.
func (c *core) firstShown() int64 {
	if c.follow {
		return c.scr.LastLine() - int64(c.rows) + 1
	}
	return c.top.Line
}

// syncBar sets the scroll bar's sizes and offset from the screen.
func (c *core) syncBar() {
	if c.ch <= 0 {
		return
	}
	c.syncing = true
	defer func() { c.syncing = false }()
	c.bar.SetSizes(float64(c.lines())*c.ch, float64(c.rows)*c.ch)
	if !c.follow {
		first := c.scr.FirstLine()
		if c.top.Line < first {
			c.top.Line, c.frac = first, 0
		}
		// Not following stays put even at the end (a scroll lock);
		// the user scrolling to the end follows again.
		off := math.Min(float64(c.top.Line-first)*c.ch+c.frac, c.bar.Max())
		c.bar.Move(off)
		c.top = vt.Pos{Line: first + int64(math.Floor(off/c.ch+1e-6))}
		c.frac = off - float64(c.top.Line-first)*c.ch
		return
	}
	c.bar.Move(c.bar.Max())
	c.frac = 0
}

// userScrolled follows a change of the bar's offset made by the user.
func (c *core) userScrolled() {
	if c.syncing || c.ch <= 0 {
		return
	}
	off := c.bar.Offset()
	if off >= c.bar.Max()-0.5 {
		c.frac = 0
		c.setFollow(true)
		return
	}
	c.setFollow(false)
	i := math.Floor(off/c.ch + 1e-6)
	c.top = vt.Pos{Line: c.scr.FirstLine() + int64(i)}
	c.frac = max(0, off-i*c.ch)
	c.refresh()
}

// setFollow starts or stops following new output.
func (c *core) setFollow(on bool) {
	if c.follow == on {
		return
	}
	if !on {
		c.top = vt.Pos{Line: c.firstShown()}
	}
	c.follow = on
	if on {
		c.syncing = true
		c.bar.SetOffset(c.bar.Max())
		c.syncing = false
		c.frac = 0
	}
	c.refresh()
	if c.onFollow != nil {
		c.onFollow(on)
	}
}

// reveal scrolls stable line ln into view, near the middle when it
// was out of view.
func (c *core) reveal(ln int64) {
	first := c.firstShown()
	if ln >= first && ln < first+int64(c.rows) {
		return
	}
	c.setFollow(false)
	c.top = vt.Pos{Line: max(c.scr.FirstLine(), ln-int64(c.rows)/2)}
	c.frac = 0
	c.syncBar()
	c.refresh()
}

// scrollLines scrolls by n lines (negative: back into the history).
func (c *core) scrollLines(n int) {
	off := c.bar.Offset() + float64(n)*c.ch
	if n > 0 && off >= c.bar.Max()-0.5 {
		c.setFollow(true) // at the end, even when the offset cannot move
		return
	}
	c.bar.SetOffset(off)
}

// wheel scrolls for a wheel or touchpad event; scrolling down at the end
// follows again.
func (c *core) wheel(e *widget.PointerEvent) bool {
	if e.Scroll.Y > 0 && c.bar.Offset() >= c.bar.Max()-0.5 {
		c.setFollow(true)
	}
	v := *e
	v.Mods &^= window.ModShift // the bar would scroll sideways
	return c.bar.Event(&v)
}

// write feeds p to the screen at once.
func (c *core) write(p []byte) {
	if len(p) == 0 {
		return
	}
	c.scr.Write(p)
	c.wrote()
}

// wrote brings the view up to date after the screen changed.
func (c *core) wrote() {
	if c.onWrote != nil {
		c.onWrote() // the screen may have resized itself
	}
	c.scr.TakeScrolled() // stable line numbers keep a scrolled view still
	c.syncBar()
	c.sel.dropGone(c.scr.FirstLine())
	c.changed()
	c.refresh()
	if c.afterWrite != nil {
		c.afterWrite()
	}
}

// changed tells the FindBar the text changed.
func (c *core) changed() {
	c.ver++
	if c.watch != nil {
		c.watch()
	}
}

// enqueue queues output to be written over the next frames, at most
// feedBudget bytes or feedTime a frame; done runs when all of p is
// written. UI goroutine only.
func (c *core) enqueue(p []byte, done func()) {
	c.queue = append(c.queue, chunk{b: p, done: done})
	c.feed()
}

// feed writes queued output over the next frames of the widget's Root,
// unless that runs already, there is no Root (then attached or parked
// feeds it), or the screen waits for a picture it decodes (then resume
// goes on).
func (c *core) feed() {
	r := c.root()
	if c.stopFeed != nil || r == nil || len(c.queue) == 0 || c.scr.Waiting() {
		return
	}
	c.feedOn = r
	c.stopFeed = r.Animate(func(time.Time) bool {
		c.drain(feedBudget, feedTime)
		if c.feedOn != r {
			return false // fed on another Root by now
		}
		if len(c.queue) == 0 || c.scr.Waiting() {
			c.stopFeed, c.feedOn = nil, nil
			return false
		}
		return true
	})
}

// resumeDue has resume called on the UI goroutine. Any goroutine.
func (c *core) resumeDue() {
	r := &c.resumes
	r.mu.Lock()
	r.due = true
	root := r.root
	r.mu.Unlock()
	if root != nil {
		root.Post(c.resume)
	}
}

// resume shows the picture the screen waited for and goes on with the
// output after it.
func (c *core) resume() {
	r := &c.resumes
	r.mu.Lock()
	due := r.due
	r.due = false
	r.mu.Unlock()
	if !due || !c.scr.Waiting() {
		return
	}
	c.scr.Resume()
	c.wrote()
	c.feed()
}

// unfeed stops feeding.
func (c *core) unfeed() {
	if c.stopFeed != nil {
		c.stopFeed()
		c.stopFeed, c.feedOn = nil, nil
	}
}

// parked goes on feeding output while a dock holds the widget out of the
// tree, on the Root it holds it on, and returns that Root; nil when it is
// not held so.
func (c *core) parked() *widget.Root {
	if c.base.Root() != nil {
		return nil
	}
	r := c.root()
	if r != nil {
		// resume posts on the Root the widget works on.
		c.resumes.mu.Lock()
		c.resumes.root = r
		c.resumes.mu.Unlock()
		c.resume()
		if c.feedOn != r {
			c.unfeed() // that Root may no longer run animations
		}
		c.feed()
	}
	return r
}

// drain writes queued output up to budget bytes or d of time.
func (c *core) drain(budget int, d time.Duration) {
	if len(c.queue) == 0 {
		return
	}
	start := time.Now()
	for len(c.queue) > 0 && budget > 0 && !c.scr.Waiting() {
		q := &c.queue[0]
		n := min(len(q.b), feedPiece, budget)
		c.scr.Write(q.b[:n])
		q.b = q.b[n:]
		budget -= n
		if len(q.b) == 0 {
			done := q.done
			c.queue[0] = chunk{}
			c.queue = c.queue[1:]
			if done != nil {
				done()
			}
		}
		if time.Since(start) >= d {
			break
		}
	}
	c.wrote()
}

// attached restarts feeding output queued before the widget was shown.
func (c *core) attached() {
	c.metrics()
	c.unfeed() // feeding ran on a Root that may no longer run animations
	c.resumes.mu.Lock()
	c.resumes.root = c.base.Root()
	c.resumes.mu.Unlock()
	c.resume() // it may have been due while there was no window
	c.feed()
}

// cellAt returns the cell position (its stable line and column) under
// the widget point p, and the column boundary nearest to it, both in the order
// of the text. across is that boundary on the grid, where blocks are selected.
// For sized text they are the first cell of its block and the nearer side of
// the block, as its text can only be selected whole.
func (c *core) cellAt(p gfx.Point) (cell vt.Pos, edge, across int) {
	y := p.Y - pad + c.frac
	row := int(math.Floor(y / c.ch))
	ln := c.firstShown() + int64(row)
	ln = max(c.scr.FirstLine(), min(ln, c.scr.LastLine()))
	line := c.scr.AbsLine(ln)
	l := c.rowLayout(ln, line)
	x := (p.X - pad) / (c.cw * float64(l.wide))
	cell = vt.Pos{Line: ln, Col: l.cell(max(0, min(int(math.Floor(x)), l.n-1)))}
	edge = max(0, min(int(math.Round(x)), l.n))
	across = edge * l.wide
	if l.order != nil {
		edge = l.edgeAt(line, cell.Col, x)
	}
	if t, ok := c.scr.SizedText(c.cellAtPos(cell)); ok {
		if at, ok := c.blockAt(cell, t); ok {
			w, v := t.Scale*t.Width, l.col(at.Col)
			right := x-float64(v) >= float64(w)/2
			if edge = at.Col; right != l.rtl(at.Col) {
				edge = min(at.Col+w, l.n)
			}
			if across = v * l.wide; right {
				across = min(v+w, l.n) * l.wide
			}
			cell = at
		}
	}
	return cell, edge, across
}

// cellRect is the widget rectangle of the cell at stable line ln and
// column col, where it is drawn.
func (c *core) cellRect(ln int64, col int) gfx.Rect {
	row := float64(ln - c.firstShown())
	l := c.rowLayout(ln, c.scr.AbsLine(ln))
	w := c.cw * float64(l.wide)
	return gfx.Rect{X: pad + float64(l.col(col))*w, Y: pad + row*c.ch - c.frac, W: w, H: c.ch}
}

// cellAtPos returns the cell of the screen at p, a blank one when p is
// outside the text.
func (c *core) cellAtPos(p vt.Pos) vt.Cell {
	l := c.scr.AbsLine(p.Line)
	if p.Col < 0 || p.Col >= len(l) {
		return vt.Cell{}
	}
	return l[p.Col]
}

// linkAt returns the link under the widget point p.
func (c *core) linkAt(p gfx.Point) uint16 {
	if c.cw <= 0 || p.X < pad || p.Y < pad {
		return 0
	}
	pos, _, _ := c.cellAt(p)
	cell := c.cellAtPos(pos)
	if cell.Width == 0 && pos.Col > 0 {
		cell = c.cellAtPos(vt.Pos{Line: pos.Line, Col: pos.Col - 1})
	}
	return cell.Link
}

// setHover updates the link shown as hovered.
func (c *core) setHover(p gfx.Point, mods window.Mods) {
	var id uint16
	if mods.Has(window.ModPrimary) && c.base.Hovered() && !c.bar.Over(p.X, p.Y) {
		id = c.linkAt(p)
	}
	if id != c.hoverLink {
		c.hoverLink = id
		c.refresh()
		if r := c.base.Root(); r != nil {
			r.CursorChanged()
		}
	}
}

// hoverFromRoot updates the hovered link from the pointer's position
// and the modifiers held, after a modifier key went down or up.
func (c *core) hoverFromRoot() {
	if r := c.base.Root(); r != nil {
		c.setHover(c.base.ToLocal(r.Pointer()), r.Mods())
	}
}

// cursor is the pointer shape over the widget.
func (c *core) cursor() window.Cursor {
	if r := c.base.Root(); r != nil {
		p := c.base.ToLocal(r.Pointer())
		if c.bar.Dragging() || c.bar.Over(p.X, p.Y) {
			return window.CursorDefault
		}
	}
	if c.hoverLink != 0 {
		return window.CursorPointer
	}
	return window.CursorText
}

// programCursor is the pointer shape the program asked for with OSC 22.
// ok is false when the widget's own shape applies: no shape or an
// unknown name, the pointer on the scroll bar or on a link with Primary
// held, or the mouse selecting.
func (c *core) programCursor() (shape window.Cursor, ok bool) {
	r := c.base.Root()
	if r == nil || c.drag || c.bar.Dragging() {
		return window.CursorDefault, false
	}
	// Look for the link now: hoverLink is not kept up while the program
	// takes the mouse.
	p := c.base.ToLocal(r.Pointer())
	if c.bar.Over(p.X, p.Y) || r.Mods().Has(window.ModPrimary) && c.linkAt(p) != 0 {
		return window.CursorDefault, false
	}
	return window.CursorByName(c.scr.PointerShape())
}

// pointer handles the mouse for scrolling, selection and links. The
// View calls it for what it does not report to the program.
func (c *core) pointer(e *widget.PointerEvent) bool {
	if c.drag {
		switch e.Kind {
		case widget.PointerMove:
			if e.Pos.Y < pad {
				c.scrollLines(-1)
			} else if e.Pos.Y > c.base.Size().H-pad {
				c.scrollLines(1)
			}
			c.extendSel(e.Pos)
			return true
		case widget.PointerUp, widget.PointerCancel:
			c.drag = false
			c.selectionDone()
			return true
		}
	}
	if e.Kind == widget.PointerScroll {
		return c.wheel(e)
	}
	if c.bar.Event(e) {
		return true
	}
	switch e.Kind {
	case widget.PointerMove, widget.PointerEnter:
		c.setHover(e.Pos, e.Mods)
	case widget.PointerLeave:
		c.setHover(e.Pos, 0)
	case widget.PointerDown:
		if e.Button != window.ButtonLeft {
			return false
		}
		c.base.Focus()
		if e.Mods.Has(window.ModPrimary) && c.opt.OnLink != nil {
			if id := c.linkAt(e.Pos); id != 0 {
				if uri := c.scr.LinkURI(id); uri != "" {
					c.opt.OnLink(uri)
				}
				return true
			}
		}
		c.startSel(e.Pos, e.Clicks, e.Mods)
		c.drag = true
		if r := c.base.Root(); r != nil {
			r.CursorChanged() // selecting has a shape of its own
		}
		return true
	}
	return false
}

// keys handles the keys both views share: copy and select all. View
// passes the rest to the program.
func (c *core) copy() {
	if s := c.selectedText(); s != "" {
		if r := c.base.Root(); r != nil {
			r.SetClipboard(s)
		}
	}
}

// selectionDone offers the selection as the primary selection.
func (c *core) selectionDone() {
	if s := c.selectedText(); s != "" {
		if r := c.base.Root(); r != nil {
			r.SetPrimarySelection(s)
		}
	}
}
