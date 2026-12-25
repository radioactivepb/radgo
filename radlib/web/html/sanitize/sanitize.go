package sanitize

import (
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/web/html"
)

// maxPasses bounds the re-parse loop that makes the output a fixed point.
// Markup that the parser restructures more times than this ends up as
// plain text.
const maxPasses = 4

// alwaysDrop are HTML elements removed with everything inside them, even
// when a Policy lists them: they hold raw text, scripts, foreign
// documents, form state or document metadata, and are where mutation XSS
// lives.
var alwaysDrop = map[string]bool{
	"applet": true, "base": true, "basefont": true, "bgsound": true,
	"datalist": true, "embed": true, "fencedframe": true, "frame": true,
	"frameset": true, "head": true, "iframe": true, "link": true,
	"meta": true, "noembed": true, "noframes": true, "noscript": true,
	"object": true, "param": true, "plaintext": true, "portal": true,
	"script": true, "select": true, "selectedcontent": true, "style": true,
	"template": true, "textarea": true, "title": true, "xmp": true,
}

// neverKeep are elements that are unwrapped even when a Policy lists
// them: a fragment cannot hold them.
var neverKeep = map[string]bool{"html": true, "body": true}

// breakElements are elements whose contents become separate words when
// the element is unwrapped.
var breakElements = map[string]bool{
	"address": true, "article": true, "aside": true, "blockquote": true,
	"br": true, "caption": true, "center": true, "dd": true,
	"details": true, "dialog": true, "dir": true, "div": true, "dl": true,
	"dt": true, "fieldset": true, "figcaption": true, "figure": true,
	"footer": true, "form": true, "h1": true, "h2": true, "h3": true,
	"h4": true, "h5": true, "h6": true, "header": true, "hgroup": true,
	"hr": true, "legend": true, "li": true, "listing": true, "main": true,
	"menu": true, "nav": true, "ol": true, "p": true, "plaintext": true,
	"pre": true, "search": true, "section": true, "summary": true,
	"table": true, "td": true, "th": true, "tr": true, "ul": true,
}

// Sanitize parses s as an HTML fragment (the contents of a body element,
// as innerHTML does), removes everything the policy does not allow and
// returns the serialized result. The result is a fixed point: sanitizing
// it again changes nothing, and parsing it as a body fragment gives the
// tree that was checked. It returns ErrTooLarge when s is over MaxBytes
// or holds more than MaxNodes nodes.
//
// Where the text of a pre or listing element starts with a newline, the
// result has one more, because parsing drops the first.
func (p *Policy) Sanitize(s string) (string, error) {
	if mb := p.maxBytes(); mb > 0 && len(s) > mb {
		return "", ErrTooLarge
	}
	return p.settle(parseFragment(s))
}

// SanitizeNodes sanitizes already parsed nodes, such as a document from
// html.Parse or the result of html.ParseFragment, and returns the
// serialized result with the same guarantees as Sanitize. A document is
// reduced to its body's contents. The nodes are not changed. MaxBytes
// applies to the result. Elements with an empty Namespace (built by
// hand rather than by web/html's parser, which sets html.HTMLNS) are
// dropped with their contents, as foreign elements are.
func (p *Policy) SanitizeNodes(nodes ...*html.Node) (string, error) {
	return p.settle(nodes)
}

// ParseFragment sanitizes s like Sanitize and returns the result as
// detached nodes, parsed as the children of a body element. Rendering
// them in order gives the string Sanitize returns, with one exception:
// the HTML serialization does not put back the newline that parsing
// drops at the start of a pre or listing, so a rendering of text that
// begins with one loses it. Use Sanitize when a string is wanted.
func (p *Policy) ParseFragment(s string) ([]*html.Node, error) {
	out, err := p.Sanitize(s)
	if err != nil {
		return nil, err
	}
	return parseFragment(out), nil
}

func parseFragment(s string) []*html.Node {
	return html.ParseFragment(s, nil)
}

// settle cleans nodes, then re-parses and cleans the output until it no
// longer changes. A tree that the parser would restructure on the way
// back in (a div inside a p, misnested table content) settles that way,
// so what a consumer parses is exactly what was checked.
func (p *Policy) settle(nodes []*html.Node) (string, error) {
	out, err := p.clean(nodes)
	if err != nil {
		return "", err
	}
	for range maxPasses {
		again, err := p.clean(parseFragment(out))
		if err != nil {
			return "", err
		}
		if again == out {
			return out, nil
		}
		out = again
	}
	// The markup is still changing: give it up and keep the text, which
	// the parser has nothing to restructure in.
	return html.OuterHTML(&html.Node{Type: html.TextNode, Data: PlainText(parseFragment(out)...)}), nil
}

type cleanItem struct {
	src   *html.Node
	dst   *html.Node
	depth int
	space bool // emit a word break into dst instead of visiting src
}

// clean copies the allowed parts of nodes into a new fragment and
// serializes it. It walks with an explicit stack, so input depth does
// not matter.
func (p *Policy) clean(nodes []*html.Node) (string, error) {
	urls := &cleaner{Policy: p}
	root := &html.Node{Type: html.DocumentFragmentNode}
	maxNodes, maxDepth := p.maxNodes(), p.maxDepth()
	stack := make([]cleanItem, 0, 64)
	for i := len(nodes) - 1; i >= 0; i-- {
		stack = append(stack, cleanItem{src: nodes[i], dst: root})
	}
	pushChildren := func(n, dst *html.Node, depth int) {
		for c := n.LastChild; c != nil; c = c.PrevSibling {
			stack = append(stack, cleanItem{src: c, dst: dst, depth: depth})
		}
	}
	count := 0
	var owed *html.Node // the node owed a word break before its next content
	var pres []*html.Node
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if it.space {
			owed = it.dst
			continue
		}
		count++
		if maxNodes > 0 && count > maxNodes {
			return "", ErrTooLarge
		}
		n := it.src
		switch n.Type {
		case html.TextNode:
			if n.Data == "" {
				continue
			}
			if owed == it.dst {
				wordBreak(it.dst)
			}
			owed = nil
			appendText(it.dst, n.Data)
		case html.DocumentNode, html.DocumentFragmentNode:
			pushChildren(n, it.dst, it.depth)
		case html.ElementNode:
			if n.Namespace != html.HTMLNS || alwaysDrop[n.Data] {
				continue
			}
			allowed, ok := p.Elements[n.Data]
			if ok && !neverKeep[n.Data] && it.depth < maxDepth {
				e := &html.Node{Type: html.ElementNode, Data: n.Data, Namespace: html.HTMLNS}
				e.Attr = urls.cleanAttrs(n, allowed)
				if owed == it.dst {
					wordBreak(it.dst)
				}
				owed = nil
				it.dst.AppendChild(e)
				if n.Data == "pre" || n.Data == "listing" {
					pres = append(pres, e)
				}
				pushChildren(n, e, it.depth+1)
				continue
			}
			if breakElements[n.Data] {
				stack = append(stack, cleanItem{dst: it.dst, space: true})
				pushChildren(n, it.dst, it.depth)
				stack = append(stack, cleanItem{dst: it.dst, space: true})
			} else {
				pushChildren(n, it.dst, it.depth)
			}
		}
		// Comments, doctypes and processing instructions are dropped.
	}
	// Parsing drops a newline that starts a pre or listing, and the
	// serialization does not put it back: without a second one the text
	// would lose a line at every pass. A carriage return, which only a
	// character reference leaves in text, parses back as a newline.
	for _, e := range pres {
		if t := e.FirstChild; t != nil && t.Type == html.TextNode && (t.Data[0] == '\n' || t.Data[0] == '\r') {
			e.InsertBefore(&html.Node{Type: html.TextNode, Data: "\n"}, t)
		}
	}
	out := html.OuterHTML(root)
	if mb := p.maxBytes(); mb > 0 && len(out) > mb {
		return "", ErrTooLarge
	}
	return out, nil
}

// appendText adds s to dst as a text node of its own. Neighbouring text
// nodes serialize as one; joining them here would copy the text over and
// over, which is quadratic on input that unwraps into many pieces.
func appendText(dst *html.Node, s string) {
	dst.AppendChild(&html.Node{Type: html.TextNode, Data: s})
}

// wordBreak adds a space to dst unless it is empty or already ends in
// whitespace or an element.
func wordBreak(dst *html.Node) {
	l := dst.LastChild
	if l == nil || l.Type != html.TextNode || l.Data == "" {
		return
	}
	switch l.Data[len(l.Data)-1] {
	case ' ', '\t', '\n', '\r', '\f':
		return
	}
	appendText(dst, " ")
}

// safeRel are the rel keywords an allowed rel attribute keeps.
var safeRel = map[string]bool{
	"nofollow": true, "ugc": true, "sponsored": true, "noopener": true,
	"noreferrer": true, "external": true, "tag": true, "bookmark": true,
	"help": true, "license": true, "prev": true, "next": true,
}

// urlAttrs are attributes that hold a URL.
var urlAttrs = map[string]bool{
	"action": true, "archive": true, "attributionsrc": true, "background": true, "cite": true,
	"classid": true, "codebase": true, "data": true, "dynsrc": true,
	"formaction": true, "href": true, "icon": true, "itemid": true,
	"itemtype": true, "longdesc": true, "lowsrc": true, "manifest": true,
	"poster": true, "profile": true, "src": true, "usemap": true,
	"xmlns": true,
}

// deniedAttr reports attributes that never pass: event handlers, nested
// documents, and pings.
func deniedAttr(k string) bool {
	return strings.HasPrefix(k, "on") || k == "srcdoc" || k == "ping" || k == "is"
}

func (c *cleaner) cleanAttrs(n *html.Node, allowed []string) []html.Attribute {
	var out []html.Attribute
	var rel string
	hasHref := false
	dataImage := n.Data == "img"
	for _, a := range n.Attr {
		k := a.Key
		if a.Namespace != "" || deniedAttr(k) {
			continue
		}
		if !slices.Contains(allowed, k) && !slices.Contains(c.GlobalAttrs, k) {
			continue
		}
		v, ok := a.Val, true
		switch {
		case k == "style":
			v, ok = c.cleanStyle(v)
		case k == "srcset":
			v, ok = c.cleanSrcset(v, dataImage)
		case k == "rel":
			rel = v
			continue
		case urlAttrs[k]:
			v, ok = c.cleanURL(v, dataImage && k == "src")
			if ok && k == "href" {
				hasHref = true
			}
		}
		if ok {
			out = append(out, html.Attribute{Key: k, Val: v})
		}
	}
	if rel != "" {
		// Only keywords that claim nothing about the page: rel=me, for
		// one, would let a comment verify an identity on the page's
		// behalf, and rel=opener undoes noopener.
		var toks []string
		for _, t := range strings.Fields(rel) {
			if safeRel[asciiLower(t)] && !slices.Contains(toks, asciiLower(t)) {
				toks = append(toks, asciiLower(t))
			}
		}
		rel = strings.Join(toks, " ")
	}
	if (n.Data == "a" || n.Data == "area") && hasHref && len(c.LinkRel) > 0 {
		toks := strings.Fields(rel)
		for _, r := range c.LinkRel {
			if !slices.ContainsFunc(toks, func(t string) bool { return strings.EqualFold(t, r) }) {
				toks = append(toks, r)
			}
		}
		rel = strings.Join(toks, " ")
	}
	if rel != "" {
		out = append(out, html.Attribute{Key: "rel", Val: rel})
	}
	return out
}
