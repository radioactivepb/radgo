package markdown

import (
	"git.radon.win/radon/radgo/radlib/internal/autolink"
)

// autolinkTree finds GFM extended autolinks (www., http://, https://,
// ftp://, e-mail addresses, mailto: and xmpp:) in text outside links,
// in document order while the node budget of bp allows.
func autolinkTree(doc *Node, bp *blockParser) {
	var texts []*Node
	doc.Walk(func(n *Node, entering bool) bool {
		if !entering {
			return true
		}
		switch n.Kind {
		case Link, Image, Code, CodeBlock, HTMLBlock, HTMLInline:
			return false
		case Text:
			texts = append(texts, n)
		}
		return true
	})
	for _, t := range texts {
		if !autolinkText(t, bp) {
			return
		}
	}
}

func isAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// gfmLinks are the finder's options for GFM's extended autolinks. The
// finder is text/linkify's, without its Public Suffix List (#537).
var gfmLinks = autolink.Options{GFM: true, Schemes: []string{"http", "https", "ftp"}}

// autolinkText links the autolinks in t, splitting it around each. It
// reports false if the node budget ran out. internal/autolink finds them all
// in one linear pass; t then moves to the Text after each link.
func autolinkText(t *Node, bp *blockParser) bool {
	m := bp.litMapOf(t)
	base := 0 // offset of t.Literal in the original Literal
	for _, l := range autolink.Find(t.Literal, gfmLinks) {
		s := t.Literal
		start, end := l.Start-base, l.End-base
		before, link, after := s[:start], s[start:end], s[end:]
		if !bp.take(2 + b2i(after != "")) {
			bp.cut = true
			return false
		}
		// Offsets in the Literal are not source offsets once entities,
		// escapes or Smart punctuation changed its length (#212).
		beforeEnd := m.src(start, true)
		ln := &Node{Kind: Link, Destination: l.URL, Start: m.src(start, false), End: m.src(end, true), Line: t.Line}
		ln.AppendChild(&Node{Kind: Text, Literal: link, Start: ln.Start, End: ln.End, Line: t.Line})
		t.InsertAfter(ln)
		var rest *Node
		if after != "" {
			rest = &Node{Kind: Text, Literal: after, Start: m.src(end, false), End: t.End, Line: t.Line}
			ln.InsertAfter(rest)
		}
		m.base += end
		t.Literal = before
		t.End = beforeEnd
		if before == "" {
			t.Unlink()
		}
		if rest == nil {
			break
		}
		t, base = rest, l.End
	}
	return true
}

// collectFootnotes numbers footnotes by first reference and moves the
// referenced definitions to the end of the document; unreferenced
// definitions are dropped.
func (p *blockParser) collectFootnotes() {
	var order []*Node
	counts := map[*Node]int{}
	// visited is set before a definition is walked, so a definition that
	// refers to itself, directly or through others, is walked once. It
	// was set only after the walk, and such a cycle recursed until the
	// stack overflowed. The reference is numbered before the walk too, so
	// the first reference in document order stays reference 1.
	visited := map[*Node]bool{}
	var visit func(root *Node)
	visit = func(root *Node) {
		root.Walk(func(n *Node, entering bool) bool {
			if !entering || n.Kind != FootnoteReference {
				return true
			}
			def := p.footnotes[normalizeLabel(n.Label)]
			if def == nil {
				return true
			}
			first := !visited[def]
			if first {
				visited[def] = true
				order = append(order, def)
				def.Index = len(order)
			}
			counts[def]++
			n.Index = def.Index
			n.RefIndex = counts[def]
			if first {
				visit(def)
			}
			return true
		})
	}
	// Definitions are visited only through references.
	var defs []*Node
	for c := p.doc.FirstChild; c != nil; c = c.Next {
		if c.Kind == FootnoteDefinition {
			defs = append(defs, c)
		}
	}
	for _, d := range p.footnotes {
		if d.Parent != nil && d.Parent.Kind != Document {
			defs = append(defs, d)
		}
	}
	for _, d := range defs {
		d.Unlink()
	}
	visit(p.doc)
	for _, d := range order {
		d.RefIndex = counts[d]
		p.doc.AppendChild(d)
	}
}
