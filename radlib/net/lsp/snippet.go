package lsp

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// Snippet is a parsed snippet: the text to insert and the places in it to
// visit.
//
// Experimental: new in 0.6.
type Snippet struct {
	// Text is the text to insert, with the placeholders' defaults and the
	// variables' values in place.
	Text string
	// Stops are the tab stops in the order to visit them: by number, with
	// 0, where the cursor ends, last. There is always a stop 0: at the end
	// of Text when the snippet names none.
	Stops []TabStop
}

// TabStop is one place to visit in a snippet, or several that are edited
// together (mirrors).
//
// Experimental: new in 0.6.
type TabStop struct {
	// Number is the stop's number in the snippet. Stops made from unknown
	// variables are numbered after the highest one.
	Number int
	// Ranges are the stop's places, as byte offsets in Snippet.Text, in
	// text order. Typing at a stop with several changes all of them. A
	// stop with a default has it selected (Start < End). The ranges of
	// nested stops lie inside those of the stops around them.
	Ranges []Span
	// Choices, if not empty, are the values to offer; the first is in
	// Text.
	Choices []string
}

// Bounds of ParseSnippet.
const (
	maxSnippetSource    = 64 << 10 // the snippet
	maxSnippetText      = 1 << 20  // the text it makes
	maxSnippetDepth     = 32       // placeholders inside placeholders
	maxSnippetRanges    = 1000     // the places of all stops
	maxSnippetSteps     = 100_000  // parts written, counting repeats
	maxSnippetTransform = 4 << 10  // one variable transform
)

// ParseSnippet parses the snippet syntax of LSP, as completion items with
// format InsertSnippet have it: tab stops ($1, ${1}), placeholders
// (${1:name}, which may hold more), choices (${1|a,b|}), variables
// ($TM_FILENAME, ${name:default}) and the escapes \$, \} and \\ (in
// choices also \, and \|).
//
// vars gives a variable's value. ok false means it does not know the
// name: the variable's default is used, and without one the name itself,
// as a tab stop. A known variable with an empty value gives its default,
// or nothing. With vars nil every variable is known and empty. Variable
// and placeholder transforms (${name/regex/format/}) are not applied: the
// value or default stands as it is.
//
// Text that is not valid snippet syntax is taken as it is. The only error
// is one that matches ErrTooLarge, for a snippet over 64 KiB, one that
// would make more than 1 MiB of text, or one with too many or too deeply
// nested parts.
//
// Experimental: new in 0.6.
func ParseSnippet(s string, vars func(name string) (value string, ok bool)) (Snippet, error) {
	if len(s) > maxSnippetSource {
		return Snippet{}, fmt.Errorf("lsp: snippet of %d bytes: %w", len(s), ErrTooLarge)
	}
	p := &snippetParser{s: s}
	nodes, _ := p.nodes(0)
	if p.deep {
		return Snippet{}, fmt.Errorf("lsp: snippet nested over %d deep: %w", maxSnippetDepth, ErrTooLarge)
	}
	w := &snippetWriter{vars: vars, defs: map[int]*snippetNode{}, stops: map[int]*TabStop{}, busy: map[int]bool{}, unknown: map[string]int{}}
	w.define(nodes)
	w.write(nodes)
	if w.over {
		return Snippet{}, fmt.Errorf("lsp: snippet expands too far: %w", ErrTooLarge)
	}
	if w.stops[0] == nil {
		w.stops[0] = &TabStop{Ranges: []Span{{w.b.Len(), w.b.Len()}}}
	}
	out := Snippet{Text: w.b.String(), Stops: make([]TabStop, 0, len(w.stops))}
	for _, t := range w.stops {
		slices.SortStableFunc(t.Ranges, func(a, b Span) int { return cmp.Compare(a.Start, b.Start) })
		out.Stops = append(out.Stops, *t)
	}
	// By number, 0 last.
	slices.SortFunc(out.Stops, func(a, b TabStop) int { return cmp.Compare(uint(a.Number-1), uint(b.Number-1)) })
	return out, nil
}

// Snippet parses what accepting the item inserts, as ParseSnippet does
// with vars; for an item that is not a snippet it is the text of Text,
// taken as it is, with the cursor at its end.
//
// Experimental: new in 0.6.
func (it *CompletionItem) Snippet(vars func(name string) (value string, ok bool)) (Snippet, error) {
	if it.InsertTextFormat != InsertSnippet {
		s := it.Text()
		return Snippet{Text: s, Stops: []TabStop{{Ranges: []Span{{len(s), len(s)}}}}}, nil
	}
	raw := it.Label
	switch {
	case it.TextEdit != nil:
		raw = it.TextEdit.NewText
	case it.InsertText != "":
		raw = it.InsertText
	}
	return ParseSnippet(raw, vars)
}

// snippetNode is a parsed part: plain text, a tab stop or a variable.
type snippetNode struct {
	text    string // plain text
	stop    int    // a tab stop's number, when isStop
	isStop  bool
	name    string // a variable's name
	body    []snippetNode
	hasBody bool // a placeholder's or variable's default
	choices []string
}

type snippetParser struct {
	s    string
	i    int
	deep bool // the nesting limit was passed
}

// nodes parses up to the end, or in a placeholder (depth > 0) up to its
// closing brace; closed says that was found.
func (p *snippetParser) nodes(depth int) (out []snippetNode, closed bool) {
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			out = append(out, snippetNode{text: text.String()})
			text.Reset()
		}
	}
	for p.i < len(p.s) && !p.deep {
		switch c := p.s[p.i]; {
		case c == '\\' && p.i+1 < len(p.s) && strings.IndexByte(`$}\`, p.s[p.i+1]) >= 0:
			text.WriteByte(p.s[p.i+1])
			p.i += 2
		case c == '}' && depth > 0:
			p.i++
			flush()
			return out, true
		case c == '$':
			flush()
			out = p.dollar(out, depth)
		default:
			text.WriteByte(c)
			p.i++
		}
	}
	flush()
	return out, false
}

// dollar parses what starts at a "$" and appends it to out. What is not
// snippet syntax is left as text.
func (p *snippetParser) dollar(out []snippetNode, depth int) []snippetNode {
	start := p.i
	p.i++ // the $
	literal := func() []snippetNode {
		p.i = start + 1
		return append(out, snippetNode{text: "$"})
	}
	brace := p.i < len(p.s) && p.s[p.i] == '{'
	if brace {
		p.i++
	}
	var n snippetNode
	if num, ok := p.number(); ok {
		n = snippetNode{stop: num, isStop: true}
	} else if name := p.name(); name != "" {
		n = snippetNode{name: name}
	} else {
		return literal()
	}
	if !brace {
		return append(out, n)
	}
	if p.i >= len(p.s) {
		return literal()
	}
	switch p.s[p.i] {
	case '}':
		p.i++
		return append(out, n)
	case ':':
		p.i++
		if depth >= maxSnippetDepth {
			p.deep = true
			return out
		}
		body, closed := p.nodes(depth + 1)
		if !closed {
			// Not a placeholder after all: its start is text, and what
			// was parsed inside it stands.
			head := p.s[start:]
			head = head[:strings.IndexByte(head, ':')+1]
			return append(append(out, snippetNode{text: head}), body...)
		}
		n.body, n.hasBody = body, true
		return append(out, n)
	case '|':
		if !n.isStop {
			return literal()
		}
		p.i++
		var ok bool
		if n.choices, ok = p.choices(); !ok {
			return literal()
		}
		return append(out, n)
	case '/':
		p.i++
		if !p.transform() {
			return literal()
		}
		return append(out, n)
	}
	return literal()
}

// number reads a tab stop's number, of at most 9 digits.
func (p *snippetParser) number() (int, bool) {
	n, i := 0, p.i
	for i < len(p.s) && p.s[i] >= '0' && p.s[i] <= '9' {
		if i-p.i >= 9 {
			return 0, false
		}
		n = n*10 + int(p.s[i]-'0')
		i++
	}
	ok := i > p.i
	p.i = i
	return n, ok
}

// name reads a variable's name.
func (p *snippetParser) name() string {
	i := p.i
	for i < len(p.s) {
		c := p.s[i]
		if c != '_' && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (i == p.i || c < '0' || c > '9') {
			break
		}
		i++
	}
	s := p.s[p.i:i]
	p.i = i
	return s
}

// choices reads "a,b|}" after the "|". An unescaped "|" ends the list, so
// a list that is not closed is given up there.
func (p *snippetParser) choices() ([]string, bool) {
	var list []string
	var b strings.Builder
	for ; p.i < len(p.s); p.i++ {
		switch c := p.s[p.i]; {
		case c == '\\' && p.i+1 < len(p.s) && strings.IndexByte(`$}\,|`, p.s[p.i+1]) >= 0:
			p.i++
			b.WriteByte(p.s[p.i])
		case c == ',':
			list = append(list, b.String())
			b.Reset()
		case c == '|':
			if p.i+1 < len(p.s) && p.s[p.i+1] == '}' {
				p.i += 2
				return append(list, b.String()), true
			}
			return nil, false
		default:
			b.WriteByte(c)
		}
	}
	return nil, false
}

// transform skips "regex/format/options}" after the first "/".
func (p *snippetParser) transform() bool {
	end := min(len(p.s), p.i+maxSnippetTransform)
	part, braces := 0, 0 // 0 regex, 1 format, 2 options
	for i := p.i; i < end; i++ {
		c := p.s[i]
		switch {
		case part == 2:
			if c == '}' {
				p.i = i + 1
				return true
			}
			if c < 'a' || c > 'z' {
				return false
			}
		case c == '\\':
			i++
		case c == '/' && braces == 0:
			part++
		case part == 1 && c == '$' && i+1 < end && p.s[i+1] == '{':
			braces++
			i++
		case part == 1 && c == '}' && braces > 0:
			braces--
		}
	}
	return false
}

type snippetWriter struct {
	b       strings.Builder
	vars    func(string) (string, bool)
	defs    map[int]*snippetNode // the first placeholder or choice of each number
	stops   map[int]*TabStop
	busy    map[int]bool // numbers being written, to end cycles
	unknown map[string]int
	top     int // the highest number named
	ranges  int
	steps   int
	over    bool
}

// define notes each number's default, which its mirrors show too.
func (w *snippetWriter) define(nodes []snippetNode) {
	for i := range nodes {
		n := &nodes[i]
		if n.isStop {
			w.top = max(w.top, n.stop)
			if w.defs[n.stop] == nil && (n.hasBody && len(n.body) > 0 || len(n.choices) > 0) {
				w.defs[n.stop] = n
			}
		}
		w.define(n.body)
	}
}

func (w *snippetWriter) emit(s string) {
	if w.b.Len()+len(s) > maxSnippetText {
		w.over = true
		return
	}
	w.b.WriteString(s)
}

func (w *snippetWriter) write(nodes []snippetNode) {
	for i := range nodes {
		if w.steps++; w.steps > maxSnippetSteps || w.over {
			w.over = true
			return
		}
		switch n := &nodes[i]; {
		case n.isStop:
			w.stop(n)
		case n.name != "":
			w.variable(n)
		default:
			w.emit(n.text)
		}
	}
}

// place adds a place of stop number num, holding what f writes.
func (w *snippetWriter) place(num int, f func()) *TabStop {
	t := w.stops[num]
	if t == nil {
		t = &TabStop{Number: num}
		w.stops[num] = t
	}
	if w.ranges++; w.ranges > maxSnippetRanges {
		w.over = true
		return t
	}
	start := w.b.Len()
	f()
	t.Ranges = append(t.Ranges, Span{start, w.b.Len()})
	return t
}

func (w *snippetWriter) stop(n *snippetNode) {
	// A placeholder shows what it holds; a mirror what the first one of
	// its number holds.
	src := n
	if len(n.body) == 0 && len(n.choices) == 0 {
		if src = w.defs[n.stop]; w.busy[n.stop] {
			if src != nil {
				return // a mirror inside itself: a cycle
			}
		}
	}
	t := w.place(n.stop, func() {
		if src == nil {
			return
		}
		was := w.busy[n.stop]
		w.busy[n.stop] = true
		if len(src.choices) > 0 {
			w.emit(src.choices[0])
		} else {
			w.write(src.body)
		}
		w.busy[n.stop] = was
	})
	if src != nil && len(t.Choices) == 0 {
		t.Choices = slices.Clone(src.choices)
	}
}

func (w *snippetWriter) variable(n *snippetNode) {
	value, known := "", true
	if w.vars != nil {
		value, known = w.vars(n.name)
	}
	switch {
	case known && value != "":
		w.emit(value)
	case n.hasBody:
		w.write(n.body)
	case !known:
		num := w.unknown[n.name]
		if num == 0 {
			num = w.top + len(w.unknown) + 1
			w.unknown[n.name] = num
		}
		w.place(num, func() { w.emit(n.name) })
	}
}
