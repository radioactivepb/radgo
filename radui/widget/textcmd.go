package widget

import (
	"strconv"
	"strings"
)

// Text editing commands shared by TextArea and CodeEditor: the
// formatting a Markdown or chat toolbar offers (bold, code, heading,
// list, quote, link), indenting lines, and continuing a list on Enter.
// Each command is one undo step and does nothing on a read-only editor.

// textCmdTarget is what the commands need from an editor.
type textCmdTarget interface {
	Selection() (start, end int)
	Select(anchor, caret int)
	Replace(start, end int, s string)
	ReadOnly() bool
	cmdLen() int
	cmdSlice(a, b int) string
	cmdLine(off int) (start, end int) // the line holding off, without its break
	cmdIndent() string                // one indent level
	cmdNewline() string               // the line break Enter inserts
	// cmdFits reports whether Replace(a, b, s) would go in: a TextArea
	// refuses one that passes its MaxLength, and the command must then
	// leave the selection alone too.
	cmdFits(a, b int, s string) bool
}

func (a *TextArea) cmdLen() int              { return len(a.ed.text) }
func (a *TextArea) cmdSlice(i, j int) string { return a.ed.text[i:j] }
func (a *TextArea) cmdNewline() string       { return "\n" }
func (a *TextArea) cmdFits(i, j int, s string) bool {
	return a.ed.fits(a.ed.snap(min(i, j)), a.ed.snap(max(i, j)), s)
}
func (a *TextArea) cmdLine(off int) (int, int) {
	t := a.ed.text
	start := strings.LastIndexByte(t[:off], '\n') + 1
	end := len(t)
	if i := strings.IndexByte(t[off:], '\n'); i >= 0 {
		end = off + i
	}
	return start, end
}
func (a *TextArea) cmdIndent() string {
	if a.ed.indent == "" {
		return "\t"
	}
	return a.ed.indent
}

func (c *CodeEditor) cmdLen() int                   { return c.buf.Len() }
func (c *CodeEditor) cmdSlice(i, j int) string      { return c.slice(i, j) }
func (c *CodeEditor) cmdNewline() string            { return c.newline() }
func (c *CodeEditor) cmdFits(int, int, string) bool { return true }
func (c *CodeEditor) cmdIndent() string             { return c.indentUnit() }
func (c *CodeEditor) cmdLine(off int) (int, int) {
	ln := c.buf.LineOf(off)
	return c.buf.LineStart(ln), c.buf.LineEnd(ln)
}

// WrapSelection puts before and after around the selection, as a Bold
// or Code button does ("**", "**"). When the markers are already there,
// just outside the selection or at its two ends, it takes them off
// instead, so the same button toggles. With nothing selected it inserts
// before+placeholder+after and selects placeholder, ready to type over
// (an empty placeholder leaves the caret between the markers). A "*" or
// "_" marker is not found in "**" or "__" (bold), so Italic on bold
// text adds to it. It is one undo step and does nothing on a read-only
// area.
func (a *TextArea) WrapSelection(before, after, placeholder string) {
	wrapSelection(a, before, after, placeholder)
}

// ToggleLinePrefix adds prefix ("# ", "- ", "> ", "1. ") to the start of
// every line the selection touches, or takes it off when every line
// already has it. Blank lines in a selection of several lines are left
// alone. A selection that ends at the start of a line leaves that line
// out. The caret goes to the end of the last line. It is one undo step
// and does nothing on a read-only area.
func (a *TextArea) ToggleLinePrefix(prefix string) { toggleLinePrefix(a, prefix) }

// IndentLines adds one indent level (see SetIndent; a tab when it is
// empty) to the start of every non-blank line the selection touches,
// and selects those lines. Unlike the Tab key it never replaces the
// selection or inserts at the caret. It is one undo step and does
// nothing on a read-only area.
func (a *TextArea) IndentLines() { indentLines(a, false) }

// OutdentLines takes one indent level off every line the selection
// touches: the indent text, a tab, or up to as many spaces as the
// indent is long. It is one undo step and does nothing on a read-only
// area.
func (a *TextArea) OutdentLines() { indentLines(a, true) }

// InsertLink replaces the selection with a Markdown link,
// "[selection](url)", and selects url, ready to type over. With nothing
// selected, label is the link text. It is one undo step and does
// nothing on a read-only area.
func (a *TextArea) InsertLink(label, url string) { insertLink(a, label, url) }

// WrapSelection is TextArea.WrapSelection for a code editor, at every cursor.
func (c *CodeEditor) WrapSelection(before, after, placeholder string) {
	c.command(func(t textCmdTarget) { wrapSelection(t, before, after, placeholder) })
}

// ToggleLinePrefix is TextArea.ToggleLinePrefix for a code editor, for the
// lines of each cursor by themselves.
func (c *CodeEditor) ToggleLinePrefix(prefix string) {
	c.command(func(t textCmdTarget) { toggleLinePrefix(t, prefix) })
}

// IndentLines adds one indent level (a tab with UseTabs, else TabWidth
// spaces) to every non-blank line the selection touches, as
// TextArea.IndentLines does.
func (c *CodeEditor) IndentLines() { c.indentLines(false) }

// OutdentLines takes one indent level off every line the selection
// touches, as TextArea.OutdentLines does.
func (c *CodeEditor) OutdentLines() { c.indentLines(true) }

func (c *CodeEditor) indentLines(out bool) {
	if len(c.more) == 0 {
		indentLines(c, out)
		return
	}
	c.indentAtCursors(out)
	c.sync(true)
}

// InsertLink is TextArea.InsertLink for a code editor, at every cursor.
func (c *CodeEditor) InsertLink(label, url string) {
	c.command(func(t textCmdTarget) { insertLink(t, label, url) })
}

func wrapSelection(t textCmdTarget, before, after, placeholder string) {
	if t.ReadOnly() || before == "" && after == "" {
		return
	}
	s, e := t.Selection()
	n := t.cmdLen()
	lb, la := len(before), len(after)
	sel := t.cmdSlice(s, e)
	// Two of a single emphasis marker are bold, not two of it: an odd
	// number on both sides holds the one to take off.
	outside, inside := true, true
	if before == after && (before == "*" || before == "_") {
		c := before[0]
		left, right := 0, 0
		for i := s; i > 0 && t.cmdSlice(i-1, i)[0] == c; i-- {
			left++
		}
		for i := e; i < n && t.cmdSlice(i, i+1)[0] == c; i++ {
			right++
		}
		outside = min(left, right)%2 == 1
		m := string(c)
		lead, trail := len(sel)-len(strings.TrimLeft(sel, m)), len(sel)-len(strings.TrimRight(sel, m))
		inside = min(lead, trail)%2 == 1
	}
	switch {
	case outside && s >= lb && e+la <= n && t.cmdSlice(s-lb, s) == before && t.cmdSlice(e, e+la) == after &&
		(sel != "" || before != after):
		// The markers sit just outside the selection: take them off. A
		// bare caret between two equal markers ("**|**" is not "|") is
		// left out: it is more likely the middle of "****" being typed.
		if !cmdReplace(t, s-lb, e+la, sel) {
			return
		}
		t.Select(s-lb, e-lb)
	case inside && sel != "" && len(sel) >= lb+la && strings.HasPrefix(sel, before) && strings.HasSuffix(sel, after):
		inner := sel[lb : len(sel)-la]
		if !cmdReplace(t, s, e, inner) {
			return
		}
		t.Select(s, s+len(inner))
	case sel == "":
		if !cmdReplace(t, s, e, before+placeholder+after) {
			return
		}
		t.Select(s+lb, s+lb+len(placeholder))
	default:
		if !cmdReplace(t, s, e, before+sel+after) {
			return
		}
		t.Select(s+lb, s+lb+len(sel))
	}
}

// cmdReplace runs t.Replace when it fits (see cmdFits) and reports
// whether it did.
func cmdReplace(t textCmdTarget, a, b int, s string) bool {
	if !t.cmdFits(a, b, s) {
		return false
	}
	t.Replace(a, b, s)
	return true
}

// selectedLines returns the byte range of the whole lines the selection
// touches, from the start of the first to the end of the last (before
// its line break). A selection ending at a line start leaves that line
// out.
func selectedLines(t textCmdTarget) (start, end int) {
	s, e := t.Selection()
	if e > s && t.cmdSlice(e-1, e) == "\n" {
		e--
	}
	start, _ = t.cmdLine(s)
	_, end = t.cmdLine(e)
	return start, end
}

// blank reports whether a line holds only white space.
func blank(l string) bool { return strings.TrimSpace(l) == "" }

func toggleLinePrefix(t textCmdTarget, prefix string) {
	if t.ReadOnly() || prefix == "" {
		return
	}
	ls, le := selectedLines(t)
	old := t.cmdSlice(ls, le)
	lines := strings.Split(old, "\n")
	skipBlank := len(lines) > 1
	all := true
	for _, l := range lines {
		if !(skipBlank && blank(l)) && !strings.HasPrefix(l, prefix) {
			all = false
			break
		}
	}
	for i, l := range lines {
		switch {
		case skipBlank && blank(l):
		case all:
			lines[i] = l[len(prefix):]
		default:
			lines[i] = prefix + l
		}
	}
	out := strings.Join(lines, "\n")
	if out == old {
		return
	}
	if !cmdReplace(t, ls, le, out) {
		return
	}
	t.Select(ls+len(out), ls+len(out))
}

func indentLines(t textCmdTarget, out bool) {
	if t.ReadOnly() {
		return
	}
	unit := t.cmdIndent()
	ls, le := selectedLines(t)
	old := t.cmdSlice(ls, le)
	lines := strings.Split(old, "\n")
	for i, l := range lines {
		switch {
		case !out:
			if !blank(l) {
				lines[i] = unit + l
			}
		case strings.HasPrefix(l, unit):
			lines[i] = l[len(unit):]
		case strings.HasPrefix(l, "\t"):
			lines[i] = l[1:]
		default:
			n := min(len(unit), len(l)-len(strings.TrimLeft(l, " ")))
			lines[i] = l[n:]
		}
	}
	s := strings.Join(lines, "\n")
	if s == old {
		return
	}
	if !cmdReplace(t, ls, le, s) {
		return
	}
	t.Select(ls, ls+len(s))
}

func insertLink(t textCmdTarget, label, url string) {
	if t.ReadOnly() {
		return
	}
	s, e := t.Selection()
	if s < e {
		label = t.cmdSlice(s, e)
	}
	if !cmdReplace(t, s, e, "["+label+"]("+url+")") {
		return
	}
	u := s + len(label) + 3
	t.Select(u, u+len(url))
}

// listMarker returns the indentation and marker a Markdown list item or
// block quote line starts with ("  - ", "1. ", "- [x] ", "> "), and the
// marker for the next item: the number one more, a task box unticked.
// ok is false for any other line.
func listMarker(line string) (lead, next string, ok bool) {
	rest := strings.TrimLeft(line, " \t")
	ind := line[:len(line)-len(rest)]
	if strings.HasPrefix(rest, ">") {
		// Nested quotes (">> ", "> > ") keep every level.
		j := 0
		for j < len(rest) && rest[j] == '>' {
			j++
			if j < len(rest) && rest[j] == ' ' {
				j++
			}
		}
		return ind + rest[:j], ind + rest[:j], true
	}
	if thematicBreak(rest) {
		return "", "", false
	}
	var m, nm string
	switch {
	case len(rest) >= 2 && strings.ContainsRune("-*+", rune(rest[0])) && (rest[1] == ' ' || rest[1] == '\t'):
		m, nm = rest[:2], rest[:2]
	default:
		d := 0
		for d < len(rest) && d < 9 && rest[d] >= '0' && rest[d] <= '9' {
			d++
		}
		if d == 0 || d+1 >= len(rest) || (rest[d] != '.' && rest[d] != ')') || (rest[d+1] != ' ' && rest[d+1] != '\t') {
			return "", "", false
		}
		v, _ := strconv.Atoi(rest[:d])
		m = rest[:d+2]
		nm = strconv.Itoa(v+1) + rest[d:d+2]
	}
	if r := rest[len(m):]; len(r) >= 4 && r[0] == '[' && strings.ContainsRune(" xX", rune(r[1])) && r[2] == ']' && (r[3] == ' ' || r[3] == '\t') {
		m += r[:4]
		nm += "[ ]" + r[3:4]
	}
	return ind + m, ind + nm, true
}

// thematicBreak reports whether s is a Markdown thematic break ("* * *",
// "---", "_ _ _"): three or more of one of -*_ and nothing else but
// spaces and tabs.
func thematicBreak(s string) bool {
	s = strings.TrimRight(s, " \t\r")
	if s == "" || !strings.ContainsRune("-*_", rune(s[0])) {
		return false
	}
	n := 0
	for _, c := range []byte(s) {
		switch c {
		case s[0]:
			n++
		case ' ', '\t':
		default:
			return false
		}
	}
	return n >= 3
}

// continueList handles Enter on a Markdown list item or quote line:
// with text after the marker it starts the next item on a new line;
// on an empty item it ends the list, taking the marker off. It reports
// false, leaving Enter to the editor, anywhere else: a line that is no
// item, a caret inside the marker, or a selection across lines.
func continueList(t textCmdTarget) bool {
	if t.ReadOnly() {
		return false
	}
	s, e := t.Selection()
	ls, le := t.cmdLine(s)
	if e > le {
		return false
	}
	line := t.cmdSlice(ls, le)
	lead, next, ok := listMarker(line)
	if !ok || s-ls < len(lead) {
		return false
	}
	if blank(line[len(lead):]) {
		// An empty item: Enter ends the list.
		if !cmdReplace(t, ls, le, "") {
			return true
		}
		t.Select(ls, ls)
		return true
	}
	ins := t.cmdNewline() + next
	if !cmdReplace(t, s, e, ins) {
		return true
	}
	t.Select(s+len(ins), s+len(ins))
	return true
}
