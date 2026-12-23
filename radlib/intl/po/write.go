package po

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

// lineWidth is the width WritePO wraps strings at, as msgcat and msgmerge
// do by default.
const lineWidth = 79

// WritePO writes f as a PO file: the header (when it is not zero), then
// each entry, separated by blank lines. Long strings and strings with
// inner newlines are split over several lines as GNU gettext's tools do,
// at 79 columns and after each "\n". An entry with IDPlural (or more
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
		w.WriteString("#. " + oneLine(c) + "\n")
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
	prefix := ""
	if e.Obsolete {
		prefix = "#~ "
	}
	prev := "#| "
	if e.Obsolete {
		prev = "#~| "
	}
	if e.PrevContext != "" {
		writeString(w, prev, "msgctxt", e.PrevContext)
	}
	if e.PrevID != "" {
		writeString(w, prev, "msgid", e.PrevID)
	}
	if e.PrevIDPlural != "" {
		writeString(w, prev, "msgid_plural", e.PrevIDPlural)
	}
	if e.Context != "" {
		writeString(w, prefix, "msgctxt", e.Context)
	}
	id := e.ID
	if header {
		id = ""
	}
	writeString(w, prefix, "msgid", id)
	if e.IDPlural != "" || len(e.Str) > 1 {
		writeString(w, prefix, "msgid_plural", e.IDPlural)
		n := len(e.Str)
		if n == 0 {
			n = 2
		}
		for i := 0; i < n; i++ {
			s := ""
			if i < len(e.Str) {
				s = e.Str[i]
			}
			writeString(w, prefix, "msgstr["+strconv.Itoa(i)+"]", s)
		}
		return
	}
	s := ""
	if len(e.Str) > 0 {
		s = e.Str[0]
	}
	writeString(w, prefix, "msgstr", s)
}

// oneLine keeps a comment on one line.
func oneLine(s string) string { return strings.ReplaceAll(s, "\n", " ") }

// writeString writes `prefix keyword "s"`, wrapped when it is long or has
// inner newlines.
func writeString(w *bufio.Writer, prefix, kw, s string) {
	head := prefix + kw + " "
	chunks := wrap(s, lineWidth-len(prefix))
	if len(chunks) == 1 && len(head)+len(chunks[0])+2 <= lineWidth {
		w.WriteString(head + `"` + chunks[0] + "\"\n")
		return
	}
	w.WriteString(head + "\"\"\n")
	for _, c := range chunks {
		w.WriteString(prefix + `"` + c + "\"\n")
	}
}

// wrap escapes s and splits it into chunks: after each "\n", and where a
// chunk with its quotes would be wider than width, after its last space
// (or anywhere between escapes when it has none).
func wrap(s string, width int) []string {
	max := width - 2 // the quotes
	if max < 8 {
		max = 8
	}
	var chunks []string
	var cur strings.Builder
	lastSpace := -1 // byte length of cur after its last space
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		tok := s[i : i+n]
		if r == utf8.RuneError && n == 1 {
			tok = fmt.Sprintf("\\%03o", s[i])
		} else {
			tok = escape(r, tok)
		}
		i += n
		if cur.Len()+len(tok) > max && cur.Len() > 0 {
			text := cur.String()
			if lastSpace > 0 && lastSpace < len(text) {
				chunks = append(chunks, text[:lastSpace])
				rest := text[lastSpace:]
				cur.Reset()
				cur.WriteString(rest)
			} else {
				chunks = append(chunks, text)
				cur.Reset()
			}
			lastSpace = -1
		}
		cur.WriteString(tok)
		if r == ' ' {
			lastSpace = cur.Len()
		}
		if r == '\n' && i < len(s) {
			chunks = append(chunks, cur.String())
			cur.Reset()
			lastSpace = -1
		}
	}
	return append(chunks, cur.String())
}

func escape(r rune, tok string) string {
	switch r {
	case '"':
		return `\"`
	case '\\':
		return `\\`
	case '\n':
		return `\n`
	case '\t':
		return `\t`
	case '\r':
		return `\r`
	case '\a':
		return `\a`
	case '\b':
		return `\b`
	case '\f':
		return `\f`
	case '\v':
		return `\v`
	}
	if r < 0x20 || r == 0x7f {
		return fmt.Sprintf("\\%03o", r)
	}
	return tok
}
