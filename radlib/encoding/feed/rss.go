package feed

import (
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ctx is the state shared while one feed is built.
type ctx struct {
	l        *Options
	fallback *url.URL // the feed's self link, used when no base is known
}

func (c *ctx) url(n *node, ref string) string {
	b := n.base
	if b == nil {
		b = c.fallback
	}
	return resolve(b, ref)
}

// rssChild returns the child local in no namespace or the RSS 1.0 one.
func rssChild(n *node, local string) *node {
	for _, k := range n.kids {
		if !k.isText && k.local == local && (k.ns == nsNone || k.ns == nsRSS1) {
			return k
		}
	}
	return nil
}

func rssText(n *node, local string) string {
	if c := rssChild(n, local); c != nil {
		return c.plain()
	}
	return ""
}

// dropNS moves the elements of namespace ns in n's tree to no
// namespace.
func dropNS(n *node, ns string) {
	if n.ns == ns {
		n.ns = nsNone
	}
	for _, k := range n.kids {
		if !k.isText {
			dropNS(k, ns)
		}
	}
}

func parseRSS(root *node, l *Options) (*Feed, error) {
	// Some RSS documents give their own elements a default namespace,
	// such as http://backend.userland.com/rss2. A namespace the package
	// knows (its short name has no ':') means something else.
	if strings.Contains(root.ns, ":") {
		dropNS(root, root.ns)
	}
	f := &Feed{Format: FormatRSS, Version: root.attr("version")}
	ch := rssChild(root, "channel")
	// Items normally sit in the channel; some feeds put them beside it,
	// or have no channel at all.
	var items []*node
	if ch != nil {
		items = rssItems(ch)
	}
	items = append(items, rssItems(root)...)
	if err := checkItems(len(items), l); err != nil {
		return nil, err
	}
	c := &ctx{l: l}
	if ch != nil {
		rssChannel(c, f, ch, root)
	}
	for _, n := range items {
		f.Items = append(f.Items, rssItem(c, n))
	}
	return f, nil
}

func parseRDF(root *node, l *Options) (*Feed, error) {
	f := &Feed{Format: FormatRDF, Version: "1.0"}
	if strings.Contains(root.attr("xmlns"), "netscape.com/rdf/simple/0.9") {
		f.Version = "0.90"
	}
	ch := rssChild(root, "channel")
	items := rssItems(root)
	if ch != nil {
		items = append(items, rssItems(ch)...)
	}
	if err := checkItems(len(items), l); err != nil {
		return nil, err
	}
	c := &ctx{l: l}
	if ch != nil {
		rssChannel(c, f, ch, root)
	}
	for _, n := range items {
		it := rssItem(c, n)
		if it.ID == "" {
			it.ID = n.attrNS(nsRDF, "about")
		}
		f.Items = append(f.Items, it)
	}
	return f, nil
}

func rssItems(n *node) []*node {
	var out []*node
	for _, k := range n.kids {
		if !k.isText && k.local == "item" && (k.ns == nsNone || k.ns == nsRSS1) {
			out = append(out, k)
		}
	}
	return out
}

// attrNS returns the attribute ns:local.
func (n *node) attrNS(ns, local string) string {
	for _, a := range n.attrs {
		if a.Name.Space == ns && a.Name.Local == local {
			return strings.TrimSpace(a.Value)
		}
	}
	return ""
}

// rssChannel fills f from an RSS channel; root is where an RSS 1.0
// image element lives.
func rssChannel(c *ctx, f *Feed, ch, root *node) {
	for _, k := range ch.elems() {
		if k.ns == nsAtom && k.local == "link" {
			switch k.attr("rel") {
			case "self":
				if f.FeedURL == "" {
					f.FeedURL = k.attr("href")
					c.fallback = parseBase(f.FeedURL)
				}
			case "next":
				if f.NextURL == "" {
					f.NextURL = k.attr("href")
				}
			}
		}
	}
	if f.FeedURL != "" && ch.base != nil {
		f.FeedURL = resolve(ch.base, f.FeedURL)
	}
	f.NextURL = c.url(ch, f.NextURL)
	f.Title = rssText(ch, "title")
	f.Link = c.url(ch, rssText(ch, "link"))
	f.Description = rssText(ch, "description")
	if f.Description != "" {
		f.Description = collapse(stripTags(f.Description))
	}
	f.Language = rssText(ch, "language")
	if f.Language == "" {
		f.Language = ch.attrNS(nsXML, "lang")
	}
	f.Copyright = rssText(ch, "copyright")
	f.Generator = rssText(ch, "generator")
	f.Published = parseDateOrZero(rssText(ch, "pubDate"))
	f.Updated = parseDateOrZero(rssText(ch, "lastBuildDate"))
	if f.Updated.IsZero() {
		f.Updated = firstDate(ch, nsAtom, "updated", nsDC, "modified")
	}
	if s := rssText(ch, "managingEditor"); s != "" {
		f.Authors = append(f.Authors, parsePerson(s))
	} else if s := rssText(ch, "author"); s != "" {
		f.Authors = append(f.Authors, parsePerson(s))
	}
	for _, k := range ch.elems() {
		switch {
		case k.local == "category" && (k.ns == nsNone || k.ns == nsRSS1):
			if s := k.plain(); s != "" {
				f.Categories = append(f.Categories, s)
			}
		case k.ns == nsDC:
			switch k.local {
			case "creator", "author":
				if s := k.plain(); s != "" && len(f.Authors) == 0 {
					f.Authors = append(f.Authors, parsePerson(s))
				}
			case "date":
				if f.Updated.IsZero() {
					f.Updated = parseDateOrZero(k.plain())
				}
			case "rights":
				if f.Copyright == "" {
					f.Copyright = k.plain()
				}
			case "language":
				if f.Language == "" {
					f.Language = k.plain()
				}
			case "subject":
				if s := k.plain(); s != "" {
					f.Categories = append(f.Categories, s)
				}
			}
		}
	}
	if f.Title == "" {
		f.Title = ch.childText(nsDC, "title")
	}
	if f.Description == "" {
		f.Description = ch.childText(nsDC, "description")
	}
	if f.Language == "" {
		f.Language = root.attrNS(nsXML, "lang")
	}
	img := rssChild(ch, "image")
	if img != nil && !img.hasElems() {
		// RSS 1.0: <image rdf:resource="..."/> in the channel, the
		// element itself beside it.
		img = rssChild(root, "image")
	}
	if img != nil {
		if u := rssText(img, "url"); u != "" {
			f.Image = &Image{
				URL:    c.url(img, u),
				Title:  rssText(img, "title"),
				Link:   c.url(img, rssText(img, "link")),
				Width:  atoi(rssText(img, "width")),
				Height: atoi(rssText(img, "height")),
			}
		}
	}
	feedExt(c, f, ch)
}

func rssItem(c *ctx, n *node) *Item {
	it := &Item{}
	it.Title = rssText(n, "title")
	it.Link = c.url(n, rssText(n, "link"))
	if d := rssChild(n, "description"); d != nil {
		it.Summary = d.rssHTML()
	} else if d := n.child(nsDC, "description"); d != nil {
		it.Summary = d.rssHTML()
	}
	if it.Title == "" {
		it.Title = n.childText(nsDC, "title")
	}
	if g := rssChild(n, "guid"); g != nil {
		it.ID = g.plain()
		if it.Link == "" && !strings.EqualFold(g.attr("isPermaLink"), "false") &&
			(strings.HasPrefix(it.ID, "http://") || strings.HasPrefix(it.ID, "https://")) {
			it.Link = it.ID
		}
	}
	it.Published = parseDateOrZero(rssText(n, "pubDate"))
	if it.Published.IsZero() {
		it.Published = firstDate(n, nsDC, "date", nsDC, "issued", nsDC, "created")
	}
	it.Updated = firstDate(n, nsAtom, "updated", nsDC, "modified")
	if s := rssText(n, "author"); s != "" {
		it.Authors = append(it.Authors, parsePerson(s))
	}
	if parseBase(it.Link) != nil {
		it.Base = it.Link
	} else if n.base != nil {
		it.Base = n.base.String()
	} else if c.fallback != nil {
		it.Base = c.fallback.String()
	}
	encoded := false // Content is from content:encoded
	for _, k := range n.elems() {
		switch {
		case k.local == "category" && (k.ns == nsNone || k.ns == nsRSS1):
			if s := k.plain(); s != "" {
				it.Categories = append(it.Categories, s)
			}
		case k.local == "enclosure" && (k.ns == nsNone || k.ns == nsRSS1):
			if u := k.attr("url"); u != "" {
				it.Enclosures = append(it.Enclosures, Enclosure{
					URL:    c.url(k, u),
					Type:   k.attr("type"),
					Length: atoi64(k.attr("length")),
				})
			}
		case k.ns == nsContent && k.local == "encoded":
			// An empty one says nothing: it neither replaces
			// xhtml:body nor hides a later one.
			if s := k.rssHTML(); s != "" && !encoded {
				it.Content, encoded = s, true
			}
		case k.ns == nsDC:
			switch k.local {
			case "creator":
				if s := k.plain(); s != "" {
					it.Authors = append(it.Authors, parsePerson(s))
				}
			case "subject":
				if s := k.plain(); s != "" {
					it.Categories = append(it.Categories, s)
				}
			}
		case k.ns == nsXHTML && k.local == "body":
			if it.Content == "" {
				it.Content = k.rssHTML()
			}
		}
	}
	if len(it.Authors) == 0 { // not a Dublin Core element, but used
		if s := n.childText(nsDC, "author"); s != "" {
			it.Authors = []Person{parsePerson(s)}
		}
	}
	itemExt(c, it, n)
	return it
}

// firstDate returns the date of the first of the children of n, given as
// namespace and name pairs, that holds one.
func firstDate(n *node, names ...string) time.Time {
	for i := 0; i+1 < len(names); i += 2 {
		if t := parseDateOrZero(n.childText(names[i], names[i+1])); !t.IsZero() {
			return t
		}
	}
	return time.Time{}
}

// address returns s as an email address, without a "mailto:", or "".
func address(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 7 && strings.EqualFold(s[:7], "mailto:") {
		s = s[7:]
	}
	if i := strings.IndexByte(s, '@'); i <= 0 || i == len(s)-1 || strings.ContainsAny(s, " \t()<>") {
		return ""
	}
	return s
}

// parsePerson reads an RSS author: "joe@example.com (Joe Bloggs)",
// "Joe Bloggs (joe@example.com)", "Joe Bloggs <joe@example.com>", an
// address or a name.
func parsePerson(s string) Person {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '('); i > 0 && strings.HasSuffix(s, ")") {
		head := strings.TrimSpace(s[:i])
		tail := strings.TrimSpace(s[i+1 : len(s)-1])
		if email := address(head); email != "" {
			return Person{Email: email, Name: tail}
		}
		if email := address(tail); email != "" {
			return Person{Name: head, Email: email}
		}
	}
	if i := strings.IndexByte(s, '<'); i >= 0 && strings.HasSuffix(s, ">") {
		if email := address(s[i+1 : len(s)-1]); email != "" {
			return Person{Name: strings.Trim(strings.TrimSpace(s[:i]), `"`), Email: email}
		}
	}
	if email := address(s); email != "" {
		return Person{Email: email}
	}
	return Person{Name: s}
}

func atoi(s string) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func atoi64(s string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func parseDateOrZero(s string) time.Time {
	t, _ := ParseDate(s)
	return t
}
