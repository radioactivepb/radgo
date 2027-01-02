package emojipicker

import (
	"fmt"
	"math"
	"strings"
	"weak"

	"git.radon.win/radon/radgo/radlib/unicode/emoji"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/internal/treehook"
	"git.radon.win/radon/radgo/radui/window"
)

// Layout of the panel, in logical pixels.
const (
	pad        = 8    // around the panel's parts
	gap        = 6    // between them
	gridPadH   = 8    // a GridView's padding, top and bottom
	gridChromW = 18   // a GridView's padding and scroll bar strip, across
	emojiScale = 0.65 // the emoji's em size in a tile
	previewPx  = 28   // the preview line's emoji size
)

// Pick is one choice the user made.
type Pick struct {
	Emoji    *emoji.Emoji // as chosen, skin tone variant included
	KeepOpen bool         // Shift was held: the picker stays open
}

// Picker is the emoji picker panel. Make one with New and keep it: it
// remembers the tone, the recent list and the scroll place between
// showings. Show it with ShowFor or ShowAt, or put it in a layout like
// any widget. Use it from the UI goroutine only.
type Picker struct {
	widget.Base
	// OnPick is called after each pick (after the insert, with
	// ShowFor).
	OnPick func(Pick)
	// OnToneChange is called when the user picks another default skin
	// tone; save it to keep the tone across runs.
	OnToneChange func(emoji.Tone)
	// OnRecentChange is called with the new recent list (a copy, most
	// recent first) after a pick changed it; save it to keep recents
	// across runs.
	OnRecentChange func(recent []string)

	opt    Options
	str    Strings
	ann    *emoji.Annotations
	filter *filter
	tone   emoji.Tone
	recent recentList
	query  string
	face   weak.Pointer[text.Face] // the face the filter checked with

	search  *widget.SearchField
	bar     *widget.GridView
	grid    *widget.GridView
	empty   *widget.EmptyState
	toneBtn *widget.Button

	secs     []section
	items    []*emoji.Emoji // what each grid tile shows
	starts   []int          // each section's first tile; nil in a search
	barIcons []*emoji.Emoji // what each bar tile shows
	stale    bool           // secs need building
	recentUp bool           // the recent list changed while shown
	// The section at the top when a search began, by what it shows,
	// so it is found again after the sections change; restore says it
	// is to be scrolled back to once the sections are built.
	place struct {
		ok, recent bool
		group      *emoji.Group
	}
	restore  bool
	active   int // the bar's highlighted section
	preview  *emoji.Emoji
	prevRect gfx.Rect // the preview line

	target  widget.Widget // ShowFor's text widget
	closeFn func()        // closes the picker's popover; nil when not shown
	sub     func()        // closes the variants or tone popover
	subGen  int           // counts the variants and tone popovers
	showGen int           // counts the picker's showings
}

// New returns a picker set up by opt; nil means all defaults.
func New(opt *Options) *Picker {
	p := &Picker{stale: true}
	treehook.Outlive(p) // a pick is reported also with the target gone
	if opt != nil {
		p.opt = *opt
	}
	p.ann = p.opt.annotations()
	p.str = p.opt.Strings.filled(p.ann.Locale())
	p.filter = newFilter(p.opt.Show)
	p.tone = validTone(p.opt.Tone)
	p.recent.max = p.opt.maxRecent()
	p.recent.set(p.opt.Recent)
	p.opt.Recent = nil

	p.search = widget.NewSearchField(p.str.Search, nil)
	p.search.SetLabel(p.str.Search)
	p.search.OnChange = p.SetQuery
	p.search.OnKey = p.searchKey

	p.bar = widget.NewGridView(0, func(i int) string {
		if i < len(p.secs) {
			return p.secs[i].title
		}
		return ""
	})
	p.bar.ClickActivates = true
	p.bar.NoTypeAhead = true
	p.bar.Spacing = 0
	p.bar.SetFocusable(false)
	p.bar.OnActivate = p.jump
	p.bar.PaintTile = p.paintBarTile

	p.grid = widget.NewGridView(0, p.tileName)
	p.grid.SetLabel(p.str.Grid)
	p.grid.ClickActivates = true
	p.grid.NoTypeAhead = true
	p.grid.Spacing = 0
	p.grid.SectionTitle = func(s int) string {
		if s < len(p.secs) && p.query == "" {
			return p.secs[s].title
		}
		return ""
	}
	p.grid.PaintTile = p.paintTile
	p.grid.OnActivate = func(i int) { p.activate(i) }
	p.grid.OnHover = p.hovered
	p.grid.OnCursor = p.setPreview
	p.grid.OnScroll = func(gfx.Point) { p.scrolled() }

	p.empty = widget.NewEmptyState(nil, p.str.NoResults, "")
	p.empty.SetHidden(true)

	p.toneBtn = widget.NewButton(toneSwatch(p.tone).String(), p.openTone)
	p.toneBtn.Kind = widget.ButtonFlat
	p.toneBtn.SetLabel(p.str.SkinTone)
	p.toneBtn.Tooltip = p.str.SkinTone

	p.SetChildren(p.search, p.bar, p.grid, p.empty, p.toneBtn)
	return p
}

// Tone returns the default skin tone; zero means none.
func (p *Picker) Tone() emoji.Tone { return p.tone }

// SetTone sets the default skin tone; zero means none, and a value
// that is not a tone is taken as none. It does not call OnToneChange.
func (p *Picker) SetTone(t emoji.Tone) {
	t = validTone(t)
	if t == p.tone {
		return
	}
	p.tone = t
	p.toneBtn.SetText(toneSwatch(t).String())
	p.layoutItems()
}

// Recent returns the recent list, most recent first, as emoji strings:
// a copy.
func (p *Picker) Recent() []string { return p.recent.strings() }

// SetRecent replaces the recent list, checked as Options.Recent is. It
// does not call OnRecentChange.
func (p *Picker) SetRecent(r []string) {
	p.recent.set(r)
	p.stale = true
	p.Relayout()
}

// AddRecent puts e at the front of the recent list, as a pick does, for
// emoji the app inserted itself (a :shortcode: the user typed, say). It
// calls OnRecentChange when the list changed. A nil e or a skin tone
// component is ignored.
func (p *Picker) AddRecent(e *emoji.Emoji) { p.addRecent(e) }

// SetAnnotations sets the locale of names, keywords and search, and of the
// group labels that Options.Strings leaves empty; nil means English.
func (p *Picker) SetAnnotations(a *emoji.Annotations) {
	if a == nil {
		a = emoji.English()
	}
	p.ann = a
	p.str = p.opt.Strings.filled(a.Locale())
	for i := range p.secs {
		if g := p.secs[i].group; g != nil {
			p.secs[i].title = p.str.group(g.Name())
		}
	}
	p.layoutItems()
}

// Query returns the search text.
func (p *Picker) Query() string { return p.query }

// SetQuery sets the search text, as if the user typed it: the grid
// shows the matching emoji, or all of them again for an empty query.
func (p *Picker) SetQuery(q string) {
	if q == p.query {
		return
	}
	was := p.query
	p.query = q
	if p.search.Text() != q {
		p.search.SetText(q) // calls SetQuery again, which returns above
	}
	if was == "" {
		p.place.ok = false
		if s := p.grid.TopSection(); s >= 0 && s < len(p.secs) {
			p.place.ok, p.place.recent, p.place.group = true, p.secs[s].recent, p.secs[s].group
		}
	}
	p.restore = q == "" && p.place.ok
	p.layoutItems()
	if q != "" {
		if len(p.items) > 0 {
			p.grid.Select(0)
		}
		if r := p.Root(); r != nil {
			r.Announce(fmt.Sprintf(p.str.Results, len(p.items)), a11y.Polite)
		}
	} else {
		p.restorePlace()
	}
}

// restorePlace scrolls back to the section a search began at, once the
// sections are current.
func (p *Picker) restorePlace() {
	if !p.restore || p.stale {
		return
	}
	p.restore = false
	for i, s := range p.secs {
		if s.recent == p.place.recent && s.group == p.place.group {
			p.grid.ScrollToSection(i)
			p.setActive(i)
			return
		}
	}
}

// addRecent puts e at the front of the recent list and reports it.
func (p *Picker) addRecent(e *emoji.Emoji) {
	if !p.recent.add(e) {
		return
	}
	if p.closeFn != nil {
		// Not now: the tiles would move under the user.
		p.recentUp = true
	} else {
		p.stale = true
		p.Relayout()
	}
	if p.OnRecentChange != nil {
		p.OnRecentChange(p.recent.strings())
	}
}

// tileSize returns the tile size in logical pixels.
func (p *Picker) tileSize() float64 {
	if p.opt.TileSize > 0 {
		return p.opt.TileSize
	}
	return DefaultTileSize
}

// ensure builds the sections if needed, with the face of the current
// theme: a new face (theme or font change) checks the fonts again.
func (p *Picker) ensure() {
	th := p.Theme()
	if th == nil {
		return
	}
	f := th.Face(widget.Regular, p.tileSize()*emojiScale)
	if w := weak.Make(f); w != p.face {
		p.face = w
		p.filter.setFace(f)
		p.stale = true
	}
	if p.stale {
		p.stale = false
		p.secs = buildSections(&p.str, p.filter, p.recent.items)
		p.barIcons = p.barIcons[:0]
		for _, s := range p.secs {
			p.barIcons = append(p.barIcons, p.barIcon(s))
		}
		p.layoutItems()
		p.restorePlace()
	}
}

// layoutItems fills the grid from the sections, or from the search.
func (p *Picker) layoutItems() {
	p.items = p.items[:0]
	if p.query != "" {
		for _, e := range search(p.ann, p.query, p.filter) {
			p.items = append(p.items, toned(e, p.tone, p.filter))
		}
		p.grid.SetCount(len(p.items))
		p.grid.SetSections(nil)
		p.starts = nil
	} else {
		starts := make([]int, 0, len(p.secs))
		for _, s := range p.secs {
			starts = append(starts, len(p.items))
			for _, e := range s.items {
				if !s.recent {
					e = toned(e, p.tone, p.filter)
				}
				p.items = append(p.items, e)
			}
		}
		p.grid.SetCount(len(p.items))
		p.grid.SetSections(starts)
		p.starts = starts
	}
	p.bar.SetCount(len(p.secs))
	p.setActive(min(p.active, len(p.secs)-1))
	none := len(p.items) == 0
	p.empty.SetHidden(!none)
	p.grid.SetHidden(none)
	if none {
		p.empty.SetTitle(p.emptyTitle())
	}
	if p.preview != nil && !p.has(p.preview) {
		p.preview = nil
	}
	p.grid.Invalidate()
	p.Relayout()
}

// emptyTitle says why the grid has nothing to show: a search without a
// hit, or fonts that draw no emoji at all, where no search would help.
func (p *Picker) emptyTitle() string {
	checked := p.opt.Show == nil && !p.stale && p.face != weak.Pointer[text.Face]{}
	if checked && len(p.secs) == 0 {
		return p.str.NoFont
	}
	return p.str.NoResults
}

// has reports whether the grid shows e.
func (p *Picker) has(e *emoji.Emoji) bool {
	for _, x := range p.items {
		if x == e {
			return true
		}
	}
	return false
}

// name returns e's name in the picker's locale.
func (p *Picker) name(e *emoji.Emoji) string {
	if n := p.ann.Name(e); n != "" {
		return n
	}
	return e.Name()
}

func (p *Picker) tileName(i int) string {
	if i < 0 || i >= len(p.items) {
		return ""
	}
	return p.name(p.items[i])
}

// jump scrolls the grid to section s, for the category bar. During a
// search it clears the search first.
func (p *Picker) jump(s int) {
	if s < 0 || s >= len(p.secs) {
		return
	}
	if p.query != "" {
		p.place.ok = false
		p.SetQuery("")
	}
	// The keyboard goes on from the section's first emoji.
	if s < len(p.starts) {
		p.grid.Select(p.starts[s])
		p.setPreview(p.starts[s])
	}
	p.grid.ScrollToSection(s)
	p.setActive(s)
	if r := p.Root(); r != nil {
		r.SetFocus(p.grid)
	}
}

// scrolled follows the grid's scrolling with the bar.
func (p *Picker) scrolled() {
	if p.query != "" {
		return
	}
	if s := p.grid.TopSection(); s >= 0 {
		p.setActive(s)
	}
}

// setActive highlights section s in the bar.
func (p *Picker) setActive(s int) {
	p.active = max(0, s)
	if s >= 0 && s < len(p.secs) {
		p.bar.Select(s)
	}
}

// hovered shows the hovered emoji in the preview line, or the cursor's
// when the pointer leaves the tiles.
func (p *Picker) hovered(i int) {
	if i < 0 {
		i = p.grid.CursorTile()
	}
	p.setPreview(i)
}

func (p *Picker) setPreview(i int) {
	var e *emoji.Emoji
	if i >= 0 && i < len(p.items) {
		e = p.items[i]
	}
	if e != p.preview {
		p.preview = e
		p.Invalidate()
	}
}

// searchKey handles the keys of the search field: Down and Tab move to
// the grid, Enter picks the first result.
func (p *Picker) searchKey(e *widget.KeyEvent) bool {
	if !e.Pressed {
		return false
	}
	m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
	switch e.Key {
	case window.KeyDown, window.KeyTab:
		if m != 0 || len(p.items) == 0 {
			return false
		}
		if r := p.Root(); r != nil {
			r.SetFocus(p.grid)
		}
		p.setPreview(p.grid.CursorTile())
		return true
	case window.KeyEnter, window.KeyKPEnter:
		if (m != 0 && m != window.ModShift) || p.query == "" || len(p.items) == 0 {
			return false
		}
		p.pick(p.items[0], m == window.ModShift)
		return true
	}
	return false
}

// Event handles what the picker's parts pass up: typed text in the grid
// goes to the search field, and the Menu key, Shift+F10 or a right
// click (a long press on a touch screen) on a tile with skin tone
// variants opens them.
func (p *Picker) Event(e widget.Event) bool {
	r := p.Root()
	if r == nil {
		return false
	}
	switch e := e.(type) {
	case *widget.TextEvent:
		if r.Focus() == widget.Widget(p.grid) && strings.TrimSpace(e.Text) != "" {
			r.SetFocus(p.search)
			widget.InsertText(p.search, e.Text)
			return true
		}
	case *widget.KeyEvent:
		m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
		if e.Pressed && r.Focus() == widget.Widget(p.grid) &&
			((e.Key == window.KeyMenu && m == 0) || (e.Key == window.KeyF10 && m == window.ModShift)) {
			return p.openVariants(p.grid.CursorTile(), gfx.Point{}, false)
		}
	case *widget.PointerEvent:
		if e.Kind == widget.PointerDown && e.Button == window.ButtonRight {
			gr := p.grid.Rect()
			local := gfx.Point{X: e.Pos.X - gr.X, Y: e.Pos.Y - gr.Y}
			if local.X >= 0 && local.Y >= 0 && local.X < gr.W && local.Y < gr.H {
				// The grid selected the pressed tile and may have
				// scrolled it into view: TileAt would be stale.
				return p.openVariants(p.grid.SelectedIndex(), e.Pos, true)
			}
		}
	}
	return false
}

// Measure asks for Columns by Rows tiles plus the search field, the
// category bar and the preview line, within c.
func (p *Picker) Measure(c widget.Constraints) widget.Size {
	p.ensure()
	cols, rows := p.opt.Columns, p.opt.Rows
	if cols <= 0 {
		cols = DefaultColumns
	}
	if rows <= 0 {
		rows = DefaultRows
	}
	t := p.tileSize()
	w := float64(cols)*t + gridChromW + 2*pad
	h := 2*pad + 3*gap + p.ctrlH() + p.barH() + float64(rows)*t + gridPadH + p.lineH()
	s := c.Clamp(widget.Size{W: w, H: h})
	for _, ch := range p.Children() {
		widget.MeasureChild(ch, widget.Loose(s))
	}
	return s
}

func (p *Picker) ctrlH() float64 {
	if th := p.Theme(); th != nil && th.ControlHeight > 0 {
		return th.ControlHeight
	}
	return 32
}

func (p *Picker) barH() float64 { return max(28, p.tileSize()*0.8) }

func (p *Picker) lineH() float64 { return max(p.ctrlH(), previewPx+8) }

// Arrange lays the parts out from the top: search field, category bar,
// grid (or the empty state), and the preview line with the tone button
// at its end.
func (p *Picker) Arrange() {
	p.ensure()
	b := p.Bounds()
	x, w := b.X+pad, max(0, b.W-2*pad)
	y := b.Y + pad
	ch := p.ctrlH()
	p.search.WidgetBase().SetRect(gfx.Rect{X: x, Y: y, W: w, H: ch})
	y += ch + gap
	bh := p.barH()
	if n := len(p.secs); n > 0 {
		// Whole pixels, so rounding never wraps the last one to a second row.
		p.bar.TileWidth = max(1, math.Floor((w-gridChromW)/float64(n)))
	}
	p.bar.TileHeight = bh - gridPadH
	p.bar.WidgetBase().SetRect(gfx.Rect{X: x, Y: y, W: w, H: bh})
	y += bh + gap
	lh := p.lineH()
	gh := max(0, b.Y+b.H-pad-lh-gap-y)
	t := p.tileSize()
	p.grid.TileWidth, p.grid.TileHeight = t, t
	gr := gfx.Rect{X: x, Y: y, W: w, H: gh}
	p.grid.WidgetBase().SetRect(gr)
	p.empty.WidgetBase().SetRect(gr)
	y += gh + gap
	tb := gfx.Rect{X: x + w - ch, Y: y + (lh-ch)/2, W: ch, H: ch}
	p.prevRect = gfx.Rect{X: x, Y: y, W: max(0, w-ch-gap), H: lh}
	if p.Direction() == widget.DirRTL {
		tb.X = x
		p.prevRect.X = x + ch + gap
	}
	p.toneBtn.WidgetBase().SetRect(tb)
}

// Paint draws the panel and the preview line: the emoji under the
// pointer or the keyboard cursor, big, with its name and first
// shortcode.
func (p *Picker) Paint(pt *widget.Painter) {
	th := pt.Theme
	pt.Fill(p.Bounds(), th.Surface)
	e := p.preview
	if e == nil {
		return
	}
	r := p.prevRect
	rtl := p.Direction() == widget.DirRTL
	big := gfx.Rect{X: r.X, Y: r.Y, W: r.H, H: r.H}
	if rtl {
		big.X = r.X + r.W - r.H
	}
	paintEmoji(pt, e, big, previewPx)
	label := p.name(e)
	if sc := e.Base().Shortcodes(); len(sc) > 0 {
		label += "  :" + sc[0] + ":"
	}
	f := th.Body()
	m := f.Metrics()
	tw := f.Advance(label)
	if room := r.W - big.W - gap; tw > room {
		label = p.name(e) // no room for the shortcode
		tw = f.Advance(label)
	}
	tx := big.X + big.W + gap
	if rtl {
		tx = big.X - gap - tw
	}
	pt.DrawText(f, label, tx, r.Y+(r.H-m.LineHeight())/2, th.Text)
}
