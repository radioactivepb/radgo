package widget

import (
	"git.radon.win/radon/radgo/radlib/text/fuzzy"
	"git.radon.win/radon/radgo/radlib/unicode/bidi"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// Command is one entry of a CommandPalette. A Command made from an
// Action (Action.Command, ActionCommands, or MenuCommands of an item
// made by Action.MenuItem) follows the action: the palette sets its
// Title, Shortcut, Disabled and Run from the action again before it
// filters and while it shows.
type Command struct {
	// Title is the command's name, what the user types to find it and
	// what screen readers read out ("Save File", "View: Zoom In").
	Title string
	// Shortcut is shown opposite the title, in the form MenuItem.Shortcut
	// takes ("Primary+S" shows as "⌘S" on macOS and "Ctrl+S" elsewhere).
	// It is a label only; the palette binds no key.
	Shortcut string
	// Run is called when the user picks the command, after the palette
	// has closed, so it may show a dialog or open another palette. A
	// nil Run just closes the palette.
	Run func()
	// Disabled commands are listed muted and cannot be run.
	Disabled bool

	act       *Action // the action the command shows (Action.Command), or nil
	actPrefix string  // put before the action's label in Title ("File: ")
}

// DefaultPaletteWidth is the width cap, in logical pixels, of a
// CommandPalette whose MaxWidth is zero.
const DefaultPaletteWidth = 560

// DefaultPaletteRows is how many results a CommandPalette shows at once
// when its MaxRows is zero; more scroll.
const DefaultPaletteRows = 8

// CommandPalette is a searchable list of commands in a popup near the
// top of the window, for "run any command": a text field filters the
// commands as the user types, with the best match first and the matched
// letters highlighted (fuzzy matching by radlib's text/fuzzy). Make one
// with NewCommandPalette and show it with Root.ShowCommandPalette.
//
// Keys, with focus staying in the field: Up and Down move through the
// results (wrapping at the ends, skipping disabled commands), Page Up and Page Down move by a page,
// Home and End jump to the first and last result (so they do not move
// the caret in the search text; Left and Right still do), Enter runs the
// chosen command and Escape closes the palette. A click on a result runs
// it; a click outside closes the palette. With no text, every command
// shows in the order given.
//
// In a right-to-left layout (Base.Direction) the title is at the right
// and the shortcut at the left. To screen readers the palette is a
// dialog holding a text field and a list whose items are the results;
// the arrow keys take a screen reader to the highlighted result, and
// typing brings it back to the field.
type CommandPalette struct {
	Base
	// Commands is what the palette offers. After changing it call
	// SetCommands, which also refreshes the results. (A shortened
	// Commands that skipped SetCommands does not panic, but the results
	// are stale until the next refresh.)
	Commands []Command
	// MaxWidth is the widest the palette may be, in logical pixels. Zero
	// or negative means DefaultPaletteWidth. It shrinks to fit a smaller
	// window.
	MaxWidth float64
	// MaxRows is how many results show before the list scrolls. Zero
	// or negative means DefaultPaletteRows.
	MaxRows int
	// OnClose, if set, is called when the palette closes, however it
	// closed (a command ran, Escape, a click outside, Close), before the
	// chosen command's Run.
	OnClose func()
	// Placeholder is what the empty search field shows, for a list that
	// is not of commands, such as "Go to symbol". Empty means the Root's
	// Strings.CommandPlaceholder. Set it before the palette is shown.
	Placeholder string

	field *TextField
	list  *List
	empty *Label
	layer *Layer

	hits  []int                // indices into Commands, best first
	spans map[int][]fuzzy.Span // highlight of each shown command
	query string
	m     *fuzzy.Matcher
}

// NewCommandPalette returns a palette of cmds. The search field's
// placeholder is the Root's Strings.CommandPlaceholder ("Type a
// command" in English).
func NewCommandPalette(cmds []Command) *CommandPalette {
	p := &CommandPalette{Commands: cmds}
	p.field = NewTextField("")
	p.field.OnChange = func(string) { p.refilter() }
	p.field.OnKey = p.key
	p.list = NewList(0, p.rowText)
	p.list.SetFocusable(false) // the keyboard stays in the field
	p.field.keyList = p.list
	p.list.PaintRow = p.paintRow
	p.list.accessHook = p.accessRow
	p.list.leftPickOnly = true // a right or middle click must not run a command
	p.list.OnSelect = func() {
		if i := p.list.SelectedIndex(); i >= 0 {
			p.run(i)
		}
	}
	p.empty = NewLabel("")
	p.empty.SetHidden(true)
	p.SetChildren(Column(p.field, p.list, p.empty).WithPadding(Pad(8)).WithGap(6))
	p.stringsChanged()
	p.refilter()
	return p
}

// stringsChanged takes the field's placeholder and the children's
// names from the Root's Strings.
func (p *CommandPalette) stringsChanged() {
	str := stringsOf(p)
	p.field.Placeholder = str.CommandPlaceholder
	if p.Placeholder != "" {
		p.field.Placeholder = p.Placeholder
	}
	p.field.Label = str.Command
	p.list.Label = str.Commands
	p.empty.SetText(str.NoMatchingCommands)
}

// SetCommands replaces the commands and refreshes the results for the
// text in the field.
func (p *CommandPalette) SetCommands(cmds []Command) {
	p.Commands = cmds
	p.refilter()
}

// Query returns the text typed in the search field.
func (p *CommandPalette) Query() string { return p.field.Text() }

// SetQuery sets the text in the search field and refreshes the results.
func (p *CommandPalette) SetQuery(s string) { p.field.SetText(s) }

// Results returns the commands shown now, best match first. The slice
// is a copy. If Commands was shortened without SetCommands, results
// that no longer exist are left out.
func (p *CommandPalette) Results() []Command {
	out := make([]Command, 0, len(p.hits))
	for i := range p.hits {
		if c, ok := p.cmd(i); ok {
			out = append(out, c)
		}
	}
	return out
}

// cmd returns result i. It reports false when i is not a result, or
// when Commands was shortened without SetCommands and the result's
// command is gone (the palette then shows nothing for it instead of
// panicking).
func (p *CommandPalette) cmd(i int) (Command, bool) {
	if i < 0 || i >= len(p.hits) || p.hits[i] < 0 || p.hits[i] >= len(p.Commands) {
		return Command{}, false
	}
	return p.Commands[p.hits[i]], true
}

// Close closes the palette and gives the keyboard back to the widget
// that had it before ShowCommandPalette. It does nothing when the
// palette is not showing.
func (p *CommandPalette) Close() {
	r := p.Root()
	l := p.layer
	if l == nil {
		return
	}
	p.layer = nil // also with no Root, so the palette can be shown again
	if r != nil {
		r.Pop(l)
	}
	if p.OnClose != nil {
		p.OnClose()
	}
}

// ShowCommandPalette shows p near the top of the window, centred, with
// the search field emptied and focused. Showing a palette that is
// already showing does nothing.
func (r *Root) ShowCommandPalette(p *CommandPalette) {
	if p.layer != nil {
		return
	}
	if p.Placeholder != "" {
		p.field.Placeholder = p.Placeholder
	}
	p.field.SetText("")
	p.refilter()
	p.layer = &Layer{Widget: p, Dismiss: p.Close}
	p.layer.Place = func(layer, win Size) gfx.Point {
		return gfx.Point{X: max(0, (win.W-layer.W)/2), Y: win.H / 8}
	}
	r.Push(p.layer)
	r.SetFocus(p.field)
}

// refilter ranks the commands against the query and shows the result.
func (p *CommandPalette) refilter() {
	p.syncCommands()
	q := p.field.Text()
	p.query = q
	p.hits = p.hits[:0]
	p.spans = map[int][]fuzzy.Span{}
	pat, err := fuzzy.Compile(q, nil)
	if err != nil || pat.Empty() {
		p.m = nil
		for i := range p.Commands {
			p.hits = append(p.hits, i)
		}
	} else {
		if p.m == nil {
			p.m = pat.NewMatcher()
		} else {
			p.m.Reset(pat)
		}
		ranked, err := p.m.RankFunc(len(p.Commands), func(i int) string { return p.Commands[i].Title }, nil)
		if err == nil {
			for _, h := range ranked {
				p.hits = append(p.hits, h.Index)
			}
		}
	}
	p.list.SetCount(len(p.hits))
	// The best match that can run: Enter does nothing on a disabled one.
	first := 0
	for i := range p.hits {
		if c, ok := p.cmd(i); ok && !c.Disabled {
			first = i
			break
		}
	}
	p.list.Select(first)
	p.list.accPointed = false // back in the field, where the query is typed
	p.list.SetHidden(len(p.hits) == 0)
	p.empty.SetHidden(len(p.hits) != 0)
	p.announceSelection()
	p.sizeList()
	p.Relayout()
	p.Invalidate()
}

// sizeList makes the list MaxRows rows tall (fewer when fewer match). The
// row height comes from the theme, so Measure calls it again: refilter
// also runs while the palette is detached and has no theme.
func (p *CommandPalette) sizeList() {
	rows := p.MaxRows
	if rows <= 0 {
		rows = DefaultPaletteRows
	}
	rows = min(rows, len(p.hits))
	h := float64(rows) * p.list.rowH()
	p.list.MinH, p.list.MaxH = h, h
}

func (p *CommandPalette) rowText(i int) string {
	c, _ := p.cmd(i)
	return c.Title
}

// matchSpans returns the highlight of result i.
func (p *CommandPalette) matchSpans(i int) []fuzzy.Span {
	c, ok := p.cmd(i)
	if !ok {
		return nil
	}
	cmd := p.hits[i]
	if s, ok := p.spans[cmd]; ok {
		return s
	}
	var out []fuzzy.Span
	if p.m != nil {
		if _, pos, ok := p.m.MatchPositions(c.Title, nil); ok {
			out = fuzzy.AppendSpans(nil, c.Title, pos)
		}
	}
	p.spans[cmd] = out
	return out
}

// accessRow tells screen readers what a result row shows besides its
// title: the shortcut, as a menu item's, and whether it is disabled.
func (p *CommandPalette) accessRow(i int, n *a11y.Node) {
	c, ok := p.cmd(i)
	if !ok {
		return
	}
	if c.Shortcut != "" {
		n.Description = shortcutText(c.Shortcut)
	}
	if c.Disabled {
		n.States |= a11y.Disabled
	}
}

// run runs result i, if enabled, after closing the palette.
func (p *CommandPalette) run(i int) {
	c, ok := p.cmd(i)
	if !ok || c.Disabled {
		return
	}
	p.Close()
	if c.Run != nil {
		c.Run()
	}
}

// move selects result i, clamped to the results.
func (p *CommandPalette) move(i int) {
	if len(p.hits) == 0 {
		return
	}
	p.list.accPointed = true // a screen reader goes to the row
	p.list.Select(max(0, min(i, len(p.hits)-1)))
	p.announceSelection()
}

// announceSelection sets the search field's accessible description to the
// selected result (title, shortcut, "disabled"), so a screen reader whose
// focus is in the field, where the query is typed, can hear what Enter
// would run, and tells the accessibility tree it changed. The arrow keys
// take the screen reader's focus to the row itself.
func (p *CommandPalette) announceSelection() {
	d := ""
	if c, ok := p.cmd(p.list.SelectedIndex()); ok {
		d = c.Title
		if c.Shortcut != "" {
			d += ", " + shortcutText(c.Shortcut)
		}
		if c.Disabled {
			d += ", disabled"
		}
	}
	if d != p.field.accDesc {
		p.field.accDesc = d
		p.field.accessChanged()
	}
}

// step moves the selection one result in direction d (+1 or -1),
// wrapping at the ends and skipping disabled commands. If every result is
// disabled the selection stays.
func (p *CommandPalette) step(d int) {
	n := len(p.hits)
	cur := p.list.SelectedIndex()
	for k := 1; k <= n; k++ {
		i := ((cur+d*k)%n + n) % n
		if c, ok := p.cmd(i); ok && !c.Disabled {
			p.move(i)
			return
		}
	}
}

// key handles the navigation keys; it runs before the field sees them.
func (p *CommandPalette) key(e *KeyEvent) bool {
	if !e.Pressed || e.Mods&(window.ModCtrl|window.ModAlt|window.ModSuper) != 0 {
		return false
	}
	n := len(p.hits)
	cur := p.list.SelectedIndex()
	page := max(1, int(p.list.Size().H/p.list.rowH())-1)
	switch e.Key {
	case window.KeyDown:
		if n > 0 {
			p.step(1)
		}
	case window.KeyUp:
		if n > 0 {
			p.step(-1)
		}
	case window.KeyPageDown:
		p.move(cur + page)
	case window.KeyPageUp:
		p.move(cur - page)
	case window.KeyHome:
		p.move(0)
	case window.KeyEnd:
		p.move(n - 1)
	case window.KeyEnter, window.KeyKPEnter:
		p.run(cur)
	case window.KeyEscape:
		p.Close()
	default:
		return false
	}
	return true
}

// paintRow draws result i: the title with its matched letters
// highlighted, and the shortcut at the other end.
func (p *CommandPalette) paintRow(pt *Painter, i int, r gfx.Rect, st RowState) {
	c, ok := p.cmd(i)
	if !ok {
		return
	}
	t := pt.Theme
	rtl := pt.Direction() == DirRTL
	col := t.Text
	if c.Disabled {
		col = t.TextDisabled
	} else if st.Selected {
		col = t.SelectionText
	}
	face := t.Body()
	pad := t.Padding
	right := r.X + r.W - pad
	left := r.X + pad
	avail := r.W - 2*pad
	if c.Shortcut != "" {
		lay := face.Layout(shortcutText(c.Shortcut), text.Options{})
		kc := t.TextMuted
		if c.Disabled {
			kc = t.TextDisabled
		} else if st.Selected {
			kc = col
		}
		x := right - lay.Width
		if rtl {
			x = left
		}
		pt.DrawLayout(lay, x, r.Y+(r.H-lay.Height)/2, kc)
		avail -= lay.Width + 2*pad
	}
	// LTR: the paragraph direction is the title's first strong letter,
	// so a Hebrew title in an English UI gets its punctuation right.
	o := text.Options{MaxWidth: max(1, avail), Align: text.AlignLeft}
	if rtl {
		o.Dir, o.Align = bidi.RightToLeft, text.AlignRight
	}
	hl := t.Highlight
	if hl.A == 0 {
		hl = LightPalette.Highlight
		if t.Scheme == Dark {
			hl = DarkPalette.Highlight
		}
	}
	rich := text.LayoutRich(p.titleSpans(face, c.Title, p.matchSpans(i), hl), o)
	x := left
	if rtl {
		x = right - max(1, avail)
	}
	pt.Save()
	pt.Clip(gfx.Rect{X: x, Y: r.Y, W: max(1, avail), H: r.H})
	pt.Text.DrawRich(pt.Canvas, rich, x, r.Y+(r.H-rich.Height)/2, col)
	pt.Restore()
}

// titleSpans splits title into plain and highlighted spans.
func (p *CommandPalette) titleSpans(face *text.Face, title string, hit []fuzzy.Span, hl gfx.Color) []text.Span {
	plain := text.Style{Face: face}
	mark := text.Style{Face: face, Background: hl}
	var out []text.Span
	at := 0
	for _, s := range hit {
		if s.Start > at {
			out = append(out, text.Span{Text: title[at:s.Start], Style: plain})
		}
		out = append(out, text.Span{Text: title[s.Start:s.End], Style: mark})
		at = s.End
	}
	if at < len(title) || len(out) == 0 {
		out = append(out, text.Span{Text: title[at:], Style: plain})
	}
	return out
}

// keepsFocus leaves the keyboard in the search field on a click on a
// disabled row, the scroll bar or the panel (focusKeeper).
func (p *CommandPalette) keepsFocus() bool { return p.field.Focused() }

// Measure returns the size the palette wants within c (Widget).
func (p *CommandPalette) Measure(c Constraints) Size {
	w := p.MaxWidth
	if w <= 0 {
		w = DefaultPaletteWidth
	}
	p.sizeList()
	s := MeasureChild(p.children[0], Constraints{MaxW: max(1, min(c.MaxW-40, w)), MaxH: c.MaxH - 40})
	return c.Clamp(Size{max(s.W, min(w, c.MaxW-40)), s.H})
}

// Overflows reports that the palette draws outside its rectangle (Overflower).
func (p *CommandPalette) Overflows() bool { return true }

// Paint draws the palette's panel (Widget).
func (p *CommandPalette) Paint(pt *Painter) {
	t := pt.Theme
	r := p.Bounds()
	pt.Shadow(r, 10, 18, t.Shadow)
	pt.FillRound(r, 10, t.Surface)
	pt.StrokeRound(r, 10, 1, t.Border)
}

// Event keeps clicks on the panel itself from reaching what is below (Widget).
func (p *CommandPalette) Event(e Event) bool {
	_, ok := e.(*PointerEvent)
	return ok
}

// syncCommands brings the commands made from actions up to date, and
// reports whether a title changed.
func (p *CommandPalette) syncCommands() bool {
	changed := false
	for i := range p.Commands {
		if p.Commands[i].syncAction() {
			changed = true
		}
	}
	return changed
}

// syncActions brings a showing palette up to date after an action
// changed: a new title filters again, other changes repaint
// (actionSyncer).
func (p *CommandPalette) syncActions() {
	if p.syncCommands() {
		p.refilter()
		return
	}
	p.announceSelection()
	p.Invalidate()
}

// MenuCommands returns the commands for items, as a command palette's
// source from an app's menus: every item that has an Action becomes a
// Command titled "Menu: Item" (submenus add their titles, "File: Recent:
// a.txt"), keeping its Shortcut. Disabled is copied when MenuCommands
// runs, and Checked and Role are not carried over, so call MenuCommands
// (or MenuBar.Commands) again, and SetCommands, each time before showing
// a palette built from menus whose state changes. Separators and items
// without an Action are left out. An item made by Action.MenuItem gives a
// command that follows its action, in the palette, whatever changes
// later (see Command).
func MenuCommands(title string, items []*MenuItem) []Command {
	var out []Command
	for _, it := range items {
		if it == nil || it.Separator {
			continue
		}
		it.syncAction()
		prefix := ""
		if title != "" {
			prefix = title + ": "
		}
		name := prefix + it.Label
		if it.Submenu != nil {
			out = append(out, MenuCommands(name, it.Submenu)...)
		}
		if it.act != nil {
			out = append(out, Command{Title: name, Shortcut: it.Shortcut, Run: it.Action, Disabled: it.Disabled, act: it.act, actPrefix: prefix})
		} else if it.Action != nil {
			out = append(out, Command{Title: name, Shortcut: it.Shortcut, Run: it.Action, Disabled: it.Disabled})
		}
	}
	return out
}

// Commands returns the commands of the bar's menus (see MenuCommands),
// each titled with its menu's title.
func (b *MenuBar) Commands() []Command {
	var out []Command
	for i, items := range b.menus {
		out = append(out, MenuCommands(b.titles[i], items)...)
	}
	return out
}
