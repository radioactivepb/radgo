package sanitize

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/web/html"
)

// maxTextIndent is the deepest list nesting PlainText indents.
const maxTextIndent = 16

// maxTextBytes bounds PlainText's result.
const maxTextBytes = 64 << 20

// textSkip are elements whose contents are not text a reader sees.
var textSkip = map[string]bool{
	"head": true, "iframe": true, "noembed": true, "noframes": true,
	"noscript": true, "object": true, "script": true, "select": true,
	"style": true, "template": true, "textarea": true, "title": true,
	"datalist": true,
}

// paragraphElements are separated from their neighbours by a blank line;
// the rest of breakElements by a line break.
var paragraphElements = map[string]bool{
	"blockquote": true, "dl": true, "figure": true, "h1": true, "h2": true,
	"h3": true, "h4": true, "h5": true, "h6": true, "hr": true,
	"ol": true, "p": true, "pre": true, "table": true, "ul": true,
}

// PlainText returns the text of nodes as a reader would see it: runs of
// whitespace collapse to one space (except inside pre), block elements
// start new lines, paragraphs, headings, lists and tables are set off by
// blank lines, br is a line break, list items start with "- " or their
// number ("1. ") and are indented two spaces per level of nesting (up
// to 16 levels), and table cells are separated by tabs.
// Scripts, styles, templates, form fields, comments, SVG and MathML are
// left out. The nodes are not changed; a document gives its body's text.
//
// The text is at most the text nodes' bytes plus a few dozen bytes per
// element, and never longer than 64 MiB: what would follow is dropped.
func PlainText(nodes ...*html.Node) string {
	t := &textWriter{}
	type item struct {
		n    *html.Node
		exit bool
	}
	var stack []item
	for i := len(nodes) - 1; i >= 0; i-- {
		stack = append(stack, item{n: nodes[i]})
	}
	type list struct {
		ordered bool
		next    int
	}
	var lists []list
	for len(stack) > 0 && t.b.Len() < maxTextBytes {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := it.n
		if it.exit {
			switch n.Data {
			case "pre":
				t.pre--
			case "ol", "ul":
				lists = lists[:len(lists)-1]
			}
			t.brk(textBreak(n.Data, len(lists)))
			continue
		}
		switch n.Type {
		case html.TextNode:
			t.text(n.Data)
			continue
		case html.DocumentNode, html.DocumentFragmentNode:
		case html.ElementNode:
			if n.Namespace != html.HTMLNS || textSkip[n.Data] {
				continue
			}
			switch n.Data {
			case "br":
				t.lineBreak()
				continue
			case "pre":
				t.pre++
			case "ol":
				start := 1
				if v, ok := n.Attrib("start"); ok {
					if s, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
						start = s
					}
				}
				lists = append(lists, list{ordered: true, next: start})
			case "ul":
				lists = append(lists, list{})
			case "td", "th":
				if n.PrevSibling != nil {
					t.tab()
				}
			}
			nest := len(lists)
			if n.Data == "ol" || n.Data == "ul" {
				nest--
			}
			t.brk(textBreak(n.Data, nest))
			if n.Data == "li" {
				indent := 0
				marker := "- "
				if len(lists) > 0 {
					indent = min(len(lists)-1, maxTextIndent)
					l := &lists[len(lists)-1]
					if l.ordered {
						if v, ok := n.Attrib("value"); ok {
							if s, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
								l.next = s
							}
						}
						marker = strconv.Itoa(l.next) + ". "
						l.next++
					}
				}
				t.prefix = strings.Repeat("  ", indent) + marker
			}
			stack = append(stack, item{n: n, exit: true})
		default:
			continue
		}
		for c := n.LastChild; c != nil; c = c.PrevSibling {
			stack = append(stack, item{n: c})
		}
	}
	out := t.b.String()
	if len(out) > maxTextBytes {
		i := maxTextBytes
		for i > 0 && !utf8.RuneStart(out[i]) {
			i--
		}
		out = out[:i]
	}
	return out
}

// textBreak is the number of newlines that separate an element from its
// neighbours; lists nested lists deep are set off by a line break only.
func textBreak(name string, lists int) int {
	switch {
	case name == "td" || name == "th":
		return 0
	case (name == "ol" || name == "ul") && lists > 0:
		return 1
	case paragraphElements[name]:
		return 2
	case breakElements[name]:
		return 1
	}
	return 0
}

// textWriter collapses whitespace and pending breaks so that output has
// no leading, trailing or doubled blank lines.
type textWriter struct {
	b       strings.Builder
	pending int    // newlines owed before the next text
	space   bool   // a space is owed before the next text
	prefix  string // list marker owed before the next text
	pre     int    // depth of pre elements
	tabbed  bool   // a tab is owed before the next text
}

func (t *textWriter) brk(n int) {
	if n == 0 {
		return
	}
	if t.b.Len() > 0 && n > t.pending {
		t.pending = n
	}
	t.space, t.tabbed = false, false
}

func (t *textWriter) lineBreak() {
	t.pending++
	if t.pending > 2 {
		t.pending = 2
	}
	t.space, t.tabbed = false, false
}

func (t *textWriter) tab() {
	if t.b.Len() > 0 && t.pending == 0 {
		t.tabbed, t.space = true, false
	}
}

func (t *textWriter) flush() {
	if t.pending > 0 && t.b.Len() > 0 {
		t.b.WriteString(strings.Repeat("\n", t.pending))
	}
	t.pending = 0
	if t.prefix != "" {
		t.b.WriteString(t.prefix)
		t.prefix = ""
		t.space = false
	}
	if t.tabbed {
		t.b.WriteByte('\t')
	} else if t.space {
		t.b.WriteByte(' ')
	}
	t.space, t.tabbed = false, false
}

func (t *textWriter) text(s string) {
	if t.pre > 0 {
		if s != "" {
			t.flush()
			t.b.WriteString(s)
		}
		return
	}
	for len(s) > 0 {
		i := 0
		for i < len(s) && isSpace(s[i]) {
			i++
		}
		if i > 0 {
			if t.b.Len() > 0 && t.pending == 0 && !t.tabbed {
				t.space = true
			}
			s = s[i:]
			continue
		}
		for i < len(s) && !isSpace(s[i]) {
			i++
		}
		t.flush()
		t.b.WriteString(s[:i])
		s = s[i:]
	}
}
