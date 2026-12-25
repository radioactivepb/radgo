package sanitize

import (
	"errors"
	"net/url"
)

// Default budgets, used when the matching Policy field is zero.
const (
	// DefaultMaxBytes is the largest input of Sanitize and the largest
	// output of every call, in bytes (4 MiB).
	DefaultMaxBytes = 4 << 20
	// DefaultMaxNodes is the most nodes one call reads (200,000).
	DefaultMaxNodes = 200_000
	// DefaultMaxDepth is the deepest element nesting kept (128); allowed
	// elements nested deeper are unwrapped, so their text survives.
	DefaultMaxDepth = 128
	// DefaultMaxStyleBytes bounds one style attribute (1 KiB); a longer
	// one is dropped whole.
	DefaultMaxStyleBytes = 1 << 10
)

// ErrTooLarge is returned when the input is over Policy.MaxBytes or has
// more than Policy.MaxNodes nodes.
var ErrTooLarge = errors.New("sanitize: input too large")

// A Policy says what survives sanitizing. The presets Basic, UGC and
// StrictText return a fresh Policy that callers may change before use.
// The methods only read the Policy, so one Policy may serve several
// goroutines as long as nobody changes it meanwhile.
//
// Whatever a Policy lists, some things never pass: elements outside the
// HTML namespace (SVG, MathML), the elements in the package doc's
// "Always removed" list, comments, event handler attributes (on*),
// srcdoc and ping, javascript: and vbscript: URLs, and URLs whose scheme
// is not in URLSchemes.
type Policy struct {
	// Elements maps the allowed HTML elements (lowercase local names) to
	// the attributes allowed on each, on top of GlobalAttrs. Elements
	// that are not allowed are unwrapped: their contents stay.
	Elements map[string][]string
	// GlobalAttrs are attributes allowed on every allowed element.
	GlobalAttrs []string
	// URLSchemes are the schemes allowed in URL attributes (href, src,
	// srcset, cite, poster, action, formaction, ...), lowercase without
	// the colon, such as "https" and "mailto". A URL attribute with
	// another scheme is dropped. "javascript" and "vbscript" have no
	// effect here: URLs that run script never pass.
	URLSchemes []string
	// AllowRelativeURLs keeps URLs without a scheme ("/a", "b.png",
	// "#top", "//host/x") as they are. Without it, and without BaseURL,
	// relative URLs are dropped. A special-scheme URL without "//"
	// after the colon ("https:/x", "http:x"), which a browser resolves
	// against the page, is dropped unless BaseURL has that scheme.
	AllowRelativeURLs bool
	// BaseURL, when set, makes relative URLs absolute (whatever
	// AllowRelativeURLs says), as a browser resolves them; the result is
	// then checked against URLSchemes. With a very long BaseURL and very
	// many relative URLs, only the first are resolved and the rest
	// dropped.
	BaseURL *url.URL
	// AllowDataImages keeps data: URLs of PNG, GIF, JPEG, WebP and AVIF
	// images in img src and srcset. SVG images are never kept: they may
	// hold scripts.
	AllowDataImages bool
	// LinkRel are rel keywords added to every kept a and area element
	// that has an href, such as "noopener", "noreferrer", "nofollow" or
	// "ugc". They are merged with an allowed rel attribute, of which
	// only keywords that claim nothing about the page are kept:
	// nofollow, ugc, sponsored, noopener, noreferrer, external, tag,
	// bookmark, help, license, prev and next (not me, author, opener or
	// alternate).
	LinkRel []string
	// StyleProperties are the CSS properties allowed in style attributes
	// (lowercase, no custom properties). Empty means style attributes
	// are dropped even when listed in Elements or GlobalAttrs. Values
	// with url(), image-set(), expression() or any function other than
	// the color and math functions are dropped.
	StyleProperties []string
	// MaxBytes bounds the input of Sanitize and the output of every
	// call, in bytes: zero means DefaultMaxBytes, negative means no
	// limit.
	MaxBytes int
	// MaxNodes bounds the nodes read: zero means DefaultMaxNodes,
	// negative means no limit.
	MaxNodes int
	// MaxDepth bounds element nesting: zero or negative means
	// DefaultMaxDepth. Allowed elements deeper than this are unwrapped.
	MaxDepth int
	// MaxStyleBytes bounds one style attribute, in bytes: zero or
	// negative means DefaultMaxStyleBytes.
	MaxStyleBytes int
}

var (
	inlineElements = map[string][]string{
		"a":      {"href", "rel", "hreflang"},
		"abbr":   nil,
		"b":      nil,
		"bdi":    nil,
		"bdo":    nil,
		"br":     nil,
		"cite":   nil,
		"code":   nil,
		"del":    {"cite", "datetime"},
		"dfn":    nil,
		"em":     nil,
		"i":      nil,
		"ins":    {"cite", "datetime"},
		"kbd":    nil,
		"mark":   nil,
		"q":      {"cite"},
		"s":      nil,
		"samp":   nil,
		"small":  nil,
		"span":   nil,
		"strong": nil,
		"sub":    nil,
		"sup":    nil,
		"time":   {"datetime"},
		"u":      nil,
		"var":    nil,
		"wbr":    nil,
	}
	basicBlocks = map[string][]string{
		"blockquote": {"cite"},
		"li":         {"value"},
		"ol":         {"start", "reversed", "type"},
		"p":          nil,
		"pre":        nil,
		"ul":         nil,
	}
	ugcBlocks = map[string][]string{
		"caption":    nil,
		"col":        {"span"},
		"colgroup":   {"span"},
		"dd":         nil,
		"details":    {"open"},
		"div":        nil,
		"dl":         nil,
		"dt":         nil,
		"figcaption": nil,
		"figure":     nil,
		"h1":         nil,
		"h2":         nil,
		"h3":         nil,
		"h4":         nil,
		"h5":         nil,
		"h6":         nil,
		"hr":         nil,
		"img":        {"src", "srcset", "sizes", "alt", "width", "height", "loading"},
		"summary":    nil,
		"table":      nil,
		"tbody":      nil,
		"td":         {"colspan", "rowspan", "headers"},
		"tfoot":      nil,
		"th":         {"colspan", "rowspan", "headers", "scope", "abbr"},
		"thead":      nil,
		"tr":         nil,
	}
)

func merge(ms ...map[string][]string) map[string][]string {
	out := map[string][]string{}
	for _, m := range ms {
		for k, v := range m {
			out[k] = append([]string(nil), v...)
		}
	}
	return out
}

// Basic returns a policy for short formatted text such as chat messages
// and comments: inline formatting (b, i, em, strong, code, a, sub, sup,
// ...), line breaks, paragraphs, lists, blockquote and pre. Links keep
// http, https and mailto URLs, relative URLs are dropped, and links get
// rel="noopener noreferrer nofollow".
func Basic() *Policy {
	return &Policy{
		Elements:    merge(inlineElements, basicBlocks),
		GlobalAttrs: []string{"title", "lang", "dir"},
		URLSchemes:  []string{"http", "https", "mailto"},
		LinkRel:     []string{"noopener", "noreferrer", "nofollow"},
	}
}

// UGC returns a policy for user-generated documents such as feed
// content, show notes, mail previews and Markdown with raw HTML:
// Basic plus headings, div, hr, images (http and https, srcset), tables,
// definition lists, figure and details. Relative URLs are kept (set
// BaseURL to make them absolute), and a few presentational style
// properties (color, background-color, text-align, font-weight,
// font-style, text-decoration) are allowed.
func UGC() *Policy {
	p := Basic()
	p.Elements = merge(inlineElements, basicBlocks, ugcBlocks)
	p.URLSchemes = []string{"http", "https", "mailto"}
	p.AllowRelativeURLs = true
	p.LinkRel = []string{"noopener", "noreferrer", "nofollow", "ugc"}
	p.GlobalAttrs = append(p.GlobalAttrs, "style")
	p.StyleProperties = []string{"color", "background-color", "text-align",
		"font-weight", "font-style", "text-decoration"}
	return p
}

// StrictText returns a policy that keeps no markup at all: the result
// is the input's text, escaped. Text inside removed elements such as
// script and style is dropped too. For readable plain text with line
// breaks use PlainText instead.
func StrictText() *Policy {
	return &Policy{Elements: map[string][]string{}}
}

func (p *Policy) maxBytes() int {
	if p.MaxBytes == 0 {
		return DefaultMaxBytes
	}
	return p.MaxBytes
}

func (p *Policy) maxNodes() int {
	if p.MaxNodes == 0 {
		return DefaultMaxNodes
	}
	return p.MaxNodes
}

func (p *Policy) maxDepth() int {
	if p.MaxDepth <= 0 {
		return DefaultMaxDepth
	}
	return p.MaxDepth
}

func (p *Policy) maxStyleBytes() int {
	if p.MaxStyleBytes <= 0 {
		return DefaultMaxStyleBytes
	}
	return p.MaxStyleBytes
}
