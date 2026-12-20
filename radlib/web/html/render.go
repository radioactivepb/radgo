package html

import (
	"bufio"
	"io"
	"strings"
)

// Render writes the HTML serialization of n to w: a document or fragment
// renders its children, an element renders itself (its outerHTML), and
// other nodes render as they would inside an element. It follows the
// HTML fragment serialization algorithm (HTML Standard 13.3). Text in a
// noscript element is written raw, except under a noscript that was
// parsed with [Parser.ScriptingDisabled], where it is escaped. Render,
// OuterHTML and InnerHTML do not recurse, so trees of any depth
// serialize.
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

// renderChildren writes the serialization of n's children (a
// template's contents for a template element).
func renderChildren(b *strings.Builder, n *Node) {
	renderTree(b, n, nil, true)
}

// renderNode writes the serialization of n itself, whose parent (for
// the raw-text rule) is parent.
func renderNode(b *strings.Builder, n, parent *Node) {
	renderTree(b, n, parent, false)
}

// renderFrame is a node whose children are being serialized.
type renderFrame struct {
	n    *Node // the node, which is the parent for its children's rules
	next *Node // the next child to serialize
	end  bool  // write n's end tag when done
}

// renderTree serializes n (or only its children when inner is set)
// without recursion, so trees of any depth serialize.
func renderTree(b *strings.Builder, n, parent *Node, inner bool) {
	var stack []renderFrame
	push := func(n *Node, end bool) {
		if n.Type == ElementNode && servesAsVoid(n) {
			return
		}
		src := n
		if n.Content != nil {
			src = n.Content
		}
		stack = append(stack, renderFrame{n: n, next: src.FirstChild, end: end})
	}
	if inner {
		push(n, false)
	} else if renderOpen(b, n, parent) {
		push(n, n.Type == ElementNode)
	}
	for len(stack) > 0 {
		f := &stack[len(stack)-1]
		c := f.next
		if c == nil {
			if f.end {
				b.WriteString("</")
				b.WriteString(f.n.Data)
				b.WriteByte('>')
			}
			stack = stack[:len(stack)-1]
			continue
		}
		f.next = c.NextSibling
		if renderOpen(b, c, f.n) {
			push(c, c.Type == ElementNode)
		}
	}
}

// renderOpen writes n's start tag, or all of n when it has no children
// to serialize, and reports whether its children (and end tag, for an
// element) are still to be written.
func renderOpen(b *strings.Builder, n, parent *Node) bool {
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
		return !servesAsVoid(n)
	case TextNode:
		// noscript text is raw only "if the scripting flag is enabled for
		// the node" (HTML 13.3): in a tree parsed with scripting disabled
		// it may hold a decoded "</noscript>", and writing that raw would
		// turn text into markup.
		if parent != nil && (parent.IsHTML("style", "script", "xmp", "iframe", "noembed", "noframes", "plaintext") ||
			parent.IsHTML("noscript") && !parent.noscriptMarkup) {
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
		return true
	}
	return false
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
