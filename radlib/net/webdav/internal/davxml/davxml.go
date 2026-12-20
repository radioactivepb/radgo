// Package davxml writes the XML request bodies of WebDAV, CalDAV and
// CardDAV. It is shared by net/webdav and its caldav and carddav packages
// and is not API.
//
// Bodies use fixed prefixes (D: for DAV:, C: for CalDAV, CR: for CardDAV,
// CS: for calendarserver.org, ICAL: for Apple's iCal namespace) so tests
// can compare them byte for byte. Other namespaces get x0:, x1: and so on
// in order of first use. The root element declares only the prefixes the
// body uses.
package davxml

import (
	"bytes"
	"encoding/xml"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Namespace names used by the DAV packages.
const (
	NSDAV     = "DAV:"
	NSCalDAV  = "urn:ietf:params:xml:ns:caldav"
	NSCardDAV = "urn:ietf:params:xml:ns:carddav"
	NSCS      = "http://calendarserver.org/ns/"
	NSApple   = "http://apple.com/ns/ical/"
)

var fixedOrder = []string{NSDAV, NSCalDAV, NSCardDAV, NSCS, NSApple}

var fixedPrefix = map[string]string{
	NSDAV: "D", NSCalDAV: "C", NSCardDAV: "CR", NSCS: "CS", NSApple: "ICAL",
}

// DAV returns the name local in the DAV: namespace.
func DAV(local string) xml.Name { return xml.Name{Space: NSDAV, Local: local} }

// Writer builds one XML document. The zero value is ready to use. It is
// for one goroutine.
type Writer struct {
	buf     bytes.Buffer
	extra   map[string]string // namespace -> x<N> prefix
	order   []string          // extra namespaces in order of first use
	used    map[string]bool
	stack   []string
	rootPos int // offset in buf where the root's xmlns attributes go
	started bool
}

func (w *Writer) qname(n xml.Name) string {
	if n.Space == "" {
		return n.Local
	}
	if w.used == nil {
		w.used = map[string]bool{}
	}
	w.used[n.Space] = true
	p, ok := fixedPrefix[n.Space]
	if !ok {
		if w.extra == nil {
			w.extra = map[string]string{}
		}
		p, ok = w.extra[n.Space]
		if !ok {
			p = "x" + strconv.Itoa(len(w.order))
			w.extra[n.Space] = p
			w.order = append(w.order, n.Space)
		}
	}
	return p + ":" + n.Local
}

func (w *Writer) open(n xml.Name, attrs []string, empty bool) {
	q := w.qname(n)
	w.buf.WriteByte('<')
	w.buf.WriteString(q)
	if !w.started {
		w.started = true
		w.rootPos = w.buf.Len()
	}
	for i := 0; i+1 < len(attrs); i += 2 {
		w.buf.WriteByte(' ')
		w.buf.WriteString(attrs[i])
		w.buf.WriteString(`="`)
		w.buf.WriteString(EscapeAttr(attrs[i+1]))
		w.buf.WriteByte('"')
	}
	if empty {
		w.buf.WriteString("/>")
		return
	}
	w.buf.WriteByte('>')
	w.stack = append(w.stack, q)
}

// Start opens element n. attrs are pairs of unqualified attribute names
// and values; values are escaped.
func (w *Writer) Start(n xml.Name, attrs ...string) { w.open(n, attrs, false) }

// Empty writes the empty element n.
func (w *Writer) Empty(n xml.Name, attrs ...string) { w.open(n, attrs, true) }

// End closes the innermost open element.
func (w *Writer) End() {
	q := w.stack[len(w.stack)-1]
	w.stack = w.stack[:len(w.stack)-1]
	w.buf.WriteString("</")
	w.buf.WriteString(q)
	w.buf.WriteByte('>')
}

// Text writes escaped character data.
func (w *Writer) Text(s string) { w.buf.WriteString(EscapeText(s)) }

// Elem writes <n>text</n>.
func (w *Writer) Elem(n xml.Name, text string) {
	w.Start(n)
	w.Text(text)
	w.End()
}

// Raw writes b as it is. b must be well-formed XML content whose
// elements declare their own namespaces.
func (w *Writer) Raw(b []byte) { w.buf.Write(b) }

// Bytes returns the document with its XML declaration and the root's
// namespace declarations. Every element must be closed.
func (w *Writer) Bytes() []byte {
	if len(w.stack) != 0 {
		panic("davxml: Bytes with open elements")
	}
	var decl strings.Builder
	for _, ns := range fixedOrder {
		if w.used[ns] {
			decl.WriteString(` xmlns:` + fixedPrefix[ns] + `="` + EscapeAttr(ns) + `"`)
		}
	}
	for _, ns := range w.order {
		decl.WriteString(` xmlns:` + w.extra[ns] + `="` + EscapeAttr(ns) + `"`)
	}
	b := w.buf.Bytes()
	out := make([]byte, 0, len(b)+decl.Len()+40)
	out = append(out, `<?xml version="1.0" encoding="utf-8"?>`+"\n"...)
	out = append(out, b[:w.rootPos]...)
	out = append(out, decl.String()...)
	out = append(out, b[w.rootPos:]...)
	return out
}

// EscapeText escapes &, <, > and CR for character data. Characters XML
// 1.0 forbids (C0 controls other than tab, LF and CR, and invalid UTF-8)
// become U+FFFD.
func EscapeText(s string) string {
	if !needsEscape(s, "&<>\r") {
		return s
	}
	s = strings.ToValidUTF8(s, "\uFFFD")
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '\r':
			b.WriteString("&#xD;")
		default:
			if c < 0x20 && c != '\t' && c != '\n' {
				b.WriteString("\uFFFD")
			} else {
				b.WriteByte(c)
			}
		}
	}
	return b.String()
}

// EscapeAttr escapes a value for a double-quoted attribute. Forbidden
// characters become U+FFFD, as in EscapeText.
func EscapeAttr(s string) string {
	if !needsEscape(s, "&<>\"\t\n\r") {
		return s
	}
	s = strings.ToValidUTF8(s, "\uFFFD")
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\t':
			b.WriteString("&#x9;")
		case '\n':
			b.WriteString("&#xA;")
		case '\r':
			b.WriteString("&#xD;")
		default:
			if c < 0x20 && c != '\t' && c != '\n' {
				b.WriteString("\uFFFD")
			} else {
				b.WriteByte(c)
			}
		}
	}
	return b.String()
}

func needsEscape(s, special string) bool {
	if strings.ContainsAny(s, special) || !utf8.ValidString(s) {
		return true
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 && s[i] != '\t' && s[i] != '\n' && s[i] != '\r' {
			return true
		}
	}
	return false
}
