package odf

import (
	"maps"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/doc/docx"
	"git.radon.win/radon/radgo/radlib/doc/internal/pagehook"
)

// The comments, headers and footers of a text document.

// maxComments is the most comments read from a document.
const maxComments = 1 << 16

const nsLOExt = "urn:org:documentfoundation:names:experimental:office:xmlns:loext:1.0"

// annotationEnds collects the names of the annotation ends below e, but
// for those in deleted text, which is not read: a comment ending there is
// one on a point.
func annotationEnds(e *node, names map[string]bool) {
	if e.is(nsOffice, "annotation-end") {
		names[e.attr(nsOffice, "name")] = true
	}
	for _, k := range e.kids {
		if k.name != "" && !k.is(nsText, "tracked-changes") {
			annotationEnds(k, names)
		}
	}
}

// annotation reads an office:annotation or office:annotation-end element
// and returns its marker runs.
func (t *textReader) annotation(e *node, link string) []docx.Run {
	if t.inComment || t.inHeader {
		return nil
	}
	name := e.attr(nsOffice, "name")
	switch e.name {
	case "annotation-end":
		id := t.open[name]
		if id == 0 {
			return nil
		}
		delete(t.open, name)
		return []docx.Run{{CommentEnd: id, Link: link}}
	case "annotation":
		if len(t.doc.Comments) >= maxComments {
			return nil
		}
		c := &docx.Comment{
			Author:   e.child(nsDC, "creator").textContent0(),
			Initials: e.child(nsMeta, "creator-initials").textContent0(),
			Date:     parseTime(strings.TrimSpace(e.child(nsDC, "date").textContent0())),
		}
		if c.Initials == "" {
			c.Initials = e.child(nsLOExt, "sender-initials").textContent0()
		}
		c.Done = e.attr(nsLOExt, "resolved") == "true"
		t.inComment = true
		saved := t.lastList
		t.lastList = nil
		c.Blocks = t.blocks(e, nil)
		t.lastList = saved
		t.inComment = false
		if t.doc.Comments == nil {
			t.doc.Comments = map[int]*docx.Comment{}
		}
		id := len(t.doc.Comments) + 1
		t.doc.Comments[id] = c
		if name != "" && t.names[name] == 0 {
			if t.names == nil {
				t.names = map[string]int{}
			}
			t.names[name] = id
		}
		if parent := e.attr(nsLOExt, "parent-name"); parent != "" {
			if t.parents == nil {
				t.parents = map[int]string{}
			}
			t.parents[id] = parent
		}
		runs := []docx.Run{{CommentStart: id, Link: link}}
		if name == "" || !t.ends[name] || t.open[name] != 0 {
			return append(runs, docx.Run{CommentEnd: id, Link: link})
		}
		if t.open == nil {
			t.open = map[string]int{}
		}
		t.open[name] = id
		return runs
	}
	return nil
}

// threads sets the Parent of the replies. It runs after the whole text
// is read, as LibreOffice writes a reply before the comment it answers.
// A name that no comment has, and a circle of names, leave Parent 0.
func (t *textReader) threads() {
	for id, name := range t.parents {
		t.doc.Comments[id].Parent = t.names[name]
	}
	// done holds the comments whose chain of parents is known to end.
	done := map[int]bool{}
	for _, id := range slices.Sorted(maps.Keys(t.parents)) {
		var path []int
		onPath := map[int]bool{}
		cur := id
		for cur != 0 && !done[cur] && !onPath[cur] {
			onPath[cur] = true
			path = append(path, cur)
			cur = t.doc.Comments[cur].Parent
		}
		if cur != 0 && onPath[cur] {
			t.doc.Comments[path[len(path)-1]].Parent = 0
		}
		for _, p := range path {
			done[p] = true
		}
	}
}

// masterPage returns the master page the document starts with: the one
// its first paragraph or table asks for, else "Standard", else the first.
// It also returns the page that follows it when that is another one.
func (t *textReader) masterPage(body *node) (first, next *node) {
	masters := t.p.styles.child(nsOffice, "master-styles")
	if masters == nil {
		return nil, nil
	}
	byName := map[string]*node{}
	for _, m := range masters.kids {
		if m.is(nsStyle, "master-page") {
			if first == nil {
				first = m
			}
			byName[m.attr(nsStyle, "name")] = m
		}
	}
	if m := byName["Standard"]; m != nil {
		first = m
	}
	if name := startMaster(t.p, body); byName[name] != nil {
		first = byName[name]
	}
	if n := byName[first.attr(nsStyle, "next-style-name")]; n != nil && n != first {
		next = n
	}
	return first, next
}

// startMaster returns the master page named by the style of the body's
// first paragraph or table, or "".
func startMaster(p *pkg, body *node) string {
	var style, family string
	var find func(e *node, depth int) bool
	find = func(e *node, depth int) bool {
		for _, k := range e.kids {
			switch {
			case k.is(nsText, "p"), k.is(nsText, "h"):
				style, family = k.attr(nsText, "style-name"), "paragraph"
				return true
			case k.is(nsTable, "table"):
				style, family = k.attr(nsTable, "style-name"), "table"
				return true
			case k.is(nsText, "list"), k.is(nsText, "list-item"), k.is(nsText, "list-header"), k.is(nsText, "section"):
				if depth < 32 && find(k, depth+1) {
					return true
				}
			}
		}
		return false
	}
	if !find(body, 0) || style == "" {
		return ""
	}
	for _, doc := range []*node{p.content, p.styles} {
		for _, group := range []string{"automatic-styles", "styles"} {
			c := doc.child(nsOffice, group)
			if c == nil {
				continue
			}
			for _, s := range c.kids {
				if s.is(nsStyle, "style") && s.attr(nsStyle, "family") == family && s.attr(nsStyle, "name") == style {
					return s.attr(nsStyle, "master-page-name")
				}
			}
		}
	}
	return ""
}

// readHeaders fills Document.Section when the document's page has headers
// or footers.
func (t *textReader) readHeaders(body *node) {
	if t.p.styles == nil {
		return
	}
	mp, next := t.masterPage(body)
	if mp == nil {
		return
	}
	shown := func(m *node, tag string) *node {
		e := m.child(nsStyle, tag)
		if e == nil {
			e = m.child(nsLOExt, tag)
		}
		if e == nil || e.attr(nsStyle, "display") == "false" {
			return nil
		}
		return e
	}
	has := false
	for _, m := range []*node{mp, next} {
		for _, tag := range []string{"header", "footer", "header-left", "footer-left", "header-first", "footer-first"} {
			has = has || m != nil && shown(m, tag) != nil
		}
	}
	if !has {
		// Document.Margins says one margin for every side, and not 0:
		// a page it can't say goes into Section.
		p := t.pageSetup(mp)
		if m := p.Margins; p.Size.Width > 0 && p.Size.Height > 0 &&
			(m.Left <= 0 || m.Top != m.Left || m.Right != m.Left || m.Bottom != m.Left) {
			t.setPage(&docx.Section{Page: p})
		}
		return
	}
	// Headers have the styles of styles.xml, whose names the body's
	// automatic styles may use for other things.
	saved, savedList := t.styles, t.lastList
	t.styles, t.lastList = newStyles(&pkg{styles: t.p.styles}), nil
	t.inHeader = true
	read := func(e *node) []docx.Block {
		if e == nil {
			return nil
		}
		blocks := t.blocks(e, nil)
		if blocks == nil {
			blocks = []docx.Block{}
		}
		return blocks
	}
	def := mp
	if next != nil {
		def = next
	}
	side := func(tag string) docx.HeaderFooter {
		hf := docx.HeaderFooter{Default: read(shown(def, tag)), Even: read(shown(def, tag+"-left"))}
		if next != nil {
			// A first page of its own, followed by the others.
			hf.First = read(shown(mp, tag))
			if hf.First == nil {
				hf.First = []docx.Block{}
			}
		} else {
			hf.First = read(shown(mp, tag+"-first"))
		}
		return hf
	}
	s := &docx.Section{Header: side("header"), Footer: side("footer")}
	t.inHeader = false
	t.styles, t.lastList = saved, savedList

	s.Page = t.pageSetup(def)
	t.setPage(s)
}

// setPage makes s the document's section, with PageSize and Margins to
// match.
func (t *textReader) setPage(s *docx.Section) {
	t.doc.Section = s
	if s.Page.Size.Width > 0 && s.Page.Size.Height > 0 {
		t.doc.PageSize = s.Page.Size
		t.doc.Margins = s.Page.Margins.Left
	}
}

// pageSetup reads the page layout of a master page. ODF measures the
// margins to the header and footer, Word to the text. As LibreOffice
// writes and lays it out, the svg:height of an ODF header is all it
// takes, spacing to the text included, and its fo:min-height is at least
// that spacing.
func (t *textReader) pageSetup(mp *node) docx.PageSetup {
	var p docx.PageSetup
	name := mp.attr(nsStyle, "page-layout-name")
	auto := t.p.styles.child(nsOffice, "automatic-styles")
	if auto == nil {
		return p
	}
	for _, pl := range auto.kids {
		if !pl.is(nsStyle, "page-layout") || pl.attr(nsStyle, "name") != name {
			continue
		}
		props := pl.child(nsStyle, "page-layout-properties")
		margin := func(side string) float64 {
			if v := props.attr(nsFO, "margin-"+side); v != "" {
				return length(v)
			}
			return length(props.attr(nsFO, "margin"))
		}
		p.Size = docx.PageSize{Width: length(props.attr(nsFO, "page-width")), Height: length(props.attr(nsFO, "page-height"))}
		p.Landscape = props.attr(nsStyle, "print-orientation") == "landscape"
		p.Margins = docx.PageMargins{Top: margin("top"), Right: margin("right"), Bottom: margin("bottom"), Left: margin("left")}
		height := func(style, spacing string) float64 {
			h := pl.child(nsStyle, style).child(nsStyle, "header-footer-properties")
			v := length(h.attr(nsFO, "min-height"))
			if v == 0 {
				if fixed := length(h.attr(nsSVG, "height")); fixed > 0 {
					return fixed
				}
			}
			// The spacing alone is the least it can be when no height
			// is given.
			return max(v, length(h.attr(nsFO, spacing)))
		}
		has := func(tag string) bool {
			e := mp.child(nsStyle, tag)
			return e != nil && e.attr(nsStyle, "display") != "false"
		}
		if has("header") {
			p.Header = p.Margins.Top
			p.Margins.Top += height("header-style", "margin-bottom")
		}
		if has("footer") {
			p.Footer = p.Margins.Bottom
			p.Margins.Bottom += height("footer-style", "margin-top")
		}
		// A layout that gives margins of 0 means it: without this, 0
		// would be written as the default.
		stated := false
		for _, a := range []string{"margin", "margin-top", "margin-right", "margin-bottom", "margin-left"} {
			stated = stated || props.attr(nsFO, a) != ""
		}
		pagehook.SetZeros(&p, stated && p.Margins == (docx.PageMargins{}),
			has("header") && p.Header == 0, has("footer") && p.Footer == 0)
		break
	}
	return p
}
