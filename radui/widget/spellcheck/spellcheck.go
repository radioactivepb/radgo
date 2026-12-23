// Package spellcheck marks misspelled words in a radui TextArea or
// RichEditor with a wavy underline and offers corrections, using radlib-go's text/spell
// (Hunspell dictionaries, as LibreOffice, Firefox and most Linux
// desktops install them).
//
// # Quick start
//
// Check a TextArea against an installed dictionary:
//
//	d, err := spell.OpenLang("en_US")
//	c := spellcheck.New(d)
//	editor.SetStyler(c) // or widget.CombineStylers(highlighter, c)
//	editor.ContextMenu = func() []*widget.MenuItem {
//		return append(c.Menu(editor, nil), editor.EditMenu()...)
//	}
//
// A RichEditor takes the same Checker with its SetStyler; its menu comes
// from MenuFor:
//
//	rich.SetStyler(c)
//	rich.ContextMenu = func() []*widget.MenuItem {
//		return append(c.MenuFor(rich, nil), rich.EditMenu()...)
//	}
//
// Code in it is not checked.
//
// Lines are checked as they are laid out and the results kept by line
// text, so typing re-checks only the line being edited. URLs and email
// addresses are skipped; Ignore skips anything else that is not prose,
// such as code (syntax.Highlighter.HasScope tells where that is).
//
// It needs a Hunspell dictionary on disk (spell.OpenLang finds the
// installed ones); without one there is nothing to check against. It
// checks words, not grammar.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"), except for what this documentation or a
// symbol's documentation marks experimental.
package spellcheck

import (
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/text/spell"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
)

// Checker is a widget.TextStyler that underlines misspelled words. Use
// it from the UI goroutine (it is not safe for concurrent use). Make one
// with New; the zero Checker is not usable.
type Checker struct {
	// Color is the wavy underline's colour; zero means red.
	Color gfx.Color
	// Ignore, if set, skips a misspelling at bytes [start, end) of line
	// i: code, links or other text that is not prose. Results are cached
	// by line text before Ignore applies, so Ignore may depend on more
	// than the line (the line's syntax, say).
	Ignore func(line, start, end int) bool
	// CheckURLs checks the words of URLs and email addresses too; by
	// default they are skipped. Call Forget after changing it.
	CheckURLs bool

	dict      *spell.Dictionary
	cur, prev map[string][]spell.Misspelling
	curBytes  int        // bytes of the lines that key cur
	long      []longLine // the last lines too long for cur, newest first
	off       bool
}

// The cache holds two generations, cur and prev; when cur reaches
// cacheLines lines or cacheBytes bytes of line text, it becomes prev and
// the old prev is dropped. The byte bound matters for long lines: an
// editor passes the whole line after each keystroke in it, so a count
// of lines alone let every edited version of a long line stay
// (radui-go issue #217). A line longer than cacheLongLine is not put in
// cur at all but kept in long, which holds the last cacheLongLines of
// them, so that painting one again does not check it again.
const (
	cacheLines     = 20000
	cacheBytes     = 4 << 20
	cacheLongLine  = 64 << 10
	cacheLongLines = 4
)

// longLine is a line too long for the cache's maps and its result.
type longLine struct {
	line string
	m    []spell.Misspelling
}

// New returns a checker using dictionary d. With a nil d it marks
// nothing until SetDictionary gives it one.
func New(d *spell.Dictionary) *Checker {
	return &Checker{dict: d, cur: map[string][]spell.Misspelling{}}
}

// Dictionary returns the dictionary.
func (c *Checker) Dictionary() *spell.Dictionary { return c.dict }

// SetDictionary switches dictionaries (another language); call
// TextArea.Restyle afterwards.
func (c *Checker) SetDictionary(d *spell.Dictionary) {
	c.dict = d
	c.Forget()
}

// SetEnabled turns the marks off or on; call TextArea.Restyle
// afterwards.
func (c *Checker) SetEnabled(on bool) { c.off = !on }

// Enabled reports whether marks are shown.
func (c *Checker) Enabled() bool { return !c.off }

// Forget drops the cached results, after the word list changed (Add,
// Remove); call TextArea.Restyle afterwards. AddWord does both.
func (c *Checker) Forget() {
	c.cur, c.prev, c.curBytes = map[string][]spell.Misspelling{}, nil, 0
	c.long = nil
}

// TextChanged is part of widget.TextStyler; lines are checked when
// styled, so it has nothing to do.
func (c *Checker) TextChanged(start, end int, text string) {}

// misspellings returns the misspelled words of a line, cached.
func (c *Checker) misspellings(line string) []spell.Misspelling {
	if len(line) > cacheLongLine {
		for k, l := range c.long {
			if l.line == line {
				copy(c.long[1:k+1], c.long[:k])
				c.long[0] = l
				return l.m
			}
		}
		l := longLine{line, c.check(line)}
		if len(c.long) < cacheLongLines {
			c.long = append(c.long, longLine{})
		}
		copy(c.long[1:], c.long)
		c.long[0] = l
		return l.m
	}
	if m, ok := c.cur[line]; ok {
		return m
	}
	m, ok := c.prev[line]
	if !ok {
		m = c.check(line)
	}
	if len(c.cur) >= cacheLines || c.curBytes+len(line) > cacheBytes {
		c.prev, c.cur, c.curBytes = c.cur, map[string][]spell.Misspelling{}, 0
	}
	c.cur[line] = m
	c.curBytes += len(line)
	return m
}

// check returns the misspelled words of a line, uncached.
func (c *Checker) check(line string) []spell.Misspelling {
	m := c.dict.Misspellings(line)
	if !c.CheckURLs {
		m = slices.DeleteFunc(m, func(w spell.Misspelling) bool {
			return inURL(line, w.Start, w.End)
		})
	}
	return m
}

// inURL reports whether bytes [s, e) of line are part of a URL or an
// email address: a run of text between spaces and brackets that holds
// "://", starts with "www." or "mailto:", or has an "@" with a dot
// after it.
func inURL(line string, s, e int) bool {
	delim := func(b byte) bool { return strings.IndexByte(" \t<>()[]{}\"'`", b) >= 0 }
	for s > 0 && !delim(line[s-1]) {
		s--
	}
	for e < len(line) && !delim(line[e]) {
		e++
	}
	f := line[s:e]
	if strings.Contains(f, "://") || strings.HasPrefix(f, "mailto:") ||
		len(f) > 4 && strings.EqualFold(f[:4], "www.") {
		return true
	}
	at := strings.IndexByte(f, '@')
	return at > 0 && strings.Contains(f[at+1:], ".")
}

// StyleLine marks the misspelled words of line i (widget.TextStyler).
func (c *Checker) StyleLine(i int, line string) []widget.TextStyle {
	if c.off || c.dict == nil || strings.TrimSpace(line) == "" {
		return nil
	}
	col := c.Color
	if col.A == 0 {
		col = gfx.RGB(224, 27, 36)
	}
	var out []widget.TextStyle
	for _, m := range c.misspellings(line) {
		if c.Ignore != nil && c.Ignore(i, m.Start, m.End) {
			continue
		}
		out = append(out, widget.TextStyle{Start: m.Start, End: m.End, Wavy: col})
	}
	return out
}

// WordAt returns the misspelled word of text at byte offset i, and
// where it is; ok is false if the word there is spelled right (or there
// is none).
func (c *Checker) WordAt(text string, i int) (start, end int, word string, ok bool) {
	if c.dict == nil {
		return 0, 0, "", false
	}
	ls := strings.LastIndexByte(text[:min(i, len(text))], '\n') + 1
	le := strings.IndexByte(text[ls:], '\n')
	if le < 0 {
		le = len(text)
	} else {
		le += ls
	}
	for _, m := range c.misspellings(text[ls:le]) {
		if i >= ls+m.Start && i <= ls+m.End {
			return ls + m.Start, ls + m.End, m.Word, true
		}
	}
	return 0, 0, "", false
}

// Target is an editor whose text a Checker checks: a *widget.TextArea,
// a *widget.RichEditor or a *widget.CodeEditor. Offsets are bytes into
// Text. When it also has the method IsCode(start, end int) bool, as
// RichEditor does, MenuFor offers nothing for words that are code.
//
// Experimental: new in 0.4; it may get more methods.
type Target interface {
	// Text returns the text.
	Text() string
	// Selection returns the selected range, start = end = the caret when
	// nothing is selected.
	Selection() (start, end int)
	// Select selects from anchor to caret.
	Select(anchor, caret int)
	// Replace replaces [start, end) with s as one undo step.
	Replace(start, end int, s string)
	// ReadOnly reports whether the user may not edit the text.
	ReadOnly() bool
	// Restyle has the text marked again.
	Restyle()
}

// AddWord adds word to the dictionary for this run, forgets cached
// results and restyles area. Keep a personal word list yourself to add
// the words again at the next start. area may be nil. The checker must
// have a dictionary.
func (c *Checker) AddWord(area *widget.TextArea, word string) {
	if area == nil {
		c.AddWordTo(nil, word)
		return
	}
	c.AddWordTo(area, word)
}

// AddWordTo is AddWord for any Target, or none when t is nil.
//
// Experimental: new in 0.4.
func (c *Checker) AddWordTo(t Target, word string) {
	c.dict.Add(word)
	c.Forget()
	if t != nil {
		t.Restyle()
	}
}

// Menu returns context menu items for the misspelled word at area's
// caret: up to five suggestions that replace it, and "Add to
// Dictionary", which calls onAdd (to save the word) after AddWord. It
// returns nil, so the menu shows only what else it holds, when the
// caret is not on a misspelled word. In a read-only area the
// suggestions are disabled.
func (c *Checker) Menu(area *widget.TextArea, onAdd func(word string)) []*widget.MenuItem {
	return c.MenuFor(area, onAdd)
}

// MenuFor is Menu for any Target.
//
// Experimental: new in 0.4.
func (c *Checker) MenuFor(t Target, onAdd func(word string)) []*widget.MenuItem {
	if c.off {
		return nil
	}
	text := t.Text()
	caret, _ := t.Selection()
	start, end, word, ok := c.WordAt(text, caret)
	if !ok {
		return nil
	}
	if code, has := t.(interface{ IsCode(start, end int) bool }); has && code.IsCode(start, end) {
		return nil
	}
	readOnly := t.ReadOnly()
	var items []*widget.MenuItem
	sugg := c.dict.Suggest(word)
	if len(sugg) > 5 {
		sugg = sugg[:5]
	}
	for _, s := range sugg {
		items = append(items, &widget.MenuItem{Label: s, Disabled: readOnly, Action: func() {
			t.Replace(start, end, s)
			t.Select(start+len(s), start+len(s))
		}})
	}
	if len(sugg) == 0 {
		items = append(items, &widget.MenuItem{Label: "No suggestions", Disabled: true})
	}
	items = append(items, &widget.MenuItem{Label: "Add “" + word + "” to Dictionary", Action: func() {
		c.AddWordTo(t, word)
		if onAdd != nil {
			onAdd(word)
		}
	}}, widget.Sep())
	return items
}
