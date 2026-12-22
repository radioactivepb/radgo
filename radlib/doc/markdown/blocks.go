package markdown

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
)

const codeIndent = 4

// Options select syntax extensions and HTML rendering behaviour. The zero
// value is plain CommonMark; the GFM variable holds the GitHub Flavored
// Markdown set. A nil *Options means GFM.
type Options struct {
	Tables        bool // GFM pipe tables
	Strikethrough bool // ~one~ and ~~two~~ tildes
	Autolinks     bool // bare www., http(s)://, ftp:// and e-mail links
	TaskLists     bool // "- [ ] item" and "- [x] item"
	Footnotes     bool // [^label] references and [^label]: definitions
	TagFilter     bool // HTML: escape <script>, <style>, <iframe> and the other GFM disallowed tags
	Smart         bool // curly quotes, en and em dashes, ellipses
	SafeHTML      bool // HTML: drop raw HTML and javascript:/vbscript:/file:/data: links (data: images of common types stay)
	HardBreaks    bool // HTML: render soft line breaks as <br />

	// MaxPaddedCells bounds the empty cells Parse adds to pad short
	// table rows to their table's column count, summed over the whole
	// document. Zero means DefaultMaxPaddedCells; a negative value means
	// no limit. A row whose padding would go over the bound ends its
	// table and starts a paragraph instead, similar to cmark-gfm's
	// per-table limit (which is per table and overshoots by one row); cells
	// written in the source are not counted, so tables without short
	// rows are never affected. ParseErr reports an ended table.
	MaxPaddedCells int

	// MaxNodes bounds the nodes Parse creates for one document, counting
	// nodes it later merges or discards, so the returned tree never holds
	// more. Zero means DefaultMaxNodes; a negative value means no limit; a
	// positive value below 3 counts as 3 (a document, a paragraph and a
	// text).
	//
	// When a new block would go over the bound, Parse closes every open
	// block and keeps the rest of the source, from where that block
	// starts, as one plain Text in a Paragraph at the end of the document;
	// link reference and footnote definitions in that text are not seen.
	// When inline parsing reaches the bound, the rest of that block's
	// inline content is one plain Text, emphasis not yet matched stays
	// literal, and later blocks get one plain Text each. GFM extended
	// autolinks are found in document order while the bound allows. The
	// result depends only on the source and the options. ParseErr reports
	// a cut.
	MaxNodes int

	// MaxMarkdownBytes bounds the Markdown RenderMarkdown writes, in
	// bytes; past it RenderMarkdown returns an error wrapping ErrTooLarge
	// and writes nothing. Zero means DefaultMaxMarkdownBytes; a negative
	// value means no limit. Parse and RenderHTML do not use it.
	//
	// Experimental: new in 0.3.
	MaxMarkdownBytes int
}

// DefaultMaxMarkdownBytes is the default for Options.MaxMarkdownBytes:
// 32 MiB. The Markdown of a tree can be far longer than the source it was
// parsed from: a line inside n block quotes gets n markers though the
// source may leave them out, and every reference link is written with the
// whole destination of its definition. Without a bound 32 KB of source
// makes 134 MB.
//
// Experimental: new in 0.3.
const DefaultMaxMarkdownBytes = 32 << 20

// DefaultMaxNodes is the default for Options.MaxNodes: 524,288 nodes.
// Real documents stay far below it: measured with GFM, the CommonMark and
// GFM specs make about 8,000 nodes, a 436 KB list of links (awesome-go's
// README) 23,000 and Node.js's 893 KB CHANGELOG.md 79,000, the densest
// seen at about 90 nodes per KB. Hostile input can make one node per
// byte; at the bound Parse allocates about 180-230 MB on 64-bit systems
// and 100-125 MB on 32-bit ones (2 MB inputs; costs linear in the input
// come on top). Lower it for untrusted input in memory-constrained
// programs.
const DefaultMaxNodes = 1 << 19

// DefaultMaxPaddedCells is the default for Options.MaxPaddedCells. Without
// a bound a 12 KB table of 2000 columns and 2000 one-cell rows would
// grow into 4 million cell nodes; 65536 padded cells cost about 28 MB at
// most and are far more than real documents use.
const DefaultMaxPaddedCells = 1 << 16

// CommonMark is plain CommonMark 0.31.2 with no extensions.
var CommonMark = Options{}

// GFM is GitHub Flavored Markdown: CommonMark plus tables,
// strikethrough, extended autolinks, task lists, footnotes and the tag
// filter.
var GFM = Options{Tables: true, Strikethrough: true, Autolinks: true, TaskLists: true, Footnotes: true, TagFilter: true}

type blockParser struct {
	opt                Options
	src                []byte
	doc                *Node
	tip                *Node
	oldtip             *Node
	line               []byte
	lineNum            int
	lineStart          int
	offset             int
	column             int
	nextNonspace       int
	nextNonspaceColumn int
	indent             int
	indented           bool
	blank              bool
	partialTab         bool
	allClosed          bool
	lastMatched        *Node
	lastLineLen        int
	refs               map[string]linkRef
	footnotes          map[string]*Node
	tableStarted       bool
	padded, maxPadded  int // empty table cells added so far, and the bound
	nodes, maxNodes    int // nodes created or reserved so far, and the bound
	// reserve is the number of nodes kept back for the plain-text tail
	// of a cut: 2 (Paragraph and Text) while parsing blocks, 1 (Text)
	// while parsing a block's inlines.
	reserve int
	cutAt   int // source offset of the block that met the budget
	// cut reports that the node budget changed the tree, padCut that
	// MaxPaddedCells ended a table (see ParseErr).
	cut, padCut bool
	// notBreak remembers, per marker ('*', '-', '_'), the offset in the
	// current line of a byte that rules out a thematic break of that
	// marker starting anywhere before it (0 means none found yet). It
	// keeps "* * * ... a", which asks the question once per nesting
	// level, linear in the line.
	notBreak     [3]int
	notBreakLine int
	// unlinks counts paragraphs removed for holding only link reference
	// definitions; see incorporateLine.
	unlinks int32 // wraps after 2^32 removals; see Node.blankRun
	// segs and maps map the Literals of Text nodes back to the source
	// (see textmap.go) during the inline phase, when task lists or
	// autolinks may split Texts later; recordLits says to keep them.
	maps       [][]litMap // chunks of litChunk
	nmaps      int
	oneMap     litMap
	oneSeg     [1]litSeg
	recordLits bool
}

// thematicBreak reports whether the line from nextNonspace on is a
// thematic break: three or more of one of '*', '-', '_', with nothing
// else but spaces and tabs.
func (p *blockParser) thematicBreak() bool {
	if p.nextNonspace >= len(p.line) {
		return false
	}
	c := p.line[p.nextNonspace]
	var k int
	switch c {
	case '*':
		k = 0
	case '-':
		k = 1
	case '_':
		k = 2
	default:
		return false
	}
	if p.notBreakLine != p.lineNum {
		p.notBreakLine, p.notBreak = p.lineNum, [3]int{}
	}
	if p.notBreak[k] > p.nextNonspace {
		return false
	}
	n := 0
	for i := p.nextNonspace; i < len(p.line); i++ {
		switch p.line[i] {
		case c:
			n++
		case ' ', '\t':
		default:
			p.notBreak[k] = i
			return false
		}
	}
	return n >= 3
}

type linkRef struct {
	dest, title string
}

// Parse parses Markdown source into a document tree. opt selects the
// extensions; nil means GFM. A document that needs more than
// Options.MaxNodes nodes is cut as Options.MaxNodes describes. Use
// ParseErr to learn whether that happened.
func Parse(src []byte, opt *Options) *Node {
	doc, _ := parse(src, opt)
	return doc
}

// ErrTooLarge is wrapped by the error ParseErr returns when a document
// reached Options.MaxNodes or Options.MaxPaddedCells, and by the error
// of FromHTML and FromHTMLNode for input or output over
// FromHTMLOptions.MaxBytes and of RenderMarkdown for output over
// Options.MaxMarkdownBytes.
var ErrTooLarge = errors.New("markdown: document too large")

// ParseErr is Parse with an error. It returns the same tree as Parse,
// never nil, and an error wrapping ErrTooLarge when the document reached
// a limit: Options.MaxNodes stopped the parser making a block, an inline,
// an emphasis or a GFM autolink, or Options.MaxPaddedCells ended a table
// early. The tree then usually differs from a parse without limits (the
// rest is plain text, as the options describe), though it can come out
// the same when what was left was plain text anyway. A nil error means
// no limit changed the tree; Markdown has no syntax errors. The tree is
// safe to render either way, so a viewer can show it with a notice and a
// converter can refuse the document.
func ParseErr(src []byte, opt *Options) (*Node, error) {
	doc, p := parse(src, opt)
	switch {
	case p.cut:
		return doc, fmt.Errorf("%w: more than %d nodes (Options.MaxNodes)", ErrTooLarge, p.maxNodes)
	case p.padCut:
		return doc, fmt.Errorf("%w: more than %d padded table cells (Options.MaxPaddedCells)", ErrTooLarge, p.maxPadded)
	}
	return doc, nil
}

// errCut is the panic value that stops block parsing at the node budget.
type errCut struct{}

// parse is Parse; it also returns the parser so tests can check the node
// count.
func parse(src []byte, opt *Options) (*Node, *blockParser) {
	o := GFM
	if opt != nil {
		o = *opt
	}
	// NUL is replaced by U+FFFD (spec 2.3). Do it once up front and map
	// node offsets back to the caller's source afterwards.
	var nuls []int // offsets of the replacements in the replaced text
	if bytes.IndexByte(src, 0) >= 0 {
		out := make([]byte, 0, len(src)+16)
		for _, c := range src {
			if c == 0 {
				nuls = append(nuls, len(out))
				out = append(out, "\ufffd"...)
			} else {
				out = append(out, c)
			}
		}
		src = out
	}
	p := &blockParser{opt: o, src: src, refs: map[string]linkRef{}, footnotes: map[string]*Node{}}
	switch {
	case o.MaxPaddedCells < 0:
		p.maxPadded = math.MaxInt
	case o.MaxPaddedCells == 0:
		p.maxPadded = DefaultMaxPaddedCells
	default:
		p.maxPadded = o.MaxPaddedCells
	}
	switch {
	case o.MaxNodes < 0:
		p.maxNodes = math.MaxInt
	case o.MaxNodes == 0:
		p.maxNodes = DefaultMaxNodes
	default:
		p.maxNodes = max(o.MaxNodes, 3)
	}
	p.doc = &Node{Kind: Document, open: true, Line: 1}
	p.nodes = 1
	p.reserve = 2
	p.tip = p.doc
	p.lastMatched = p.doc
	if !p.parseBlocks() {
		p.cutBlocks()
	}
	for p.tip != nil {
		p.finalize(p.tip, p.lineNum)
	}
	p.doc.End = len(src)
	p.reserve = 0
	ip := newInlineParser(p)
	ip.processAll(p.doc)
	if o.Footnotes {
		p.collectFootnotes()
	}
	if nuls != nil {
		unmapNULs(p.doc, nuls)
	}
	return p.doc, p
}

// parseBlocks runs the block phase over every line. It reports false if
// the node budget stopped it (p.cutAt is then where).
func (p *blockParser) parseBlocks() (ok bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, isCut := r.(errCut); !isCut {
				panic(r)
			}
			ok = false
		}
	}()
	src := p.src
	pos := 0
	for pos < len(src) {
		end := pos
		for end < len(src) && src[end] != '\n' && src[end] != '\r' {
			end++
		}
		next := end
		if next < len(src) {
			if src[next] == '\r' && next+1 < len(src) && src[next+1] == '\n' {
				next += 2
			} else {
				next++
			}
		}
		p.lineStart = pos
		p.incorporateLine(src[pos:end])
		pos = next
	}
	return true
}

// spend counts k new block nodes, or stops block parsing (see
// parseBlocks) with the cut at source offset at if they would take the
// document over its node budget. It is called before the parser changes
// anything for the new nodes.
func (p *blockParser) spend(k, at int) {
	p.check(k, at)
	p.nodes += k
}

// check stops block parsing at source offset at, as spend does, unless k
// more nodes fit in the budget.
func (p *blockParser) check(k, at int) {
	if p.nodes+k+p.reserve > p.maxNodes {
		p.cutAt = at
		p.cut = true
		panic(errCut{})
	}
}

// cutBlocks ends the block phase at source offset cut: it closes every
// open block, ending none after cut, and puts the rest of the source in
// a Paragraph that inline parsing keeps as one plain Text.
func (p *blockParser) cutBlocks() {
	cut := p.cutAt
	for n := p.tip; n != nil; n = n.Parent {
		n.End = min(n.End, cut)
	}
	for p.tip != nil {
		p.finalize(p.tip, p.lineNum)
	}
	rest := bytes.TrimRight(p.src[cut:], " \t\n\r")
	if len(rest) == 0 {
		return
	}
	// The budget kept these two nodes back (reserve).
	p.nodes += 2
	para := &Node{Kind: Paragraph, Start: cut, End: cut + len(rest), Line: p.lineNum, literal: true}
	para.content = rest
	para.contentMap = []span{{0, cut}}
	p.doc.AppendChild(para)
}

// unmapNULs converts node offsets in the NUL-replaced text back to offsets
// in the original source, where each 3-byte U+FFFD was one byte.
func unmapNULs(doc *Node, nuls []int) {
	conv := func(off int) int {
		i := sort.SearchInts(nuls, off) // replacements starting before off
		if i < len(nuls) && nuls[i] == off {
			return off - 2*i
		}
		if i > 0 && off < nuls[i-1]+3 {
			return nuls[i-1] - 2*(i-1) // inside a replacement
		}
		return off - 2*i
	}
	doc.Walk(func(n *Node, entering bool) bool {
		if entering {
			n.Start, n.End = conv(n.Start), conv(n.End)
		}
		return true
	})
}

func (p *blockParser) srcPos() int { return p.lineStart + p.offset }

func (p *blockParser) addLine() {
	t := p.tip
	if p.partialTab {
		p.offset++
		n := 4 - p.column%4
		t.contentMap = append(t.contentMap, span{len(t.content), p.lineStart + p.offset})
		t.content = append(t.content, strings.Repeat(" ", n)...)
	}
	t.contentMap = append(t.contentMap, span{len(t.content), p.lineStart + p.offset})
	if p.offset < len(p.line) {
		t.content = append(t.content, p.line[p.offset:]...)
	}
	t.content = append(t.content, '\n')
	t.End = p.lineStart + len(p.line)
}

func (p *blockParser) canContain(parent, child Kind) bool {
	switch parent {
	case Document, BlockQuote, Item, FootnoteDefinition:
		return child != Item
	case List:
		return child == Item
	}
	return false
}

// blockCost is the node budget a new block of kind k takes: blocks that
// hold inlines also reserve one node for their first inline, so a cut in
// the inline phase always has room for its plain-text tail.
func blockCost(k Kind) int {
	if k == Paragraph || k == Heading || k == TableCell {
		return 2
	}
	return 1
}

func acceptsLines(k Kind) bool {
	return k == Paragraph || k == CodeBlock || k == HTMLBlock || k == Table
}

func (p *blockParser) addChild(k Kind, offset int) *Node {
	p.spend(blockCost(k), p.lineStart+offset)
	for !p.canContain(p.tip.Kind, k) {
		p.finalize(p.tip, p.lineNum-1)
	}
	n := &Node{Kind: k, open: true, Start: p.lineStart + offset, End: p.lineStart + len(p.line), Line: p.lineNum}
	p.tip.AppendChild(n)
	p.tip = n
	return n
}

func (p *blockParser) closeUnmatched() {
	if p.allClosed {
		return
	}
	for p.oldtip != p.lastMatched {
		parent := p.oldtip.Parent
		p.finalize(p.oldtip, p.lineNum-1)
		p.oldtip = parent
	}
	p.allClosed = true
}

func (p *blockParser) advanceOffset(count int, columns bool) {
	for count > 0 && p.offset < len(p.line) {
		if p.line[p.offset] == '\t' {
			toTab := 4 - p.column%4
			if columns {
				p.partialTab = toTab > count
				adv := min(toTab, count)
				p.column += adv
				if !p.partialTab {
					p.offset++
				}
				count -= adv
			} else {
				p.partialTab = false
				p.column += toTab
				p.offset++
				count--
			}
		} else {
			p.partialTab = false
			p.offset++
			p.column++
			count--
		}
	}
}

func (p *blockParser) advanceNextNonspace() {
	p.offset = p.nextNonspace
	p.column = p.nextNonspaceColumn
	p.partialTab = false
}

func (p *blockParser) findNextNonspace() {
	// Everything from offset to a nextNonspace found earlier on this line
	// is space, so while offset has not reached it the answer is the
	// same (as cmark caches first_nonspace): rescanning for every open
	// container made deeply nested input cubic.
	if p.nextNonspace > p.offset {
		p.indent = p.nextNonspaceColumn - p.column
		p.indented = p.indent >= codeIndent
		return
	}
	i, cols := p.offset, p.column
	for i < len(p.line) {
		c := p.line[i]
		if c == ' ' {
			i++
			cols++
		} else if c == '\t' {
			i++
			cols += 4 - cols%4
		} else {
			break
		}
	}
	p.blank = i >= len(p.line)
	p.nextNonspace = i
	p.nextNonspaceColumn = cols
	p.indent = cols - p.column
	p.indented = p.indent >= codeIndent
}

func (p *blockParser) peek(i int) byte {
	if i < len(p.line) {
		return p.line[i]
	}
	return 0
}

func isSpaceOrTab(c byte) bool { return c == ' ' || c == '\t' }

// continueBlock is the per-kind continuation check: 0 matched, 1 not
// matched, 2 line consumed.
func (p *blockParser) continueBlock(n *Node) int {
	switch n.Kind {
	case BlockQuote:
		if !p.indented && p.peek(p.nextNonspace) == '>' {
			p.advanceNextNonspace()
			p.advanceOffset(1, false)
			if isSpaceOrTab(p.peek(p.offset)) {
				p.advanceOffset(1, true)
			}
			return 0
		}
		return 1
	case Item:
		if p.blank {
			if n.FirstChild == nil {
				return 1
			}
			p.advanceNextNonspace()
		} else if p.indent >= n.List.markerOff+n.List.padding {
			p.advanceOffset(n.List.markerOff+n.List.padding, true)
		} else {
			return 1
		}
		return 0
	case FootnoteDefinition:
		if p.blank {
			p.advanceNextNonspace()
			return 0
		}
		if p.indent >= 4 {
			p.advanceOffset(4, true)
			return 0
		}
		return 1
	case Heading, ThematicBreak:
		return 1
	case CodeBlock:
		if n.Fenced {
			rest := p.line[min(p.nextNonspace, len(p.line)):]
			if p.indent <= 3 && len(rest) > 0 && rest[0] == n.fenceChar {
				k := 0
				for k < len(rest) && rest[k] == n.fenceChar {
					k++
				}
				if k >= n.fenceLength && len(bytes.Trim(rest[k:], " \t")) == 0 {
					p.lastLineLen = len(p.line)
					n.End = p.lineStart + len(p.line)
					p.finalize(n, p.lineNum)
					return 2
				}
			}
			for i := n.fenceOffset; i > 0 && isSpaceOrTab(p.peek(p.offset)); i-- {
				p.advanceOffset(1, true)
			}
			return 0
		}
		if p.indent >= codeIndent {
			p.advanceOffset(codeIndent, true)
		} else if p.blank {
			p.advanceNextNonspace()
		} else {
			return 1
		}
		return 0
	case HTMLBlock:
		if p.blank && (n.htmlBlockType == 6 || n.htmlBlockType == 7) {
			return 1
		}
		return 0
	case Paragraph, Table:
		if p.blank {
			return 1
		}
		return 0
	}
	return 0
}

func (p *blockParser) incorporateLine(ln []byte) {
	container := p.doc
	p.oldtip = p.tip
	p.offset, p.column = 0, 0
	p.nextNonspace = -1 // not yet found on this line
	p.blank, p.partialTab = false, false
	p.lineNum++
	p.line = ln
	p.tableStarted = false
	allMatched := true
	for container.LastChild != nil && container.LastChild.open {
		container = container.LastChild
		p.findNextNonspace()
		if k := container.Kind; k == List || k == FootnoteDefinition {
			// A blank line continues every open list item and footnote
			// definition, so walking them all for each of many blank
			// lines was quadratic in nesting depth (radlib-go #210). As
			// in cmark, a blank line that follows another one reaching
			// this list (or footnote definition), with nothing left on
			// it to consume, changes nothing below it that the first
			// did not, except for a line added to an open code or HTML
			// block, so the rest of the line is skipped. A paragraph of
			// link reference definitions removed meanwhile can leave a
			// list item empty, which a blank line then closes, so such a
			// removal (p.unlinks) makes the next blank line take the
			// whole walk.
			if p.blank {
				if container.blankRun == p.unlinks+1 && p.indent == 0 {
					if t := p.tip.Kind; t == CodeBlock || t == HTMLBlock {
						p.addLine()
					}
					p.lastLineLen = len(ln)
					return
				}
				container.blankRun = p.unlinks + 1
			} else {
				container.blankRun = 0
			}
		}
		switch p.continueBlock(container) {
		case 1:
			allMatched = false
		case 2:
			p.lastLineLen = len(ln)
			return
		}
		if !allMatched {
			container = container.Parent
			break
		}
	}
	p.allClosed = container == p.oldtip
	p.lastMatched = container
	matchedLeaf := container.Kind != Paragraph && container.Kind != Table && acceptsLines(container.Kind)
	for !matchedLeaf {
		p.findNextNonspace()
		if !p.indented && !maybeSpecial(p.peek(p.nextNonspace), p.opt) {
			p.advanceNextNonspace()
			break
		}
		res := p.tryStarts(container)
		if res == 0 {
			p.advanceNextNonspace()
			break
		}
		container = p.tip
		if res == 2 {
			matchedLeaf = true
		}
	}
	if !p.allClosed && !p.blank && p.tip.Kind == Paragraph {
		p.addLine() // lazy continuation
	} else {
		p.closeUnmatched()
		if p.blank && container.LastChild != nil {
			container.LastChild.lastLineBlank = true
		}
		t := container.Kind
		lastLineBlank := p.blank && t != BlockQuote && t != Heading && t != ThematicBreak &&
			!(t == CodeBlock && container.Fenced) &&
			!(t == Item && container.FirstChild == nil && container.Line == p.lineNum)
		container.lastLineBlank = lastLineBlank
		for c := container; c.Parent != nil; c = c.Parent {
			c.Parent.lastLineBlank = false
		}
		switch {
		case acceptsLines(t) && t != Table:
			p.addLine()
			if t == HTMLBlock && container.htmlBlockType >= 1 && container.htmlBlockType <= 5 &&
				htmlBlockClose[container.htmlBlockType].Match(p.line[min(p.offset, len(p.line)):]) {
				p.lastLineLen = len(ln)
				p.finalize(container, p.lineNum)
			}
		case t == Table:
			if !p.tableStarted {
				p.addTableRow(container)
			}
		case p.offset < len(ln) && !p.blank:
			p.addChild(Paragraph, p.offset)
			p.advanceNextNonspace()
			p.addLine()
		}
	}
	p.lastLineLen = len(ln)
}

func maybeSpecial(c byte, o Options) bool {
	switch c {
	case '#', '`', '~', '*', '+', '_', '=', '<', '>', '-':
		return true
	case '|', ':':
		return o.Tables
	case '[':
		return o.Footnotes
	}
	return c >= '0' && c <= '9' || o.Tables
}

func (p *blockParser) finalize(b *Node, line int) {
	above := b.Parent
	b.open = false
	switch b.Kind {
	case List:
		b.List.Tight = true
		for item := b.FirstChild; item != nil; item = item.Next {
			if item.lastLineBlank && item.Next != nil {
				b.List.Tight = false
				break
			}
			for sub := item.FirstChild; sub != nil; sub = sub.Next {
				if (item.Next != nil || sub.Next != nil) && endsWithBlankLine(sub) {
					b.List.Tight = false
					break
				}
			}
			if !b.List.Tight {
				break
			}
		}
		if b.LastChild != nil {
			b.End = max(b.End, b.LastChild.End)
		}
	case Item, BlockQuote, FootnoteDefinition:
		if b.LastChild != nil {
			b.End = max(b.End, b.LastChild.End)
		}
	case CodeBlock:
		if b.Fenced {
			c := b.content
			nl := bytes.IndexByte(c, '\n')
			first := c
			rest := []byte(nil)
			if nl >= 0 {
				first, rest = c[:nl], c[nl+1:]
			}
			b.Info = unescapeString(strings.TrimSpace(string(first)))
			b.Literal = string(rest)
		} else {
			lines := strings.Split(string(b.content), "\n")
			for len(lines) > 0 && strings.Trim(lines[len(lines)-1], " \t") == "" {
				lines = lines[:len(lines)-1]
			}
			b.Literal = strings.Join(lines, "\n") + "\n"
		}
		b.content = nil
	case HTMLBlock:
		b.Literal = strings.TrimSuffix(string(b.content), "\n")
		b.content = nil
	case Paragraph:
		hasRefs := p.stripReferences(b)
		if hasRefs && isBlank(b.content) {
			b.Unlink()
			p.unlinks++
		}
	}
	p.tip = above
}

// stripReferences parses link reference definitions at the start of a
// paragraph's content, removes them, and reports whether there were any.
func (p *blockParser) stripReferences(b *Node) bool {
	if len(b.content) == 0 || b.content[0] != '[' {
		return false
	}
	// One conversion for the whole run of definitions: a copy per
	// definition is quadratic in a paragraph made of thousands.
	content := string(b.content)
	off := 0
	for off < len(content) && content[off] == '[' {
		n := p.parseReference(content[off:])
		if n == 0 {
			break
		}
		off += n
	}
	if off == 0 {
		return false
	}
	b.content = b.content[off:]
	b.contentMap = shiftMap(b.contentMap, off)
	return true
}

func shiftMap(m []span, n int) []span {
	out := m[:0:0]
	for i, s := range m {
		end := math.MaxInt
		if i+1 < len(m) {
			end = m[i+1].at
		}
		if end <= n {
			continue
		}
		if s.at < n {
			out = append(out, span{0, s.src + n - s.at})
		} else {
			out = append(out, span{s.at - n, s.src})
		}
	}
	return out
}

func endsWithBlankLine(n *Node) bool {
	for n != nil {
		if n.lastLineChecked {
			return false
		}
		n.lastLineChecked = true
		if n.lastLineBlank {
			return true
		}
		if n.Kind == List || n.Kind == Item {
			n = n.LastChild
		} else {
			break
		}
	}
	return false
}

func isBlank(b []byte) bool {
	for _, c := range b {
		if c != ' ' && c != '\t' && c != '\n' && c != '\r' && c != '\v' && c != '\f' {
			return false
		}
	}
	return true
}

var (
	htmlBlockOpen = []*regexp.Regexp{
		nil,
		regexp.MustCompile(`(?i)^<(?:script|pre|textarea|style)(?:[ \t\n\v\f\r]|>|$)`),
		regexp.MustCompile(`^<!--`),
		regexp.MustCompile(`^<[?]`),
		regexp.MustCompile(`^<![A-Za-z]`),
		regexp.MustCompile(`^<!\[CDATA\[`),
		regexp.MustCompile(`(?i)^</?(?:address|article|aside|base|basefont|blockquote|body|caption|center|col|colgroup|dd|details|dialog|dir|div|dl|dt|fieldset|figcaption|figure|footer|form|frame|frameset|h[123456]|head|header|hr|html|iframe|legend|li|link|main|menu|menuitem|nav|noframes|ol|optgroup|option|p|param|search|section|summary|table|tbody|td|tfoot|th|thead|title|tr|track|ul)(?:[ \t\n\v\f\r]|/?>|$)`),
		regexp.MustCompile(`(?i)^(?:` + openTag + `|` + closeTag + `)[ \t\n\v\f\r]*$`),
	}
	htmlBlockClose = []*regexp.Regexp{
		nil,
		regexp.MustCompile(`(?i)</(?:script|pre|textarea|style)>`),
		regexp.MustCompile(`-->`),
		regexp.MustCompile(`\?>`),
		regexp.MustCompile(`>`),
		regexp.MustCompile(`\]\]>`),
	}
	reSetextLine = regexp.MustCompile(`^(?:=+|-+)[ \t]*$`)
	reATXMarker  = regexp.MustCompile(`^#{1,6}(?:[ \t]+|$)`)
)

// tryStarts tries each block start: 0 none, 1 container, 2 leaf.
func (p *blockParser) tryStarts(container *Node) int {
	rest := p.line[min(p.nextNonspace, len(p.line)):]
	// Block quote.
	if !p.indented && p.peek(p.nextNonspace) == '>' {
		p.advanceNextNonspace()
		p.advanceOffset(1, false)
		if isSpaceOrTab(p.peek(p.offset)) {
			p.advanceOffset(1, true)
		}
		p.closeUnmatched()
		p.addChild(BlockQuote, p.nextNonspace)
		return 1
	}
	// ATX heading.
	if !p.indented {
		if m := reATXMarker.Find(rest); m != nil {
			p.advanceNextNonspace()
			p.advanceOffset(len(m), false)
			p.closeUnmatched()
			h := p.addChild(Heading, p.nextNonspace)
			h.Level = len(bytes.TrimRight(m, " \t"))
			content := p.line[p.offset:]
			// Strip a closing sequence of #s.
			c := bytes.TrimRight(content, " \t")
			k := len(c)
			for k > 0 && c[k-1] == '#' {
				k--
			}
			if k == 0 {
				c = c[:0]
			} else if k < len(c) && (c[k-1] == ' ' || c[k-1] == '\t') {
				c = bytes.TrimRight(c[:k], " \t")
			}
			h.contentMap = []span{{0, p.lineStart + p.offset}}
			h.content = append([]byte(nil), c...)
			p.advanceOffset(len(p.line)-p.offset, false)
			return 2
		}
	}
	// Fenced code.
	if !p.indented && len(rest) >= 3 && (rest[0] == '`' || rest[0] == '~') {
		fc := rest[0]
		k := 0
		for k < len(rest) && rest[k] == fc {
			k++
		}
		if k >= 3 && (fc == '~' || bytes.IndexByte(rest[k:], '`') < 0) {
			p.closeUnmatched()
			c := p.addChild(CodeBlock, p.nextNonspace)
			c.Fenced = true
			c.fenceLength = k
			c.fenceChar = fc
			c.fenceOffset = p.indent
			p.advanceNextNonspace()
			p.advanceOffset(k, false)
			return 2
		}
	}
	// HTML block.
	if !p.indented && p.peek(p.nextNonspace) == '<' {
		for t := 1; t <= 7; t++ {
			if htmlBlockOpen[t].Match(rest) && (t < 7 || (container.Kind != Paragraph && !(!p.allClosed && !p.blank && p.tip.Kind == Paragraph))) {
				p.closeUnmatched()
				b := p.addChild(HTMLBlock, p.offset)
				b.htmlBlockType = t
				return 2
			}
		}
	}
	// GFM table: the line is a delimiter row under a paragraph's last line.
	if p.opt.Tables && !p.indented && container.Kind == Paragraph {
		if p.tryTable(container, rest) {
			return 2
		}
	}
	// Setext heading.
	if !p.indented && container.Kind == Paragraph && reSetextLine.Match(rest) {
		p.closeUnmatched()
		p.stripReferences(container)
		if len(container.content) > 0 {
			p.spend(blockCost(Heading), p.lineStart+p.nextNonspace)
			h := &Node{Kind: Heading, open: true, Setext: true, Start: container.Start, Line: container.Line}
			if rest[0] == '=' {
				h.Level = 1
			} else {
				h.Level = 2
			}
			h.content, h.contentMap = container.content, container.contentMap
			h.End = p.lineStart + len(p.line)
			container.InsertAfter(h)
			container.Unlink()
			p.tip = h
			p.advanceOffset(len(p.line)-p.offset, false)
			return 2
		}
		return 0
	}
	// Thematic break.
	if !p.indented && p.thematicBreak() {
		p.closeUnmatched()
		p.addChild(ThematicBreak, p.nextNonspace)
		p.advanceOffset(len(p.line)-p.offset, false)
		return 2
	}
	// Footnote definition.
	if p.opt.Footnotes && !p.indented && len(rest) > 3 && rest[0] == '[' && rest[1] == '^' {
		if label, n := footnoteDefStart(rest); n > 0 {
			p.closeUnmatched()
			f := p.addChild(FootnoteDefinition, p.nextNonspace)
			f.Label = label
			p.advanceNextNonspace()
			p.advanceOffset(n, false)
			key := normalizeLabel(label)
			if _, dup := p.footnotes[key]; !dup {
				p.footnotes[key] = f
			}
			return 1
		}
	}
	// List item.
	if !p.indented || container.Kind == List {
		if data := p.parseListMarker(container); data != nil {
			p.closeUnmatched()
			if p.tip.Kind != List || !listsMatch(container.List, data) {
				p.check(2, p.lineStart+p.nextNonspace) // no List without its Item

				l := p.addChild(List, p.nextNonspace)
				d := *data
				l.List = &d
			}
			it := p.addChild(Item, p.nextNonspace)
			it.List = data
			return 1
		}
	}
	// Indented code.
	if p.indented && p.tip.Kind != Paragraph && !p.blank {
		p.advanceOffset(codeIndent, true)
		p.closeUnmatched()
		p.addChild(CodeBlock, p.offset)
		return 2
	}
	return 0
}

func footnoteDefStart(s []byte) (string, int) {
	// [^label]: with a label of non-space characters, no brackets.
	i := 2
	for i < len(s) && s[i] != ']' {
		if s[i] == '[' || s[i] == ' ' || s[i] == '\t' {
			return "", 0
		}
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
		i++
	}
	if i >= len(s) || i == 2 || i+1 >= len(s) || s[i+1] != ':' || i > 1000 {
		return "", 0
	}
	label := string(s[2:i])
	n := i + 2
	for n < len(s) && isSpaceOrTab(s[n]) {
		n++
	}
	return label, n
}

func listsMatch(a, b *ListData) bool {
	return a != nil && a.Ordered == b.Ordered && a.Delimiter == b.Delimiter && a.BulletChar == b.BulletChar
}

func (p *blockParser) parseListMarker(container *Node) *ListData {
	if p.indent >= 4 {
		return nil
	}
	rest := p.line[min(p.nextNonspace, len(p.line)):]
	data := &ListData{Tight: true, markerOff: p.indent}
	mlen := 0
	if len(rest) > 0 && (rest[0] == '*' || rest[0] == '+' || rest[0] == '-') {
		data.BulletChar = rest[0]
		mlen = 1
	} else {
		k := 0
		for k < len(rest) && k < 10 && rest[k] >= '0' && rest[k] <= '9' {
			k++
		}
		if k == 0 || k > 9 || k >= len(rest) || (rest[k] != '.' && rest[k] != ')') {
			return nil
		}
		start := 0
		for _, c := range rest[:k] {
			start = start*10 + int(c-'0')
		}
		if container.Kind == Paragraph && start != 1 {
			return nil
		}
		data.Ordered, data.Start, data.Delimiter = true, start, rest[k]
		mlen = k + 1
	}
	next := p.peek(p.nextNonspace + mlen)
	if !(p.nextNonspace+mlen >= len(p.line) || next == '\t' || next == ' ') {
		return nil
	}
	if container.Kind == Paragraph && isBlank(p.line[min(p.nextNonspace+mlen, len(p.line)):]) {
		return nil
	}
	p.advanceNextNonspace()
	p.advanceOffset(mlen, true)
	spacesStartCol, spacesStartOff := p.column, p.offset
	for {
		p.advanceOffset(1, true)
		if !(p.column-spacesStartCol < 5 && isSpaceOrTab(p.peek(p.offset))) {
			break
		}
	}
	blankItem := p.offset >= len(p.line)
	spaces := p.column - spacesStartCol
	if spaces >= 5 || spaces < 1 || blankItem {
		data.padding = mlen + 1
		p.column, p.offset = spacesStartCol, spacesStartOff
		if isSpaceOrTab(p.peek(p.offset)) {
			p.advanceOffset(1, true)
		}
	} else {
		data.padding = mlen + spaces
	}
	return data
}
