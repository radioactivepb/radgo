package feed

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radlib-go/v2/text/textenc"
)

// Canonical namespace names. Namespace URLs are compared after
// normalising case, scheme and a trailing '/' or '#', and an undeclared
// prefix that is the usual one for a namespace counts as that namespace.
const (
	nsNone    = ""
	nsRSS1    = "rss1"
	nsRDF     = "rdf"
	nsAtom    = "atom"
	nsAtom03  = "atom03"
	nsItunes  = "itunes"
	nsPodcast = "podcast"
	nsMedia   = "media"
	nsContent = "content"
	nsDC      = "dc"
	nsXML     = "xml"
	nsXHTML   = "xhtml"
)

var nsByURL = map[string]string{
	"purl.org/rss/1.0":                    nsRSS1,
	"my.netscape.com/rdf/simple/0.9":      nsRSS1,
	"www.w3.org/1999/02/22-rdf-syntax-ns": nsRDF,
	"www.w3.org/2005/atom":                nsAtom,
	"purl.org/atom/ns":                    nsAtom03,
	"www.itunes.com/dtds/podcast-1.0.dtd": nsItunes,
	"podcastindex.org/namespace/1.0":      nsPodcast,
	"github.com/podcastindex-org/podcast-namespace/blob/main/docs/1.0.md": nsPodcast,
	"search.yahoo.com/mrss":            nsMedia,
	"video.search.yahoo.com/mrss":      nsMedia,
	"purl.org/rss/1.0/modules/content": nsContent,
	"purl.org/dc/elements/1.1":         nsDC,
	"purl.org/dc/terms":                nsDC,
	"www.w3.org/xml/1998/namespace":    nsXML,
	"www.w3.org/1999/xhtml":            nsXHTML,
}

var nsByPrefix = map[string]string{
	"itunes": nsItunes, "podcast": nsPodcast, "media": nsMedia,
	"content": nsContent, "dc": nsDC, "dcterms": nsDC, "atom": nsAtom,
	"atom10": nsAtom, "rdf": nsRDF, "xml": nsXML, "xhtml": nsXHTML,
}

func canonNS(space string) string {
	if space == "" {
		return nsNone
	}
	if ns, ok := nsByPrefix[space]; ok {
		return ns
	}
	s := strings.ToLower(space)
	s = strings.TrimPrefix(s, "http://")
	s = strings.TrimPrefix(s, "https://")
	s = strings.TrimRight(s, "/#")
	if ns, ok := nsByURL[s]; ok {
		return ns
	}
	return space
}

// node is an element or, when isText, a run of character data.
type node struct {
	ns, local string
	attrs     []xml.Attr // Name.Space canonical
	kids      []*node
	text      string
	isText    bool
	base      *url.URL // effective xml:base, or nil
}

func (n *node) is(ns, local string) bool { return n.ns == ns && n.local == local }

// child returns the first child element ns:local, or nil.
func (n *node) child(ns, local string) *node {
	for _, k := range n.kids {
		if !k.isText && k.ns == ns && k.local == local {
			return k
		}
	}
	return nil
}

// childText returns the plain text of the first child ns:local.
func (n *node) childText(ns, local string) string {
	if c := n.child(ns, local); c != nil {
		return c.plain()
	}
	return ""
}

// elems returns the child elements.
func (n *node) elems() []*node {
	var out []*node
	for _, k := range n.kids {
		if !k.isText {
			out = append(out, k)
		}
	}
	return out
}

// attr returns the attribute named local, preferring one in no namespace.
func (n *node) attr(local string) string {
	v, found := "", false
	for _, a := range n.attrs {
		if a.Name.Local == local {
			if a.Name.Space == "" {
				return strings.TrimSpace(a.Value)
			}
			if !found {
				v, found = a.Value, true
			}
		}
	}
	return strings.TrimSpace(v)
}

func (n *node) hasElems() bool {
	for _, k := range n.kids {
		if !k.isText {
			return true
		}
	}
	return false
}

// textAll appends all character data below n.
func (n *node) textAll(b *strings.Builder) {
	for _, k := range n.kids {
		if k.isText {
			b.WriteString(k.text)
		} else {
			k.textAll(b)
		}
	}
}

func (n *node) rawText() string {
	if len(n.kids) == 1 && n.kids[0].isText {
		return n.kids[0].text
	}
	var b strings.Builder
	n.textAll(&b)
	return b.String()
}

// plain returns n's content as plain text, with surrounding space
// trimmed and runs of white space collapsed. Markup is removed from an
// Atom type="html" construct; escaped markup in an RSS element is left
// alone, since RSS titles are text by convention and stripping would eat
// a literal "<" in them.
func (n *node) plain() string {
	s := n.rawText()
	switch strings.ToLower(n.attr("type")) {
	case "html", "text/html":
		if n.ns == nsAtom || n.ns == nsAtom03 || n.ns == nsNone {
			s = stripTags(s)
		}
	}
	return collapse(s)
}

// atomHTML returns an Atom text construct as HTML.
func (n *node) atomHTML() string {
	switch t := strings.ToLower(n.attr("type")); t {
	case "", "text", "text/plain":
		return html.EscapeString(strings.TrimSpace(n.rawText()))
	case "html", "text/html":
		return strings.TrimSpace(n.rawText())
	case "xhtml", "application/xhtml+xml":
		kids := n.kids
		// The content is a single xhtml div, which is not part of it.
		var el []*node
		for _, k := range kids {
			if !k.isText {
				el = append(el, k)
			} else if strings.TrimSpace(k.text) != "" {
				el = nil
				break
			}
		}
		if len(el) == 1 && el[0].local == "div" {
			kids = el[0].kids
		}
		var b strings.Builder
		for _, k := range kids {
			writeHTML(&b, k)
		}
		return strings.TrimSpace(b.String())
	default:
		if strings.HasPrefix(t, "text/") {
			return html.EscapeString(strings.TrimSpace(n.rawText()))
		}
		return "" // base64 media and other types are not HTML
	}
}

// rssHTML returns an RSS element's content as HTML: escaped markup as
// is, and markup a lenient parse turned into elements serialized back.
func (n *node) rssHTML() string {
	if !n.hasElems() {
		return strings.TrimSpace(n.rawText())
	}
	var b strings.Builder
	for _, k := range n.kids {
		writeHTML(&b, k)
	}
	return strings.TrimSpace(b.String())
}

var voidElements = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true,
	"img": true, "input": true, "link": true, "meta": true, "source": true,
	"track": true, "wbr": true,
}

func writeHTML(b *strings.Builder, n *node) {
	if n.isText {
		b.WriteString(html.EscapeString(n.text))
		return
	}
	b.WriteByte('<')
	b.WriteString(n.local)
	for _, a := range n.attrs {
		if a.Name.Space == "xmlns" || (a.Name.Space == "" && a.Name.Local == "xmlns") {
			continue
		}
		b.WriteByte(' ')
		b.WriteString(a.Name.Local)
		b.WriteString(`="`)
		b.WriteString(html.EscapeString(a.Value))
		b.WriteByte('"')
	}
	b.WriteByte('>')
	if voidElements[strings.ToLower(n.local)] && len(n.kids) == 0 {
		return
	}
	for _, k := range n.kids {
		writeHTML(b, k)
	}
	b.WriteString("</")
	b.WriteString(n.local)
	b.WriteByte('>')
}

// blockTags are the elements stripTags replaces with a space, so that
// words in separate blocks stay apart.
var blockTags = map[string]bool{
	"br": true, "p": true, "div": true, "li": true, "ul": true, "ol": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"tr": true, "td": true, "th": true, "blockquote": true, "hr": true, "pre": true,
}

// stripTags removes markup from an HTML fragment and decodes its
// character references.
func stripTags(s string) string {
	if !strings.ContainsAny(s, "<&") {
		return s
	}
	var b strings.Builder
	for {
		i := strings.IndexByte(s, '<')
		if i < 0 {
			b.WriteString(s)
			break
		}
		b.WriteString(s[:i])
		j := strings.IndexByte(s[i:], '>')
		if j < 0 {
			break // an unclosed tag runs to the end
		}
		name := strings.TrimLeft(s[i+1:i+j], "/")
		if k := strings.IndexAny(name, " \t\r\n/"); k >= 0 {
			name = name[:k]
		}
		if blockTags[strings.ToLower(name)] {
			b.WriteByte(' ')
		}
		s = s[i+j+1:]
	}
	return html.UnescapeString(b.String())
}

// collapse trims s and turns each run of white space into one space.
func collapse(s string) string {
	s = strings.TrimSpace(s)
	if !strings.ContainsAny(s, "\t\n\r\v\f  ") {
		return s
	}
	return strings.Join(strings.Fields(s), " ")
}

// resolve resolves ref against base. A ref that does not parse is
// returned trimmed but unchanged.
func resolve(base *url.URL, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" || base == nil {
		return ref
	}
	u, err := url.Parse(ref)
	if err != nil || u.IsAbs() {
		return ref
	}
	return base.ResolveReference(u).String()
}

// parseBase returns s as an absolute URL, or nil.
func parseBase(s string) *url.URL {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || !u.IsAbs() {
		return nil
	}
	return u
}

var xmlDeclEncoding = regexp.MustCompile(`^[ \t\r\n]*<\?xml[^>]*?encoding[ \t\r\n]*=[ \t\r\n]*["']([A-Za-z0-9._:-]+)["']`)

// toUTF8 decodes an XML document to valid UTF-8 (see the package doc
// for the order of precedence) and drops characters XML forbids.
func toUTF8(data []byte, charset string) []byte {
	var enc *textenc.Encoding
	if e, n := textenc.BOMSniff(data); e != nil {
		enc, data = e, data[n:]
	} else if e := textenc.Lookup(charset); e != nil && charset != "" {
		enc = e
	} else {
		head := data
		if len(head) > 1024 {
			head = head[:1024]
		}
		if m := xmlDeclEncoding.FindSubmatch(head); m != nil {
			// A declaration we can read is in an ASCII-compatible
			// encoding, whatever it says: ignore UTF-16 there.
			if e := textenc.Lookup(string(m[1])); e != nil && e != textenc.UTF16LE && e != textenc.UTF16BE {
				enc = e
			}
		}
	}
	if (enc == nil || enc == textenc.UTF8) && utf8.Valid(data) {
		return cleanXMLChars(data)
	}
	if enc == nil {
		enc = textenc.UTF8
	}
	return cleanXMLChars([]byte(enc.DecodeString(data)))
}

func isXMLChar(r rune) bool {
	return r == 0x09 || r == 0x0A || r == 0x0D ||
		r >= 0x20 && r <= 0xD7FF ||
		r >= 0xE000 && r <= 0xFFFD ||
		r >= 0x10000 && r <= 0x10FFFF
}

// cleanXMLChars drops characters that are not allowed in XML, which
// encoding/xml rejects, from valid UTF-8.
func cleanXMLChars(b []byte) []byte {
	clean := true
	for _, r := range string(b) {
		if !isXMLChar(r) {
			clean = false
			break
		}
	}
	if clean {
		return b
	}
	out := make([]byte, 0, len(b))
	for _, r := range string(b) {
		if isXMLChar(r) {
			out = utf8.AppendRune(out, r)
		}
	}
	return out
}

// autoClose lists the HTML void elements unescaped markup in a lenient
// feed may leave open. It is xml.HTMLAutoClose without "link", which is
// an RSS and Atom element with content.
var autoClose = []string{"area", "base", "basefont", "br", "col", "frame", "hr", "img", "input", "isindex", "meta", "param", "wbr"}

// parseXML decodes data into a tree of nodes rooted at the document
// element. Anything after the root element closes is ignored.
func parseXML(data []byte, l *Options) (*node, error) {
	data = toUTF8(data, l.Charset)
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = false
	d.AutoClose = autoClose
	d.Entity = xml.HTMLEntity
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	base := parseBase(l.BaseURL)

	var root *node
	var stack []*node
	// Character data is gathered in tb and stored in text when the run
	// ends, so many short runs (CDATA sections) cost linear time.
	var tb strings.Builder
	var text *node
	flush := func() {
		if text != nil {
			text.text = tb.String()
			tb.Reset()
			text = nil
		}
	}
	for {
		tok, err := d.Token()
		if _, ok := tok.(xml.CharData); !ok {
			flush()
		}
		if err != nil {
			if errors.Is(err, io.EOF) && root == nil {
				return nil, fmt.Errorf("%w: no root element", ErrFormat)
			}
			if errors.Is(err, io.EOF) {
				// Token reports an unclosed root as a syntax error,
				// so a plain EOF here means the root has closed.
				return root, nil
			}
			return nil, fmt.Errorf("feed: XML: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if limit := l.MaxDepth; limit >= 0 && len(stack) >= limit {
				return nil, fmt.Errorf("%w: elements nested deeper than %d", ErrTooLarge, limit)
			}
			n := &node{ns: canonNS(t.Name.Space), local: t.Name.Local}
			if len(t.Attr) > 0 {
				n.attrs = make([]xml.Attr, len(t.Attr))
				for i, a := range t.Attr {
					a.Name.Space = canonNS(a.Name.Space)
					n.attrs[i] = a
				}
			}
			if len(stack) > 0 {
				n.base = stack[len(stack)-1].base
				parent := stack[len(stack)-1]
				parent.kids = append(parent.kids, n)
			} else {
				n.base = base
				root = n
			}
			for _, a := range n.attrs {
				if a.Name.Space == nsXML && a.Name.Local == "base" {
					if n.base != nil {
						if u, err := n.base.Parse(strings.TrimSpace(a.Value)); err == nil {
							n.base = u
						}
					} else {
						n.base = parseBase(a.Value)
					}
				}
			}
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			if len(stack) == 0 {
				return root, nil
			}
		case xml.CharData:
			if len(stack) == 0 {
				continue
			}
			if text == nil {
				p := stack[len(stack)-1]
				text = &node{isText: true}
				p.kids = append(p.kids, text)
			}
			tb.Write(t)
		}
	}
}
