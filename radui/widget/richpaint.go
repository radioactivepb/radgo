package widget

import (
	"runtime"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget/internal/icons"
	"git.radon.win/radon/radgo/radui/window"
)

// paint is the area's paint hook: bands, quote bars and list markers
// under the text, pictures over it.
func (e *RichEditor) paint(p *Painter, x, y, top, bottom float64, after bool) {
	th := p.Theme
	l := e.area.ed.layout(e.area.textWidth())
	w := e.area.textWidth()
	u := e.unit()
	l.visible(top, bottom, func(k int) {
		if k >= len(e.doc.paras) {
			return
		}
		box := l.paras[k]
		f := e.doc.paras[k]
		if after {
			e.paintPictures(p, l, k, x, y)
			return
		}
		y0, y1 := y+box.y, y+box.y+box.lay.Height
		if k > 0 {
			prev := l.paras[k-1]
			if g := e.doc.paras[k-1]; sameBand(g, f) || g.Quote && f.Quote {
				y0 = y + prev.y + prev.lay.Height // join the band or bar
			}
		}
		indent, _, bar := e.indentOf(f)
		rtl := box.x == 0 && indent > 0
		side := func(off, width float64) float64 {
			if rtl {
				return x + w - off - width
			}
			return x + off
		}
		if banded(f) {
			start := indent - 0.5*u
			p.Fill(gfx.Rect{X: side(start, w-start), Y: y0, W: w - start, H: y1 - y0}, codeTint(th))
		}
		if f.Quote {
			p.Fill(gfx.Rect{X: side(bar, 0.25*u), Y: y0, W: 0.25 * u, H: y1 - y0}, th.BorderStrong)
		}
		if f.Kind != BlockItem || len(box.lay.Lines) == 0 {
			return
		}
		ln := box.lay.Lines[0]
		base := y + box.y + ln.Y
		switch {
		case f.Task:
			r := e.taskBox(f, box, x, y, w)
			p.StrokeRound(r, 2, max(1, th.BorderWidth), th.BorderStrong)
			if f.Checked {
				p.FillRound(r, 2, th.Accent)
				p.Line(r.X+r.W*0.22, r.Y+r.H*0.52, r.X+r.W*0.42, r.Y+r.H*0.72, 1.6, th.AccentText)
				p.Line(r.X+r.W*0.42, r.Y+r.H*0.72, r.X+r.W*0.78, r.Y+r.H*0.3, 1.6, th.AccentText)
			}
		default:
			s := "•"
			if f.Ordered {
				s = strconv.Itoa(e.number(k)) + "."
			} else if f.Indent%2 == 1 {
				s = "◦"
			}
			face := th.Body()
			ml := face.Layout(s, text.Options{})
			mx := x + indent - ml.Width - 0.4*u
			if rtl {
				mx = x + w - indent + 0.4*u
			}
			p.DrawLayout(ml, mx, base-ml.Lines[0].Y, th.TextMuted)
		}
	})
}

// taskBox returns paragraph box's task box, in the coordinates the text
// origin (x, y) is in.
func (e *RichEditor) taskBox(f ParagraphFormat, box paraBox, x, y, w float64) gfx.Rect {
	indent, _, _ := e.indentOf(f)
	ln := box.lay.Lines[0]
	s := max(8, ln.Ascent*0.8)
	bx := x + indent - s - 0.4*e.unit()
	if box.x == 0 && indent > 0 {
		bx = x + w - indent + 0.4*e.unit()
	}
	base := y + box.y + ln.Y
	return gfx.Rect{X: bx, Y: base - s, W: s, H: s}
}

// number returns ordered item k's number: its list's start plus the
// items at its depth before it.
func (e *RichEditor) number(k int) int {
	f := e.doc.paras[k]
	if f.start > 0 {
		return f.start - 1
	}
	n, _ := e.nextNumber(k, f)
	return n
}

// nextNumber returns the number of paragraph k as an ordered item with
// format f and no start of its own, and whether it goes on with a list
// before it.
func (e *RichEditor) nextNumber(k int, f ParagraphFormat) (n int, joins bool) {
	n = 1
	for q := k - 1; q >= 0; q-- {
		g := e.doc.paras[q]
		switch {
		case g.Quote != f.Quote || g.Source || f.Quote && e.doc.paras[q+1].qfirst: // another quote
			return n, joins
		case g.Kind == BlockItem && g.Indent > f.Indent, g.Continue && g.Indent >= f.Indent:
			continue
		case g.Kind == BlockItem && g.Indent == f.Indent && g.Ordered:
			joins = true
			if g.start > 0 {
				return g.start - 1 + n, joins
			}
			n++
		default:
			return n, joins
		}
	}
	return n, joins
}

// paintPictures draws paragraph k's loaded pictures in their boxes,
// tinted where selected.
func (e *RichEditor) paintPictures(p *Painter, l *paraLayout, k int, x, y float64) {
	box := l.paras[k]
	if box.rich == nil {
		return
	}
	a, b := e.area.ed.selection()
	for i, sp := range box.rich.Spans {
		if sp.Style.Inline == nil {
			continue
		}
		at := e.area.ed.fromDisplay(box.start + box.rich.SpanStart(i))
		r, ok := e.doc.runAt(at)
		rect, ok2 := box.rich.InlineRect(i)
		if !ok || !ok2 || r.img == nil || rect.Empty() {
			continue
		}
		rect.X += x + box.x
		rect.Y += y + box.y
		if r.img.Image == nil {
			p.StrokeRound(rect, 2, 1, p.Theme.Border)
		} else {
			p.Canvas.DrawImage(gfx.FromImage(r.img.Image), rect)
		}
		if a <= at && at < b {
			sel := p.Theme.Selection
			p.Fill(rect, gfx.RGBA(sel.R, sel.G, sel.B, 128))
		}
	}
}

// event is the area's event hook: the keys and clicks RichEditor
// handles itself.
func (e *RichEditor) event(ev Event) bool {
	switch ev := ev.(type) {
	case *KeyEvent:
		if !ev.Pressed {
			return false
		}
		esc := e.esc
		e.esc = ev.Key == window.KeyEscape
		if e.area.ed.preedit != "" {
			if ev.Key != window.KeyTab {
				return false
			}
			if e.area.ed.finishPreedit() {
				return true
			}
		}
		return e.key(ev, esc)
	case *PointerEvent:
		if ev.Kind != PointerDown || ev.Button != window.ButtonLeft {
			return false
		}
		return e.click(ev)
	}
	return false
}

// click handles a press on a task box, and Primary+click on a link.
func (e *RichEditor) click(ev *PointerEvent) bool {
	l := e.area.ed.layout(e.area.textWidth())
	x, y := e.area.textOrigin()
	k := l.paraAtY(ev.Pos.Y - y)
	if k < len(e.doc.paras) && k < len(l.paras) {
		f := e.doc.paras[k]
		if f.Kind == BlockItem && f.Task && len(l.paras[k].lay.Lines) > 0 {
			r := e.taskBox(f, l.paras[k], x, y, e.area.textWidth())
			if r.Inset(-3).Contains(ev.Pos) && !e.ReadOnly() {
				e.toggleTask(k)
				return true
			}
		}
	}
	m := ev.Mods &^ (window.ModCapsLock | window.ModNumLock | window.ModShift)
	if m == window.ModPrimary && e.OnLink != nil {
		i := e.area.ed.fromDisplay(l.Index(ev.Pos.X-x, ev.Pos.Y-y))
		if target, _, _, ok := e.LinkAt(i); ok {
			e.OnLink(target)
			return true
		}
	}
	return false
}

// key handles the keys RichEditor changes from TextArea's.
func (e *RichEditor) key(ev *KeyEvent, esc bool) bool {
	m := ev.Mods &^ (window.ModCapsLock | window.ModNumLock)
	shift := m.Has(window.ModShift)
	plain := m &^ window.ModShift
	we := window.KeyEvent{Key: ev.Key, Code: ev.Code, Pressed: ev.Pressed, Repeat: ev.Repeat, Mods: ev.Mods}
	// Windows reads AltGr as Ctrl+Alt: those keys type characters.
	altGr := runtime.GOOS == "windows" && m.Has(window.ModCtrl) && m.Has(window.ModAlt)
	for _, a := range e.FormatActions() {
		if !a.Enabled() || altGr {
			continue
		}
		for _, sc := range a.keys {
			if sc.Match(we) {
				a.Run()
				return true
			}
		}
	}
	ed := &e.area.ed
	ro := ed.readOnly
	enter := ev.Key == window.KeyEnter || ev.Key == window.KeyKPEnter
	switch {
	case ev.Key == window.KeyC && plain == window.ModPrimary && !shift, ev.Key == window.KeyInsert && plain == window.ModCtrl && !shift:
		e.Copy()
	case ev.Key == window.KeyX && plain == window.ModPrimary && !shift, ev.Key == window.KeyDelete && m == window.ModShift:
		e.Cut()
	case ev.Key == window.KeyV && plain == window.ModPrimary:
		if shift {
			e.PasteText()
		} else {
			e.Paste()
		}
	case ev.Key == window.KeyInsert && m == window.ModShift:
		e.Paste()
	case ev.Key == window.KeyTab && plain == 0:
		if esc || ro {
			return false
		}
		return e.tab(shift)
	case enter && ro:
		if target, _, _, ok := e.LinkAt(ed.caret); ok && e.OnLink != nil && m == 0 {
			e.OnLink(target)
			return true
		}
		return false
	case enter && plain == window.ModPrimary && !shift && e.OnSubmit != nil:
		e.OnSubmit()
	case enter && plain == window.ModPrimary && e.tickCaret():
	case enter && m == 0:
		f := e.ParagraphFormat()
		if e.OnSubmit != nil && f.Kind != BlockItem && f.Kind != BlockCode && !f.Source {
			e.OnSubmit()
			return true
		}
		e.enter()
	case enter && m == window.ModShift:
		a, b := ed.selection()
		switch {
		case e.OnSubmit != nil || e.inCode(a) || oneLineHeading(e.ParagraphFormat()):
			e.enter()
		default:
			ed.replace(a, b, "\u2028", kindNone)
		}
	case ev.Key == window.KeyBackspace && m == 0 && !ro:
		return e.backspace()
	default:
		return false
	}
	return true
}

// tickCaret ticks or unticks the checklist item the caret is in, says
// which to screen readers, and reports whether it is in one.
func (e *RichEditor) tickCaret() bool {
	k := richParaOf(e.Text(), e.area.ed.caret)
	if k >= len(e.doc.paras) || e.doc.paras[k].Kind != BlockItem || !e.doc.paras[k].Task {
		return false
	}
	e.toggleTask(k)
	str := stringsOf(e)
	e.announce(pick(e.doc.paras[k].Checked, str.RichTaskChecked, str.RichTaskNotChecked))
	return true
}

// tab indents or outdents list items, and inserts a tab in code.
func (e *RichEditor) tab(outdent bool) bool {
	a, _ := e.Selection()
	f := e.ParagraphFormat()
	switch {
	case f.Kind == BlockItem || f.Continue:
		if outdent {
			e.OutdentList()
		} else {
			e.IndentList()
		}
	case banded(f) && !outdent:
		_, b := e.Selection()
		t := e.Text()
		ka, kb := richParaOf(t, a), richParaOf(t, b)
		if ka == kb {
			e.area.ed.replace(a, b, "\t", kindNone)
			break
		}
		// Lines selected in code are indented, keeping their formats.
		saved := append([]ParagraphFormat(nil), e.doc.paras[ka:kb+1]...)
		pa, _ := e.bounds(ka)
		_, pb := e.bounds(kb)
		// Kept source can hold pictures and code raw HTML: their runs
		// move with the tabs put before them.
		runs := append([]richRun(nil), e.doc.runsIn(pa, pb)...)
		for i := range runs {
			n := strings.Count(t[pa:runs[i].start], "\n") + 1
			runs[i].start += n
			runs[i].end += n
		}
		lines := strings.Split(t[pa:pb], "\n")
		for i, l := range lines {
			if !banded(saved[i]) {
				return true // a selection leaving the code is not indented
			}
			lines[i] = "\t" + l
		}
		s := strings.Join(lines, "\n")
		if !e.area.ed.fitsStrict(pa, pb, s) {
			break // refused whole: a cut would delete the last lines' ends
		}
		want := t[:pa] + s + t[pb:]
		e.userEdit(pa, pb, s, &richRun{}, func(t string, _ int, _ string) {
			copy(e.doc.paras[ka:], saved)
			e.doc.runs = append(e.doc.runs, runs...)
			e.doc.normalize(t) // sorts them in
		})
		if e.Text() == want { // OnChange may have changed it
			ed := &e.area.ed
			ed.anchor, ed.caret = pa, pa+len(s)
			if n := len(ed.undo); n > 0 { // and redo selects them again
				ed.undo[n-1].after = [2]int{ed.caret, ed.anchor}
			}
		}
	default:
		return false
	}
	return true
}

// enter splits the paragraph, or ends an empty item, a code line's
// block or, on its second empty last line, kept source.
func (e *RichEditor) enter() {
	ed := &e.area.ed
	a, b := ed.selection()
	t := e.Text()
	k := richParaOf(t, a)
	f := e.doc.paras[k]
	pa, pb := e.bounds(k)
	empty := a == b && pa == pb
	switch {
	case empty && f.Kind == BlockItem:
		e.OutdentList()
		return
	case empty && f.Kind == BlockCode && (k+1 == len(e.doc.paras) || e.doc.paras[k+1].Kind != BlockCode):
		e.setParas(func(f *ParagraphFormat) { f.Kind, f.Lang = BlockParagraph, "" })
		return
	case empty && f.Source && e.sourceTail(k):
		// The empty line before goes too: one paragraph, undone at once.
		e.replaceMany([]richEdit{{a: pa - 1, b: pa}}, func(string) {
			e.doc.paras[k-1] = ParagraphFormat{Quote: f.Quote}
		})
		e.area.sync(true)
		e.syncActions()
		e.kindNow = e.kindName(e.ParagraphFormat())
		e.announce(e.kindNow)
		return
	case empty && f.Quote && f.Kind == BlockParagraph:
		e.setParas(func(f *ParagraphFormat) { f.Quote = false })
		return
	}
	atEnd := b == pb
	ed.programEdit = false
	e.post = func(t string, at int, s string) {
		if s != "\n" {
			return // cut at the max length
		}
		n := richParaOf(t, at+len(s))
		if n >= len(e.doc.paras) || n == 0 {
			return
		}
		if f.Kind == BlockHeading && atEnd {
			e.doc.paras[n] = ParagraphFormat{Quote: f.Quote}
		}
		if g := &e.doc.paras[n]; g.Kind == BlockItem {
			g.Checked = false
		}
	}
	ok := ed.replace(a, b, "\n", kindNone)
	e.post = nil
	if ok && a == b && atEnd {
		e.autoFence(k, a)
	}
}

// sourceTail reports whether empty paragraph k ends a kept-source block
// after another empty line of it, so that Enter leaves the block. One
// empty line stays in it, as a footnote's text may need.
func (e *RichEditor) sourceTail(k int) bool {
	if k == 0 || k+1 < len(e.doc.paras) && sameBand(e.doc.paras[k], e.doc.paras[k+1]) || !sameBand(e.doc.paras[k-1], e.doc.paras[k]) {
		return false
	}
	a, b := e.bounds(k - 1)
	return a == b
}

// backspace at a paragraph's start takes its format off before joining
// it to the paragraph before.
func (e *RichEditor) backspace() bool {
	a, b := e.Selection()
	if a != b {
		return false
	}
	t := e.Text()
	k := richParaOf(t, a)
	if pa, _ := e.bounds(k); pa != a || k >= len(e.doc.paras) {
		return false
	}
	f := e.doc.paras[k]
	switch {
	case f.Source:
		return false
	case f.Kind == BlockItem || f.Kind == BlockHeading:
		e.setParas(func(f *ParagraphFormat) {
			if f.Kind == BlockItem && f.Indent > 0 || f.Kind == BlockItem && k > 0 && e.doc.paras[k-1].Kind == BlockItem {
				f.Continue = true // the item's text stays in the list
			}
			f.Kind = BlockParagraph
		})
	case f.Kind == BlockCode && (k == 0 || e.doc.paras[k-1].Kind != BlockCode):
		e.setParas(func(f *ParagraphFormat) { f.Kind, f.Lang = BlockParagraph, "" })
	case f.Quote && (k == 0 || !e.doc.paras[k-1].Quote):
		e.setParas(func(f *ParagraphFormat) { f.Quote = false })
	case f.Continue:
		e.setParas(func(f *ParagraphFormat) { f.Continue = false })
	default:
		return false
	}
	return true
}

// FormatActions returns the editor's format actions, made once: Bold
// (Primary+B), Italic (Primary+I), Strikethrough (Primary+Shift+X), Code
// (Primary+E), Link (Primary+K), Heading 1 to 3 (Primary+Alt+1 to 3),
// Paragraph (Primary+Alt+0), Numbered List (Primary+Shift+7), Bulleted
// List (Primary+Shift+8), Checklist (Primary+Shift+9), Quote and Code
// Block (no key). Their IDs are "format.bold", "format.italic",
// "format.strikethrough", "format.code", "format.link",
// "format.heading1" to "format.heading3", "format.paragraph",
// "format.numberedList", "format.bulletedList", "format.checklist",
// "format.quote" and "format.codeBlock". Bold, Italic, Strikethrough,
// Code, Link, Heading 1, the lists and Quote have the icons of the same
// names in package icon (Heading 1 has icon.Heading, Bulleted List
// icon.List). All but Link are checkable and
// follow the selection. The shortcuts work while the editor has the
// focus; change them with SetShortcuts. On Windows, which reads AltGr
// as Ctrl+Alt, shortcuts with Ctrl+Alt are left to typing, so the
// heading and paragraph keys work there only from a menu or a toolbar
// that runs them; SetShortcuts can give them other keys. A tool button
// (Action.ToolButton) takes the keyboard when clicked: wrap OnRun to
// give it back with Focus, as examples/composer does.
func (e *RichEditor) FormatActions() []*Action {
	if e.acts != nil {
		return e.acts
	}
	str := stringsOf(e)
	e.actFor = map[string]*Action{}
	add := func(id, label string, keys string, check bool, run func()) {
		a := NewAction("format."+id, label, run)
		if ic := richIcons[id]; ic != nil {
			a.SetIcon(fromIcons(ic))
		}
		if keys != "" {
			a.SetShortcuts(keys)
		}
		a.SetCheckable(check)
		e.acts = append(e.acts, a)
		e.actFor[id] = a
	}
	inline := func(f TextFormat) func() { return func() { e.ToggleFormat(f) } }
	add("bold", str.RichBold, "Primary+B", true, inline(FormatBold))
	add("italic", str.RichItalic, "Primary+I", true, inline(FormatItalic))
	add("strikethrough", str.RichStrikethrough, "Primary+Shift+X", true, inline(FormatStrikethrough))
	add("code", str.RichCode, "Primary+E", true, inline(FormatCode))
	add("link", str.RichLink, "Primary+K", false, e.ShowLinkEditor)
	heads := []string{str.RichHeading1, str.RichHeading2, str.RichHeading3}
	for i, h := range heads {
		lv := i + 1
		add("heading"+strconv.Itoa(lv), h, "Primary+Alt+"+strconv.Itoa(lv), true, func() {
			e.blockKind(func(f ParagraphFormat) bool { return f.Kind == BlockHeading && f.Level == lv },
				func(f *ParagraphFormat) { f.Kind, f.Level = BlockHeading, lv })
		})
	}
	add("paragraph", str.RichParagraph, "Primary+Alt+0", true, func() {
		e.setParas(func(f *ParagraphFormat) {
			f.Kind, f.Continue, f.Quote = BlockParagraph, false, false
		})
	})
	list := func(ordered, task bool) func() {
		return func() {
			e.blockKind(func(f ParagraphFormat) bool { return f.Kind == BlockItem && f.Ordered == ordered && f.Task == task },
				func(f *ParagraphFormat) {
					if f.Kind != BlockItem {
						f.Indent = 0
					}
					f.Kind, f.Ordered, f.Task = BlockItem, ordered, task
				})
		}
	}
	add("numberedList", str.RichNumberedList, "Primary+Shift+7", true, list(true, false))
	add("bulletedList", str.RichBulletedList, "Primary+Shift+8", true, list(false, false))
	add("checklist", str.RichChecklist, "Primary+Shift+9", true, list(false, true))
	add("quote", str.RichQuote, "", true, func() {
		on := !e.ParagraphFormat().Quote
		e.setParas(func(f *ParagraphFormat) { f.Quote = on })
	})
	add("codeBlock", str.RichCodeBlock, "", true, func() {
		e.blockKind(func(f ParagraphFormat) bool { return f.Kind == BlockCode },
			func(f *ParagraphFormat) { f.Kind = BlockCode })
	})
	e.syncActions()
	return e.acts
}

// richIcons are the format actions' icons (package icon's, which
// widget cannot import).
var richIcons = map[string]icons.Func{
	"bold": icons.Bold, "italic": icons.Italic, "strikethrough": icons.Strikethrough,
	"code": icons.Code, "link": icons.Link, "heading1": icons.Heading,
	"numberedList": icons.NumberedList, "bulletedList": icons.List,
	"checklist": icons.Checklist, "quote": icons.Quote,
}

// blockKind sets the selection's paragraphs to a kind with set, or back
// to plain paragraphs when all of them already are (is).
func (e *RichEditor) blockKind(is func(ParagraphFormat) bool, set func(f *ParagraphFormat)) {
	a, b := e.Selection()
	t := e.Text()
	all := true
	for p := richParaOf(t, a); p <= richParaOf(t, b) && p < len(e.doc.paras); p++ {
		all = all && is(e.doc.paras[p])
	}
	if all {
		e.setParas(func(f *ParagraphFormat) {
			f.Kind, f.Level, f.Ordered, f.Task, f.Checked, f.Lang = BlockParagraph, 0, false, false, false, ""
			f.Continue = false
		})
		return
	}
	e.setParas(set)
}

// syncActions brings the checkable actions in step with the selection.
func (e *RichEditor) syncActions() {
	if e.acts == nil {
		return
	}
	f := e.Format()
	p := e.ParagraphFormat()
	ro := e.ReadOnly()
	set := func(id string, on bool) {
		a := e.actFor[id]
		if a.Checked() != on {
			a.SetChecked(on)
		}
		if a.Enabled() == ro {
			a.SetEnabled(!ro)
		}
	}
	set("bold", f&FormatBold != 0)
	set("italic", f&FormatItalic != 0)
	set("strikethrough", f&FormatStrikethrough != 0)
	set("code", f&FormatCode != 0)
	set("link", false)
	for lv := 1; lv <= 3; lv++ {
		set("heading"+strconv.Itoa(lv), p.Kind == BlockHeading && p.Level == lv)
	}
	set("paragraph", p.Kind == BlockParagraph && !p.Quote && !p.Source)
	set("numberedList", p.Kind == BlockItem && p.Ordered)
	set("bulletedList", p.Kind == BlockItem && !p.Ordered && !p.Task)
	set("checklist", p.Kind == BlockItem && p.Task)
	set("quote", p.Quote)
	set("codeBlock", p.Kind == BlockCode)
}

// stringsChanged relabels the actions for a new Strings table.
func (e *RichEditor) stringsChanged() {
	if e.acts == nil {
		return
	}
	str := stringsOf(e)
	labels := map[string]string{
		"bold": str.RichBold, "italic": str.RichItalic, "strikethrough": str.RichStrikethrough,
		"code": str.RichCode, "link": str.RichLink, "heading1": str.RichHeading1,
		"heading2": str.RichHeading2, "heading3": str.RichHeading3, "paragraph": str.RichParagraph,
		"numberedList": str.RichNumberedList, "bulletedList": str.RichBulletedList,
		"checklist": str.RichChecklist, "quote": str.RichQuote, "codeBlock": str.RichCodeBlock,
	}
	for id, l := range labels {
		e.actFor[id].SetLabel(l)
	}
}

// EditMenu returns the editor's context menu: Undo, Redo, Cut, Copy,
// Paste and Select All, then Open Link, Edit Link and Remove Link when
// the caret is in a link. Set Base.ContextMenu to a function that adds
// items of its own (spelling suggestions, say) to these.
func (e *RichEditor) EditMenu() []*MenuItem {
	str := stringsOf(e)
	ro := e.ReadOnly()
	a, b := e.Selection()
	sel := a < b
	items := []*MenuItem{
		{Label: str.Undo, Shortcut: "Primary+Z", Disabled: ro || !e.CanUndo(), Action: e.Undo},
		{Label: str.Redo, Shortcut: "Primary+Shift+Z", Disabled: ro || !e.CanRedo(), Action: e.Redo},
		Sep(),
		{Label: str.Cut, Shortcut: "Primary+X", Disabled: ro || !sel, Action: e.Cut},
		{Label: str.Copy, Shortcut: "Primary+C", Disabled: !sel, Action: e.Copy},
		{Label: str.Paste, Shortcut: "Primary+V", Disabled: ro, Action: e.Paste},
		Sep(),
		{Label: str.SelectAll, Shortcut: "Primary+A", Action: e.SelectAll},
	}
	if target, _, _, ok := e.LinkAt(e.area.ed.caret); ok {
		items = append(items, Sep(),
			&MenuItem{Label: str.OpenLink, Disabled: e.OnLink == nil, Action: func() {
				if e.OnLink != nil {
					e.OnLink(target)
				}
			}},
			&MenuItem{Label: str.EditLink, Shortcut: "Primary+K", Disabled: ro, Action: e.ShowLinkEditor},
			&MenuItem{Label: str.RemoveLink, Disabled: ro, Action: func() { e.SetLink(nil) }},
		)
	}
	return items
}
