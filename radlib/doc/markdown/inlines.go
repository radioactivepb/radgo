package markdown

import (
	"bytes"
	"html"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	tagName       = `[A-Za-z][A-Za-z0-9-]*`
	attrName      = `[a-zA-Z_:][a-zA-Z0-9:._-]*`
	unquotedValue = "[^\"'=<>`\\x00-\\x20]+"
	attrValue     = `(?:` + unquotedValue + `|'[^']*'|"[^"]*")`
	ws            = `[ \t\n\v\f\r]`
	attrValueSpec = `(?:` + ws + `*=` + ws + `*` + attrValue + `)`
	attribute     = `(?:` + ws + `+` + attrName + attrValueSpec + `?)`
	openTag       = `<` + tagName + attribute + `*` + ws + `*/?>`
	closeTag      = `</` + tagName + ws + `*>`
	escapable     = "[!\"#$%&'()*+,./:;<=>?@\\[\\\\\\]^_`{|}~-]"
)

var (
	reHTMLTag     = regexp.MustCompile(`^(?:` + openTag + `|` + closeTag + `)`)
	reEntity      = regexp.MustCompile(`^&(?:#[xX][a-fA-F0-9]{1,6}|#[0-9]{1,7}|[a-zA-Z][a-zA-Z0-9]{1,31});`)
	reEmailAuto   = regexp.MustCompile(`^<([a-zA-Z0-9.!#$%&'*+/=?^_` + "`" + `{|}~-]+@[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*)>`)
	reAutolink    = regexp.MustCompile(`^<[A-Za-z][A-Za-z0-9.+-]{1,31}:[^<>\x00-\x20]*>`)
	reLinkTitle   = regexp.MustCompile(`^(?:"(?:\\` + escapable + `|\\[^\\]|[^\\"\x00])*"|'(?:\\` + escapable + `|\\[^\\]|[^\\'\x00])*'|\((?:\\` + escapable + `|\\[^\\]|[^\\()\x00])*\))`)
	reDestBraces  = regexp.MustCompile(`^<(?:[^<>\n\\\x00]|\\.)*>`)
	reEscapable   = regexp.MustCompile(`^` + escapable)
	reEntityOrEsc = regexp.MustCompile(`\\` + escapable + `|&(?:#[xX][a-fA-F0-9]{1,6}|#[0-9]{1,7}|[a-zA-Z][a-zA-Z0-9]{1,31});`)
)

func isEscapable(c byte) bool {
	return c < 128 && strings.IndexByte("!\"#$%&'()*+,./:;<=>?@[\\]^_`{|}~-", c) >= 0
}

// decodeEntity decodes one entity reference like "&amp;" or "&#35;";
// unknown names stay as they are.
func decodeEntity(s string) string {
	if len(s) > 2 && s[1] == '#' {
		var v int64
		hex := s[2] == 'x' || s[2] == 'X'
		digits := s[2 : len(s)-1]
		if hex {
			digits = digits[1:]
		}
		for _, c := range digits {
			d := int64(0)
			switch {
			case c >= '0' && c <= '9':
				d = int64(c - '0')
			case c >= 'a' && c <= 'f':
				d = int64(c-'a') + 10
			case c >= 'A' && c <= 'F':
				d = int64(c-'A') + 10
			}
			if hex {
				v = v*16 + d
			} else {
				v = v*10 + d
			}
			if v > 0x10ffff {
				v = 0x110000
			}
		}
		if v == 0 || v > 0x10ffff || (v >= 0xd800 && v <= 0xdfff) {
			return "�"
		}
		return string(rune(v))
	}
	d := html.UnescapeString(s)
	if d == s {
		return s
	}
	// html.UnescapeString also accepts legacy entities without a
	// semicolon as a prefix; require the whole reference to match.
	if strings.HasSuffix(d, ";") && !strings.HasSuffix(s[1:len(s)-1], ";") && len(d) > 1 {
		return s
	}
	return d
}

// unescapeString processes backslash escapes and entity references.
func unescapeString(s string) string {
	if strings.IndexByte(s, '\\') < 0 && strings.IndexByte(s, '&') < 0 {
		return s
	}
	return reEntityOrEsc.ReplaceAllStringFunc(s, func(m string) string {
		if m[0] == '\\' {
			return m[1:]
		}
		return decodeEntity(m)
	})
}

// normalizeLabel case-folds a link label and collapses its whitespace.
func normalizeLabel(s string) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\v' || r == '\f'
	}), " ")
	s = strings.ToLower(s)
	s = strings.ReplaceAll(s, "ß", "ss")
	return strings.ToUpper(s)
}

type delimiter struct {
	cc                byte
	numdelims         int
	origdelims        int
	node              *Node
	prev, next        *delimiter
	canOpen, canClose bool
	// pos orders the delimiters of one subject (a counter, increasing up
	// the stack); openers_bottom bounds are positions, as in cmark, so a
	// bound survives the removal of the delimiter it was taken from (#415).
	pos int
	// prevSame and nextSame link the delimiters of the same character, so
	// an opener search visits no other kind (#417).
	prevSame, nextSame *delimiter
}

// delimClass indexes inlineParser.lastDelim by delimiter character.
func delimClass(cc byte) int {
	switch cc {
	case '*':
		return 0
	case '_':
		return 1
	case '~':
		return 2
	case '\'':
		return 3
	}
	return 4 // '"'
}

type bracket struct {
	node         *Node
	prev         *bracket
	prevDelim    *delimiter
	index        int
	image        bool
	active       bool
	bracketAfter bool
	// swept is set once a link has closed above this opener: every "["
	// opener at or below it is then inactive, and stays so.
	swept bool
}

type inlineParser struct {
	bp      *blockParser
	opt     Options
	subject string
	pos     int
	delims  *delimiter
	// lastDelim is the top delimiter of each character (delimClass);
	// delimPos numbers the delimiters of the subject.
	lastDelim [5]*delimiter
	delimPos  int
	brackets  *bracket
	block     *Node
	base      int // subject offset 0 is block content offset base
	smap      []span
	// cellMap is smap in a table cell with "\\|" escapes, else nil:
	// parseString ends its runs at its spans (see runEnd).
	cellMap []span
	// backticks maps each backtick run length to the start of its last
	// run in the subject; backticksDone reports that it has been built.
	backticks     map[int]int
	backticksDone bool
	// noHTMLEnd records, per raw HTML construct (comment, processing
	// instruction, CDATA, declaration), that the rest of the subject has
	// no closer, so unclosed openers stay linear.
	noHTMLEnd [4]bool
}

func newInlineParser(bp *blockParser) *inlineParser {
	return &inlineParser{bp: bp, opt: bp.opt}
}

// srcOf maps a subject offset to a source offset.
func (p *inlineParser) srcOf(at int) int {
	if p.smap == nil {
		return 0
	}
	return mapOffset(p.smap, at+p.base)
}

func (p *inlineParser) processAll(doc *Node) {
	var targets []*Node
	doc.Walk(func(n *Node, entering bool) bool {
		if entering && (n.Kind == Paragraph || n.Kind == Heading || n.Kind == TableCell) {
			targets = append(targets, n)
		}
		return true
	})
	p.bp.recordLits = p.opt.TaskLists || p.opt.Autolinks
	for _, n := range targets {
		p.parse(n)
	}
	if p.opt.TaskLists {
		markTasks(doc, p.bp)
	}
	if p.opt.Autolinks {
		autolinkTree(doc, p.bp)
	}
	if p.bp.recordLits {
		// The maps are gone; do not leave indexes into them.
		doc.Walk(func(n *Node, entering bool) bool {
			n.textMap = 0
			return true
		})
	}
	p.bp.recordLits, p.bp.maps, p.bp.nmaps = false, nil, 0
}

func (p *inlineParser) parse(block *Node) {
	c := string(block.content)
	lead := len(c) - len(strings.TrimLeft(c, " \t\n\r\v\f"))
	p.subject = strings.TrimRight(c[lead:], " \t\n\r\v\f")
	p.base = lead
	p.smap = block.contentMap
	p.cellMap = nil
	if block.Kind == TableCell && len(p.smap) > 1 {
		p.cellMap = p.smap
	}
	p.pos = 0
	p.delims = nil
	p.lastDelim = [5]*delimiter{}
	p.brackets = nil
	p.block = block
	p.backticks = nil
	p.backticksDone = false
	p.noHTMLEnd = [4]bool{}
	bp := p.bp
	// The block's reserved node (blockCost) is the tail's: while parsing,
	// one node stays back so a cut always has room for it.
	bp.nodes--
	bp.reserve = 1
	if !block.literal {
		// One parseInline step makes at most maxStepNodes nodes outside
		// processEmphasis, which asks the budget itself.
		for bp.room(maxStepNodes) && p.parseInline(block) {
		}
	}
	bp.reserve = 0
	if p.pos < len(p.subject) {
		// The budget cut this block (or the block phase cut the
		// document here): the rest is plain text.
		bp.cut = true
		block.AppendChild(p.text(p.subject[p.pos:], p.pos, len(p.subject)))
	}
	block.content = nil
	block.contentMap = nil
	p.processEmphasis(nil)
	bp.mergeText(block)
}

// maxStepNodes is the most nodes one parseInline call makes, not counting
// emphasis nodes: an autolink's Link and Text.
const maxStepNodes = 2

// room reports whether k more nodes fit in the budget beside the reserve.
func (p *blockParser) room(k int) bool { return p.nodes+k+p.reserve <= p.maxNodes }

// take counts k new nodes if they fit in the budget beside the reserve.
func (p *blockParser) take(k int) bool {
	if !p.room(k) {
		return false
	}
	p.nodes += k
	return true
}

// mergeText joins adjacent Text nodes. When p.recordLits is set it
// records where each piece of a joined Literal came from.
func (p *blockParser) mergeText(n *Node) {
	for c := n.FirstChild; c != nil; c = c.Next {
		if c.Kind == Text {
			if c.Next == nil || c.Next.Kind != Text {
				continue
			}
			// The pieces go to one until a second, not joined to it,
			// needs segs, allocated then for the rest of the run.
			var one litSeg
			var segs []litSeg
			if p.recordLits {
				one = p.seg(c, 0)
			}
			var b strings.Builder
			b.WriteString(c.Literal)
			for c.Next != nil && c.Next.Kind == Text {
				nx := c.Next
				switch {
				case !p.recordLits:
				case segs != nil:
					segs = appendSeg(segs, p.seg(nx, b.Len()))
				default:
					if s := p.seg(nx, b.Len()); !joinSeg(&one, s) {
						k := 2
						for r := nx.Next; r != nil && r.Kind == Text; r = r.Next {
							k++
						}
						segs = append(make([]litSeg, 0, k), one, s)
					}
				}
				b.WriteString(nx.Literal)
				c.End = max(c.End, nx.End)
				nx.Unlink()
			}
			c.Literal = b.String()
			switch {
			case !p.recordLits || segs == nil && one.verbatim:
				// No map: litMapOf maps a Text of one verbatim piece.
			case segs == nil:
				p.addLitMap(c, []litSeg{one})
			default:
				p.addLitMap(c, segs)
			}
		} else if c.FirstChild != nil {
			p.mergeText(c)
		}
	}
}

func (p *inlineParser) peek() int {
	if p.pos < len(p.subject) {
		return int(p.subject[p.pos])
	}
	return -1
}

func (p *inlineParser) text(s string, start, end int) *Node {
	p.bp.nodes++
	return &Node{Kind: Text, Literal: s, Start: p.srcOf(start), End: p.srcOf(end), Line: p.block.Line}
}

func (p *inlineParser) node(k Kind, start, end int) *Node {
	p.bp.nodes++
	return &Node{Kind: k, Start: p.srcOf(start), End: p.srcOf(end), Line: p.block.Line}
}

func (p *inlineParser) parseInline(block *Node) bool {
	c := p.peek()
	if c == -1 {
		return false
	}
	res := false
	switch c {
	case '\n':
		res = p.parseNewline(block)
	case '\\':
		res = p.parseBackslash(block)
	case '`':
		res = p.parseBackticks(block)
	case '*', '_':
		res = p.handleDelim(byte(c), block)
	case '~':
		if p.opt.Strikethrough {
			res = p.handleDelim('~', block)
		}
	case '\'', '"':
		res = p.opt.Smart && p.handleDelim(byte(c), block)
	case '[':
		res = p.parseOpenBracket(block)
	case '!':
		res = p.parseBang(block)
	case ']':
		res = p.parseCloseBracket(block)
	case '<':
		res = p.parseAutolink(block) || p.parseHTMLTag(block)
	case '&':
		res = p.parseEntity(block)
	default:
		res = p.parseString(block)
	}
	if !res {
		_, size := utf8.DecodeRuneInString(p.subject[p.pos:])
		block.AppendChild(p.text(p.subject[p.pos:p.pos+size], p.pos, p.pos+size))
		p.pos += size
	}
	return true
}

func isSpecial(c byte, o Options) bool {
	switch c {
	case '\n', '`', '[', ']', '\\', '!', '<', '&', '*', '_':
		return true
	case '\'', '"':
		return o.Smart
	case '~':
		return o.Strikethrough
	case '.', '-':
		return o.Smart
	}
	return false
}

func (p *inlineParser) parseString(block *Node) bool {
	start := p.pos
	end := p.runEnd(start)
	for p.pos < end && !isSpecial(p.subject[p.pos], p.opt) {
		p.pos++
	}
	if p.pos == start {
		if p.opt.Smart {
			return p.parseSmartPunct(block)
		}
		return false
	}
	block.AppendChild(p.text(p.subject[start:p.pos], start, p.pos))
	return true
}

// runEnd returns where a run of plain text from subject offset start
// must end: the end of the subject, or in a table cell the next "|"
// that was "\\|" in the source, or the byte after it. The escaped "|"
// is then a Text of its own whose source is the two bytes "\\|", and
// the runs around it are verbatim, so the GFM autolinks and task
// lists find the source offsets of their bytes (radlib-go #223).
func (p *inlineParser) runEnd(start int) int {
	m := p.cellMap
	if m == nil {
		return len(p.subject)
	}
	at := start + p.base
	i := sort.Search(len(m), func(i int) bool { return m[i].at > at })
	if i == len(m) {
		return len(p.subject)
	}
	return min(m[i].at-p.base, len(p.subject))
}

func (p *inlineParser) parseSmartPunct(block *Node) bool {
	start := p.pos
	s := p.subject[p.pos:]
	if strings.HasPrefix(s, "...") {
		p.pos += 3
		block.AppendChild(p.text("…", start, p.pos))
		return true
	}
	if s[0] == '-' {
		n := 0
		for n < len(s) && s[n] == '-' {
			n++
		}
		p.pos += n
		var en, em int
		switch {
		case n%3 == 0:
			em = n / 3
		case n%2 == 0:
			en = n / 2
		case n%3 == 2:
			em = (n - 2) / 3
			en = 1
		default:
			em = (n - 4) / 3
			en = 2
		}
		if n == 1 {
			block.AppendChild(p.text("-", start, p.pos))
			return true
		}
		block.AppendChild(p.text(strings.Repeat("—", em)+strings.Repeat("–", en), start, p.pos))
		return true
	}
	if s[0] == '.' {
		p.pos++
		block.AppendChild(p.text(".", start, p.pos))
		return true
	}
	return false
}

func (p *inlineParser) parseNewline(block *Node) bool {
	start := p.pos
	p.pos++
	last := block.LastChild
	if last != nil && last.Kind == Text && strings.HasSuffix(last.Literal, " ") {
		hard := strings.HasSuffix(last.Literal, "  ")
		last.Literal = strings.TrimRight(last.Literal, " ")
		k := SoftBreak
		if hard {
			k = LineBreak
		}
		block.AppendChild(p.node(k, start, p.pos))
	} else {
		block.AppendChild(p.node(SoftBreak, start, p.pos))
	}
	for p.pos < len(p.subject) && p.subject[p.pos] == ' ' {
		p.pos++
	}
	return true
}

func (p *inlineParser) parseBackslash(block *Node) bool {
	start := p.pos
	p.pos++
	switch {
	case p.peek() == '\n':
		p.pos++
		block.AppendChild(p.node(LineBreak, start, p.pos))
	case p.pos < len(p.subject) && isEscapable(p.subject[p.pos]):
		block.AppendChild(p.text(p.subject[p.pos:p.pos+1], start, p.pos+1))
		p.pos++
	default:
		block.AppendChild(p.text("\\", start, p.pos))
	}
	return true
}

func (p *inlineParser) parseBackticks(block *Node) bool {
	start := p.pos
	for p.pos < len(p.subject) && p.subject[p.pos] == '`' {
		p.pos++
	}
	ticks := p.pos - start
	after := p.pos
	if !p.backticksDone {
		// One scan records where the last run of each length starts, so
		// an opener with no later run of its length fails in O(1).
		p.backticksDone = true
		p.backticks = map[int]int{}
		for i := after; i < len(p.subject); {
			j := strings.IndexByte(p.subject[i:], '`')
			if j < 0 {
				break
			}
			j += i
			k := j
			for k < len(p.subject) && p.subject[k] == '`' {
				k++
			}
			p.backticks[k-j] = j
			i = k
		}
	}
	if last, ok := p.backticks[ticks]; !ok || last < after {
		block.AppendChild(p.text(p.subject[start:after], start, after))
		return true
	}
	i := after
	for i < len(p.subject) {
		j := strings.IndexByte(p.subject[i:], '`')
		if j < 0 {
			break
		}
		j += i
		k := j
		for k < len(p.subject) && p.subject[k] == '`' {
			k++
		}
		if k-j == ticks {
			contents := strings.ReplaceAll(p.subject[after:j], "\n", " ")
			if len(contents) > 0 && strings.Trim(contents, " ") != "" && contents[0] == ' ' && contents[len(contents)-1] == ' ' {
				contents = contents[1 : len(contents)-1]
			}
			n := p.node(Code, start, k)
			n.Literal = contents
			block.AppendChild(n)
			p.pos = k
			return true
		}
		i = k
	}
	p.pos = after
	block.AppendChild(p.text(p.subject[start:after], start, after))
	return true
}

func isUnicodeSpace(r rune) bool {
	return r == '\t' || r == '\n' || r == '\f' || r == '\r' || unicode.Is(unicode.Zs, r)
}

func isPunct(r rune) bool {
	return unicode.IsPunct(r) || unicode.IsSymbol(r)
}

func (p *inlineParser) scanDelims(cc byte) (n int, canOpen, canClose bool) {
	start := p.pos
	if cc == '\'' || cc == '"' {
		n = 1
	} else {
		for p.pos+n < len(p.subject) && p.subject[p.pos+n] == cc {
			n++
		}
	}
	before := '\n'
	if start > 0 {
		before, _ = utf8.DecodeLastRuneInString(p.subject[:start])
	}
	after := '\n'
	if start+n < len(p.subject) {
		after, _ = utf8.DecodeRuneInString(p.subject[start+n:])
	}
	afterWS, afterP := isUnicodeSpace(after), isPunct(after)
	beforeWS, beforeP := isUnicodeSpace(before), isPunct(before)
	left := !afterWS && (!afterP || beforeWS || beforeP)
	right := !beforeWS && (!beforeP || afterWS || afterP)
	switch cc {
	case '_':
		canOpen = left && (!right || beforeP)
		canClose = right && (!left || afterP)
	case '\'', '"':
		canOpen = left && !right
		canClose = right
	default:
		canOpen, canClose = left, right
	}
	if cc == '~' && n > 2 {
		canOpen, canClose = false, false
	}
	return
}

func (p *inlineParser) handleDelim(cc byte, block *Node) bool {
	n, canOpen, canClose := p.scanDelims(cc)
	if n == 0 {
		return false
	}
	start := p.pos
	p.pos += n
	contents := p.subject[start:p.pos]
	switch cc {
	case '\'':
		contents = "’"
	case '"':
		contents = "“"
	}
	node := p.text(contents, start, p.pos)
	block.AppendChild(node)
	if canOpen || canClose {
		d := &delimiter{cc: cc, numdelims: n, origdelims: n, node: node, prev: p.delims, canOpen: canOpen, canClose: canClose, pos: p.delimPos}
		p.delimPos++
		if p.delims != nil {
			p.delims.next = d
		}
		p.delims = d
		k := delimClass(cc)
		if d.prevSame = p.lastDelim[k]; d.prevSame != nil {
			d.prevSame.nextSame = d
		}
		p.lastDelim[k] = d
	}
	return true
}

func (p *inlineParser) removeDelim(d *delimiter) {
	if d.prev != nil {
		d.prev.next = d.next
	}
	if d.next == nil {
		p.delims = d.prev
	} else {
		d.next.prev = d.prev
	}
	if d.prevSame != nil {
		d.prevSame.nextSame = d.nextSame
	}
	if d.nextSame == nil {
		p.lastDelim[delimClass(d.cc)] = d.prevSame
	} else {
		d.nextSame.prevSame = d.prevSame
	}
}

func (p *inlineParser) processEmphasis(bottom *delimiter) {
	// Openers are searched above bottom and, per closer kind, at or above
	// openersBottom: positions, as in cmark (#415).
	bottomPos := -1
	if bottom != nil {
		bottomPos = bottom.pos
	}
	var openersBottom [16]int
	for i := range openersBottom {
		openersBottom[i] = bottomPos + 1
	}
	if p.delims == bottom {
		// Nothing above bottom; without this the search below would walk
		// the whole stack, which is quadratic for input like "*[a](b)"*n.
		return
	}
	closer := p.delims
	for closer != nil && closer.prev != bottom {
		closer = closer.prev
	}
	for closer != nil {
		if !closer.canClose {
			closer = closer.next
			continue
		}
		cc := closer.cc
		var idx int
		switch cc {
		case '\'':
			idx = 0
		case '"':
			idx = 1
		case '_':
			idx = 2 + b2i(closer.canOpen)*3 + closer.origdelims%3
		case '*':
			idx = 8 + b2i(closer.canOpen)*3 + closer.origdelims%3
		case '~':
			idx = 14 + b2i(closer.numdelims == 2)
		}
		// Only openers of the closer's own character can match, so the
		// search follows that character's chain (#417).
		opener := closer.prevSame
		found := false
		for opener != nil && opener.pos > bottomPos && opener.pos >= openersBottom[idx] {
			oddMatch := (closer.canOpen || opener.canClose) && closer.origdelims%3 != 0 && (opener.origdelims+closer.origdelims)%3 == 0
			if cc == '~' {
				oddMatch = opener.numdelims != closer.numdelims
			}
			if opener.canOpen && !oddMatch {
				found = true
				break
			}
			opener = opener.prevSame
		}
		if found && (cc == '*' || cc == '_' || cc == '~') && !p.bp.take(1) {
			// No room for the emphasis node: the delimiters stay text.
			found = false
			p.bp.cut = true
		}
		oldCloser := closer
		switch cc {
		case '*', '_', '~':
			if !found {
				closer = closer.next
				break
			}
			use := 1
			if closer.numdelims >= 2 && opener.numdelims >= 2 {
				use = 2
			}
			if cc == '~' {
				use = closer.numdelims
			}
			oi, ci := opener.node, closer.node
			opener.numdelims -= use
			closer.numdelims -= use
			oi.Literal = oi.Literal[:len(oi.Literal)-use]
			ci.Literal = ci.Literal[:len(ci.Literal)-use]
			k := Emph
			if cc == '~' {
				k = Strikethrough
			} else if use == 2 {
				k = Strong
			}
			emph := &Node{Kind: k, Start: oi.End - use, End: ci.Start + use, Line: oi.Line}
			oi.End -= use
			ci.Start += use
			for tmp := oi.Next; tmp != nil && tmp != ci; {
				next := tmp.Next
				emph.AppendChild(tmp)
				tmp = next
			}
			oi.InsertAfter(emph)
			// Remove delimiters between opener and closer.
			for d := opener.next; d != closer; {
				next := d.next
				p.removeDelim(d) // each delimiter is removed once: linear overall
				d = next
			}
			if opener.numdelims == 0 {
				oi.Unlink()
				p.removeDelim(opener)
			}
			if closer.numdelims == 0 {
				ci.Unlink()
				next := closer.next
				p.removeDelim(closer)
				closer = next
			}
		case '\'':
			closer.node.Literal = "’"
			closer = closer.next
			if found {
				opener.node.Literal = "‘"
				// A matched pair is done: drop both, as cmark 0.30 does,
				// so later closers do not walk back over them (#394).
				p.removeDelim(opener)
				p.removeDelim(oldCloser)
			}
		case '"':
			closer.node.Literal = "”"
			closer = closer.next
			if found {
				opener.node.Literal = "“"
				// A matched pair is done: drop both, as cmark 0.30 does,
				// so later closers do not walk back over them (#394).
				p.removeDelim(opener)
				p.removeDelim(oldCloser)
			}
		}
		if !found {
			openersBottom[idx] = oldCloser.pos
			if !oldCloser.canOpen {
				p.removeDelim(oldCloser)
			}
		}
	}
	for p.delims != nil && p.delims != bottom {
		p.removeDelim(p.delims)
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (p *inlineParser) addBracket(n *Node, index int, image bool) {
	if p.brackets != nil {
		p.brackets.bracketAfter = true
	}
	p.brackets = &bracket{node: n, prev: p.brackets, prevDelim: p.delims, index: index, image: image, active: true}
}

// footnoteLabel returns the length of "[^label]" at pos, or 0.
func (p *inlineParser) footnoteLabel() int {
	s := p.subject[p.pos:]
	if !p.opt.Footnotes || len(s) < 4 || s[0] != '[' || s[1] != '^' {
		return 0
	}
	for i := 2; i < len(s) && i < 1000; i++ {
		switch s[i] {
		case ']':
			if i == 2 {
				return 0
			}
			return i + 1
		case '[', ' ', '\t', '\n', '\r':
			return 0
		}
	}
	return 0
}

func (p *inlineParser) parseOpenBracket(block *Node) bool {
	if n := p.footnoteLabel(); n > 0 {
		start := p.pos
		inner := p.subject[start+1 : start+n-1]
		p.pos += n
		if def := p.footnoteFor(inner); def != nil {
			p.bp.nodes++
			block.AppendChild(&Node{Kind: FootnoteReference, Label: def.Label, Start: p.srcOf(start), End: p.srcOf(p.pos), Line: block.Line})
		} else {
			block.AppendChild(p.text(p.subject[start:p.pos], start, p.pos))
		}
		return true
	}
	start := p.pos
	p.pos++
	n := p.text("[", start, p.pos)
	block.AppendChild(n)
	p.addBracket(n, p.pos, false)
	return true
}

func (p *inlineParser) parseBang(block *Node) bool {
	start := p.pos
	p.pos++
	if p.peek() == '[' && p.footnoteLabel() == 0 {
		p.pos++
		n := p.text("![", start, p.pos)
		block.AppendChild(n)
		p.addBracket(n, p.pos, true)
	} else {
		block.AppendChild(p.text("!", start, p.pos))
	}
	return true
}

func (p *inlineParser) spnl() {
	for p.pos < len(p.subject) && p.subject[p.pos] == ' ' {
		p.pos++
	}
	if p.pos < len(p.subject) && p.subject[p.pos] == '\n' {
		p.pos++
	}
	for p.pos < len(p.subject) && p.subject[p.pos] == ' ' {
		p.pos++
	}
}

// spnlWS skips spaces, tabs and at most one newline (link syntax allows
// any whitespace there).
func (p *inlineParser) spnlWS() {
	nl := false
	for p.pos < len(p.subject) {
		c := p.subject[p.pos]
		if c == ' ' || c == '\t' {
			p.pos++
		} else if c == '\n' && !nl {
			nl = true
			p.pos++
		} else {
			break
		}
	}
}

func isWhitespaceByte(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r'
}

func (p *inlineParser) parseLinkDestination() (string, bool) {
	if m := reDestBraces.FindString(p.subject[p.pos:]); m != "" {
		p.pos += len(m)
		return unescapeString(m[1 : len(m)-1]), true
	}
	if p.peek() == '<' {
		return "", false
	}
	start := p.pos
	parens := 0
	for p.pos < len(p.subject) {
		c := p.subject[p.pos]
		if c == '\\' && p.pos+1 < len(p.subject) && isEscapable(p.subject[p.pos+1]) {
			p.pos += 2
		} else if c == '(' {
			p.pos++
			parens++
			if parens > 32 {
				return "", false
			}
		} else if c == ')' {
			if parens < 1 {
				break
			}
			p.pos++
			parens--
		} else if isWhitespaceByte(c) || c < 0x20 || c == 0x7f {
			break
		} else {
			p.pos++
		}
	}
	if p.pos == start && p.peek() != ')' {
		return "", false
	}
	if parens != 0 {
		return "", false
	}
	return unescapeString(p.subject[start:p.pos]), true
}

func (p *inlineParser) parseLinkTitle() (string, bool) {
	m := reLinkTitle.FindString(p.subject[p.pos:])
	if m == "" {
		return "", false
	}
	p.pos += len(m)
	return unescapeString(m[1 : len(m)-1]), true
}

// parseLinkLabel returns the length of a link label at pos, or 0.
func (p *inlineParser) parseLinkLabel() int {
	s := p.subject[p.pos:]
	if len(s) == 0 || s[0] != '[' {
		return 0
	}
	for i := 1; i < len(s) && i <= 1001; i++ {
		switch s[i] {
		case '\\':
			if i+1 < len(s) {
				i++
			}
		case '[':
			return 0
		case ']':
			if i > 1000 {
				return 0
			}
			p.pos += i + 1
			return i + 1
		}
	}
	return 0
}

func (p *inlineParser) parseCloseBracket(block *Node) bool {
	p.pos++
	startpos := p.pos
	opener := p.brackets
	if opener == nil {
		block.AppendChild(p.text("]", startpos-1, startpos))
		return true
	}
	if !opener.active {
		block.AppendChild(p.text("]", startpos-1, startpos))
		p.brackets = opener.prev
		return true
	}
	image := opener.image
	var dest, title string
	matched := false
	savepos := p.pos
	if p.peek() == '(' {
		p.pos++
		p.spnlWS()
		var ok bool
		if dest, ok = p.parseLinkDestination(); ok {
			p.spnlWS()
			if p.pos > 0 && isWhitespaceByte(p.subject[p.pos-1]) {
				if t, ok := p.parseLinkTitle(); ok {
					title = t
				}
			}
			p.spnlWS()
			if p.peek() == ')' {
				p.pos++
				matched = true
			}
		}
		if !matched {
			p.pos = savepos
		}
	}
	var reflabel string
	if !matched {
		before := p.pos
		n := p.parseLinkLabel()
		if n > 2 {
			reflabel = p.subject[before : before+n]
		} else if !opener.bracketAfter {
			reflabel = p.subject[opener.index-1 : startpos]
		}
		if n == 0 {
			p.pos = savepos
		}
		if reflabel != "" {
			inner := reflabel[1 : len(reflabel)-1]
			if r, ok := p.bp.refs[normalizeLabel(inner)]; ok && !(p.opt.Footnotes && strings.HasPrefix(inner, "^") && p.footnoteFor(inner) != nil) {
				dest, title = r.dest, r.title
				matched = true
			}
		}
	}
	if matched {
		k := Link
		if image {
			k = Image
		}
		p.bp.nodes++
		n := &Node{Kind: k, Destination: dest, Title: title, Start: opener.node.Start, End: p.srcOf(p.pos), Line: opener.node.Line}
		for tmp := opener.node.Next; tmp != nil; {
			next := tmp.Next
			n.AppendChild(tmp)
			tmp = next
		}
		block.AppendChild(n)
		p.processEmphasis(opener.prevDelim)
		p.brackets = opener.prev
		opener.node.Unlink()
		if !image {
			// No links in links: every "[" still open becomes inactive.
			// The openers an earlier link went over are skipped, since
			// walking all of them for every link made unmatched "[" or
			// "![" followed by links quadratic (#422). cmark stops at
			// the first inactive "[", which does not help after "![".
			for o := p.brackets; o != nil && !o.swept; o = o.prev {
				o.swept = true
				if !o.image {
					o.active = false
				}
			}
		}
		return true
	}
	p.brackets = opener.prev
	p.pos = startpos
	block.AppendChild(p.text("]", startpos-1, startpos))
	return true
}

func (p *inlineParser) footnoteFor(inner string) *Node {
	label := inner[1:]
	if label == "" || strings.ContainsAny(label, " \t\n") {
		return nil
	}
	return p.bp.footnotes[normalizeLabel(label)]
}

func (p *inlineParser) parseAutolink(block *Node) bool {
	s := p.subject[p.pos:]
	start := p.pos
	if m := reEmailAuto.FindStringSubmatch(s); m != nil {
		p.pos += len(m[0])
		n := p.node(Link, start, p.pos)
		n.Destination = "mailto:" + m[1]
		n.AppendChild(p.text(m[1], start+1, p.pos-1))
		block.AppendChild(n)
		return true
	}
	if m := reAutolink.FindString(s); m != "" {
		p.pos += len(m)
		n := p.node(Link, start, p.pos)
		n.Destination = m[1 : len(m)-1]
		n.AppendChild(p.text(m[1:len(m)-1], start+1, p.pos-1))
		block.AppendChild(n)
		return true
	}
	return false
}

func (p *inlineParser) parseHTMLTag(block *Node) bool {
	m := p.scanHTMLTag(p.subject[p.pos:])
	if m == "" {
		return false
	}
	n := p.node(HTMLInline, p.pos, p.pos+len(m))
	n.Literal = m
	p.pos += len(m)
	block.AppendChild(n)
	return true
}

// scanHTMLTag returns the raw HTML construct at the start of s, or "".
// Comments, processing instructions, CDATA and declarations are scanned by
// hand: a regexp would search to the end of the subject at every "<".
func (p *inlineParser) scanHTMLTag(s string) string {
	if len(s) < 2 {
		return ""
	}
	closed := func(kind, from int, end string) string {
		if p.noHTMLEnd[kind] {
			return ""
		}
		i := strings.Index(s[from:], end)
		if i < 0 {
			p.noHTMLEnd[kind] = true
			return ""
		}
		return s[:from+i+len(end)]
	}
	switch {
	case strings.HasPrefix(s, "<!--"):
		if strings.HasPrefix(s, "<!-->") {
			return s[:5]
		}
		if strings.HasPrefix(s, "<!--->") {
			return s[:6]
		}
		return closed(0, 4, "-->")
	case s[1] == '?':
		return closed(1, 2, "?>")
	case strings.HasPrefix(s, "<![CDATA["):
		return closed(2, 9, "]]>")
	case s[1] == '!':
		if len(s) < 3 || !isASCIILetter(s[2]) {
			return ""
		}
		return closed(3, 3, ">")
	}
	return reHTMLTag.FindString(s)
}

func isASCIILetter(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

func (p *inlineParser) parseEntity(block *Node) bool {
	m := reEntity.FindString(p.subject[p.pos:])
	if m == "" {
		return false
	}
	d := decodeEntity(m)
	if d == m {
		return false
	}
	block.AppendChild(p.text(d, p.pos, p.pos+len(m)))
	p.pos += len(m)
	return true
}

// parseReference parses a link reference definition at the start of s
// and returns its length, or 0.
func (bp *blockParser) parseReference(s string) int {
	p := &inlineParser{bp: bp, opt: bp.opt, subject: s}
	n := p.parseLinkLabel()
	if n == 0 {
		return 0
	}
	raw := p.subject[:n]
	if p.peek() != ':' {
		return 0
	}
	p.pos++
	p.spnlWS()
	dest, ok := p.parseLinkDestination()
	if !ok {
		return 0
	}
	beforeTitle := p.pos
	p.spnlWS()
	title := ""
	hasTitle := false
	if p.pos != beforeTitle {
		title, hasTitle = p.parseLinkTitle()
	}
	if !hasTitle {
		p.pos = beforeTitle
	}
	atEnd := func() bool {
		i := p.pos
		for i < len(p.subject) && (p.subject[i] == ' ' || p.subject[i] == '\t') {
			i++
		}
		if i == len(p.subject) || p.subject[i] == '\n' {
			if i < len(p.subject) {
				i++
			}
			p.pos = i
			return true
		}
		return false
	}
	if !atEnd() {
		if !hasTitle {
			return 0
		}
		title, hasTitle = "", false
		p.pos = beforeTitle
		if !atEnd() {
			return 0
		}
	}
	inner := raw[1 : len(raw)-1]
	label := normalizeLabel(inner)
	if label == "" {
		return 0
	}
	if bp.opt.Footnotes && strings.HasPrefix(inner, "^") {
		// "[^x]: ..." lines are footnote definitions in GFM; never
		// references.
		return 0
	}
	if _, dup := bp.refs[label]; !dup {
		bp.refs[label] = linkRef{dest, title}
	}
	return p.pos
}

// markTasks turns "[ ] " and "[x] " at the start of a list item's first
// paragraph into task markers.
func markTasks(doc *Node, bp *blockParser) {
	doc.Walk(func(n *Node, entering bool) bool {
		if !entering || n.Kind != Item {
			return true
		}
		para := n.FirstChild
		if para == nil || para.Kind != Paragraph || para.FirstChild == nil || para.FirstChild.Kind != Text {
			return true
		}
		t := para.FirstChild
		s := t.Literal
		if len(s) < 3 || s[0] != '[' || s[2] != ']' || (s[1] != ' ' && s[1] != 'x' && s[1] != 'X') {
			return true
		}
		if len(s) > 3 && s[3] != ' ' && s[3] != '\t' {
			return true
		}
		if len(s) == 3 && t.Next != nil && t.Next.Kind != SoftBreak {
			return true
		}
		// The bracket must be written as such: "\\[x]" or "&#91;x]" is
		// text, as in cmark-gfm, which matches the source line.
		m := bp.litMapOf(t)
		if at := m.src(0, false); at >= len(bp.src) || bp.src[at] != '[' {
			return true
		}
		n.Task = true
		n.Checked = s[1] != ' '
		rest := strings.TrimLeft(s[3:], " \t")
		consumed := len(s) - len(rest)
		m.base += consumed
		t.Literal = rest
		t.Start = m.src(0, false)
		if rest == "" {
			t.Unlink()
		}
		return true
	})
}

var _ = bytes.Equal
