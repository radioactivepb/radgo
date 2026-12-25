package po

import (
	"bufio"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/unicode/linebreak"
	"git.radon.win/radon/radgo/radlib/unicode/width"
)

// lineWidth is the width, in columns, that WritePO wraps lines at, as
// msgcat and msgmerge do by default.
const lineWidth = 79

// WritePO writes f as a PO file: the header (when it is not zero), then
// each entry, separated by blank lines. Long strings and strings with
// inner newlines are split over several lines as GNU gettext's tools
// split them: after each "\n", and, unless the entry is flagged
// "no-wrap", at UAX #14 break opportunities to stay within 79 columns,
// East Asian wide characters counting two. Where gettext 0.21 departs
// from today's UAX #14, WritePO follows gettext: it also breaks between
// ".", ",", ":" or ";" and a letter, and not between a quotation mark
// and an opening bracket. An entry with IDPlural (or more
// than one Str) is written with msgid_plural and msgstr[N]; one without
// Str gets an empty msgstr.
func (f *File) WritePO(w io.Writer) error {
	bw := bufio.NewWriter(w)
	first := true
	write := func(e *Entry, header bool) {
		if !first {
			bw.WriteString("\n")
		}
		first = false
		writeEntry(bw, e, header)
	}
	if h := &f.Header; h.Str != nil || len(h.Comments) > 0 || len(h.Flags) > 0 {
		write(h, true)
	}
	for _, e := range f.Entries {
		write(e, false)
	}
	return bw.Flush()
}

func writeEntry(w *bufio.Writer, e *Entry, header bool) {
	for _, c := range e.Comments {
		if c == "" {
			w.WriteString("#\n")
		} else {
			w.WriteString("# " + oneLine(c) + "\n")
		}
	}
	for _, c := range e.ExtractedComments {
		if c == "" {
			w.WriteString("#.\n")
		} else {
			w.WriteString("#. " + oneLine(c) + "\n")
		}
	}
	if len(e.References) > 0 {
		line := "#:"
		for _, r := range e.References {
			r = strings.Join(strings.Fields(r), "")
			if len(line) > 2 && len(line)+1+len(r) > lineWidth {
				w.WriteString(line + "\n")
				line = "#:"
			}
			line += " " + r
		}
		w.WriteString(line + "\n")
	}
	if len(e.Flags) > 0 {
		fl := make([]string, len(e.Flags))
		for i, f := range e.Flags {
			fl[i] = strings.ReplaceAll(oneLine(f), ",", "")
		}
		w.WriteString("#, " + strings.Join(fl, ", ") + "\n")
	}
	// msgcat leaves the strings of a "no-wrap" entry as long as they are.
	room := lineWidth - 2 // between the quotes
	if slices.Contains(e.Flags, "no-wrap") {
		room = math.MaxInt32
	}
	prefix := ""
	if e.Obsolete {
		prefix = "#~ "
	}
	prev := "#| "
	if e.Obsolete {
		prev = "#~| "
	}
	if e.PrevContext != "" {
		writeString(w, prev, "msgctxt", e.PrevContext, room)
	}
	if e.PrevID != "" {
		writeString(w, prev, "msgid", e.PrevID, room)
	}
	if e.PrevIDPlural != "" {
		writeString(w, prev, "msgid_plural", e.PrevIDPlural, room)
	}
	if e.Context != "" {
		writeString(w, prefix, "msgctxt", e.Context, room)
	}
	id := e.ID
	if header {
		id = ""
	}
	writeString(w, prefix, "msgid", id, room)
	if e.IDPlural != "" || len(e.Str) > 1 {
		writeString(w, prefix, "msgid_plural", e.IDPlural, room)
		n := len(e.Str)
		if n == 0 {
			n = 2
		}
		for i := 0; i < n; i++ {
			s := ""
			if i < len(e.Str) {
				s = e.Str[i]
			}
			writeString(w, prefix, "msgstr["+strconv.Itoa(i)+"]", s, room)
		}
		return
	}
	s := ""
	if len(e.Str) > 0 {
		s = e.Str[0]
	}
	writeString(w, prefix, "msgstr", s, room)
}

// oneLine keeps a comment on one line.
func oneLine(s string) string { return strings.ReplaceAll(s, "\n", " ") }

// writeString writes `prefix keyword "s"`, split into lines as GNU
// gettext's tools split it: after each "\n", and at UAX #14 break
// opportunities (see wrap) where the text between a line's quotes would
// be wider than room columns, less the prefix.
func writeString(w *bufio.Writer, prefix, kw, s string, room int) {
	portions := strings.SplitAfter(s, "\n")
	if n := len(portions); n > 1 && portions[n-1] == "" {
		portions = portions[:n-1]
	}
	room -= len(prefix)
	// The keyword's line holds the string only when no line break is
	// needed there; otherwise it gets "" and the lines follow.
	head := prefix + kw + " "
	if len(portions) == 1 {
		text, fixed := escape(portions[0])
		if len(wrap(text, fixed, room, len(kw)+1)) == 1 {
			w.WriteString(head + `"` + text + "\"\n")
			return
		}
	}
	w.WriteString(head + "\"\"\n")
	for _, portion := range portions {
		text, fixed := escape(portion)
		for _, c := range wrap(text, fixed, room, 0) {
			w.WriteString(prefix + `"` + c + "\"\n")
		}
	}
}

// escape returns s as it stands between the quotes of a PO string, and
// for each byte offset of that text whether a line must not be broken
// there: inside an escape, and before a final \n.
func escape(s string) (string, []bool) {
	b := make([]byte, 0, len(s)+2)
	fixed := make([]bool, 0, len(s)+2)
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		tok := s[i : i+n]
		switch {
		case r == utf8.RuneError && n == 1:
			tok = fmt.Sprintf("\\%03o", s[i])
		case r == '"':
			tok = `\"`
		case r == '\\':
			tok = `\\`
		case r == '\n':
			tok = `\n`
		case r == '\t':
			tok = `\t`
		case r == '\r':
			tok = `\r`
		case r == '\a':
			tok = `\a`
		case r == '\b':
			tok = `\b`
		case r == '\f':
			tok = `\f`
		case r == '\v':
			tok = `\v`
		case r < 0x20 || r == 0x7f:
			tok = fmt.Sprintf("\\%03o", r)
		}
		escaped := len(tok) != n
		b = append(b, tok...)
		fixed = append(fixed, r == '\n' && i+n == len(s))
		for j := 1; j < len(tok); j++ {
			fixed = append(fixed, escaped)
		}
		i += n
	}
	return string(b), fixed
}

// wrap splits escaped text into lines of at most room columns, the first
// starting at column col, as gettext's width-limited line breaker does:
// each piece between two break opportunities goes to the next line when
// it does not fit, and a piece wider than a line stays whole.
func wrap(text string, fixed []bool, room, col int) []string {
	var lines []string
	start, last := 0, 0 // the current line, and the last break seen
	piece, seen := 0, 0 // the columns of text[last:seen]
	end := func() {
		if last > start && col+piece > room {
			lines = append(lines, text[start:last])
			start, col = last, 0
		}
	}
	at := func(p int) {
		if p < len(text) && (fixed[p] || quoteThenOpen(text, p)) {
			return
		}
		piece += columns(text[seen:p])
		seen = p
		end()
		if p < len(text) {
			col, piece, last = col+piece, 0, p
		}
	}
	b := linebreak.NewBreaker(text)
	done := 0
	for {
		p, _ := b.Next()
		if p < 0 {
			break
		}
		// gettext also breaks between ".,:;" and a letter ("org." /
		// "freedesktop"), which UAX #14 keeps together.
		for q := done + 1; q < p; q++ {
			if strings.IndexByte(".,:;", text[q-1]) >= 0 {
				if r, _ := utf8.DecodeRuneInString(text[q:]); unicode.IsLetter(r) {
					at(q)
				}
			}
		}
		at(p)
		done = p
	}
	return append(lines, text[start:])
}

// quoteThenOpen reports whether p parts a quotation mark from an
// opening bracket, with only spaces between: "“%s” (". gettext keeps
// them together, the rule of UAX #14 before Unicode 15.1.
func quoteThenOpen(text string, p int) bool {
	next, _ := utf8.DecodeRuneInString(text[p:])
	prev, _ := utf8.DecodeLastRuneInString(strings.TrimRight(text[:p], " "))
	return linebreak.Class(next) == "OP" && linebreak.Class(prev) == "QU"
}

// columns counts the terminal columns of s, rune by rune, as gettext does.
func columns(s string) int { return width.Runes(s) }
