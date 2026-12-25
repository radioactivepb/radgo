package feed

// atomChild returns the first child local in namespace ns (the root's
// Atom namespace) or, leniently, in no namespace.
func atomChild(ns string, n *node, local string) *node {
	for _, k := range n.kids {
		if !k.isText && k.local == local && (k.ns == ns || k.ns == nsNone) {
			return k
		}
	}
	return nil
}

func atomElems(ns string, n *node, local string) []*node {
	var out []*node
	for _, k := range n.kids {
		if !k.isText && k.local == local && (k.ns == ns || k.ns == nsNone) {
			out = append(out, k)
		}
	}
	return out
}

func atomText(ns string, n *node, local string) string {
	if k := atomChild(ns, n, local); k != nil {
		return k.plain()
	}
	return ""
}

func parseAtom(root *node, l *Options) (*Feed, error) {
	ns := root.ns
	if ns == nsNone {
		ns = nsAtom
	}
	f := &Feed{Format: FormatAtom, Version: "1.0"}
	if ns == nsAtom03 {
		f.Version = root.attr("version")
		if f.Version == "" {
			f.Version = "0.3"
		}
	}
	entries := atomElems(ns, root, "entry")
	if err := checkItems(len(entries), l); err != nil {
		return nil, err
	}
	c := &ctx{l: l}
	for _, k := range atomElems(ns, root, "link") {
		if k.attr("rel") == "self" && f.FeedURL == "" {
			f.FeedURL = c.url(k, k.attr("href"))
			c.fallback = parseBase(f.FeedURL)
		}
	}
	f.ID = atomText(ns, root, "id")
	f.Title = atomText(ns, root, "title")
	f.Description = atomText(ns, root, "subtitle")
	if f.Description == "" {
		f.Description = atomText(ns, root, "tagline")
	}
	for _, k := range atomElems(ns, root, "link") {
		switch rel := k.attr("rel"); rel {
		case "", "alternate":
			if f.Link == "" {
				f.Link = c.url(k, k.attr("href"))
			}
		case "next":
			if f.NextURL == "" {
				f.NextURL = c.url(k, k.attr("href"))
			}
		}
	}
	f.Language = root.attrNS(nsXML, "lang")
	f.Copyright = atomText(ns, root, "rights")
	if f.Copyright == "" {
		f.Copyright = atomText(ns, root, "copyright")
	}
	f.Generator = atomText(ns, root, "generator")
	f.Updated = parseDateOrZero(atomText(ns, root, "updated"))
	if f.Updated.IsZero() {
		f.Updated = parseDateOrZero(atomText(ns, root, "modified"))
	}
	f.Authors = atomPeople(c, ns, root)
	f.Categories = atomCategories(ns, root)
	if k := atomChild(ns, root, "icon"); k != nil {
		f.Icon = c.url(k, k.plain())
	}
	if k := atomChild(ns, root, "logo"); k != nil && k.plain() != "" {
		f.Image = &Image{URL: c.url(k, k.plain())}
	}
	feedExt(c, f, root)
	for _, e := range entries {
		f.Items = append(f.Items, atomEntry(c, ns, f, e))
	}
	return f, nil
}

func atomPeople(c *ctx, ns string, n *node) []Person {
	var out []Person
	for _, a := range atomElems(ns, n, "author") {
		p := Person{Name: atomText(ns, a, "name"), Email: atomText(ns, a, "email")}
		if k := atomChild(ns, a, "uri"); k != nil {
			p.URL = c.url(k, k.plain())
		} else if k := atomChild(ns, a, "url"); k != nil {
			p.URL = c.url(k, k.plain())
		}
		if p != (Person{}) {
			out = append(out, p)
		}
	}
	return out
}

func atomCategories(ns string, n *node) []string {
	var out []string
	for _, k := range atomElems(ns, n, "category") {
		s := k.attr("label")
		if s == "" {
			s = k.attr("term")
		}
		if s == "" { // term is required, but some feeds write text
			s = k.plain()
		}
		if s = collapse(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func atomEntry(c *ctx, ns string, f *Feed, n *node) *Item {
	it := &Item{ID: atomText(ns, n, "id"), Title: atomText(ns, n, "title")}
	for _, k := range atomElems(ns, n, "link") {
		href := k.attr("href")
		if href == "" {
			continue
		}
		switch k.attr("rel") {
		case "", "alternate":
			if it.Link == "" {
				it.Link = c.url(k, href)
			}
		case "enclosure":
			it.Enclosures = append(it.Enclosures, Enclosure{
				URL: c.url(k, href), Type: k.attr("type"),
				Length: atoi64(k.attr("length")), Title: k.attr("title"),
			})
		}
	}
	if k := atomChild(ns, n, "summary"); k != nil {
		it.Summary = k.atomHTML()
	}
	if k := atomChild(ns, n, "content"); k != nil && k.attr("src") == "" {
		it.Content = k.atomHTML()
		if k.base != nil {
			it.Base = k.base.String()
		}
	}
	if it.Base == "" {
		if n.base != nil {
			it.Base = n.base.String()
		} else if c.fallback != nil {
			it.Base = c.fallback.String()
		}
	}
	it.Published = parseDateOrZero(atomText(ns, n, "published"))
	if it.Published.IsZero() {
		it.Published = parseDateOrZero(atomText(ns, n, "issued"))
	}
	it.Updated = parseDateOrZero(atomText(ns, n, "updated"))
	if it.Updated.IsZero() {
		it.Updated = parseDateOrZero(atomText(ns, n, "modified"))
	}
	it.Authors = atomPeople(c, ns, n)
	if len(it.Authors) == 0 {
		if src := atomChild(ns, n, "source"); src != nil {
			it.Authors = atomPeople(c, ns, src)
		}
	}
	if len(it.Authors) == 0 && len(f.Authors) > 0 {
		// RFC 4287 4.2.1: an entry without authors has the feed's.
		it.Authors = append([]Person(nil), f.Authors...)
	}
	it.Categories = atomCategories(ns, n)
	for _, k := range n.elems() {
		if k.ns == nsDC && k.local == "creator" && len(it.Authors) == 0 {
			if s := k.plain(); s != "" {
				it.Authors = []Person{{Name: s}}
			}
		}
	}
	itemExt(c, it, n)
	return it
}
