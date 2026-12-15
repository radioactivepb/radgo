// Package spellcheck marks misspelled words in a radui TextArea with a
// wavy underline and offers corrections, using radlib-go's text/spell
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
// Lines are checked as they are laid out and the results kept by line
// text, so typing re-checks only the line being edited. URLs and email
// addresses are skipped; Ignore skips anything else that is not prose,
// such as code (syntax.Highlighter.HasScope tells where that is).
//
// It needs a Hunspell dictionary on disk (spell.OpenLang finds the
// installed ones); without one there is nothing to check against. It
// checks words, not grammar.
package spellcheck

import (
	"slices"
	"strings"

	"git.radon.win/radon/radlib-go/v2/text/spell"
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/widget"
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
	off       bool
}

// cacheLines is how many distinct lines the cache holds before it
// starts forgetting the least recently checked.
const cacheLines = 20000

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
	c.cur, c.prev = map[string][]spell.Misspelling{}, nil
}

// TextChanged is part of widget.TextStyler; lines are checked when
// styled, so it has nothing to do.
func (c *Checker) TextChanged(start, end int, text string) {}

// misspellings returns the misspelled words of a line, cached.
func (c *Checker) misspellings(line string) []spell.Misspelling {
	if m, ok := c.cur[line]; ok {
		return m
	}
	m, ok := c.prev[line]
	if !ok {
		m = c.dict.Misspellings(line)
		if !c.CheckURLs {
			m = slices.DeleteFunc(m, func(w spell.Misspelling) bool {
				return inURL(line, w.Start, w.End)
			})
		}
	}
	if len(c.cur) >= cacheLines {
		c.prev, c.cur = c.cur, map[string][]spell.Misspelling{}
	}
	c.cur[line] = m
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

// AddWord adds word to the dictionary for this run, forgets cached
// results and restyles area. Keep a personal word list yourself to add
// the words again at the next start. area may be nil. The checker must
// have a dictionary.
func (c *Checker) AddWord(area *widget.TextArea, word string) {
	c.dict.Add(word)
	c.Forget()
	if area != nil {
		area.Restyle()
	}
}

// Menu returns context menu items for the misspelled word at area's
// caret: up to five suggestions that replace it, and "Add to
// Dictionary", which calls onAdd (to save the word) after AddWord. It
// returns nil, so the menu shows only what else it holds, when the
// caret is not on a misspelled word.
func (c *Checker) Menu(area *widget.TextArea, onAdd func(word string)) []*widget.MenuItem {
	if c.off {
		return nil
	}
	text := area.Text()
	caret, _ := area.Selection()
	start, end, word, ok := c.WordAt(text, caret)
	if !ok {
		return nil
	}
	var items []*widget.MenuItem
	sugg := c.dict.Suggest(word)
	if len(sugg) > 5 {
		sugg = sugg[:5]
	}
	for _, s := range sugg {
		items = append(items, &widget.MenuItem{Label: s, Action: func() {
			area.Replace(start, end, s)
			area.Select(start+len(s), start+len(s))
		}})
	}
	if len(sugg) == 0 {
		items = append(items, &widget.MenuItem{Label: "No suggestions", Disabled: true})
	}
	items = append(items, &widget.MenuItem{Label: "Add “" + word + "” to Dictionary", Action: func() {
		c.AddWord(area, word)
		if onAdd != nil {
			onAdd(word)
		}
	}}, widget.Sep())
	return items
}
