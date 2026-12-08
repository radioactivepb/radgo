package html

import (
	"bufio"
	"io"
	"strings"
)

// Render writes the HTML serialization of n to w: a document or fragment
// renders its children, an element renders itself (its outerHTML), and
// other nodes render as they would inside an element. It follows the
// HTML fragment serialization algorithm (HTML Standard 13.3).
func Render(w io.Writer, n *Node) error {
	bw, ok := w.(*bufio.Writer)
	if !ok {
		bw = bufio.NewWriter(w)
	}
	var b strings.Builder
	switch n.Type {
	case DocumentNode, DocumentFragmentNode:
		renderChildren(&b, n)
	default:
		renderNode(&b, n, n.Parent)
	}
	if _, err := bw.WriteString(b.String()); err != nil {
		return err
	}
	return bw.Flush()
}

// OuterHTML returns the serialization of n including n itself.
func OuterHTML(n *Node) string {
	var b strings.Builder
	if n.Type == DocumentNode || n.Type == DocumentFragmentNode {
		renderChildren(&b, n)
	} else {
		renderNode(&b, n, n.Parent)
	}
	return b.String()
}

// InnerHTML returns the serialization of n's children (a template's
// contents for a template element).
func InnerHTML(n *Node) string {
	var b strings.Builder
	renderChildren(&b, n)
	return b.String()
}

func servesAsVoid(n *Node) bool {
	if n.Namespace != HTMLNS {
		return false
	}
	switch n.Data {
	case "area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "source", "track", "wbr",
		"basefont", "bgsound", "frame", "keygen", "param":
		return true
	}
	return false
}

func renderChildren(b *strings.Builder, n *Node) {
	if n.Type == ElementNode && servesAsVoid(n) {
		return
	}
	parent := n
	if n.Content != nil {
		parent = n.Content
	}
	for c := parent.FirstChild; c != nil; c = c.NextSibling {
		renderNode(b, c, n)
	}
}

func renderNode(b *strings.Builder, n, parent *Node) {
	switch n.Type {
	case ElementNode:
		b.WriteByte('<')
		b.WriteString(n.Data)
		for _, a := range n.Attr {
			b.WriteByte(' ')
			switch a.Namespace {
			case "":
			case XMLNS:
				b.WriteString("xml:")
			case XMLNSNS:
				if a.Key != "xmlns" {
					b.WriteString("xmlns:")
				}
			case XLinkNS:
				b.WriteString("xlink:")
			default:
				if a.Prefix != "" {
					b.WriteString(a.Prefix + ":")
				}
			}
			b.WriteString(a.Key)
			b.WriteString(`="`)
			escape(b, a.Val, true)
			b.WriteByte('"')
		}
		b.WriteByte('>')
		if servesAsVoid(n) {
			return
		}
		renderChildren(b, n)
		b.WriteString("</")
		b.WriteString(n.Data)
		b.WriteByte('>')
	case TextNode:
		if parent != nil && parent.IsHTML("style", "script", "xmp", "iframe", "noembed", "noframes", "plaintext", "noscript") {
			b.WriteString(n.Data)
		} else {
			escape(b, n.Data, false)
		}
	case CommentNode:
		b.WriteString("<!--")
		b.WriteString(n.Data)
		b.WriteString("-->")
	case ProcessingInstructionNode:
		b.WriteString("<?")
		b.WriteString(n.Data)
		b.WriteByte(' ')
		b.WriteString(n.Value)
		b.WriteString("?>")
	case DoctypeNode:
		b.WriteString("<!DOCTYPE ")
		b.WriteString(n.Data)
		b.WriteByte('>')
	case DocumentNode, DocumentFragmentNode:
		renderChildren(b, n)
	}
}

// escape implements "escaping a string" (in attribute mode when attr).
func escape(b *strings.Builder, s string, attr bool) {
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
			if !attr {
				continue
			}
			rep = "&quot;"
		case 0xC2:
			if i+1 < len(s) && s[i+1] == 0xA0 {
				b.WriteString(s[last:i])
				b.WriteString("&nbsp;")
				i++
				last = i + 1
			}
			continue
		default:
			continue
		}
		b.WriteString(s[last:i])
		b.WriteString(rep)
		last = i + 1
	}
	b.WriteString(s[last:])
}
