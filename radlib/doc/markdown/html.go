package markdown

import (
	"bytes"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// ToHTML converts Markdown to HTML. opt selects the extensions and HTML
// options; nil means GFM.
func ToHTML(src []byte, opt *Options) []byte {
	var b bytes.Buffer
	RenderHTML(&b, Parse(src, opt), opt)
	return b.Bytes()
}

// RenderHTML writes the HTML for a parsed document (or any subtree) to w.
// opt supplies the HTML options (TagFilter, SafeHTML, HardBreaks); nil
// means GFM's.
func RenderHTML(w io.Writer, doc *Node, opt *Options) error {
	o := GFM
	if opt != nil {
		o = *opt
	}
	r := &htmlRenderer{opt: o}
	r.render(doc)
	_, err := w.Write(r.buf.Bytes())
	return err
}

type htmlRenderer struct {
	opt           Options
	buf           bytes.Buffer
	plain         *Node // inside an image: write alt text only
	footnotesOpen bool
	max           int // when positive, stop once buf is longer
}

func (r *htmlRenderer) cr() {
	if b := r.buf.Bytes(); len(b) > 0 && b[len(b)-1] != '\n' {
		r.buf.WriteByte('\n')
	}
}

func escapeHTML(b *bytes.Buffer, s string) {
	last := 0
	for i := 0; i < len(s); i++ {
		var rep string
		switch s[i] {
		case '&':
			rep = "&amp;"
		case '<':
			rep = "&lt;"
		case '>':
			rep = "&gt;"
		case '"':
			rep = "&quot;"
		default:
			continue
		}
		b.WriteString(s[last:i])
		b.WriteString(rep)
		last = i + 1
	}
	b.WriteString(s[last:])
}

const hexDigits = "0123456789ABCDEF"

// NormalizeURL percent-encodes a link destination for use in an href:
// characters outside the URL-safe set are encoded as UTF-8, existing
// %XX escapes are kept.
func NormalizeURL(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '%' && i+2 < len(s) && unhexByte(s[i+1]) && unhexByte(s[i+2]) {
			b.WriteString(s[i : i+3])
			i += 2
			continue
		}
		if isAlnum(c) || strings.IndexByte(";/?:@&=+$,-_.!~*'()#", c) >= 0 {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hexDigits[c>>4])
		b.WriteByte(hexDigits[c&15])
	}
	return b.String()
}

func unhexByte(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// unsafeURL reports javascript:, vbscript:, file: and data: URLs (except
// data: images of common types), which SafeHTML drops.
func unsafeURL(u string) bool {
	l := strings.ToLower(strings.TrimSpace(u))
	if strings.HasPrefix(l, "data:") {
		for _, t := range []string{"image/png", "image/gif", "image/jpeg", "image/webp"} {
			if strings.HasPrefix(l[5:], t) {
				return false
			}
		}
		return true
	}
	return strings.HasPrefix(l, "javascript:") || strings.HasPrefix(l, "vbscript:") || strings.HasPrefix(l, "file:")
}

var filteredTags = []string{"title", "textarea", "style", "xmp", "iframe", "noembed", "noframes", "script", "plaintext"}

// tagFilter escapes the opening '<' of the HTML tags GFM disallows.
func tagFilter(s string) string {
	if strings.IndexByte(s, '<') < 0 {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '<' {
			j := i + 1
			if j < len(s) && s[j] == '/' {
				j++
			}
			for _, t := range filteredTags {
				if len(s)-j >= len(t) && strings.EqualFold(s[j:j+len(t)], t) {
					k := j + len(t)
					if k == len(s) || strings.IndexByte(" \t\n\f\r/>", s[k]) >= 0 {
						b.WriteString("&lt;")
						goto next
					}
				}
			}
		}
		b.WriteByte(s[i])
	next:
	}
	return b.String()
}

func (r *htmlRenderer) rawHTML(s string) {
	if r.opt.SafeHTML {
		r.buf.WriteString("<!-- raw HTML omitted -->")
		return
	}
	if r.opt.TagFilter {
		s = tagFilter(s)
	}
	r.buf.WriteString(s)
}

func (r *htmlRenderer) url(u string) {
	if r.opt.SafeHTML && unsafeURL(u) {
		return
	}
	escapeHTML(&r.buf, NormalizeURL(u))
}

func (r *htmlRenderer) render(root *Node) {
	root.Walk(func(n *Node, entering bool) bool {
		if r.max > 0 && r.buf.Len() > r.max {
			return false
		}
		r.node(n, entering)
		return true
	})
}

func (r *htmlRenderer) tightParagraph(n *Node) bool {
	if gp := n.Parent; gp != nil {
		if gp = gp.Parent; gp != nil && gp.Kind == List && gp.List != nil && gp.List.Tight {
			return true
		}
	}
	return false
}

func footnoteID(label string) string {
	return NormalizeURL(label)
}

func (r *htmlRenderer) node(n *Node, entering bool) {
	b := &r.buf
	if r.plain != nil {
		switch n.Kind {
		case Text, Code, HTMLInline:
			if entering {
				escapeHTML(b, n.Literal)
			}
		case SoftBreak, LineBreak:
			if entering {
				b.WriteByte(' ')
			}
		case Image:
			if !entering && n == r.plain {
				b.WriteString(`"`)
				if n.Title != "" {
					b.WriteString(` title="`)
					escapeHTML(b, n.Title)
					b.WriteString(`"`)
				}
				b.WriteString(" />")
				r.plain = nil
			}
		}
		return
	}
	switch n.Kind {
	case Document:
		if !entering && r.footnotesOpen {
			b.WriteString("</ol>\n</section>\n")
		}
	case Text:
		escapeHTML(b, n.Literal)
	case SoftBreak:
		if r.opt.HardBreaks {
			b.WriteString("<br />\n")
		} else {
			b.WriteByte('\n')
		}
	case LineBreak:
		b.WriteString("<br />\n")
	case Code:
		b.WriteString("<code>")
		escapeHTML(b, n.Literal)
		b.WriteString("</code>")
	case HTMLInline:
		r.rawHTML(n.Literal)
	case Emph:
		if entering {
			b.WriteString("<em>")
		} else {
			b.WriteString("</em>")
		}
	case Strong:
		if entering {
			b.WriteString("<strong>")
		} else {
			b.WriteString("</strong>")
		}
	case Strikethrough:
		if entering {
			b.WriteString("<del>")
		} else {
			b.WriteString("</del>")
		}
	case Link:
		if entering {
			b.WriteString(`<a href="`)
			r.url(n.Destination)
			b.WriteString(`"`)
			if n.Title != "" {
				b.WriteString(` title="`)
				escapeHTML(b, n.Title)
				b.WriteString(`"`)
			}
			b.WriteString(">")
		} else {
			b.WriteString("</a>")
		}
	case Image:
		if entering {
			b.WriteString(`<img src="`)
			r.url(n.Destination)
			b.WriteString(`" alt="`)
			r.plain = n
			if n.FirstChild == nil {
				r.node(n, false)
			}
		}
	case FootnoteReference:
		id := footnoteID(n.Label)
		ref := "fnref-" + id
		if n.RefIndex > 1 {
			ref += "-" + strconv.Itoa(n.RefIndex)
		}
		fmt.Fprintf(b, `<sup class="footnote-ref"><a href="#fn-%s" id="%s" data-footnote-ref>%d</a></sup>`, id, ref, n.Index)
	case Paragraph:
		if r.tightParagraph(n) {
			if !entering && n.Parent.Kind == FootnoteDefinition && n.Next == nil {
				r.backrefs(n.Parent)
			}
			return
		}
		if entering {
			r.cr()
			b.WriteString("<p>")
			if n.Parent != nil && n.Parent.Kind == Item && n.Parent.Task && n.Prev == nil {
				r.checkbox(n.Parent)
			}
		} else {
			if n.Parent.Kind == FootnoteDefinition && n.Next == nil {
				r.backrefs(n.Parent)
			}
			b.WriteString("</p>\n")
		}
	case Heading:
		tag := "h" + strconv.Itoa(n.Level)
		if entering {
			r.cr()
			b.WriteString("<" + tag + ">")
		} else {
			b.WriteString("</" + tag + ">\n")
		}
	case CodeBlock:
		r.cr()
		b.WriteString("<pre><code")
		if info := strings.Fields(n.Info); len(info) > 0 {
			b.WriteString(` class="language-`)
			escapeHTML(b, info[0])
			b.WriteString(`"`)
		}
		b.WriteString(">")
		escapeHTML(b, n.Literal)
		b.WriteString("</code></pre>\n")
	case HTMLBlock:
		r.cr()
		r.rawHTML(n.Literal)
		r.cr()
	case ThematicBreak:
		r.cr()
		b.WriteString("<hr />\n")
	case BlockQuote:
		if entering {
			r.cr()
			b.WriteString("<blockquote>\n")
		} else {
			r.cr()
			b.WriteString("</blockquote>\n")
		}
	case List:
		tag := "ul"
		if n.List.Ordered {
			tag = "ol"
		}
		if entering {
			r.cr()
			b.WriteString("<" + tag)
			if n.List.Ordered && n.List.Start != 1 {
				fmt.Fprintf(b, ` start="%d"`, n.List.Start)
			}
			b.WriteString(">\n")
		} else {
			r.cr()
			b.WriteString("</" + tag + ">\n")
		}
	case Item:
		if entering {
			r.cr()
			b.WriteString("<li>")
			if n.Task && (n.FirstChild == nil || n.FirstChild.Kind != Paragraph || r.tightParagraph(n.FirstChild)) {
				r.checkbox(n)
			}
		} else {
			b.WriteString("</li>\n")
		}
	case Table:
		if entering {
			r.cr()
			b.WriteString("<table>\n")
		} else {
			if n.FirstChild != nil && n.FirstChild.Next != nil {
				b.WriteString("</tbody>\n")
			}
			b.WriteString("</table>\n")
		}
	case TableRow:
		header := n.Prev == nil
		if entering {
			if header {
				b.WriteString("<thead>\n")
			} else if n.Prev.Prev == nil {
				b.WriteString("<tbody>\n")
			}
			b.WriteString("<tr>\n")
		} else {
			b.WriteString("</tr>\n")
			if header {
				b.WriteString("</thead>\n")
			}
		}
	case TableCell:
		tag := "td"
		if n.Parent != nil && n.Parent.Prev == nil {
			tag = "th"
		}
		if entering {
			b.WriteString("<" + tag)
			if len(n.Align) > 0 {
				switch n.Align[0] {
				case AlignLeft:
					b.WriteString(` align="left"`)
				case AlignCenter:
					b.WriteString(` align="center"`)
				case AlignRight:
					b.WriteString(` align="right"`)
				}
			}
			b.WriteString(">")
		} else {
			b.WriteString("</" + tag + ">\n")
		}
	case FootnoteDefinition:
		if entering {
			if !r.footnotesOpen {
				r.cr()
				b.WriteString("<section class=\"footnotes\" data-footnotes>\n<ol>\n")
				r.footnotesOpen = true
			}
			fmt.Fprintf(b, "<li id=\"fn-%s\">\n", footnoteID(n.Label))
		} else {
			if n.LastChild == nil || n.LastChild.Kind != Paragraph {
				r.backrefs(n)
				b.WriteByte('\n')
			}
			b.WriteString("</li>\n")
		}
	}
}

func (r *htmlRenderer) checkbox(item *Node) {
	if item.Checked {
		r.buf.WriteString(`<input type="checkbox" checked="" disabled="" /> `)
	} else {
		r.buf.WriteString(`<input type="checkbox" disabled="" /> `)
	}
}

func (r *htmlRenderer) backrefs(def *Node) {
	id := footnoteID(def.Label)
	for i := 1; i <= max(1, def.RefIndex); i++ {
		if i > 1 || r.buf.Len() > 0 && r.buf.Bytes()[r.buf.Len()-1] != '\n' {
			r.buf.WriteByte(' ')
		}
		ref, idx, sup := "fnref-"+id, strconv.Itoa(def.Index), ""
		if i > 1 {
			ref += "-" + strconv.Itoa(i)
			idx += "-" + strconv.Itoa(i)
			sup = `<sup class="footnote-ref">` + strconv.Itoa(i) + `</sup>`
		}
		fmt.Fprintf(&r.buf, `<a href="#%s" class="footnote-backref" data-footnote-backref data-footnote-backref-idx="%s" aria-label="Back to reference %s">↩%s</a>`, ref, idx, idx, sup)
	}
}
