package widget

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"

	"git.radon.win/radon/radlib-go/v2/web/html"
	"git.radon.win/radon/radui-go/v2/gfx"
)

// ErrTooLarge is wrapped by the error HTMLBlocks returns when one of
// its limits cut the result short.
var ErrTooLarge = errors.New("widget: too large")

// Limits of HTMLBlocks, used when the HTMLOptions field is zero.
const (
	// DefaultHTMLMaxDepth is how many elements deep HTMLBlocks reads;
	// deeper content is dropped.
	DefaultHTMLMaxDepth = 64
	// DefaultHTMLMaxText is how many bytes of text HTMLBlocks keeps;
	// conversion stops there.
	DefaultHTMLMaxText = 1 << 20
	// DefaultHTMLMaxBlocks is how many Blocks (counting nested ones)
	// HTMLBlocks makes; conversion stops there.
	DefaultHTMLMaxBlocks = 10000
	// DefaultHTMLMaxSpans is how many text spans (runs of one style)
	// HTMLBlocks makes in all; conversion stops there. It bounds the
	// result when the text changes style every few bytes.
	DefaultHTMLMaxSpans = 1 << 16
)

// htmlDepthCeiling is the most elements deep HTMLBlocks reads whatever
// HTMLOptions.MaxDepth says, so that a hand-built or unbounded tree
// cannot overflow the stack (the conversion recurses a few small frames
// per level). It is well above html.DefaultMaxDepth.
const htmlDepthCeiling = 1 << 12

// HTMLOptions adjusts HTMLBlocks; nil or the zero value means the
// defaults.
type HTMLOptions struct {
	// Base resolves relative link and image addresses. With no Base
	// they are kept as written, network-path ones ("//host/x", which
	// name another host) included.
	Base *url.URL
	// MaxDepth, MaxText (bytes), MaxBlocks and MaxSpans bound the work
	// and the result; zero means DefaultHTMLMaxDepth,
	// DefaultHTMLMaxText, DefaultHTMLMaxBlocks or DefaultHTMLMaxSpans,
	// and a negative value means no limit. The depth has a hard
	// ceiling of 4096 (1<<12) elements all the same, which a negative
	// or larger MaxDepth cannot lift, because the conversion recurses:
	// a tree built by hand or by an html.Parser with no depth limit can
	// be deeper than the stack allows. Past a limit the rest is dropped
	// and HTMLBlocks returns an error wrapping ErrTooLarge with the
	// blocks made so far.
	MaxDepth, MaxText, MaxBlocks, MaxSpans int
}

// HTMLBlocks converts HTML parsed by radlib-go's web/html (a document,
// an element or a fragment's parent) into Blocks for a DocView, for
// showing web content such as feed items. It keeps a small, safe
// subset: paragraphs and other block containers, headings h1 to h6,
// bulleted and numbered lists, block quotes, preformatted code (its
// language from a "language-" class), rules, images, links, bold,
// italic, strikethrough, underline and inline code. Whitespace is
// collapsed as a browser would and <br> breaks the line. Scripts,
// styles, forms, embedded frames and objects, SVG and MathML are
// dropped; other elements show their text.
//
// Links carry their address (a string) as the span's Link and images
// their address as the BlockImage's Image, both resolved against
// o.Base; only http and https addresses with a host, relative
// addresses and, for links, mailto are kept, so javascript:, data: and
// file: addresses never reach the application. Without o.Base,
// relative addresses are kept as written, and that includes
// network-path references such as "//other.example/x", which point at
// another host: an application must resolve them against its own base
// before it opens or fetches them. Image addresses may point at any
// host (a tracking pixel, say); the loader decides whether to fetch
// them. An image inside text ends the paragraph and goes on its
// own, with the link around it, if any, as its Block.Link; images in
// headings show their alternative text. HTMLBlocks
// fetches nothing: DocView.LoadImage or LoadImageAsync decides what to
// load. Each block's Data is the element it came from, if any.
//
// The result is bounded by o's limits, so hostile input cannot make it
// huge; the parser bounds the tree itself (html.Parser). When a limit
// cut the result short (dropped text, an image or a rule; only blank
// or empty elements past a limit do not count), HTMLBlocks returns the blocks converted up to
// that point, ready to show, and an error wrapping ErrTooLarge that
// names the first limit reached, so an application can say that the
// content was cut short. The error is nil otherwise; it is the only
// error HTMLBlocks returns.
func HTMLBlocks(n *html.Node, o *HTMLOptions) ([]Block, error) {
	if n == nil {
		return nil, nil
	}
	c := &htmlConv{maxDepth: DefaultHTMLMaxDepth, textLeft: DefaultHTMLMaxText, blocksLeft: DefaultHTMLMaxBlocks,
		spansLeft: DefaultHTMLMaxSpans}
	if o != nil {
		c.base = o.Base
		c.maxDepth = min(htmlLimit(o.MaxDepth, DefaultHTMLMaxDepth), htmlDepthCeiling)
		c.textLeft = htmlLimit(o.MaxText, DefaultHTMLMaxText)
		c.blocksLeft = htmlLimit(o.MaxBlocks, DefaultHTMLMaxBlocks)
		c.spansLeft = htmlLimit(o.MaxSpans, DefaultHTMLMaxSpans)
	}
	var out []Block
	if n.Type == html.ElementNode || n.Type == html.TextNode {
		c.node(n, 0, &out)
	} else {
		c.walk(n, 0, &out)
	}
	c.flush(&out, nil)
	if c.cut != "" {
		return out, fmt.Errorf("widget: HTMLBlocks: %s limit reached: %w", c.cut, ErrTooLarge)
	}
	return out, nil
}

// htmlLimit returns the limit an HTMLOptions field v asks for: def for
// zero, no limit for a negative value.
func htmlLimit(v, def int) int {
	switch {
	case v == 0:
		return def
	case v < 0:
		return math.MaxInt
	}
	return v
}

// htmlConv carries the state of one HTMLBlocks call.
type htmlConv struct {
	base       *url.URL
	maxDepth   int
	textLeft   int
	blocksLeft int
	spansLeft  int
	stopped    bool   // a limit was reached: convert nothing more
	cut        string // the first limit that dropped content, if any

	st      mdStyle // the inline style in effect
	under   int     // <u> and <ins> depth
	mono    int     // <code> and the like
	heading bool    // inside a heading: blocks and images are inline
	spans   []Span  // the paragraph being collected, but for its last span
	// The last span of the paragraph, if any (cur), is built in curText
	// so that merging text into it costs only the new text; its Text is
	// set when the next span starts or the paragraph is taken.
	cur     Span
	curText []byte
	hasCur  bool
	para    *html.Node
}

// htmlSkip are elements whose content is never shown.
var htmlSkip = map[string]bool{
	"head": true, "title": true, "script": true, "style": true, "template": true, "noscript": true,
	"iframe": true, "frame": true, "frameset": true, "object": true, "embed": true, "applet": true,
	"form": true, "input": true, "button": true, "select": true, "textarea": true, "option": true,
	"canvas": true, "audio": true, "video": true, "map": true, "dialog": true,
	"meta": true, "link": true, "base": true, "param": true, "source": true, "track": true,
}

// htmlBlock are elements that start and end a paragraph and hold
// blocks, flattened into the surrounding run of blocks.
var htmlBlock = map[string]bool{
	"html": true, "body": true, "p": true, "div": true, "section": true, "article": true, "main": true,
	"header": true, "footer": true, "aside": true, "nav": true, "figure": true, "figcaption": true,
	"address": true, "details": true, "summary": true, "center": true, "dl": true, "dt": true, "dd": true,
	"table": true, "caption": true, "thead": true, "tbody": true, "tfoot": true, "tr": true,
	"td": true, "th": true, "fieldset": true, "legend": true, "hgroup": true, "search": true,
}

// truncated records that limit dropped content; the first one is
// named in HTMLBlocks's error.
func (c *htmlConv) truncated(limit string) {
	if c.cut == "" {
		c.cut = limit
	}
}

// stop records that limit dropped content and ends the conversion.
func (c *htmlConv) stop(limit string) {
	c.truncated(limit)
	c.stopped = true
}

// block counts one more block against the limit.
func (c *htmlConv) block() bool {
	if c.blocksLeft <= 0 {
		c.stop("block")
		return false
	}
	c.blocksLeft--
	return true
}

// blockFor counts one more block, for x, against the limit; past the
// limit it stops the conversion only if x holds content, so that an
// empty element at the limit is not reported as truncation.
func (c *htmlConv) blockFor(x *html.Node) bool {
	if c.blocksLeft <= 0 {
		if c.cut != "" || c.hasContent(x, false) {
			c.stop("block")
		}
		return false
	}
	c.blocksLeft--
	return true
}

// depthCut records that the depth limit dropped x, if x holds content;
// inPre is whether x is inside preformatted text.
func (c *htmlConv) depthCut(x *html.Node, inPre bool) {
	if c.cut == "" && c.hasContent(x, inPre) {
		c.truncated("depth")
	}
}

// hasContent reports whether converting x would show something: text
// other than spaces (any text inside preformatted text), an image with
// an address or alternative text, or a rule. It walks x's subtree
// without recursing, so it is safe at any depth; it is only called on
// subtrees the conversion then skips, so the whole conversion stays
// linear in the size of the tree.
func (c *htmlConv) hasContent(x *html.Node, inPre bool) bool {
	type item struct {
		n   *html.Node
		pre bool
	}
	stack := []item{{x, inPre}}
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := it.n
		switch n.Type {
		case html.TextNode:
			if it.pre && n.Data != "" || strings.TrimSpace(n.Data) != "" {
				return true
			}
			continue
		case html.ElementNode:
		default:
			continue
		}
		if n.Namespace != html.HTMLNS && n.Namespace != "" || htmlSkip[n.Data] {
			continue
		}
		switch n.Data {
		case "img":
			if strings.TrimSpace(htmlAttr(n, "alt")) != "" {
				return true
			}
			if _, ok := c.ref(htmlAttr(n, "src"), false); ok && !it.pre {
				return true
			}
		case "hr":
			if !it.pre {
				return true
			}
		case "br":
			if it.pre {
				return true // pre() writes it as a newline
			}
		}
		pre := it.pre
		switch n.Data {
		case "pre", "listing", "xmp", "plaintext":
			pre = true
		}
		for y := n.FirstChild; y != nil; y = y.NextSibling {
			stack = append(stack, item{y, pre})
		}
	}
	return false
}

// walk converts the children of n.
func (c *htmlConv) walk(n *html.Node, depth int, out *[]Block) {
	for x := n.FirstChild; x != nil && !c.stopped; x = x.NextSibling {
		c.node(x, depth, out)
	}
}

// node converts n, adding inline content to the paragraph being
// collected and blocks to out.
func (c *htmlConv) node(x *html.Node, depth int, out *[]Block) {
	switch x.Type {
	case html.TextNode:
		c.text(x.Data)
		return
	case html.ElementNode:
	default:
		return
	}
	if x.Namespace != html.HTMLNS && x.Namespace != "" || htmlSkip[x.Data] {
		return
	}
	if depth >= c.maxDepth {
		c.depthCut(x, false)
		return
	}
	d := depth + 1
	name := x.Data
	if c.heading {
		switch name {
		case "br":
			c.add("\n")
		case "img":
			if alt := strings.TrimSpace(htmlAttr(x, "alt")); alt != "" {
				sp := c.span(alt)
				sp.Muted = true
				c.addSpan(sp)
			}
		default:
			if htmlBlock[name] || name == "li" || name == "pre" {
				c.add(" ")
			}
			c.inline(x, d, out)
		}
		return
	}
	if htmlBlock[name] {
		c.flush(out, nil)
		c.walk(x, d, out)
		c.flush(out, x)
		return
	}
	switch name {
	case "h1", "h2", "h3", "h4", "h5", "h6":
		c.flush(out, nil)
		c.heading = true
		c.walk(x, d, out)
		c.heading = false
		spans := c.take()
		if len(spans) > 0 && c.block() {
			*out = append(*out, Block{Kind: BlockHeading, Level: int(name[1] - '0'), Spans: spans, Data: x})
		}
	case "ul", "ol", "menu", "dir":
		c.flush(out, nil)
		c.list(x, d, out)
	case "blockquote":
		c.flush(out, nil)
		if !c.blockFor(x) {
			return
		}
		kids := c.sub(x, d)
		if len(kids) > 0 {
			*out = append(*out, Block{Kind: BlockQuote, Children: kids, Data: x})
		} else {
			c.blocksLeft++ // nothing to show: give the block back
		}
	case "li":
		// An item outside a list: show its content as a paragraph.
		c.flush(out, nil)
		c.walk(x, d, out)
		c.flush(out, x)
	case "pre", "listing", "xmp", "plaintext":
		c.flush(out, nil)
		c.pre(x, d, out)
	case "hr":
		c.flush(out, nil)
		if c.block() {
			*out = append(*out, Block{Kind: BlockRule, Data: x})
		}
	case "img":
		c.image(x, out)
	case "br":
		c.add("\n")
	default:
		c.inline(x, d, out)
	}
}

// inline converts an inline element's content in its style.
func (c *htmlConv) inline(x *html.Node, d int, out *[]Block) {
	st := c.st
	under, mono := c.under, c.mono
	switch x.Data {
	case "b", "strong":
		c.st.bold++
	case "i", "em", "cite", "dfn", "var":
		c.st.italic++
	case "s", "strike", "del":
		c.st.strike++
	case "u", "ins":
		c.under++
	case "code", "kbd", "samp", "tt":
		c.mono++
	case "a":
		link := ""
		if h, ok := c.ref(htmlAttr(x, "href"), true); ok {
			link = h
		}
		c.st.link = append(c.st.link[:len(c.st.link):len(c.st.link)], link)
	}
	c.walk(x, d, out)
	c.st, c.under, c.mono = st, under, mono
}

// span returns a span of t in the current style.
func (c *htmlConv) span(t string) Span {
	sp := c.st.span(t)
	if l, ok := sp.Link.(string); ok && l == "" {
		sp.Link = nil
	}
	sp.Underline = c.under > 0
	if c.mono > 0 {
		sp.Style = Mono
		sp.Background = gfx.RGBA(128, 128, 128, 40)
	}
	return sp
}

// text adds a text node's content, its whitespace collapsed.
func (c *htmlConv) text(s string) {
	var b strings.Builder
	space := false
	for _, r := range s {
		switch r {
		case ' ', '\t', '\n', '\r', '\f':
			space = true
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteRune(r)
	}
	if space {
		b.WriteByte(' ')
	}
	c.add(b.String())
}

// add adds t in the current style, dropping a space at the start of a
// line or after another space.
func (c *htmlConv) add(t string) {
	if strings.HasPrefix(t, " ") {
		if k := len(c.curText); !c.hasCur || k > 0 && (c.curText[k-1] == ' ' || c.curText[k-1] == '\n') {
			t = t[1:]
		}
	}
	if t == "" {
		return
	}
	c.addSpan(c.span(t))
}

// addSpan adds sp to the paragraph, merging it with the last span when
// they look the same, within the text limit.
func (c *htmlConv) addSpan(sp Span) {
	if c.stopped {
		return
	}
	if len(sp.Text) > c.textLeft {
		kept := trimUTF8(sp.Text, c.textLeft)
		if strings.TrimSpace(sp.Text[len(kept):]) != "" {
			c.stop("text")
		}
		// Spaces past the limit lose nothing: go on, so that text
		// after them is reported if it is dropped.
		sp.Text = kept
	}
	c.textLeft -= len(sp.Text)
	if sp.Text == "" {
		return
	}
	if sp.Text == "\n" {
		// A line break drops the space before it.
		for k := len(c.curText); k > 0 && c.curText[k-1] == ' '; k-- {
			c.curText = c.curText[:k-1]
		}
	}
	if c.hasCur && spanLooksSame(c.cur, sp) {
		c.curText = append(c.curText, sp.Text...)
		return
	}
	if c.spansLeft <= 0 {
		if strings.TrimSpace(sp.Text) == "" {
			// Spaces lose nothing in the last span's style.
			if c.hasCur {
				c.curText = append(c.curText, sp.Text...)
			}
			return
		}
		c.stop("span")
		return
	}
	c.spansLeft--
	c.endSpan()
	c.cur, c.hasCur = sp, true
	c.cur.Text = ""
	c.curText = append(c.curText[:0], sp.Text...)
}

// endSpan moves the span being built, if any, to the paragraph's spans.
func (c *htmlConv) endSpan() {
	if !c.hasCur {
		return
	}
	c.cur.Text = string(c.curText)
	c.spans = append(c.spans, c.cur)
	c.cur, c.hasCur = Span{}, false
	c.curText = c.curText[:0]
}

// spanLooksSame reports whether a and b differ only in their Text.
func spanLooksSame(a, b Span) bool {
	return a.Style == b.Style && a.Size == b.Size && a.Scale == b.Scale && a.Color == b.Color &&
		a.Muted == b.Muted && a.Background == b.Background && a.Underline == b.Underline &&
		a.Strikethrough == b.Strikethrough && a.Link == b.Link
}

// trimUTF8 cuts s to at most n bytes without splitting a character.
func trimUTF8(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}

// take returns the collected spans, trimmed, and starts a new
// paragraph; nil if they hold only spaces.
func (c *htmlConv) take() []Span {
	c.endSpan()
	spans := c.spans
	c.spans = nil
	for len(spans) > 0 {
		k := len(spans) - 1
		spans[k].Text = strings.TrimRight(spans[k].Text, " \n")
		if spans[k].Text != "" {
			break
		}
		spans = spans[:k]
	}
	for len(spans) > 0 {
		spans[0].Text = strings.TrimLeft(spans[0].Text, " \n")
		if spans[0].Text != "" {
			break
		}
		spans = spans[1:]
	}
	return spans
}

// flush ends the paragraph being collected, adding it to out; from is
// the element it came from, if it was one.
func (c *htmlConv) flush(out *[]Block, from *html.Node) {
	spans := c.take()
	if len(spans) == 0 {
		return
	}
	if !c.block() {
		return
	}
	b := Block{Kind: BlockParagraph, Spans: spans}
	if from != nil {
		b.Data = from
	}
	*out = append(*out, b)
}

// sub converts x's children into a separate run of blocks.
func (c *htmlConv) sub(x *html.Node, d int) []Block {
	var kids []Block
	c.walk(x, d, &kids)
	c.flush(&kids, nil)
	return kids
}

// list converts a ul or ol.
func (c *htmlConv) list(x *html.Node, d int, out *[]Block) {
	if !c.blockFor(x) {
		return
	}
	b := Block{Kind: BlockList, Ordered: x.Data == "ol", Start: 1, Tight: true, Data: x}
	if s, err := strconv.Atoi(strings.TrimSpace(htmlAttr(x, "start"))); err == nil && b.Ordered {
		b.Start = max(-1e6, min(s, 1e6))
	}
	for y := x.FirstChild; y != nil && !c.stopped; y = y.NextSibling {
		if y.Type == html.TextNode && strings.TrimSpace(y.Data) == "" {
			continue
		}
		if y.Type != html.ElementNode && y.Type != html.TextNode {
			continue
		}
		if !c.blockFor(y) {
			if c.stopped {
				break
			}
			continue // an empty item past the block limit
		}
		it := Block{Kind: BlockItem}
		if y.Type == html.ElementNode && y.Data == "li" {
			it.Data = y
			if d < c.maxDepth {
				it.Children = c.sub(y, d+1)
			} else {
				c.depthCut(y, false)
			}
		} else {
			// Stray content between items gets an item of its own.
			var kids []Block
			c.node(y, d, &kids)
			c.flush(&kids, nil)
			it.Children = kids
		}
		b.Children = append(b.Children, it)
	}
	if len(b.Children) > 0 {
		*out = append(*out, b)
	} else {
		c.blocksLeft++ // nothing to show: give the block back
	}
}

// pre converts preformatted text into a code block.
func (c *htmlConv) pre(x *html.Node, d int, out *[]Block) {
	var sb strings.Builder
	lang := langOf(x)
	var walk func(n *html.Node, depth int)
	walk = func(n *html.Node, depth int) {
		for y := n.FirstChild; y != nil; y = y.NextSibling {
			switch y.Type {
			case html.TextNode:
				sb.WriteString(y.Data)
			case html.ElementNode:
				if y.Data == "br" {
					sb.WriteByte('\n')
				} else if !htmlSkip[y.Data] && (y.Namespace == html.HTMLNS || y.Namespace == "") {
					if depth >= c.maxDepth {
						c.depthCut(y, true)
						break
					}
					if lang == "" && y.Data == "code" {
						lang = langOf(y)
					}
					walk(y, depth+1)
				}
			}
			if sb.Len() > c.textLeft {
				return
			}
		}
	}
	walk(x, d)
	code := sb.String()
	if len(code) > c.textLeft {
		code = trimUTF8(code, c.textLeft)
		c.stop("text")
	}
	c.textLeft -= len(code)
	if code == "" || !c.block() {
		return
	}
	*out = append(*out, Block{Kind: BlockCode, Code: code, Lang: lang, Data: x})
}

// langOf returns the language named by a "language-x" or "lang-x"
// class.
func langOf(x *html.Node) string {
	for _, f := range strings.Fields(htmlAttr(x, "class")) {
		for _, p := range []string{"language-", "lang-"} {
			if l, ok := strings.CutPrefix(f, p); ok && l != "" {
				return l
			}
		}
	}
	return ""
}

// image adds an image block, ending the paragraph around it. An image
// with no usable address shows its alternative text inline.
func (c *htmlConv) image(x *html.Node, out *[]Block) {
	alt := strings.TrimSpace(htmlAttr(x, "alt"))
	if len(alt) > c.textLeft {
		alt = trimUTF8(alt, c.textLeft)
		c.truncated("text")
	}
	src, ok := c.ref(htmlAttr(x, "src"), false)
	if !ok {
		if alt != "" {
			sp := c.span(alt)
			sp.Muted = true
			c.addSpan(sp)
		}
		return
	}
	c.textLeft -= len(alt)
	c.flush(out, nil)
	if !c.block() {
		return
	}
	b := Block{Kind: BlockImage, Image: src, Data: x}
	if k := len(c.st.link); k > 0 && c.st.link[k-1] != "" {
		b.Link = c.st.link[k-1]
	}
	if alt != "" {
		b.Spans = []Span{{Text: alt}}
	}
	*out = append(*out, b)
}

// ref resolves an address against the base, keeping only http and
// https with a host, relative ones and, for links, mailto.
func (c *htmlConv) ref(s string, link bool) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 8192 {
		return "", false
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", false
	}
	if c.base != nil {
		u = c.base.ResolveReference(u)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		if u.Host == "" || u.Opaque != "" {
			return "", false // "http:javascript:x", "https:evil.com"
		}
	case "mailto":
		if !link {
			return "", false
		}
	case "":
		if u.Opaque != "" {
			return "", false
		}
	default:
		return "", false
	}
	return u.String(), true
}

// htmlAttr returns the value of x's attribute key, or "".
func htmlAttr(x *html.Node, key string) string {
	for _, a := range x.Attr {
		if a.Key == key && a.Namespace == "" {
			return a.Val
		}
	}
	return ""
}
