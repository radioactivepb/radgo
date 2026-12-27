package odf

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/doc/docx"
	"git.radon.win/radon/radgo/radlib/doc/internal/pagehook"
)

// ReadTextFile reads an OpenDocument text file (.odt, .ott or flat
// .fodt); see ReadText.
func ReadTextFile(name string, opt *Options) (*docx.Document, error) {
	var d *docx.Document
	err := openFile(name, opt, func(r io.ReaderAt, size int64, opt *Options) error {
		var err error
		d, err = ReadText(r, size, opt)
		return err
	})
	return d, err
}

// ReadText reads an OpenDocument text document into the docx package's
// document model, so it can be turned into text (Document.Text),
// Markdown (Document.Markdown) or a Word file (Document.Write). It
// reads headings, paragraphs with character formatting resolved
// through styles, lists (nesting, numbering, start values), links,
// tables with merged cells, images, footnotes and endnotes, sections
// and indexes, comments, headers and footers, and the document
// properties. Tracked deletions are left out.
//
// Comments (annotations) are Document.Comments, marked in the text by
// runs with CommentStart and CommentEnd, as docx.Read gives them,
// with Parent and Done for replies and resolved comments. A
// document with headers or footers has a Document.Section with its
// page, header and footer, from the master page the document starts
// with; their page numbers and page counts are runs with Run.Field set.
// (Comments, headers and footers are new in 0.6.)
//
// Repeat counts let a tiny file describe vast tables, so a table cell
// that is repeated, or sits in a repeated row, is read once and the
// copies share its content (do not modify it); a document whose tables
// expand to more than MaxCells cells, rows, spanned columns and nested
// tables included, fails with ErrTooLarge, as does one whose images
// decompress past the total of Options.MaxPartSize. Unless MaxPartSize
// is negative, so does one whose copies would hold more than 128 MiB of
// text and formatting (not counting 128 bytes for each), or whose link
// targets over 256 bytes add up to more than 64 MiB. An image file that several draw:image
// elements refer to is likewise read once and shared. Text boxes are
// read at most 8 deep.
func ReadText(r io.ReaderAt, size int64, opt *Options) (*docx.Document, error) {
	p, err := openPkg(r, size, opt)
	if err != nil {
		return nil, err
	}
	if p.mimetype != "" && !strings.HasPrefix(p.mimetype, "application/vnd.oasis.opendocument.text") {
		return nil, fmt.Errorf("%w: %s is not a text document", ErrFormat, p.mimetype)
	}
	body := p.content.path(nsOffice, "body", nsOffice, "text")
	if body == nil {
		return nil, fmt.Errorf("%w: no text body", ErrFormat)
	}
	t := &textReader{p: p, doc: &docx.Document{}, styles: newStyles(p)}
	t.readMeta()
	t.readPage()
	t.ends = map[string]bool{}
	annotationEnds(body, t.ends)
	t.doc.Blocks = t.blocks(body, nil)
	t.threads()
	t.readHeaders(body)
	if err := p.totalErr(); err != nil {
		return nil, err
	}
	switch {
	case t.tooLarge:
		return nil, ErrTooLarge
	case p.imagesTooLarge:
		return nil, fmt.Errorf("%w: images decompress past %d bytes", ErrTooLarge, p.opt.MaxPartSize)
	case t.linkBytes > maxLinkBytes && !p.unlimited():
		return nil, fmt.Errorf("%w: link targets repeat past %d bytes", ErrTooLarge, maxLinkBytes)
	}
	pagehook.MarkRead(t.doc)
	return t.doc, nil
}

type textReader struct {
	p        *pkg
	doc      *docx.Document
	styles   *styles
	foot     int
	end      int
	lists    int
	lastList map[string]int // list style -> last list ID, for continued numbering

	// cells caches the content of each table cell element: a cell repeated
	// by number-columns-repeated or inside a repeated row is read once and
	// the copies share it. charged counts the cells made so far, copies
	// and nested tables included, against MaxCells.
	cells    map[*node]cachedCell
	charged  int
	tooLarge bool
	// weight is the size of the content made so far, and copied of what of
	// it repeats cells already read: against maxCopied.
	weight, copied int
	// linkBytes counts the long link targets of the runs read.
	linkBytes int
	// boxDepth counts the text boxes open around the content being read.
	boxDepth int

	// ends are the names of the annotations that have an end; open maps
	// those started to their comment. inComment and inHeader are set
	// while reading a comment or a header or footer.
	ends map[string]bool
	open map[string]int
	// names are the comments by the names of their annotations, and
	// parents the names of those that replies answer.
	names     map[string]int
	parents   map[int]string
	inComment bool
	inHeader  bool
}

type cachedCell struct {
	blocks []docx.Block
	cost   int // cells charged while reading it, nested tables included
	weight int // the size of its content
}

const (
	// maxCopied bounds the size of the content that repeated table cells
	// and rows hold besides the first: the copies share memory, but every
	// one is written out again. What a copy has up to freeCopied bytes
	// does not count, as MaxCells bounds that: a large sheet can well have
	// millions of cells with the same short text.
	maxCopied  = 128 << 20
	freeCopied = 128
	// maxLinkBytes bounds the link targets over longLink bytes that the
	// runs of a document may have in all: a file holds a target once, and
	// output repeats it for each link to it.
	maxLinkBytes = 64 << 20
	longLink     = 256
	// maxStyleName bounds the name of a paragraph's style, in bytes, which
	// every paragraph of the style gets.
	maxStyleName = 1024
	// maxBoxDepth is how deep text boxes nest before deeper ones are
	// skipped.
	maxBoxDepth = 8
)

// shortName cuts s to maxStyleName bytes, between two characters.
func shortName(s string) string {
	if len(s) <= maxStyleName {
		return s
	}
	n := maxStyleName
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// count adds a paragraph to the content's size, and its long link targets,
// once for each link output writes: one for neighbouring runs with the same
// target, which a picture ends.
func (t *textReader) count(p *docx.Paragraph) {
	n := 16 + len(p.Style)
	for i, r := range p.Runs {
		n += 16 + len(r.Text) + len(r.Link)
		if r.Image != nil {
			n += len(r.Image.AltText) + len(r.Image.Name)
		}
		if len(r.Link) <= longLink || i > 0 && p.Runs[i-1].Link == r.Link && p.Runs[i-1].Image == nil && r.Image == nil {
			continue
		}
		t.linkBytes = min(t.linkBytes+len(r.Link), maxLinkBytes+1)
	}
	t.weight += n
}

func (t *textReader) readMeta() {
	m := t.p.meta
	if m == nil {
		return
	}
	get := func(space, name string) string { return strings.TrimSpace(m.child(space, name).textContent0()) }
	t.doc.Title = get(nsDC, "title")
	t.doc.Subject = get(nsDC, "subject")
	t.doc.Author = get(nsMeta, "initial-creator")
	if t.doc.Author == "" {
		t.doc.Author = get(nsDC, "creator")
	}
	t.doc.Created = parseTime(get(nsMeta, "creation-date"))
	t.doc.Modified = parseTime(get(nsDC, "date"))
}

func (n *node) textContent0() string {
	if n == nil {
		return ""
	}
	return n.textContent()
}

func parseTime(s string) time.Time {
	for _, f := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02T15:04:05", "2006-01-02"} {
		if tm, err := time.Parse(f, s); err == nil {
			return tm
		}
	}
	return time.Time{}
}

// readPage takes the page size from the first master page's layout.
func (t *textReader) readPage() {
	st := t.p.styles
	if st == nil {
		return
	}
	mp := st.path(nsOffice, "master-styles", nsStyle, "master-page")
	name := mp.attr(nsStyle, "page-layout-name")
	auto := st.child(nsOffice, "automatic-styles")
	if auto == nil {
		return
	}
	for _, pl := range auto.kids {
		if pl.is(nsStyle, "page-layout") && (pl.attr(nsStyle, "name") == name || name == "") {
			props := pl.child(nsStyle, "page-layout-properties")
			w, h := length(props.attr(nsFO, "page-width")), length(props.attr(nsFO, "page-height"))
			if w > 0 && h > 0 {
				t.doc.PageSize = docx.PageSize{Width: w, Height: h}
				t.doc.Margins = length(props.attr(nsFO, "margin-left"))
			}
			return
		}
	}
}

// listCtx is the list a block is in.
type listCtx struct {
	style  string
	levels listLevels // of style, or nil
	level  int
	id     int
	start  int // start value for the next item, 0 for none
}

func (t *textReader) blocks(e *node, list *listCtx) []docx.Block {
	return t.appendBlocks(nil, e, list)
}

// appendBlocks is blocks appending to out: lists and sections nest, and
// copying their blocks at each level would cost their number times the
// depth.
func (t *textReader) appendBlocks(out []docx.Block, e *node, list *listCtx) []docx.Block {
	if e == nil {
		return out
	}
	for _, k := range e.kids {
		switch {
		case k.is(nsText, "p"), k.is(nsText, "h"):
			out = append(out, t.paragraph(k, list)...)
			if list != nil {
				list = &listCtx{style: list.style, levels: list.levels, level: list.level, id: list.id} // only the first paragraph of an item is the item
				list.level = -1 - list.level                                                            // marks continuation paragraphs
			}
		case k.is(nsText, "list"):
			out = t.appendList(out, k, list)
		case k.is(nsTable, "table"):
			out = append(out, t.table(k))
		case k.is(nsText, "section"), k.is(nsText, "index-body"), k.is(nsText, "table-of-content"),
			k.is(nsText, "illustration-index"), k.is(nsText, "alphabetical-index"), k.is(nsText, "user-index"),
			k.is(nsText, "bibliography"), k.is(nsText, "object-index"), k.is(nsText, "table-index"),
			k.is(nsText, "index-title"), k.is(nsText, "soft-page-break"), k.is(nsTable, "table-rows"):
			out = t.appendBlocks(out, k, list)
		}
	}
	return out
}

func (t *textReader) appendList(out []docx.Block, e *node, parent *listCtx) []docx.Block {
	style := e.attr(nsText, "style-name")
	l := &listCtx{style: style, levels: t.styles.lists[style]}
	if parent != nil {
		base := parent.level
		if base < 0 { // the item's later paragraphs carry -1-level
			base = -1 - base
		}
		l.level = base + 1
		l.id = parent.id
		if style == "" {
			l.style, l.levels = parent.style, parent.levels
		}
	} else {
		if t.lastList == nil {
			t.lastList = map[string]int{}
		}
		if id, ok := t.lastList[l.style]; ok && (e.attr(nsText, "continue-numbering") == "true" || e.attr(nsText, "continue-list") != "") {
			l.id = id
		} else {
			t.lists++
			l.id = t.lists
		}
		t.lastList[l.style] = l.id
	}
	for _, item := range e.kids {
		if !item.is(nsText, "list-item") && !item.is(nsText, "list-header") {
			continue
		}
		il := *l
		if item.is(nsText, "list-header") {
			il.level = -1 - il.level // a header has no marker
		}
		if sv := item.attr(nsText, "start-value"); sv != "" {
			il.start, _ = strconv.Atoi(sv)
		}
		out = t.appendBlocks(out, item, &il)
	}
	return out
}

func (t *textReader) paragraph(e *node, list *listCtx) []docx.Block {
	p := &docx.Paragraph{}
	style := e.attr(nsText, "style-name")
	ps := t.styles.chain("paragraph", style)
	if len(ps) > 0 {
		p.Style = ps[0].display
		if p.Style == "" {
			p.Style = ps[0].name
		}
		// Automatic styles are anonymous; report the named parent.
		for _, s := range ps {
			if !s.auto {
				p.Style = s.name
				if s.display != "" {
					p.Style = s.display
				}
				break
			}
		}
		p.Style = shortName(p.Style)
		p.StyleName = p.Style
	}
	if e.is(nsText, "h") {
		p.Heading = 1
		if l, err := strconv.Atoi(e.attr(nsText, "outline-level")); err == nil && l >= 1 {
			p.Heading = min(l, 9)
		}
	} else if lv := t.styles.outlineLevel(ps); lv > 0 {
		p.Heading = lv
	}
	for _, s := range ps {
		if a := s.align; a != "" {
			p.Align = a
			break
		}
	}
	if list != nil && list.level >= 0 && p.Heading == 0 {
		ordered, start := t.styles.listLevel(list.levels, list.level, ps)
		p.List = &docx.List{Level: min(list.level, 8), Ordered: ordered, ID: list.id}
		if list.start > 0 {
			start = list.start
		}
		if ordered && start > 1 {
			p.List.Start = start
		}
	}
	base := t.styles.textProps(ps, nil)
	var extra []docx.Block
	p.Runs = mergeRuns(t.appendInline(nil, e, base, "", &extra))
	t.count(p)
	return append([]docx.Block{p}, extra...)
}

// appendInline appends the runs of a paragraph's content to out (spans
// nest, so they are not copied from level to level). Blocks found inside
// (tables in frames) go to extra.
func (t *textReader) appendInline(out []docx.Run, e *node, rp runProps, link string, extra *[]docx.Block) []docx.Run {
	add := func(s string) {
		if s == "" {
			return
		}
		r := rp.run()
		r.Text, r.Link = s, link
		out = append(out, r)
	}
	for _, k := range e.kids {
		if k.name == "" {
			add(collapse(k.text))
			continue
		}
		if t.inHeader && k.space == nsText && (k.name == "page-number" || k.name == "page-count") {
			r := rp.run()
			r.Text, r.Link, r.Field = collapse(k.textContent()), link, "PAGE"
			if k.name == "page-count" {
				r.Field = "NUMPAGES"
			}
			out = append(out, r)
			continue
		}
		switch k.space {
		case nsText:
			switch k.name {
			case "s":
				add(strings.Repeat(" ", spaces(k)))
			case "tab":
				add("\t")
			case "line-break":
				add("\n")
			case "span":
				cs := t.styles.chain("text", k.attr(nsText, "style-name"))
				out = t.appendInline(out, k, t.styles.textProps(cs, &rp), link, extra)
			case "a":
				out = t.appendInline(out, k, rp, k.attr(nsXlink, "href"), extra)
			case "note":
				r := docx.Run{}
				body := t.blocks(k.child(nsText, "note-body"), nil)
				if k.attr(nsText, "note-class") == "endnote" {
					t.end++
					r.Endnote = t.end
					if t.doc.Endnotes == nil {
						t.doc.Endnotes = map[int][]docx.Block{}
					}
					t.doc.Endnotes[t.end] = body
				} else {
					t.foot++
					r.Footnote = t.foot
					if t.doc.Footnotes == nil {
						t.doc.Footnotes = map[int][]docx.Block{}
					}
					t.doc.Footnotes[t.foot] = body
				}
				out = append(out, r)
			case "tracked-changes", "bookmark", "bookmark-start", "bookmark-end", "reference-mark",
				"reference-mark-start", "reference-mark-end", "change", "change-start", "change-end",
				"soft-page-break", "toc-mark", "alphabetical-index-mark", "user-index-mark", "sequence-ref":
				if k.name == "sequence-ref" {
					add(collapse(k.textContent()))
				}
			default:
				// Fields (page numbers, dates, sequences, ...) show their
				// current text; ruby, meta and the like their content.
				out = t.appendInline(out, k, rp, link, extra)
			}
		case nsDraw:
			switch k.name {
			case "frame":
				out = t.appendFrame(out, k, rp, link, extra)
			case "a":
				out = t.appendInline(out, k, rp, k.attr(nsXlink, "href"), extra)
			}
		case nsOffice:
			out = append(out, t.annotation(k, link)...)
		}
	}
	return out
}

func (t *textReader) appendFrame(out []docx.Run, f *node, rp runProps, link string, extra *[]docx.Block) []docx.Run {
	start := len(out)
	alt := strings.TrimSpace(f.child(nsSVG, "desc").textContent0())
	if alt == "" {
		alt = strings.TrimSpace(f.child(nsSVG, "title").textContent0())
	}
	// The frame's own attributes are read once, not for each picture in
	// it that cannot be read.
	width, height := length(f.attr(nsSVG, "width")), length(f.attr(nsSVG, "height"))
	name := f.attr(nsDraw, "name")
	for _, k := range f.kids {
		switch {
		case k.is(nsDraw, "image"):
			img := &docx.Image{Width: width, Height: height, AltText: alt, Name: name}
			if !t.p.opt.NoImages {
				img.Data, img.ContentType = t.p.image(k)
			} else {
				img.ContentType = statedType(k)
			}
			if img.Data == nil && !t.p.opt.NoImages {
				continue
			}
			r := rp.run()
			r.Image, r.Link = img, link
			return append(out, r) // the first usable image; others are fallbacks
		case k.is(nsDraw, "text-box"):
			if t.boxDepth >= maxBoxDepth {
				continue
			}
			t.boxDepth++
			blocks := t.blocks(k, nil)
			t.boxDepth--
			for _, b := range blocks {
				switch b := b.(type) {
				case *docx.Paragraph:
					if len(out) > start && len(b.Runs) > 0 {
						out = append(out, docx.Run{Text: " "})
					}
					out = append(out, b.Runs...)
				default:
					*extra = append(*extra, b)
				}
			}
		}
	}
	return out
}

// collapse applies ODF white-space handling to a text node: runs of
// spaces, tabs and newlines become one space.
func collapse(s string) string {
	if !strings.ContainsAny(s, "\t\n\r") && !strings.Contains(s, "  ") {
		return s
	}
	var b strings.Builder
	sp := false
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			if !sp {
				b.WriteByte(' ')
			}
			sp = true
			continue
		}
		sp = false
		b.WriteRune(r)
	}
	return b.String()
}

func (t *textReader) table(e *node) *docx.Table {
	tbl := &docx.Table{Style: e.attr(nsTable, "style-name")}
	var vspan []int // remaining rows a cell above covers, per grid column
	var rows func(e *node, header bool)
	rows = func(e *node, header bool) {
		for _, k := range e.kids {
			switch {
			case k.is(nsTable, "table-header-rows"):
				rows(k, true)
			case k.is(nsTable, "table-rows"), k.is(nsTable, "table-row-group"):
				rows(k, header)
			case k.is(nsTable, "table-row"):
				rep := 1
				if n, err := strconv.Atoi(k.attr(nsTable, "number-rows-repeated")); err == nil && n > 1 {
					rep = min(n, 100)
				}
				for range rep {
					if len(tbl.Rows) >= 10000 || t.tooLarge {
						return
					}
					t.charge(1) // a row, with or without cells
					tbl.Rows = append(tbl.Rows, t.row(k, header, &vspan))
				}
			}
		}
	}
	rows(e, false)
	return tbl
}

// charge counts n cells against MaxCells.
func (t *textReader) charge(n int) {
	if t.charged += n; t.charged > MaxCells {
		t.tooLarge = true
	}
}

// cellBlocks returns the content of a table cell, reading each cell
// element once and charging every use of it to the cell budget.
func (t *textReader) cellBlocks(c *node) []docx.Block {
	cc, ok := t.cells[c]
	if ok {
		t.charge(cc.cost)
		t.weight += cc.weight
		if t.copied += max(cc.weight-freeCopied, 0); t.copied > maxCopied && !t.p.unlimited() {
			t.tooLarge = true
		}
	} else {
		before, weight := t.charged, t.weight
		cc = cachedCell{blocks: t.blocks(c, nil)}
		cc.cost, cc.weight = t.charged-before, t.weight-weight
		if t.cells == nil {
			t.cells = map[*node]cachedCell{}
		}
		t.cells[c] = cc
	}
	t.charge(1)
	return cc.blocks
}

func (t *textReader) row(e *node, header bool, vspan *[]int) docx.TableRow {
	row := docx.TableRow{Header: header}
	col := 0
	for _, c := range e.kids {
		covered := c.is(nsTable, "covered-table-cell")
		if !c.is(nsTable, "table-cell") && !covered {
			continue
		}
		rep := 1
		if n, err := strconv.Atoi(c.attr(nsTable, "number-columns-repeated")); err == nil && n > 1 {
			rep = min(n, 64)
		}
		// Read once, not for each repeat.
		span, rs := 0, 0
		if !covered {
			if n, err := strconv.Atoi(c.attr(nsTable, "number-columns-spanned")); err == nil && n > 1 {
				span = min(n, 1000)
			}
			rs, _ = strconv.Atoi(c.attr(nsTable, "number-rows-spanned"))
		}
		for range rep {
			if t.tooLarge {
				return row
			}
			for len(*vspan) <= col {
				*vspan = append(*vspan, 0)
			}
			if covered {
				if (*vspan)[col] > 0 {
					(*vspan)[col]--
					row.Cells = append(row.Cells, docx.TableCell{Merged: true})
					t.charge(1)
				}
				// Covered by a horizontal span: the spanning cell holds it.
				col++
				continue
			}
			cell := docx.TableCell{Blocks: t.cellBlocks(c), Span: span}
			// The grid columns spanned are cells too to what is written.
			t.charge(max(span-1, 0))
			for k := 0; k < max(cell.Span, 1); k++ {
				for len(*vspan) <= col+k {
					*vspan = append(*vspan, 0)
				}
				(*vspan)[col+k] = max(rs-1, 0)
			}
			row.Cells = append(row.Cells, cell)
			col++
		}
	}
	return row
}

// mergeRuns joins neighbouring text runs with the same formatting, one
// Builder per stretch (repeated += would be quadratic).
func mergeRuns(in []docx.Run) []docx.Run {
	var out []docx.Run
	for i := 0; i < len(in); {
		r := in[i]
		j := i + 1
		if plain(r) {
			for j < len(in) && plain(in[j]) && same(r, in[j]) {
				j++
			}
			if j > i+1 {
				var b strings.Builder
				for _, x := range in[i:j] {
					b.WriteString(x.Text)
				}
				r.Text = b.String()
			}
			if r.Text == "" {
				i = j
				continue
			}
		}
		out = append(out, r)
		i = j
	}
	return out
}

func plain(r docx.Run) bool {
	return r.Image == nil && !r.PageBreak && r.Footnote == 0 && r.Endnote == 0 && r.Field == "" &&
		r.CommentStart == 0 && r.CommentEnd == 0
}

func same(a, b docx.Run) bool {
	a.Text, b.Text = "", ""
	return a == b
}
