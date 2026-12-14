package markdown

import (
	"strings"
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

// validDomain returns the length of a domain at the start of s: segments
// of alphanumerics, '-' and '_' separated by periods, with no '_' in the
// last two segments. At least one period when needPeriod.
func validDomain(s string, needPeriod bool) int {
	i := 0
	periods := 0
	underscore := []bool{false}
	for i < len(s) {
		c := s[i]
		if c == '.' {
			if i+1 >= len(s) || !(isAlnum(s[i+1]) || s[i+1] == '-' || s[i+1] == '_' || s[i+1] >= 0x80) {
				break
			}
			periods++
			underscore = append(underscore, false)
		} else if c == '_' {
			underscore[len(underscore)-1] = true
		} else if !(isAlnum(c) || c == '-' || c >= 0x80) {
			break
		}
		i++
	}
	if i == 0 || (needPeriod && periods == 0) {
		return 0
	}
	n := len(underscore)
	if underscore[n-1] || (n > 1 && underscore[n-2]) {
		return 0
	}
	return i
}

// linkEnd applies GFM's trailing-punctuation rules to a candidate link.
func linkEnd(s string) int {
	end := 0
	for end < len(s) && s[end] != '<' && !isWhitespaceByte(s[end]) {
		end++
	}
	for end > 0 {
		c := s[end-1]
		switch c {
		case '?', '!', '.', ',', ':', '*', '_', '~', '\'', '"':
			end--
			continue
		case ')':
			open, close := strings.Count(s[:end], "("), strings.Count(s[:end], ")")
			if close > open {
				end--
				continue
			}
		case ';':
			// Strip an entity-like suffix "&abc;".
			j := end - 2
			for j >= 0 && isAlnum(s[j]) {
				j--
			}
			if j >= 0 && s[j] == '&' && j < end-2 {
				end = j
				continue
			}
		}
		break
	}
	return end
}

// autolinkText links the autolinks in t. It reports false if the node
// budget ran out. It loops rather than recursing on the text after each
// link, so a text of many links does not grow the stack.
func autolinkText(t *Node, bp *blockParser) bool {
	m := bp.litMapOf(t)
	for t != nil {
		var ok bool
		if t, ok = autolinkFirst(t, m, bp); !ok {
			return false
		}
	}
	return true
}

// autolinkFirst links the first autolink in t and returns the Text after
// it (nil if none); ok is false if the node budget ran out. m maps t's
// Literal to the source; on return it maps the returned Text's.
func autolinkFirst(t *Node, m *litMap, bp *blockParser) (rest *Node, ok bool) {
	s := t.Literal
	for i := 0; i < len(s); i++ {
		var linkLen int
		var dest string
		var start = i
		c := s[i]
		boundary := i == 0 || strings.IndexByte(" \t\n*_~(", s[i-1]) >= 0
		switch {
		case (c == 'w' || c == 'W') && boundary && len(s)-i >= 4 && strings.EqualFold(s[i:i+4], "www."):
			// EqualFold on four bytes: lowering the rest of s at every
			// "w" made a text of many "www." links quadratic.
			if validDomain(s[i:], true) == 0 {
				continue
			}
			linkLen = linkEnd(s[i:])
			dest = "http://" + s[i:i+linkLen]
		case c == ':' && strings.HasPrefix(s[i:], "://"):
			// Walk back over the scheme.
			j := i
			for j > 0 && isAlnum(s[j-1]) {
				j--
			}
			scheme := strings.ToLower(s[j:i])
			if scheme != "http" && scheme != "https" && scheme != "ftp" {
				continue
			}
			if j > 0 && isAlnum(s[j-1]) {
				continue
			}
			if validDomain(s[i+3:], false) == 0 {
				continue
			}
			start = j
			linkLen = linkEnd(s[j:])
			dest = s[j : j+linkLen]
		case c == '@':
			j := i
			for j > 0 && (isAlnum(s[j-1]) || strings.IndexByte(".-_+", s[j-1]) >= 0) {
				j--
			}
			if j == i {
				continue
			}
			prefix := ""
			if j >= 7 && strings.EqualFold(s[j-7:j], "mailto:") && (j == 7 || !isAlnum(s[j-8])) {
				prefix, j = "mailto:", j-7
			} else if j >= 5 && strings.EqualFold(s[j-5:j], "xmpp:") && (j == 5 || !isAlnum(s[j-6])) {
				prefix, j = "xmpp:", j-5
			}
			d := validEmailDomain(s[i+1:])
			if d == 0 {
				continue
			}
			end := i + 1 + d
			if prefix == "xmpp:" && end < len(s) && s[end] == '/' {
				k := end + 1
				for k < len(s) && (isAlnum(s[k]) || s[k] == '@' || s[k] == '.') {
					k++
				}
				for k > end+1 && s[k-1] == '.' {
					k--
				}
				end = k
			}
			start = j
			linkLen = end - j
			if prefix == "" {
				dest = "mailto:" + s[j:end]
			} else {
				dest = s[j:end]
			}
		default:
			continue
		}
		if linkLen <= 0 {
			continue
		}
		// Split the text node around the link.
		before, link, after := s[:start], s[start:start+linkLen], s[start+linkLen:]
		if !bp.take(2 + b2i(after != "")) {
			bp.cut = true
			return nil, false
		}
		// Offsets in the Literal are not source offsets once entities,
		// escapes or Smart punctuation changed its length (#212).
		beforeEnd := m.src(start, true)
		ln := &Node{Kind: Link, Destination: dest, Start: m.src(start, false), End: m.src(start+linkLen, true), Line: t.Line}
		ln.AppendChild(&Node{Kind: Text, Literal: link, Start: ln.Start, End: ln.End, Line: t.Line})
		t.InsertAfter(ln)
		if after != "" {
			rest = &Node{Kind: Text, Literal: after, Start: m.src(start+linkLen, false), End: t.End, Line: t.Line}
			ln.InsertAfter(rest)
		}
		m.base += start + linkLen
		t.Literal = before
		t.End = beforeEnd
		if before == "" {
			t.Unlink()
		}
		return rest, true
	}
	return nil, true
}

func validEmailDomain(s string) int {
	i := 0
	periods := 0
	for i < len(s) {
		c := s[i]
		if c == '.' {
			if i+1 >= len(s) || !isAlnum(s[i+1]) {
				break
			}
			periods++
		} else if !(isAlnum(c) || c == '-' || c == '_') {
			break
		}
		i++
	}
	if periods == 0 || i == 0 {
		return 0
	}
	last := s[i-1]
	if last == '-' || last == '_' {
		return 0
	}
	return i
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
