package lineedit

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/text/ansi"
	"git.radon.win/radon/radgo/radlib/text/columns"
	"git.radon.win/radon/radgo/radlib/text/vt/keys"
)

// Completion is one candidate from Options.Complete.
//
// Experimental: new in 0.3.
type Completion struct {
	// Value replaces the text from start to the cursor.
	Value string
	// Description is shown next to Value when candidates are listed.
	Description string
	// NoSpace: do not add a space after Value when it is the only
	// candidate (for a directory or a "--flag=").
	NoSpace bool
}

// maxListed is the most candidates a second Tab lists.
const maxListed = 200

// searchState is a Ctrl+R or Ctrl+S search in progress.
type searchState struct {
	query  string
	idx    int // the matching entry, or len(hist) for none yet
	back   bool
	failed bool
	orig   buffer // the text before the search, for Ctrl+G
}

// histMove moves through the history: dir -1 is older, 1 is newer.
// Called with e.mu held.
func (e *Editor) histMove(dir int) {
	i := e.edit.hidx + dir
	if i < 0 || i > len(e.edit.hist) {
		e.bell()
		return
	}
	e.show(i)
}

// keepEdits puts the text shown into the history, where a search finds
// it, when an entry is shown.
func (e *Editor) keepEdits() {
	if i := e.edit.hidx; i < len(e.edit.hist) {
		e.edit.hist[i] = e.buf.text
	}
}

// show leaves the entry shown, keeping its edits and undo for a return
// to it, and shows entry i with the cursor at its end. As in GNU
// readline, moving through the history is not a step to undo.
func (e *Editor) show(i int) {
	e.keepEdits()
	if e.edit.left == nil {
		e.edit.left = map[int]shown{}
	}
	e.edit.left[e.edit.hidx] = shown{e.buf, e.edit.undo}
	s, ok := e.edit.left[i]
	if !ok {
		s.buf.text = e.edit.hist[i] // only the new text can be past the end
	}
	s.buf.pos = len(s.buf.text)
	e.edit.hidx, e.buf, e.edit.undo, e.edit.typing = i, s.buf, s.undo, false
}

// upDown moves between rows of multiline text, and through the history
// from the first or last row.
func (e *Editor) upDown(dir int) {
	b := &e.buf
	if dir < 0 && b.lineStart(b.pos) == 0 || dir > 0 && b.lineEnd(b.pos) == len(b.text) {
		if e.opt.History != nil {
			e.histMove(dir)
		}
		return
	}
	e.vertical(dir)
}

// startSearch begins an incremental search. Called with e.mu held.
func (e *Editor) startSearch(back bool) {
	e.keepEdits()
	e.edit.search = &searchState{idx: len(e.edit.hist), back: back, orig: e.buf}
}

// find looks for the query from entry from on, in the search's
// direction, and shows the match. It passes over entries that are skip.
func (e *Editor) find(from int, skip string) {
	s := e.edit.search
	h := e.edit.hist
	step := 1
	if s.back {
		step = -1
	}
	for i := from; i >= 0 && i < len(h); i += step {
		if j := strings.Index(h[i], s.query); j >= 0 && h[i] != skip {
			s.idx, s.failed = i, false
			e.buf = buffer{text: h[i], pos: j}
			return
		}
	}
	s.failed = true
	e.bell()
}

// searchKey handles a key during a search. It reports whether the key
// was used; if not, the search has ended and the key is handled as
// usual.
func (e *Editor) searchKey(in keys.Input) bool {
	s := e.edit.search
	h := e.edit.hist
	switch {
	case in.Key == 0 && in.Mods.Ctrl && !in.Mods.Alt && (in.Rune == 'r' || in.Rune == 's'):
		s.back = in.Rune == 'r'
		if s.query == "" {
			// The last search again.
			if s.query = e.carry.search; s.query != "" {
				e.find(e.searchStart(), "")
			}
			return true
		}
		from, skip := s.idx-1, ""
		if !s.back {
			from = s.idx + 1
		}
		if s.idx >= len(h) {
			from = len(h) - 1
		} else {
			skip = h[s.idx] // the same line again would look like no move
		}
		e.find(from, skip)
	case in.Key == 0 && in.Mods.Ctrl && !in.Mods.Alt && in.Rune == 'g':
		e.endSearch(false)
	case in.Key == keys.KeyBackspace && !in.Mods.Alt ||
		in.Key == 0 && in.Mods.Ctrl && in.Rune == 'h': // ^H decodes as Ctrl+Backspace
		if s.query == "" {
			return true
		}
		_, n := utf8.DecodeLastRuneInString(s.query)
		s.query = s.query[:len(s.query)-n]
		s.idx = len(h)
		if s.query == "" {
			e.buf = s.orig
			s.failed = false
			return true
		}
		e.find(e.searchStart(), "")
	case in.Key == keys.KeyEscape && in.Mods == (keys.Mods{}):
		e.endSearch(true)
	case in.Key == 0 && !in.Mods.Ctrl && !in.Mods.Alt && in.Reply == nil && !in.Pasted && in.Rune >= 0x20:
		s.query += string(in.Rune)
		from := s.idx
		if from >= len(h) {
			from = e.searchStart()
		}
		e.find(from, "")
	default:
		e.endSearch(true)
		return false
	}
	return true
}

// endSearch ends the search, keeping the match or going back to the
// text from before it. A kept match becomes the history position, as if
// Up or Down had led to it.
func (e *Editor) endSearch(keep bool) {
	s := e.edit.search
	e.edit.search = nil
	if !keep || s.idx >= len(e.edit.hist) {
		e.buf = s.orig
		return
	}
	e.carry.search = s.query
	pos := e.buf.pos // in the match
	e.buf = s.orig
	e.show(s.idx)
	e.buf.pos = min(pos, len(e.buf.text))
}

func (e *Editor) searchStart() int {
	if e.edit.search.back {
		return len(e.edit.hist) - 1
	}
	return 0
}

// searchPrompt is the editing line's prompt during a search.
func (e *Editor) searchPrompt() string {
	s := e.edit.search
	p := "reverse-i-search"
	if !s.back {
		p = "i-search"
	}
	if s.failed {
		p = "failed " + p
	}
	return fmt.Sprintf("(%s)`%s': ", p, oneLine(s.query))
}

// complete handles Tab. Called with e.mu held; it releases it while
// Options.Complete runs, so that the callback may use Writer.
func (e *Editor) complete() {
	b := &e.buf
	text, pos := b.text, b.pos
	e.mu.Unlock()
	start, cs := e.opt.Complete(text, pos)
	e.mu.Lock()
	if start < 0 || start > pos || len(cs) == 0 {
		e.bell()
		return
	}
	word := text[start:pos]
	if len(cs) == 1 {
		v := oneLine(cs[0].Value)
		// As GNU readline: the space only at the end of a line.
		if !cs[0].NoSpace && pos == b.lineEnd(pos) {
			v += " "
		}
		e.replaceWord(start, v)
		return
	}
	prefix := oneLine(cs[0].Value)
	for _, c := range cs[1:] {
		v := oneLine(c.Value)
		n := 0
		for n < len(prefix) && n < len(v) && prefix[n] == v[n] {
			n++
		}
		prefix = prefix[:n]
	}
	for len(prefix) > 0 && !utf8.ValidString(prefix) {
		prefix = prefix[:len(prefix)-1]
	}
	if len(prefix) > len(word) {
		// Never shorter than the word: a completer may match loosely.
		e.replaceWord(start, prefix)
		return
	}
	if !e.edit.lastTab {
		e.bell()
		return
	}
	e.listCompletions(cs)
}

// replaceWord replaces the text from start to the cursor with v.
func (e *Editor) replaceWord(start int, v string) {
	b := &e.buf
	if room := e.maxLine() - (len(b.text) - (b.pos - start)); len(v) > room {
		e.bell()
		return
	}
	e.change(false)
	b.replace(start, b.pos, v)
}

// listCompletions shows the candidates above the prompt.
func (e *Editor) listCompletions(cs []Completion) {
	e.region.WriteAbove([]byte(completionList(cs, e.region.Cols(), e.model)))
}

// completionList lays cs out for a terminal cols cells wide: a column of
// values and one of descriptions, or without descriptions as many equal
// columns of values as fit, read downwards.
func completionList(cs []Completion, cols int, m ansi.Model) string {
	more := 0
	if len(cs) > maxListed {
		cs, more = cs[:maxListed], len(cs)-maxListed
	}
	vals := make([]string, len(cs))
	descs := make([]string, len(cs))
	vw, described := 0, false
	for i, c := range cs {
		vals[i] = oneLine(c.Value)
		descs[i] = oneLine(c.Description)
		vw = max(vw, ansi.Width(vals[i], m))
		described = described || descs[i] != ""
	}
	var b strings.Builder
	opt := &columns.Options{Padding: 2, Model: m}
	if described {
		vw = min(vw, cols/2)
		opt.MinWidth, opt.MaxWidth, opt.Truncate = vw, max(cols-1, 1), true
		w := columns.NewWriter(&b, opt)
		for i := range vals {
			// Cutting to the screen first keeps the table small.
			fmt.Fprintf(w, "%s\t%s\n", ansi.Truncate(vals[i], vw, "", m), ansi.Truncate(descs[i], cols, "…", m))
		}
		w.Flush() // the table is within the limits, and b takes any text
	} else {
		cw := min(vw+2, cols)
		ncol := min(max(1, cols/cw), columns.MaxColumns)
		rows := (len(vals) + ncol - 1) / ncol
		opt.MinWidth = cw - 2
		w := columns.NewWriter(&b, opt)
		for r := range rows {
			sep := ""
			for i := r; i < len(vals); i += rows {
				io.WriteString(w, sep+ansi.Truncate(vals[i], cw-2, "…", m))
				sep = "\t"
			}
			io.WriteString(w, "\n")
		}
		w.Flush()
	}
	if more > 0 {
		fmt.Fprintf(&b, "(%d more)\n", more)
	}
	return b.String()
}

// oneLine makes s safe to show on one line: escape sequences and
// controls are dropped and line breaks become spaces.
func oneLine(s string) string {
	return strings.ReplaceAll(clean(ansi.Strip(s)), "\n", " ")
}
