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
// first <body start tag outside a <template>, so a large page costs at
// most that much; a head cut off by the limit still gives what came
// before the cut. The HTML is parsed by web/html, which bounds its own work. Every list in
// a Page holds at most MaxItems entries and every icon at most MaxItems
// sizes; text values are cut to MaxText bytes. Fetch reads a web app
// manifest only when Options.FollowManifest is set, at most
// DefaultMaxManifestBytes of it. A page with a very long base URL and
// thousands of links has only the first of them resolved.
//
// Parse and Fetch stop at the body because metadata belongs in the head.
// A few sites put some in the body all the same; to read that too, parse
// the whole page with web/html and call FromDocument.
//
// # Choices
//
// Title is og:title, then twitter:title, then <title>. Description is
// og:description, then twitter:description, then <meta name=description>.
// SiteName is og:site_name, then <meta name=application-name>.
// Canonical is <link rel=canonical>, then og:url. Of a tag written twice
// the first wins, as the Open Graph protocol asks. Meta keys are read
// from the property attribute, then the name attribute, so the common
// <meta name="og:title"> mistake still works; a twitter: tag without
// content is read from value. og:image:secure_url replaces the URL of
// its image, whether the site writes it after the image or before.
//
// URLs are resolved as browsers resolve them (the URL Standard, see
// net/url in this module) against the first <base href>, so they come
// out in that standard's form ("https://example.com/", not
// "HTTPS://Example.com:443"). Only http and https URLs are kept, and,
// for icons and images, data URLs.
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
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
//
// Checked on 1,565 saved pages of real sites against what Chrome 159
// reads in them, and compared with open-graph-scraper; ParseManifest was
// compared with Chrome's manifest reader on generated manifests. Fetch
// is tested against a local server only.
package pagemeta

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	weburl "git.radon.win/radon/radgo/radlib/net/url"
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

// maxResolveBytes bounds the work of resolving one page's URLs: each
// costs a copy of the base URL, which the page chooses, so a long
// <base href> and many links would otherwise take quadratic time.
// Past it, further URLs are left out.
const maxResolveBytes = 16 << 20

// ErrNotHTML is returned by Fetch when the response is not an HTML
// document (its Content-Type is set and is neither text/html nor
// application/xhtml+xml). A URL that is itself a feed gives this error.
var ErrNotHTML = errors.New("pagemeta: not an HTML document")

// Page is the metadata of one page. Fields the page does not provide
// are empty. URL fields are absolute when the page URL was known.
type Page struct {
	// URL is the page URL the relative URLs were resolved against (after
	// redirects, for Fetch), before any <base href>, without a user name
	// and password.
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
// is added. A user name and password in pageURL are left out of Page.URL and
// of the links resolved against it. Use it when the document is already
// parsed; it does not stop at <body>.
func FromDocument(doc *html.Node, pageURL *url.URL) *Page {
	c := collector{page: &Page{}, base: standardURL(pageURL), pageURL: standardURL(pageURL)}
	if pageURL != nil {
		u := *pageURL
		u.User = nil
		c.page.URL = u.String()
	}
	c.run(doc)
	return c.page
}

type collector struct {
	page *Page
	// base resolves relative URLs (<base href> overrides it); pageURL is
	// the document's own URL, whose origin the /favicon.ico fallback
	// uses, as browsers do.
	base, pageURL *weburl.URL
	// baseLen is the length of base, and spent its sum over the URLs
	// resolved so far.
	baseLen, spent int
	// From <title>, <meta name=...> and Twitter tags: fallbacks.
	docTitle, twTitle, metaDesc, twDesc, appName, ogURL string
	twImage, twPlayer                                   Media
	hasIconLink                                         bool
	// og:image:secure_url and og:video:secure_url.
	imageSecure, videoSecure secureURL
	// cur is the og:image or og:video that structured properties
	// (og:image:width ...) apply to; nil before the first one.
	cur *Media
}

// secureURL pairs an og:image:secure_url or og:video:secure_url with
// its image or video. Open Graph puts it after the one it belongs to,
// but some sites (TYPO3's among them) write it before.
type secureURL struct {
	before bool   // this page writes it before
	held   string // waiting for the next image or video
	of     string // the URL it replaced in the current one
}

// standardURL converts u to the URL Standard's form, which is what
// browsers resolve against; nil when there is none. It leaves out a user
// name and password: they are for fetching the page or manifest, and would
// end up in every link of it.
func standardURL(u *url.URL) *weburl.URL {
	if u == nil {
		return nil
	}
	w, err := weburl.Parse(u.String())
	if err != nil {
		return nil
	}
	w.Username, w.Password = "", ""
	return w
}

// setBase applies the first <base href>, which governs every URL of the
// document, those written before it too.
func (c *collector) setBase(doc *html.Node) {
	for n := range doc.All() {
		if !n.IsHTML("base") {
			continue
		}
		href, ok := n.Attrib("href")
		if !ok {
			continue
		}
		if u, err := weburl.ParseRef(href, c.base); err == nil && u.Scheme != "data" && u.Scheme != "javascript" {
			c.base = u
		}
		return
	}
}

func (c *collector) run(doc *html.Node) {
	c.setBase(doc)
	for n := range doc.All() {
		if !n.IsHTML() {
			continue
		}
		switch n.Data {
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
		u := pu.Clone()
		u.Path, u.Query, u.Fragment = []string{"favicon.ico"}, nil, nil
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
	val, ok := n.Attrib("content")
	if !ok && strings.HasPrefix(key, "twitter:") {
		val, _ = n.Attrib("value") // Twitter's early form, still common
	}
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
			c.twImage.URL = c.resolveImage(val)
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
		list, resolve := &p.Images, c.resolveImage
		if strings.HasPrefix(key, "og:video") {
			list, resolve = &p.Videos, c.resolve
		}
		u := resolve(val)
		s := c.secure(key)
		// og:image:url repeating og:image names the same image.
		if c.cur != nil && u != "" && (u == c.cur.URL || u == s.of) && len(*list) > 0 && c.cur == &(*list)[len(*list)-1] {
			return
		}
		c.cur, s.of = nil, ""
		if u == "" {
			return
		}
		if s.held != "" {
			if !strings.HasPrefix(u, "https:") {
				u, s.of = s.held, u
			}
			s.held = ""
		}
		if addMedia(list, Media{URL: u}) {
			c.cur = &(*list)[len(*list)-1]
		}
	case "og:image:secure_url", "og:video:secure_url":
		u := c.resolve(val)
		if !strings.HasPrefix(u, "https:") {
			return
		}
		s, list := c.secure(key), p.Images
		if strings.HasPrefix(key, "og:video") {
			list = p.Videos
		}
		switch {
		case len(list) == 0 || s.before:
			s.before, s.held = true, u
		case c.cur == &list[len(list)-1]:
			s.of, c.cur.URL = c.cur.URL, u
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

func (c *collector) secure(key string) *secureURL {
	if strings.HasPrefix(key, "og:video") {
		return &c.videoSecure
	}
	return &c.imageSecure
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
	if isIcon {
		c.hasIconLink = true
	}
	var feed, oembed bool
	switch typ {
	case "application/rss+xml", "application/atom+xml", "application/feed+json":
		feed = isAlt
	case "application/json+oembed", "text/xml+oembed", "application/xml+oembed":
		oembed = isAlt
	}
	if !(isIcon || isApple || isCanon || isManifest || feed || oembed) {
		return // a style sheet or the like: nothing to resolve
	}
	resolve := c.resolve
	if isIcon || isApple {
		resolve = c.resolveImage
	}
	u := resolve(href)
	if u == "" {
		return
	}
	switch {
	case isIcon || isApple:
		ic := Icon{URL: u, Rel: "icon", Type: clean(typ)}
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
	case feed:
		addLink(&p.Feeds, Link{URL: u, Type: typ, Title: clean(title)})
	case oembed:
		addLink(&p.OEmbed, Link{URL: u, Type: typ, Title: clean(title)})
	}
}

// resolve makes ref absolute against the base, as a browser does (the
// URL Standard), and keeps only http and https URLs (and relative ones
// when there is no base).
func (c *collector) resolve(ref string) string {
	if u := c.resolveImage(ref); !strings.HasPrefix(u, "data:") {
		return u
	}
	return ""
}

// resolveImage is resolve for icons and images, which may also be data
// URLs.
func (c *collector) resolveImage(ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ""
	}
	if c.base != nil {
		if c.baseLen == 0 {
			c.baseLen = len(c.base.Href())
		}
		if c.spent += c.baseLen; c.spent > maxResolveBytes {
			return ""
		}
	}
	u, err := weburl.ParseRef(ref, c.base)
	if err != nil {
		// Without a base a relative URL is kept as written.
		if r, err := url.Parse(ref); c.base == nil && err == nil && r.Scheme == "" {
			return r.String()
		}
		return ""
	}
	switch u.Scheme {
	case "http", "https", "data":
		return u.Href()
	}
	return ""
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
