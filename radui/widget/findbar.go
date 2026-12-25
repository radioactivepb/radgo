package widget

import (
	"regexp"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/intl/message"
	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget/internal/findword"
	"git.radon.win/radon/radgo/radui/widget/internal/icons"
	"git.radon.win/radon/radgo/radui/window"
)

// FindOptions are how a FindBar matches its query.
type FindOptions struct {
	// MatchCase matches upper and lower case exactly.
	MatchCase bool
	// WholeWord matches only whole words. Word characters are letters,
	// digits, combining marks and the underscore, of any script, so a
	// query does not match inside "foo_bar" or "cafés". Scripts written
	// without spaces (Chinese, Japanese hiragana, Thai, Lao, Khmer,
	// Burmese) end a word anywhere.
	WholeWord bool
	// Regexp reads the query as a regular expression (Go's regexp
	// syntax), and the replacement's $1 or ${name} as its groups ($$
	// for a dollar sign). Without it both are plain text.
	Regexp bool
}

// FindCountLimit is how many matches a FindBar counts at most; past it
// the count reads "10000+".
const FindCountLimit = 10000

// findRefreshDelay is how long after an edit to the target the bar
// counts and marks the matches again, so typing in a large text does
// not rescan it on every key.
const findRefreshDelay = 150 * time.Millisecond

// FindBar is a find and replace bar over a CodeEditor, TextArea,
// RichEditor, DocView or MarkdownView: a query field with match case, whole word
// and regular expression toggles, a "3 of 12" count, previous and next
// buttons and, for an editable target, a replacement field with Replace
// and Replace All. While it is open every match in the target is
// highlighted (the theme's Highlight colour) and the current one is
// selected. Matches are found a line at a time, so a match does not
// span lines, and a pattern that matches the empty string finds only
// its non-empty matches.
//
// A FindBar is a container: it shows the bar, while open, above
// content, the widget that holds the target (the target itself, or a
// ScrollView around a DocView). Put the FindBar where content would
// have gone. Keys pressed anywhere inside it work as in most editors:
//
//   - Primary+F opens the bar (seeded with the selection when that is
//     one line), Primary+H or Primary+Alt+F opens it with the
//     replacement field (macOS: Primary+Alt+F only, as Cmd+H hides the
//     app).
//   - Enter and Shift+Enter in the query, F3 and Shift+F3, or Primary+G
//     and Primary+Shift+G go to the next and previous match, wrapping
//     around the ends.
//   - Enter in the replacement field replaces the current match and
//     goes to the next; Primary+Alt+Enter replaces all.
//   - Alt+C, Alt+W and Alt+R (macOS: Primary+Alt+C, W, R) toggle match
//     case, whole word and regular expression.
//   - Escape closes the bar and gives the keyboard back to the widget
//     that had it when the bar opened (else the target).
//
// Replace and Replace All are each one undo step in the target, as a
// program's edit. A read-only target (TextArea.SetReadOnly,
// CodeEditor.SetReadOnly, RichEditor.SetReadOnly, any DocView) gets no
// replacement field.
//
// In a RichEditor the bar searches the editing text (RichEditor.Text),
// Markdown kept as source included. A match does not span a hard line
// break or a picture. A replacement takes the formats and link of the
// text it replaces (the first character's, where a match has several);
// with Regexp, what a group keeps ($1) keeps its own. A link that shows
// its own address follows a change to it. Paragraphs keep their formats.
//
// The count is taken again shortly after the target's text changes, and
// at each step; it stops at FindCountLimit. Counting and Find read a
// CodeEditor's text a line at a time without copying it, so a bar over
// a 10 MB file stays usable while typing (see CodeEditor.Find); the
// other targets are searched as one string. The count is a plain label:
// it is not announced to screen readers when it changes.
//
// Make one with NewFindBar; the zero FindBar is not usable.
type FindBar struct {
	Flex
	// OnChange, if set, is called with the query and options when the
	// user edits the query or turns an option on or off (its button,
	// or Alt+C, Alt+W, Alt+R), so an app can remember them. SetQuery,
	// SetOptions and the query that opening the bar takes from the
	// selection do not call it.
	OnChange func(query string, o FindOptions)

	target findTarget
	quiet  bool // the program is setting the query

	bar        *Toolbar
	replRow    *Flex
	query      *TextField
	repl       *TextField
	toggles    [3]*findToggle
	count      *Label
	expand     *Button
	prev, next *Button
	replB      *Button
	replAllB   *Button
	closeB     *Button
	countMsg   int // what count shows from the Strings: one of the count* constants
	replaced   int // how many Replace All replaced, for countReplaced

	opts     FindOptions
	opened   bool
	re       *regexp.Regexp
	reErr    bool
	origin   int    // where typing in the query searches from
	back     Widget // had the keyboard when the bar opened
	unwatch  func()
	pending  func() // cancels a scheduled refresh
	pendOn   *Root  // whose timer it is
	total    int    // matches counted, up to FindCountLimit
	current  int    // 1-based index of the selected match, 0 for none
	overflow bool   // more than FindCountLimit
}

// NewFindBar returns a closed find bar over target, shown above
// content; nil content means target itself. content's Grow is raised to
// at least 1, so it fills the FindBar. target must be a
// *CodeEditor, *TextArea, *RichEditor, *DocView or *MarkdownView, or a
// *terminal.Output or *terminal.View (package widget/terminal, which is
// itself experimental), else NewFindBar panics. Over a terminal.View the
// bar also opens on Primary+Shift+F, since the view sends Primary+F to
// its program.
func NewFindBar(target, content Widget) *FindBar {
	f := &FindBar{target: newFindTarget(target)}
	if f.target == nil {
		panic("widget: NewFindBar: target must be a *CodeEditor, *TextArea, *RichEditor, *DocView or *MarkdownView")
	}
	if content == nil {
		content = target
	}
	f.Axis = Vertical
	f.Align = AlignStretch
	f.build()
	content.WidgetBase().Grow = max(content.WidgetBase().Grow, 1)
	f.SetChildren(f.bar, content)
	return f
}

func (f *FindBar) build() {
	f.query = NewTextField("")
	f.query.Grow = 1
	f.query.MinW = 120
	f.query.OnChange = func(string) {
		f.queryChanged()
		if !f.quiet {
			f.userChanged()
		}
	}
	f.query.OnKey = f.fieldKey
	f.repl = NewTextField("")
	f.repl.Grow = 1
	f.repl.MinW = 120
	f.repl.OnKey = f.fieldKey

	for i, text := range [3]string{"Aa", "ab", ".*"} {
		i := i
		t := newFindToggle(text, "", func(on bool) { f.setOption(i, on) })
		f.toggles[i] = t
	}
	f.count = NewLabel("")
	f.count.Muted = true
	f.count.MinW = 72
	f.count.Align = text.AlignCenter
	f.prev = NewIconButton(fromIcons(icons.ChevronUp), "", f.Previous)
	f.next = NewIconButton(fromIcons(icons.ChevronDown), "", f.Next)
	f.closeB = NewIconButton(closeIcon, "", f.Close)
	f.expand = NewIconButton(fromIcons(icons.ChevronRight), "", func() { f.showReplace(f.replRow.Hidden()) })
	f.replB = NewButton("", f.Replace)
	f.replB.Kind = ButtonFlat
	f.replAllB = NewButton("", func() { f.ReplaceAll() })
	f.replAllB.Kind = ButtonFlat

	gap := &findGap{like: f.expand}
	row := Row(f.expand, f.query, f.toggles[0], f.toggles[1], f.toggles[2], f.count, f.prev, f.next, f.closeB).WithGap(2).WithAlign(AlignCenter)
	f.replRow = Row(gap, f.repl, f.replB, f.replAllB).WithGap(2).WithAlign(AlignCenter)
	f.replRow.SetHidden(true)
	f.bar = NewToolbar(row, f.replRow)
	f.bar.Axis = Vertical
	f.bar.Align = AlignStretch
	f.bar.SetHidden(true)
	f.stringsChanged()
}

// stringsChanged takes the bar's text from the Root's Strings.
func (f *FindBar) stringsChanged() {
	str := stringsOf(f)
	f.query.Placeholder, f.query.Label = str.Find, str.Find
	f.repl.Placeholder, f.repl.Label = str.Replace, str.ReplaceWith
	for i, label := range [3]string{str.MatchCase, str.WholeWord, str.RegularExpression} {
		f.toggles[i].Label, f.toggles[i].Tooltip = label, label
	}
	f.prev.Label, f.prev.Tooltip = str.PreviousMatch, str.PreviousMatch
	f.next.Label, f.next.Tooltip = str.NextMatch, str.NextMatch
	f.closeB.Label, f.closeB.Tooltip = str.Close, str.Close
	f.replB.SetText(str.Replace)
	f.replAllB.SetText(str.ReplaceAll)
	f.bar.Label = str.FindAndReplace
	f.labelExpand()
	f.setCountMsg(f.countMsg)
}

// labelExpand names the button that shows or hides the replace row.
func (f *FindBar) labelExpand() {
	str := stringsOf(f)
	l := str.ShowReplace
	if !f.replRow.Hidden() {
		l = str.HideReplace
	}
	f.expand.Label, f.expand.Tooltip = l, l
}

// What a FindBar's count shows (countMsg), each from the Strings.
const (
	countNone      = iota // nothing
	countNoResults        // NoResults
	countInvalid          // InvalidPattern
	countPosition         // FindPosition of current and total
	countMatches          // FindMatches of total
	countReplaced         // FindReplaced of replaced
)

// setCountMsg shows m in the count, so that stringsChanged can show it
// again from a new table.
func (f *FindBar) setCountMsg(m int) {
	f.countMsg = m
	more := ""
	if f.overflow {
		more = "+"
	}
	var t string
	switch m {
	case countNoResults:
		t = stringsOf(f).NoResults
	case countInvalid:
		t = stringsOf(f).InvalidPattern
	case countPosition:
		t = formatString(f, func(s *Strings) string { return s.FindPosition },
			message.Args{"current": f.current, "total": f.total, "more": more})
	case countMatches:
		t = formatString(f, func(s *Strings) string { return s.FindMatches },
			message.Args{"count": f.total, "more": more})
	case countReplaced:
		t = formatString(f, func(s *Strings) string { return s.FindReplaced },
			message.Args{"count": f.replaced})
	}
	f.count.SetText(t)
}

// Open shows the bar with the query field focused and its text
// selected. If the target's selection is non-empty and on one line, it
// becomes the query (as plain text when Regexp is off, quoted when on).
func (f *FindBar) Open() { f.open(false) }

// OpenReplace is Open with the replacement field shown, when the target
// is editable.
func (f *FindBar) OpenReplace() { f.open(true) }

func (f *FindBar) open(replace bool) {
	if r := f.Root(); r != nil && !f.opened {
		f.back = r.Focus()
	}
	a, b := f.target.selection()
	f.origin = a
	if a < b && b-a <= 1000 {
		if s := f.target.text(a, b); !strings.ContainsAny(s, "\r\n") {
			if f.opts.Regexp {
				s = regexp.QuoteMeta(s)
			}
			f.setQuery(s)
		}
	}
	if !f.opened {
		f.opened = true
		f.bar.SetHidden(false)
		f.unwatch = f.target.watch(f.schedule)
		f.refresh()
	}
	f.showReplace(replace || !f.replRow.Hidden())
	f.query.Select(0, len(f.query.Text()))
	f.query.Focus()
}

// Close hides the bar, clears the highlights and gives the keyboard
// back to the widget that had it when the bar opened, or else to the
// target. The query and options are kept for the next Open, and for
// Next and Previous meanwhile.
func (f *FindBar) Close() {
	if !f.opened {
		return
	}
	f.opened = false
	if f.unwatch != nil {
		f.unwatch()
		f.unwatch = nil
	}
	if f.pending != nil {
		f.pending()
		f.pending = nil
	}
	f.target.mark(nil, [2]int{})
	focusIn := false
	if r := f.Root(); r != nil {
		if fw := r.Focus(); fw != nil && isAncestor(f.bar, fw) {
			focusIn = true
		}
	}
	f.bar.SetHidden(true)
	if r := f.Root(); r != nil && (focusIn || r.Focus() == nil) {
		back := f.back
		if back == nil || !canFocus(back, r) || isAncestor(f.bar, back) {
			back = f.target.widget()
		}
		r.SetFocus(back)
	}
	f.back = nil
}

// isAncestor reports whether a is w or holds it.
func isAncestor(a, w Widget) bool {
	for ; w != nil; w = w.WidgetBase().parent {
		if w == a {
			return true
		}
	}
	return false
}

// IsOpen reports whether the bar is shown.
func (f *FindBar) IsOpen() bool { return f.opened }

// Query returns the text searched for.
func (f *FindBar) Query() string { return f.query.Text() }

// SetQuery sets the text searched for and, when the bar is open,
// selects the first match from the target's selection on.
func (f *FindBar) SetQuery(s string) { f.setQuery(s) }

// setQuery sets the query for the program: the field's OnChange
// searches, but OnChange is not called.
func (f *FindBar) setQuery(s string) {
	f.quiet = true
	defer func() { f.quiet = false }()
	f.query.SetText(s)
}

// userChanged tells OnChange of the user's edit.
func (f *FindBar) userChanged() {
	if f.OnChange != nil {
		f.OnChange(f.query.Text(), f.opts)
	}
}

// Replacement returns the text Replace and ReplaceAll put in place of a
// match.
func (f *FindBar) Replacement() string { return f.repl.Text() }

// SetReplacement sets the text Replace and ReplaceAll put in place of a
// match: plain text, or with Regexp set a regexp.Expand template ($1,
// ${name}, $$ for a dollar sign).
func (f *FindBar) SetReplacement(s string) { f.repl.SetText(s) }

// Options returns how the query matches.
func (f *FindBar) Options() FindOptions { return f.opts }

// SetOptions sets how the query matches, and searches again when the
// bar is open.
func (f *FindBar) SetOptions(o FindOptions) {
	f.opts = o
	for i, on := range []bool{o.MatchCase, o.WholeWord, o.Regexp} {
		f.toggles[i].setOn(on)
	}
	f.queryChanged()
}

func (f *FindBar) setOption(i int, on bool) {
	o := f.opts
	switch i {
	case 0:
		o.MatchCase = on
	case 1:
		o.WholeWord = on
	case 2:
		o.Regexp = on
	}
	f.SetOptions(o)
	f.userChanged()
}

// Matches returns the 1-based index of the selected match (0 when the
// selection is not a match) and how many there are, as the count shows
// them; total stops at FindCountLimit.
func (f *FindBar) Matches() (current, total int) { return f.current, f.total }

// Pattern returns the compiled query, or nil when it is empty or not a
// valid regular expression. With WholeWord its own matching methods see
// only ASCII word characters (\b); CodeEditor.Find, ReplaceAll and
// MatchStyler take it as the bar does.
func (f *FindBar) Pattern() *regexp.Regexp { return f.re }

// Next selects the next match after the target's selection, wrapping
// around at the end.
func (f *FindBar) Next() { f.step(false) }

// Previous selects the match before the target's selection, wrapping
// around at the start.
func (f *FindBar) Previous() { f.step(true) }

func (f *FindBar) step(back bool) {
	if f.re == nil {
		f.compile()
	}
	if f.re == nil {
		return
	}
	a, b := f.target.selection()
	from := b
	if back {
		from = a
	}
	if s, e, ok := f.findWrap(from, back); ok {
		f.target.show(s, e)
		f.origin = s
	}
	f.refresh()
}

// findWrap finds the next match from from, wrapping around the end.
func (f *FindBar) findWrap(from int, back bool) (int, int, bool) {
	if s, e, ok := f.target.find(f.re, from, back); ok {
		return s, e, ok
	}
	if back {
		return f.target.find(f.re, f.target.length(), true)
	}
	return f.target.find(f.re, 0, false)
}

// Replace replaces the selected match with the replacement and selects
// the next match; when the selection is not a match it only selects the
// next one. It does nothing on a read-only target, nor when the
// replacement would pass the SetMaxLength of a TextArea or RichEditor
// (the match stays selected).
func (f *FindBar) Replace() {
	if f.re == nil || !f.target.editable() {
		return
	}
	a, b := f.target.selection()
	if s, e, ok := f.target.find(f.re, a, false); ok && s == a && e == b {
		var end int
		if t, isRich := f.target.(*richFind); isRich {
			end, ok = t.replaceMatch(f.re, f.template(), s, e)
		} else {
			with := f.expandMatch(s, e)
			end, ok = s+len(with), f.target.replace(s, e, with)
		}
		if !ok {
			return // refused (MaxLength): the match stays selected
		}
		if s2, e2, ok := f.findWrap(end, false); ok {
			f.target.show(s2, e2)
			f.origin = s2
		}
		f.refresh()
		return
	}
	f.Next()
}

// ReplaceAll replaces every match with the replacement, as one undo
// step, and returns how many it replaced. It does nothing on a
// read-only target, nor on a TextArea or RichEditor whose SetMaxLength
// the result would pass (it then replaces none and returns 0).
func (f *FindBar) ReplaceAll() int {
	if f.re == nil || !f.target.editable() {
		return 0
	}
	n := f.target.replaceAll(f.re, f.template())
	f.refresh()
	if n > 0 {
		f.replaced = n
		f.setCountMsg(countReplaced)
	}
	return n
}

// template is the replacement as a regexp.Expand template.
func (f *FindBar) template() string {
	s := f.repl.Text()
	if !f.opts.Regexp {
		s = strings.ReplaceAll(s, "$", "$$")
	}
	return s
}

// expandMatch returns the replacement for the match [s, e).
func (f *FindBar) expandMatch(s, e int) string {
	tmpl := f.template()
	var out []byte
	f.target.lines(s, func(ls int, line []byte) bool {
		for _, m := range findword.AllSubmatch(f.re, line) {
			if ls+m[0] == s && ls+m[1] == e {
				out = f.re.Expand(nil, []byte(tmpl), line, m)
				break
			}
		}
		return false
	})
	return string(out)
}

// compile builds f.re from the query and options.
func (f *FindBar) compile() {
	f.re, f.reErr = nil, false
	q := f.query.Text()
	if q == "" {
		return
	}
	re, err := findPattern(q, f.opts)
	if err != nil {
		f.reErr = true
		return
	}
	f.re = re
}

// findPattern compiles query as opts say.
func findPattern(query string, opts FindOptions) (*regexp.Regexp, error) {
	p := query
	if !opts.Regexp {
		p = regexp.QuoteMeta(p)
	}
	flags := ""
	if !opts.MatchCase {
		flags = `(?i)`
	}
	if opts.WholeWord {
		// By itself first: "a)|(b" is valid only inside the brackets.
		if re, err := regexp.Compile(flags + p); err != nil {
			return re, err
		}
		return regexp.Compile(findword.Pattern(flags, p))
	}
	return regexp.Compile(flags + p)
}

// queryChanged compiles the query and, while open, selects the first
// match from where the search started.
func (f *FindBar) queryChanged() {
	f.compile()
	if !f.opened {
		return
	}
	if f.re != nil {
		if s, e, ok := f.findWrap(f.origin, false); ok {
			f.target.show(s, e)
		}
	}
	f.refresh()
}

// schedule refreshes the count and highlights a moment after an edit.
func (f *FindBar) schedule() {
	r := f.Root()
	if r == nil || !f.opened || f.pending != nil && f.pendOn == r {
		return // a refresh on a window since closed never runs
	}
	f.pendOn = r
	f.pending = r.After(findRefreshDelay, func() {
		f.pending = nil
		if f.opened {
			f.refresh()
		}
	})
}

// refresh counts the matches, finds the selected one's index and
// highlights them all.
func (f *FindBar) refresh() {
	f.total, f.current, f.overflow = 0, 0, false
	if !f.opened || f.re == nil {
		f.target.mark(nil, [2]int{})
		if f.reErr {
			f.setCountMsg(countInvalid)
		} else {
			f.setCountMsg(countNone)
		}
		f.updateButtons()
		return
	}
	a, b := f.target.selection()
	cur := [2]int{-1, -1}
	f.target.lines(0, func(ls int, line []byte) bool {
		for _, m := range lineMatches(f.re, line) {
			if f.total == FindCountLimit {
				f.overflow = true
				return false
			}
			f.total++
			if ls+m[0] == a && ls+m[1] == b {
				f.current = f.total
				cur = [2]int{a, b}
			}
		}
		return true
	})
	f.target.mark(f.re, cur)
	switch {
	case f.total == 0:
		f.setCountMsg(countNoResults)
	case f.current > 0:
		f.setCountMsg(countPosition)
	default:
		f.setCountMsg(countMatches)
	}
	f.updateButtons()
}

func (f *FindBar) updateButtons() {
	none := f.total == 0
	f.prev.SetDisabled(none)
	f.next.SetDisabled(none)
	ro := !f.target.editable()
	f.replB.SetDisabled(none || ro)
	f.replAllB.SetDisabled(none || ro)
	f.expand.SetHidden(ro)
	if ro {
		f.replRow.SetHidden(true)
	}
}

// showReplace shows or hides the replacement row.
func (f *FindBar) showReplace(on bool) {
	on = on && f.target.editable()
	f.replRow.SetHidden(!on)
	if on {
		f.expand.Icon = fromIcons(icons.ChevronDown)
	} else {
		f.expand.Icon = fromIcons(icons.ChevronRight)
	}
	f.labelExpand()
	f.expand.Invalidate()
	if !on && f.repl.Focused() {
		f.query.Focus()
	}
}

// fieldKey handles Enter, Shift+Enter and Escape in the two fields.
func (f *FindBar) fieldKey(e *KeyEvent) bool {
	if !e.Pressed {
		return false
	}
	mods := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
	switch e.Key {
	case window.KeyEnter, window.KeyKPEnter:
		switch {
		case f.repl.Focused() && mods == window.ModPrimary|window.ModAlt:
			f.ReplaceAll()
		case f.repl.Focused() && mods == 0:
			f.Replace()
		case mods == window.ModShift:
			f.Previous()
		case mods == 0:
			f.Next()
		default:
			return false
		}
		return true
	case window.KeyEscape:
		if mods == 0 {
			f.Close()
			return true
		}
	}
	return false
}

// Event handles the bar's shortcuts for keys pressed anywhere inside
// the FindBar (Widget); see FindBar.
func (f *FindBar) Event(e Event) bool {
	k, ok := e.(*KeyEvent)
	if !ok || !k.Pressed {
		return false
	}
	alt := window.ModAlt
	if macKeys {
		alt = window.ModPrimary | window.ModAlt
	}
	switch {
	case k.Shortcut(window.ModPrimary, window.KeyF),
		f.shiftF() && k.Shortcut(window.ModPrimary|window.ModShift, window.KeyF):
		f.Open()
	case k.Shortcut(window.ModPrimary|window.ModAlt, window.KeyF),
		!macKeys && k.Shortcut(window.ModPrimary, window.KeyH):
		f.OpenReplace()
	case k.Shortcut(0, window.KeyF3), k.Shortcut(window.ModPrimary, window.KeyG):
		f.Next()
	case k.Shortcut(window.ModShift, window.KeyF3), k.Shortcut(window.ModPrimary|window.ModShift, window.KeyG):
		f.Previous()
	case f.opened && k.Shortcut(0, window.KeyEscape):
		f.Close()
	case f.opened && k.Shortcut(alt, window.KeyC):
		f.toggles[0].click()
	case f.opened && k.Shortcut(alt, window.KeyW):
		f.toggles[1].click()
	case f.opened && k.Shortcut(alt, window.KeyR):
		f.toggles[2].click()
	default:
		return false
	}
	return true
}

// shiftF reports whether Primary+Shift+F also opens the bar: for a
// target that passes Primary+F on to a program (a terminal).
func (f *FindBar) shiftF() bool {
	h, ok := f.target.(hookFind)
	return ok && h.t.SendsPrimaryF()
}

// findGap is an empty space as wide as like, lining the replacement
// field up under the query.
type findGap struct {
	Base
	like Widget
}

// Measure returns like's width (Widget).
func (g *findGap) Measure(c Constraints) Size {
	return c.Clamp(Size{W: g.like.Measure(Constraints{MaxW: Inf, MaxH: Inf}).W})
}

// findToggle is a small button that stays pressed: the bar's match
// case, whole word and regular expression switches.
type findToggle struct {
	Button
	on       bool
	onChange func(bool)
}

func newFindToggle(text, label string, onChange func(bool)) *findToggle {
	t := &findToggle{onChange: onChange}
	t.text = text
	t.Kind = ButtonFlat
	t.Label, t.Tooltip = label, label
	t.OnClick = t.click
	t.SetFocusable(true)
	return t
}

func (t *findToggle) click() {
	t.setOn(!t.on)
	if t.onChange != nil {
		t.onChange(t.on)
	}
}

func (t *findToggle) setOn(on bool) {
	if on != t.on {
		t.on = on
		t.Invalidate()
	}
}

// Paint draws the button with an accent tint while pressed.
func (t *findToggle) Paint(p *Painter) {
	if t.on {
		th := p.Theme
		r := t.Bounds()
		p.FillRound(r, th.Radius, Mix(th.Window, th.Accent, 0.25))
		p.StrokeRound(r, th.Radius, th.BorderWidth, th.Accent)
	}
	t.Button.Paint(p)
}

// Access describes the toggle as a toggle button, pressed while on.
func (t *findToggle) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleToggleButton
	c.Node.Name = t.Label
	c.Node.States |= a11y.Checkable
	if t.on {
		c.Node.States |= a11y.Pressed | a11y.Checked
	}
	c.Node.Actions = []a11y.Action{a11y.Click}
}

// findStyler marks the matches of re in a CodeEditor, TextArea or
// RichEditor, in the theme of owner as it is when the line is styled.
type findStyler struct {
	re    *regexp.Regexp
	owner Widget
	rich  bool // a RichEditor: search richPieces of the line
	// The current match is bytes [curA, curB) of line curLine.
	curLine, curA, curB int
}

// TextChanged does nothing: matches are found per line when styled.
func (s *findStyler) TextChanged(start, end int, text string) {}

// StyleLine returns a background for each match in line.
func (s *findStyler) StyleLine(i int, line string) []TextStyle {
	if s.re == nil || line == "" {
		return nil
	}
	bg, cbg := DarkPalette.Highlight, DarkPalette.Warning
	if th := s.owner.WidgetBase().Theme(); th != nil {
		bg, cbg = matchBackground(th), currentMatchBackground(th)
	}
	var out []TextStyle
	mark := func(ls int, line []byte) bool {
		for _, m := range lineMatches(s.re, line) {
			c := bg
			if i == s.curLine && ls+m[0] == s.curA && ls+m[1] == s.curB {
				c = cbg
			}
			out = append(out, TextStyle{Start: ls + m[0], End: ls + m[1], Background: c})
		}
		return true
	}
	if s.rich {
		richPieces(line, 0, mark)
	} else {
		mark(0, []byte(line))
	}
	return out
}

// withFindMarks layers the find marks of line i, if any, over styles.
func withFindMarks(marks TextStyler, i int, line string, styles []TextStyle) []TextStyle {
	if marks == nil {
		return styles
	}
	mk := marks.StyleLine(i, line)
	switch {
	case len(mk) == 0:
		return styles
	case len(styles) == 0:
		return mk
	}
	return layerStyles(line, [][]TextStyle{styles, mk})
}

// findTarget is what a FindBar searches.
type findTarget interface {
	// lines calls f with each line from the one holding from to the
	// end, without its line break, and the offset where it starts,
	// until f returns false. f must not keep line.
	lines(from int, f func(ls int, line []byte) bool)
	// find is CodeEditor.Find.
	find(re *regexp.Regexp, from int, backward bool) (start, end int, ok bool)
	length() int
	text(a, b int) string
	selection() (start, end int)
	// show selects [start, end) and scrolls it into view.
	show(start, end int)
	editable() bool
	replace(start, end int, s string) bool // false when refused (MaxLength)
	replaceAll(re *regexp.Regexp, repl string) int
	// mark highlights every match of re, and the match cur (bytes
	// [cur[0], cur[1]) of the text) more strongly; nil clears.
	mark(re *regexp.Regexp, cur [2]int)
	// watch calls f after each change to the text until cancelled.
	watch(f func()) (cancel func())
	widget() Widget
}

func newFindTarget(w Widget) findTarget {
	switch t := w.(type) {
	case *CodeEditor:
		return &codeFind{c: t}
	case *TextArea:
		return &areaFind{a: t}
	case *RichEditor:
		return &richFind{areaFind{a: t.area}, t}
	case *DocView:
		return &docFind{d: t}
	case *MarkdownView:
		return &docFind{d: &t.DocView, w: t}
	}
	return hookTarget(w)
}

// findInLines is find for targets without a faster way: it reads every
// line before from (backward) or after it (forward).
func findInLines(t findTarget, re *regexp.Regexp, from int, backward bool) (start, end int, ok bool) {
	if re == nil {
		return 0, 0, false
	}
	from = max(0, min(from, t.length()))
	if !backward {
		t.lines(from, func(ls int, line []byte) bool {
			for _, m := range lineMatches(re, line) {
				if ls+m[0] >= from {
					start, end, ok = ls+m[0], ls+m[1], true
					return false
				}
			}
			return true
		})
		return
	}
	t.lines(0, func(ls int, line []byte) bool {
		if ls >= from && ls > 0 {
			return false
		}
		for _, m := range lineMatches(re, line) {
			if ls+m[0] < from {
				start, end, ok = ls+m[0], ls+m[1], true
			}
		}
		return true
	})
	return
}

// stringLines is lines over s, a whole text in memory.
func stringLines(s string, from int, f func(ls int, line []byte) bool) {
	from = max(0, min(from, len(s)))
	ls := strings.LastIndexByte(s[:from], '\n') + 1
	b := []byte(s[ls:])
	for {
		i := indexNL(b)
		if i < 0 {
			f(ls, b)
			return
		}
		if !f(ls, trimCR(b[:i])) {
			return
		}
		ls += i + 1
		b = b[i+1:]
	}
}

// codeFind is a CodeEditor's findTarget.
type codeFind struct {
	c *CodeEditor
	// shown is the match show last selected in the text of version ver,
	// and sel what it selected, which is more when a match starts or
	// ends inside a grapheme cluster.
	shown, sel [2]int
	ver        uint64
}

func (t *codeFind) lines(from int, f func(int, []byte) bool) {
	t.c.flush()
	snap := t.c.buf.Snapshot()
	from = t.c.clampOff(from)
	codeLines(snap, snap.LineStart(snap.LineOf(from)), snap.Len(), f)
}

func (t *codeFind) find(re *regexp.Regexp, from int, back bool) (int, int, bool) {
	return t.c.Find(re, from, back)
}
func (t *codeFind) length() int          { return t.c.buf.Len() }
func (t *codeFind) text(a, b int) string { return t.c.slice(a, b) }
func (t *codeFind) selection() (int, int) {
	a, b := t.c.Selection()
	if a < b && t.sel == [2]int{a, b} && t.ver == t.c.buf.Version() {
		return t.shown[0], t.shown[1]
	}
	return a, b
}

// show selects whole grapheme clusters, as areaFind.show does.
func (t *codeFind) show(s, e int) {
	end := t.c.snapOff(e)
	if end < e {
		end = t.c.nextGrapheme(end)
	}
	t.c.Select(s, end)
	a, b := t.c.Selection()
	t.shown, t.sel, t.ver = [2]int{s, e}, [2]int{a, b}, t.c.buf.Version()
}
func (t *codeFind) editable() bool                  { return !t.c.readOnly }
func (t *codeFind) replace(s, e int, r string) bool { t.c.Replace(s, e, r); return true }
func (t *codeFind) replaceAll(re *regexp.Regexp, repl string) int {
	return t.c.ReplaceAll(re, repl)
}
func (t *codeFind) widget() Widget { return t.c }

func (t *codeFind) mark(re *regexp.Regexp, cur [2]int) {
	if re == nil {
		if t.c.findMarks == nil {
			return
		}
		t.c.findMarks = nil
	} else {
		st := &findStyler{re: re, owner: t.c, curLine: -1}
		if cur[0] >= 0 && cur[1] <= t.c.buf.Len() {
			st.curLine = t.c.buf.LineOf(cur[0])
			ls := t.c.buf.LineStart(st.curLine)
			st.curA, st.curB = cur[0]-ls, cur[1]-ls
		}
		t.c.findMarks = st
	}
	t.c.Restyle()
}

func (t *codeFind) watch(f func()) func() {
	return t.c.buf.Watch(func(buffer.Change) { f() })
}

// areaFind is a TextArea's findTarget.
type areaFind struct {
	a *TextArea
	// shown is the match show last selected in shownIn, the text, and sel
	// what it selected, which is more when a match ends inside a
	// grapheme cluster.
	shown, sel [2]int
	shownIn    string
}

func (t *areaFind) lines(from int, f func(int, []byte) bool) { stringLines(t.a.ed.text, from, f) }
func (t *areaFind) find(re *regexp.Regexp, from int, back bool) (int, int, bool) {
	return findInLines(t, re, from, back)
}
func (t *areaFind) length() int { return len(t.a.ed.text) }
func (t *areaFind) text(a, b int) string {
	n := len(t.a.ed.text)
	return t.a.ed.text[max(0, min(a, n)):max(0, min(b, n))]
}
func (t *areaFind) selection() (int, int) {
	a, b := t.a.Selection()
	if a < b && t.sel == [2]int{a, b} && t.shownIn == t.a.ed.text {
		return t.shown[0], t.shown[1]
	}
	return a, b
}

// show selects whole grapheme clusters: a selection cut back to the
// start of the one a match ends in would be empty and hold Next there.
func (t *areaFind) show(s, e int) {
	t.a.Select(s, t.a.ed.snapUp(max(0, e)))
	a, b := t.a.Selection()
	t.shown, t.sel, t.shownIn = [2]int{s, e}, [2]int{a, b}, t.a.ed.text
}
func (t *areaFind) editable() bool { return !t.a.ed.readOnly }
func (t *areaFind) replace(s, e int, r string) bool {
	s, e, r = t.a.ed.widened(s, e, r)
	if !t.a.cmdFits(s, e, r) {
		return false // MaxLength refuses it
	}
	t.a.Replace(s, e, r)
	return true
}
func (t *areaFind) widget() Widget { return t.a }

// replaceAll replaces the span from the first match to the end of the
// last at once, so it is one undo step.
func (t *areaFind) replaceAll(re *regexp.Regexp, repl string) int {
	if re == nil {
		return 0
	}
	var out []byte
	var edits []richEdit // for the caret
	first, last, n := -1, 0, 0
	tmpl := []byte(repl)
	src := t.a.ed.text
	t.lines(0, func(ls int, line []byte) bool {
		for _, m := range findword.AllSubmatch(re, line) {
			if m[0] == m[1] {
				continue
			}
			if first < 0 {
				first, last = ls+m[0], ls+m[0]
			}
			out = append(out, src[last:ls+m[0]]...)
			from := len(out)
			out = re.Expand(out, tmpl, line, m)
			last = ls + m[1]
			edits = append(edits, richEdit{a: ls + m[0], b: last, s: string(out[from:])})
			n++
		}
		return true
	})
	if n == 0 {
		return 0
	}
	first, last, with := t.a.ed.widened(first, last, string(out))
	if !t.a.cmdFits(first, last, with) {
		return 0 // MaxLength refuses the whole edit
	}
	want := src[:first] + with + src[last:]
	caret, anchor := movedBy(edits, t.a.ed.caret), movedBy(edits, t.a.ed.anchor)
	t.a.Replace(first, last, with)
	if t.a.ed.text == want { // OnChange may have changed it
		t.a.ed.setCaret(caret, anchor)
		t.a.sync(false)
	}
	return n
}

func (t *areaFind) mark(re *regexp.Regexp, cur [2]int) { t.markAs(re, cur, false) }

func (t *areaFind) markAs(re *regexp.Regexp, cur [2]int, rich bool) {
	if re == nil {
		if t.a.ed.findMarks == nil {
			return
		}
		t.a.ed.findMarks = nil
	} else {
		st := &findStyler{re: re, owner: t.a, rich: rich, curLine: -1}
		if s := t.a.ed.text; cur[0] >= 0 && cur[1] <= len(s) {
			st.curLine = strings.Count(s[:cur[0]], "\n")
			ls := strings.LastIndexByte(s[:cur[0]], '\n') + 1
			st.curA, st.curB = cur[0]-ls, cur[1]-ls
		}
		t.a.ed.findMarks = st
	}
	t.a.Restyle()
}

// watch installs f as the editor's find hook. The editor holds one
// callback, so a second FindBar on the same TextArea takes over the hook.
func (t *areaFind) watch(f func()) func() {
	t.a.ed.findHook = f
	return func() { t.a.ed.findHook = nil }
}

// richFind is a RichEditor's findTarget: its TextArea's, with lines that
// end at hard line breaks and pictures too, and edits that keep formats.
type richFind struct {
	areaFind
	e *RichEditor
}

func (t *richFind) lines(from int, f func(int, []byte) bool) { richPieces(t.e.Text(), from, f) }
func (t *richFind) find(re *regexp.Regexp, from int, back bool) (int, int, bool) {
	return findInLines(t, re, from, back)
}

// text gives pictures and hard line breaks as line breaks, so Open does
// not take a selection holding one, which nothing matches, as the query.
func (t *richFind) text(a, b int) string {
	return strings.NewReplacer("\u2028", "\n", "\uFFFC", "\n").Replace(t.areaFind.text(a, b))
}

func (t *richFind) mark(re *regexp.Regexp, cur [2]int) { t.markAs(re, cur, true) }

// replaceMatch replaces the match [s, e) with the expansion of repl, and
// returns where the new text ends, or false when it does not fit.
func (t *richFind) replaceMatch(re *regexp.Regexp, repl string, s, e int) (end int, ok bool) {
	var edits []richEdit
	t.lines(s, func(ls int, line []byte) bool {
		for _, m := range findword.AllSubmatch(re, line) {
			if ls+m[0] == s && ls+m[1] == e {
				edits = t.e.doc.matchEdits(t.e.Text(), ls, m, templateParts(re, repl))
				break
			}
		}
		return false
	})
	if !t.e.replaceMany(edits, nil) {
		return 0, false
	}
	return movedBy(edits, e), true
}

func (t *richFind) replaceAll(re *regexp.Regexp, repl string) int {
	if re == nil {
		return 0
	}
	var edits []richEdit
	n := 0
	parts := templateParts(re, repl)
	t.lines(0, func(ls int, line []byte) bool {
		for _, m := range findword.AllSubmatch(re, line) {
			if m[0] < m[1] {
				edits = append(edits, t.e.doc.matchEdits(t.e.Text(), ls, m, parts)...)
				n++
			}
		}
		return true
	})
	if !t.e.replaceMany(edits, nil) {
		return 0
	}
	return n
}

// docFind is a DocView's findTarget. Its text is the text of every
// paragraph (RichText) in the view, in order, each followed by a line
// break.
type docFind struct {
	d   *DocView
	w   Widget    // the widget given, for focus (a MarkdownView)
	cur *RichText // the paragraph show last selected in
}

// paras returns the view's paragraphs in order, with the offset where
// each starts.
func (t *docFind) paras() ([]*RichText, []int) {
	var ps []*RichText
	var offs []int
	n := 0
	Walk(t.d, func(w Widget) bool {
		if rt, ok := w.(*RichText); ok {
			ps = append(ps, rt)
			offs = append(offs, n)
			n += len(rt.Text()) + 1
			return false
		}
		return true
	})
	return ps, offs
}

func (t *docFind) lines(from int, f func(int, []byte) bool) {
	ps, offs := t.paras()
	for i, p := range ps {
		end := offs[i] + len(p.Text())
		if end < from {
			continue
		}
		stop := false
		stringLines(p.Text(), from-offs[i], func(ls int, line []byte) bool {
			if !f(offs[i]+ls, line) {
				stop = true
				return false
			}
			return true
		})
		if stop {
			return
		}
	}
}

func (t *docFind) find(re *regexp.Regexp, from int, back bool) (int, int, bool) {
	return findInLines(t, re, from, back)
}

func (t *docFind) length() int {
	ps, offs := t.paras()
	if len(ps) == 0 {
		return 0
	}
	return offs[len(ps)-1] + len(ps[len(ps)-1].Text())
}

func (t *docFind) text(a, b int) string {
	var sb strings.Builder
	t.lines(a, func(ls int, line []byte) bool {
		if ls >= b {
			return false
		}
		lo, hi := max(a-ls, 0), min(b-ls, len(line))
		if lo < hi {
			if sb.Len() > 0 {
				sb.WriteByte('\n')
			}
			sb.Write(line[lo:hi])
		}
		return true
	})
	return sb.String()
}

// selection is the selection in the paragraph show last selected in,
// else in the first paragraph that has one, else empty at the start.
func (t *docFind) selection() (int, int) {
	ps, offs := t.paras()
	for i, p := range ps {
		if p == t.cur {
			a, b := p.Selection()
			return offs[i] + a, offs[i] + b
		}
	}
	for i, p := range ps {
		if a, b := p.Selection(); a < b {
			return offs[i] + a, offs[i] + b
		}
	}
	return 0, 0
}

func (t *docFind) show(s, e int) {
	ps, offs := t.paras()
	for i, p := range ps {
		end := offs[i] + len(p.Text())
		if s < offs[i] || s > end {
			if a, b := p.Selection(); a < b {
				p.Select(0, 0)
			}
			continue
		}
		p.Select(s-offs[i], e-offs[i])
		t.cur = p
		revealText(p, s-offs[i])
	}
}

// revealText scrolls every ScrollView around rt so that the line
// holding byte a of its text shows.
func revealText(rt *RichText, a int) {
	if rt.root == nil {
		return
	}
	l := rt.layoutFor(rt.rect.W)
	r := gfx.Rect{W: rt.rect.W, H: rt.rect.H}
	for k := range l.Lines {
		ln := &l.Lines[k]
		if a >= ln.Start && a <= ln.End {
			r = gfx.Rect{Y: ln.Y - ln.Ascent, W: rt.rect.W, H: ln.Ascent + ln.Descent}
			break
		}
	}
	for p := rt.parent; p != nil; p = p.WidgetBase().parent {
		sv, ok := p.(*ScrollView)
		if !ok || len(sv.children) == 0 {
			continue
		}
		wr := rt.WindowRect()
		o := sv.contentOrigin()
		sv.s.reveal(gfx.Rect{X: wr.X - o.X + r.X, Y: wr.Y - o.Y + r.Y - 8, W: r.W, H: r.H + 16})
	}
}

func (t *docFind) editable() bool                        { return false }
func (t *docFind) replace(int, int, string) bool         { return false }
func (t *docFind) replaceAll(*regexp.Regexp, string) int { return 0 }
func (t *docFind) widget() Widget {
	if t.w != nil {
		return t.w
	}
	return t.d
}

func (t *docFind) mark(re *regexp.Regexp, _ [2]int) {
	ps, _ := t.paras()
	for _, p := range ps {
		var marks [][2]int
		if re != nil {
			stringLines(p.Text(), 0, func(ls int, line []byte) bool {
				for _, m := range lineMatches(re, line) {
					marks = append(marks, [2]int{ls + m[0], ls + m[1]})
				}
				return true
			})
		}
		if len(marks) > 0 || len(p.marks) > 0 {
			p.marks = marks
			p.Invalidate()
		}
	}
}

// watch installs f as the view's find hook. The view holds one
// callback, so a second FindBar on the same DocView takes over the hook.
func (t *docFind) watch(f func()) func() {
	t.d.findHook = f
	return func() { t.d.findHook = nil }
}
