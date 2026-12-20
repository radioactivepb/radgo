package html

import (
	"sort"
	"strings"
)

// dumpTree renders a node in the html5lib-tests tree format.
func dumpTree(b *strings.Builder, n *Node, depth int) {
	indent := "| " + strings.Repeat("  ", depth)
	switch n.Type {
	case DoctypeNode:
		b.WriteString(indent + "<!DOCTYPE " + n.Data)
		if n.PublicID != "" || n.SystemID != "" {
			b.WriteString(` "` + n.PublicID + `" "` + n.SystemID + `"`)
		}
		b.WriteString(">\n")
	case CommentNode:
		b.WriteString(indent + "<!-- " + n.Data + " -->\n")
	case ProcessingInstructionNode:
		b.WriteString(indent + "<?" + n.Data + " " + n.Value + "?>\n")
	case TextNode:
		b.WriteString(indent + `"` + n.Data + "\"\n")
	case ElementNode:
		b.WriteString(indent + "<")
		switch n.Namespace {
		case SVGNS:
			b.WriteString("svg ")
		case MathMLNS:
			b.WriteString("math ")
		}
		b.WriteString(n.Data + ">\n")
		var attrs []string
		for _, a := range n.Attr {
			name := a.Key
			if a.Namespace != "" {
				switch a.Namespace {
				case XLinkNS:
					name = "xlink " + a.Key
				case XMLNS:
					name = "xml " + a.Key
				case XMLNSNS:
					name = "xmlns " + a.Key
				}
			}
			attrs = append(attrs, name+`="`+a.Val+`"`)
		}
		sort.Strings(attrs)
		for _, a := range attrs {
			b.WriteString(indent + "  " + a + "\n")
		}
		if n.Content != nil {
			b.WriteString(indent + "  content\n")
			for c := n.Content.FirstChild; c != nil; c = c.NextSibling {
				dumpTree(b, c, depth+2)
			}
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		dumpTree(b, c, depth+1)
	}
}
