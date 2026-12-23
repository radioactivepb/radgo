// Package pagemeta reads the metadata in a web page's head that link
// previews, bookmarks and feed readers need: the title, description,
// canonical URL and site name, Open Graph and Twitter Card images and
// videos, oEmbed discovery links, the page's icons (with the best size
// picked for a given pixel size) and its feeds (RSS, Atom and JSON Feed
// autodiscovery).
//
//	page, err := pagemeta.Fetch(ctx, "https://example.com/post", nil)
//	if err != nil {
//		return err
//	}
//	fmt.Println(page.Title, page.Description)
//	if img := page.Image(); img != nil {
//		// show img.URL in the link card
//	}
//	if icon, ok := page.BestIcon(32); ok {
//		// fetch icon.URL; decode .ico files with image/ico
//	}
//	for _, f := range page.Feeds {
//		// offer f.URL to subscribe
//	}
//
// [Parse] does the same for a page the caller has already fetched, and
// [FromDocument] for a parsed web/html tree.
//
// # Untrusted pages
//
// Pages are hostile input. Parse and Fetch read at most
// Options.MaxBytes (DefaultMaxBytes, 1 MiB) and stop reading at the
// first <body start tag, so a large page costs at most that much; a
// head cut off by the limit still gives what came before the cut. The
// HTML is parsed by web/html, which bounds its own work. Every list in
// a Page holds at most MaxItems entries and every icon at most MaxItems
// sizes; text values are cut to MaxText bytes. Fetch reads a web app
// manifest only when Options.FollowManifest is set, at most
// DefaultMaxManifestBytes of it.
//
// The <body test is a byte scan, not a parse: a "<body" inside a
// comment or script in the head ends the read there, and the metadata
// after it is lost.
//
// # Choices
//
// Title is og:title, then twitter:title, then <title>. Description is
// og:description, then twitter:description, then <meta name=description>.
// SiteName is og:site_name, then <meta name=application-name>.
// Canonical is <link rel=canonical>, then og:url. Meta keys are read
// from the property attribute, then the name attribute, so the common
// <meta name="og:title"> mistake still works. URLs are resolved against
// the first <base href>, and only http, https and data URLs are kept.
//
// Icons come from <link rel=icon> (including "shortcut icon"),
// apple-touch-icon and apple-touch-icon-precomposed, in document order,
// then from the manifest when one was read. When the page declares no
// rel=icon link, /favicon.ico at the page's origin is added last, as
// browsers do. mask-icon (Safari's monochrome pinned-tab icon) is not
// collected.
//
// # Status
//
// Experimental: new in 0.3; tested against hand-written pages and an
// offline httptest server, not yet against a corpus of real sites.
package pagemeta

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/web/html"
)

// Limits on what a Page holds, whatever the input.
const (
	// MaxItems caps each list in a Page (Images, Videos, Icons, Feeds,
	// OEmbed) and the Sizes of each Icon.
	MaxItems = 64
	// MaxText caps each text value (title, description, alt text and
	// the like), in bytes; longer values are cut at a UTF-8 boundary.
	MaxText = 4096
)

// ErrNotHTML is returned by Fetch when the response is not an HTML
// document (its Content-Type is set and is neither text/html nor
// application/xhtml+xml). A URL that is itself a feed gives this error.
var ErrNotHTML = errors.New("pagemeta: not an HTML document")

// Page is the metadata of one page. Fields the page does not provide
// are empty. URL fields are absolute when the page URL was known.
type Page struct {
	// URL is the page URL the relative URLs were resolved against
	// (after redirects, for Fetch), before any <base href>.
	URL string

	Title       string
	Description string
	SiteName    string
	Canonical   string
	// Type is og:type ("website", "article", "video.other", ...).
	Type string
	// TwitterCard is twitter:card ("summary", "summary_large_image",
	// "player", "app").
	TwitterCard string

	// Images are og:image entries, then twitter:image, without
	// duplicates. Videos are og:video entries, then twitter:player
	// (an embeddable player page, Type "text/html").
	Images []Media
	Videos []Media

	// OEmbed lists the oEmbed discovery links (JSON first when both
	// are given); fetch one to get the provider's embed.
	OEmbed []Link
	// Feeds lists <link rel=alternate> RSS, Atom and JSON Feed links.
	Feeds []Link

	// Icons lists the page's icons; see BestIcon.
	Icons []Icon
	// Manifest is the URL of the web app manifest (<link rel=manifest>).
	Manifest string
}

// Media is an image or video from Open Graph or Twitter Card tags.
type Media struct {
	URL  string
	Type string // MIME type, if given
	// Width and Height are in pixels; 0 when not given.
	Width, Height int
	Alt           string
}

// Link is a discovery link: a feed or an oEmbed endpoint.
type Link struct {
	URL   string
	Type  string // MIME type, such as application/rss+xml
	Title string
}

// Icon is one icon a page offers.
type Icon struct {
	URL string
	// Rel is where it came from: "icon", "apple-touch-icon",
	// "manifest" or "fallback" (the implied /favicon.ico).
	Rel  string
	Type string // MIME type, if given
	// Sizes are the declared sizes, in pixels; empty when not given.
	Sizes []Size
	// Scalable is set for sizes="any" (usually an SVG icon).
	Scalable bool
	// Purpose is a manifest icon's purpose ("any", "maskable",
	// "monochrome", space-separated); empty for other icons.
	Purpose string
}

// Size is an icon size in pixels.
type Size struct{ Width, Height int }

// Image returns the first image, or nil when there is none.
func (p *Page) Image() *Media {
	if len(p.Images) == 0 {
		return nil
	}
	return &p.Images[0]
}

// FromDocument reads the metadata from a parsed document. pageURL is the
// page's URL, used to resolve relative URLs and for the /favicon.ico
// fallback; with nil, relative URLs are kept as written and no fallback
// is added. Use it when the document is already parsed; it does not
// stop at <body>.
func FromDocument(doc *html.Node, pageURL *url.URL) *Page {
	c := collector{page: &Page{}, base: pageURL, pageURL: pageURL}
	if pageURL != nil {
		c.page.URL = pageURL.String()
	}
	c.run(doc)
	return c.page
}

type collector struct {
	page *Page
	// base resolves relative URLs (<base href> overrides it); pageURL is
	// the document's own URL, whose origin the /favicon.ico fallback
	// uses, as browsers do.
	base, pageURL *url.URL
	// From <title>, <meta name=...> and Twitter tags: fallbacks.
	docTitle, twTitle, metaDesc, twDesc, appName, ogURL string
	twImage, twPlayer                                   Media
	baseSet, hasIconLink                                bool
	// cur is the og:image or og:video that structured properties
	// (og:image:width ...) apply to; nil before the first one.
	cur *Media
}

func (c *collector) run(doc *html.Node) {
	for n := range doc.All() {
		if !n.IsHTML() {
			continue
		}
		switch n.Data {
		case "base":
			if href, ok := n.Attrib("href"); ok && !c.baseSet {
				c.baseSet = true
				if u, err := url.Parse(strings.TrimSpace(href)); err == nil {
					if c.base != nil {
						u = c.base.ResolveReference(u)
					}
					if u.IsAbs() {
						c.base = u
					}
				}
			}
		case "title":
			if c.docTitle == "" {
				c.docTitle = clean(n.Text())
			}
		case "meta":
			c.meta(n)
		case "link":
			c.link(n)
		}
	}
	p := c.page
	p.Title = first(p.Title, c.twTitle, c.docTitle)
	p.Description = first(p.Description, c.twDesc, c.metaDesc)
	p.SiteName = first(p.SiteName, c.appName)
	p.Canonical = first(p.Canonical, c.ogURL)
	if c.twImage.URL != "" {
		addMedia(&p.Images, c.twImage)
	}
	if c.twPlayer.URL != "" {
		c.twPlayer.Type = "text/html"
		addMedia(&p.Videos, c.twPlayer)
	}
	// JSON oEmbed first: it is the one most clients read.
	for i := 1; i < len(p.OEmbed); i++ {
		if strings.Contains(p.OEmbed[i].Type, "json") && !strings.Contains(p.OEmbed[0].Type, "json") {
			p.OEmbed[0], p.OEmbed[i] = p.OEmbed[i], p.OEmbed[0]
			break
		}
	}
	if pu := c.pageURL; !c.hasIconLink && pu != nil && (pu.Scheme == "http" || pu.Scheme == "https") && len(p.Icons) < MaxItems {
		u := url.URL{Scheme: pu.Scheme, Host: pu.Host, Path: "/favicon.ico"}
		p.Icons = append(p.Icons, Icon{URL: u.String(), Rel: "fallback", Type: "image/x-icon"})
	}
}

func (c *collector) meta(n *html.Node) {
	key, ok := n.Attrib("property")
	if !ok || strings.TrimSpace(key) == "" {
		key, _ = n.Attrib("name")
	}
	key = strings.ToLower(strings.TrimSpace(key))
	if key == "" {
		return
	}
	val, _ := n.Attrib("content")
	p := c.page
	switch key {
	case "og:title":
		setOnce(&p.Title, val)
	case "og:description":
		setOnce(&p.Description, val)
	case "og:site_name":
		setOnce(&p.SiteName, val)
	case "og:type":
		setOnce(&p.Type, val)
	case "og:url":
		if c.ogURL == "" {
			c.ogURL = c.resolve(val)
		}
	case "description":
		setOnce(&c.metaDesc, val)
	case "application-name":
		setOnce(&c.appName, val)
	case "twitter:title":
		setOnce(&c.twTitle, val)
	case "twitter:description":
		setOnce(&c.twDesc, val)
	case "twitter:card":
		setOnce(&p.TwitterCard, val)
	case "twitter:image", "twitter:image:src":
		if c.twImage.URL == "" {
			c.twImage.URL = c.resolve(val)
		}
	case "twitter:image:alt":
		setOnce(&c.twImage.Alt, val)
	case "twitter:player":
		if c.twPlayer.URL == "" {
			c.twPlayer.URL = c.resolve(val)
		}
	case "twitter:player:width":
		setInt(&c.twPlayer.Width, val)
	case "twitter:player:height":
		setInt(&c.twPlayer.Height, val)
	case "og:image", "og:image:url", "og:video", "og:video:url":
		list := &p.Images
		if strings.HasPrefix(key, "og:video") {
			list = &p.Videos
		}
		u := c.resolve(val)
		// og:image:url repeating og:image names the same image.
		if c.cur != nil && u == c.cur.URL && len(*list) > 0 && c.cur == &(*list)[len(*list)-1] {
			return
		}
		c.cur = nil
		if u != "" && addMedia(list, Media{URL: u}) {
			c.cur = &(*list)[len(*list)-1]
		}
	default:
		if c.cur == nil {
			return
		}
		var prop string
		if s, ok := strings.CutPrefix(key, "og:image:"); ok {
			if len(p.Images) == 0 || c.cur != &p.Images[len(p.Images)-1] {
				return
			}
			prop = s
		} else if s, ok := strings.CutPrefix(key, "og:video:"); ok {
			if len(p.Videos) == 0 || c.cur != &p.Videos[len(p.Videos)-1] {
				return
			}
			prop = s
		} else {
			return
		}
		switch prop {
		case "secure_url":
			// Prefer the https URL when the page gave both.
			if u := c.resolve(val); strings.HasPrefix(u, "https:") {
				c.cur.URL = u
			}
		case "type":
			setOnce(&c.cur.Type, val)
		case "width":
			setInt(&c.cur.Width, val)
		case "height":
			setInt(&c.cur.Height, val)
		case "alt":
			setOnce(&c.cur.Alt, val)
		}
	}
}

func (c *collector) link(n *html.Node) {
	rel, _ := n.Attrib("rel")
	href, ok := n.Attrib("href")
	if !ok {
		return
	}
	typ, _ := n.Attrib("type")
	typ = strings.ToLower(strings.TrimSpace(typ))
	if i := strings.IndexByte(typ, ';'); i >= 0 {
		typ = strings.TrimSpace(typ[:i])
	}
	title, _ := n.Attrib("title")
	var isIcon, isApple, isAlt, isCanon, isManifest bool
	for _, r := range strings.Fields(strings.ToLower(rel)) {
		switch r {
		case "icon":
			isIcon = true
		case "apple-touch-icon", "apple-touch-icon-precomposed":
			isApple = true
		case "alternate":
			isAlt = true
		case "canonical":
			isCanon = true
		case "manifest":
			isManifest = true
		}
	}
	p := c.page
	u := c.resolve(href)
	if isIcon {
		c.hasIconLink = true
	}
	if u == "" {
		return
	}
	switch {
	case isIcon || isApple:
		ic := Icon{URL: u, Rel: "icon", Type: typ}
		if !isIcon {
			ic.Rel = "apple-touch-icon"
		}
		sizes, _ := n.Attrib("sizes")
		ic.Sizes, ic.Scalable = ParseSizes(sizes)
		if len(p.Icons) < MaxItems {
			p.Icons = append(p.Icons, ic)
		}
	case isCanon:
		if p.Canonical == "" {
			p.Canonical = u
		}
	case isManifest:
		if p.Manifest == "" {
			p.Manifest = u
		}
	case isAlt:
		l := Link{URL: u, Type: typ, Title: clean(title)}
		switch typ {
		case "application/rss+xml", "application/atom+xml", "application/feed+json":
			addLink(&p.Feeds, l)
		case "application/json+oembed", "text/xml+oembed", "application/xml+oembed":
			addLink(&p.OEmbed, l)
		}
	}
}

// resolve makes ref absolute against the base and keeps only http,
// https and data URLs (and relative ones when there is no base).
func (c *collector) resolve(ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ""
	}
	u, err := url.Parse(ref)
	if err != nil {
		return ""
	}
	if c.base != nil {
		u = c.base.ResolveReference(u)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "data":
	case "":
		if c.base != nil {
			return ""
		}
	default:
		return ""
	}
	return u.String()
}

// ParseSizes parses an HTML sizes attribute (or a manifest icon's sizes
// member): space-separated "WxH" tokens (the x in either case) or "any".
// Invalid tokens are skipped; at most MaxItems sizes are returned.
func ParseSizes(s string) (sizes []Size, scalable bool) {
	for _, tok := range strings.Fields(s) {
		if strings.EqualFold(tok, "any") {
			scalable = true
			continue
		}
		w, h, ok := strings.Cut(strings.ToLower(tok), "x")
		if !ok {
			continue
		}
		wi, ok1 := dim(w)
		hi, ok2 := dim(h)
		if ok1 && ok2 && len(sizes) < MaxItems {
			sizes = append(sizes, Size{wi, hi})
		}
	}
	return sizes, scalable
}

// dim parses a positive pixel count of at most 5 digits.
func dim(s string) (int, bool) {
	if s == "" || len(s) > 5 {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 || s[0] < '0' || s[0] > '9' {
		return 0, false
	}
	return n, true
}

func setInt(dst *int, s string) {
	if *dst != 0 {
		return
	}
	if n, ok := dim(strings.TrimSpace(s)); ok {
		*dst = n
	}
}

func addMedia(list *[]Media, m Media) bool {
	if len(*list) >= MaxItems {
		return false
	}
	for _, e := range *list {
		if e.URL == m.URL {
			return false
		}
	}
	*list = append(*list, m)
	return true
}

func addLink(list *[]Link, l Link) {
	if len(*list) >= MaxItems {
		return
	}
	for _, e := range *list {
		if e.URL == l.URL {
			return
		}
	}
	*list = append(*list, l)
}

func setOnce(dst *string, s string) {
	if *dst == "" {
		*dst = clean(s)
	}
}

func first(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

// clean collapses white space and cuts s to MaxText bytes.
func clean(s string) string {
	if len(s) > 4*MaxText {
		s = s[:4*MaxText]
	}
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > MaxText {
		i := MaxText
		for i > 0 && !utf8.RuneStart(s[i]) {
			i--
		}
		s = s[:i]
	}
	return strings.ToValidUTF8(s, "\uFFFD")
}
