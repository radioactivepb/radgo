package feed

import (
	"bufio"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
	"time"
)

// OPML is an OPML 2.0 document: here, a list of feed subscriptions,
// possibly in folders.
type OPML struct {
	Title        string
	DateCreated  time.Time // zero if not given
	DateModified time.Time // zero if not given
	OwnerName    string
	OwnerEmail   string
	Outlines     []*Outline
}

// Outline is one outline element: a subscription when XMLURL is set,
// otherwise usually a folder holding Outlines.
type Outline struct {
	// Text is what a reader shows. OPML requires it; WriteTo writes
	// Title, else XMLURL, when it is empty.
	Text  string
	Title string
	Type  string // "rss" for a subscription (also for Atom and JSON feeds)
	// XMLURL is the feed's URL and HTMLURL the site's. Both come from the
	// file and may have any scheme, javascript: included: check them
	// before use.
	XMLURL      string
	HTMLURL     string
	Description string
	Language    string
	// Attrs holds the other attributes in no namespace, as read, and is
	// written back after the ones above.
	Attrs    []xml.Attr
	Outlines []*Outline
}

// Feeds returns every outline with an XMLURL, depth first, flattening
// folders.
func (o *OPML) Feeds() []*Outline {
	var out []*Outline
	var walk func([]*Outline)
	walk = func(os []*Outline) {
		for _, x := range os {
			if x.XMLURL != "" {
				out = append(out, x)
			}
			walk(x.Outlines)
		}
	}
	walk(o.Outlines)
	return out
}

// ParseOPML reads an OPML document (any version: 1.0 and 2.0 differ
// little for subscription lists). Attribute names are matched without
// regard to case, since exporters disagree on "xmlUrl". Relative URLs
// are resolved against Options.BaseURL. MaxItems limits the number of
// outlines.
func ParseOPML(data []byte, opts *Options) (*OPML, error) {
	l := opts.limits()
	if over(len(data), l.MaxSize) {
		return nil, fmt.Errorf("%w: %d bytes (limit %d)", ErrTooLarge, len(data), l.MaxSize)
	}
	root, err := parseXML(data, &l)
	if err != nil {
		return nil, err
	}
	if root.local != "opml" {
		return nil, fmt.Errorf("%w: root element <%s>, not <opml>", ErrFormat, root.local)
	}
	o := &OPML{}
	if h := root.child(root.ns, "head"); h != nil {
		o.Title = h.childText(root.ns, "title")
		o.DateCreated = parseDateOrZero(h.childText(root.ns, "dateCreated"))
		o.DateModified = parseDateOrZero(h.childText(root.ns, "dateModified"))
		o.OwnerName = h.childText(root.ns, "ownerName")
		o.OwnerEmail = h.childText(root.ns, "ownerEmail")
	}
	body := root.child(root.ns, "body")
	if body == nil {
		return o, nil
	}
	c := &ctx{l: &l}
	count := 0
	var walk func(n *node) ([]*Outline, error)
	walk = func(n *node) ([]*Outline, error) {
		var out []*Outline
		for _, k := range n.elems() {
			if k.local != "outline" {
				continue
			}
			if count++; over(count, l.MaxItems) {
				return nil, fmt.Errorf("%w: more than %d outlines", ErrTooLarge, l.MaxItems)
			}
			x := &Outline{}
			for _, a := range k.attrs {
				if a.Name.Space != "" {
					continue
				}
				switch v := a.Value; strings.ToLower(a.Name.Local) {
				case "text":
					x.Text = v
				case "title":
					x.Title = v
				case "type":
					x.Type = v
				case "xmlurl":
					x.XMLURL = c.url(k, v)
				case "htmlurl":
					x.HTMLURL = c.url(k, v)
				case "description":
					x.Description = v
				case "language":
					x.Language = v
				default:
					x.Attrs = append(x.Attrs, a)
				}
			}
			kids, err := walk(k)
			if err != nil {
				return nil, err
			}
			x.Outlines = kids
			out = append(out, x)
		}
		return out, nil
	}
	if o.Outlines, err = walk(body); err != nil {
		return nil, err
	}
	return o, nil
}

// WriteTo writes o as an OPML 2.0 document in UTF-8, indented.
func (o *OPML) WriteTo(w io.Writer) (int64, error) {
	cw := &countWriter{w: w}
	b := bufio.NewWriter(cw)
	b.WriteString(xml.Header)
	b.WriteString("<opml version=\"2.0\">\n  <head>\n")
	head := func(name, v string) {
		if v != "" {
			fmt.Fprintf(b, "    <%s>", name)
			xml.EscapeText(b, []byte(v))
			fmt.Fprintf(b, "</%s>\n", name)
		}
	}
	head("title", o.Title)
	if !o.DateCreated.IsZero() {
		head("dateCreated", o.DateCreated.Format(time.RFC1123Z))
	}
	if !o.DateModified.IsZero() {
		head("dateModified", o.DateModified.Format(time.RFC1123Z))
	}
	head("ownerName", o.OwnerName)
	head("ownerEmail", o.OwnerEmail)
	b.WriteString("  </head>\n  <body>\n")
	var walk func(os []*Outline, indent string)
	walk = func(os []*Outline, indent string) {
		for _, x := range os {
			b.WriteString(indent)
			b.WriteString("<outline")
			text := x.Text
			if text == "" {
				text = x.Title
			}
			if text == "" {
				text = x.XMLURL
			}
			attr := func(name, v string, always bool) {
				if v == "" && !always {
					return
				}
				b.WriteString(" ")
				b.WriteString(name)
				b.WriteString(`="`)
				xml.EscapeText(b, []byte(v))
				b.WriteString(`"`)
			}
			attr("text", text, true)
			attr("title", x.Title, false)
			attr("type", x.Type, false)
			attr("xmlUrl", x.XMLURL, false)
			attr("htmlUrl", x.HTMLURL, false)
			attr("description", x.Description, false)
			attr("language", x.Language, false)
			for _, a := range x.Attrs {
				if a.Name.Space == "" && isXMLName(a.Name.Local) {
					attr(a.Name.Local, a.Value, true)
				}
			}
			if len(x.Outlines) == 0 {
				b.WriteString("/>\n")
				continue
			}
			b.WriteString(">\n")
			walk(x.Outlines, indent+"  ")
			b.WriteString(indent)
			b.WriteString("</outline>\n")
		}
	}
	walk(o.Outlines, "    ")
	b.WriteString("  </body>\n</opml>\n")
	err := b.Flush()
	return cw.n, err
}

// isXMLName reports whether s can be written as an attribute name. It
// is strict (ASCII letters, digits, '-', '_', '.'), which every real
// OPML attribute meets.
func isXMLName(s string) bool {
	if s == "" || s[0] >= '0' && s[0] <= '9' || s[0] == '-' || s[0] == '.' {
		return false
	}
	switch strings.ToLower(s) {
	case "text", "title", "type", "xmlurl", "htmlurl", "description", "language", "xmlns":
		return false // written from the fields, or not an attribute
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}
