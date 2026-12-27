package docx

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/doc/internal/opc"
)

// ErrFormat reports a file that is not a readable DOCX document.
var ErrFormat = errors.New("docx: not a valid document")

// Options configure reading.
type Options struct {
	// MaxPartSize limits the decompressed size of each part (the main
	// document, images), in bytes; 0 means 512 MiB. All the images
	// together, and all the header and footer parts together, have the
	// same limit, for which only what a part has beyond 32 times its
	// compressed size counts. A negative value means no limit, for
	// trusted files only: a zip entry of a few KiB can then decompress to
	// more bytes than memory holds. It also lifts the total on long link
	// targets.
	MaxPartSize int64
	// MaxTotalSize limits what all the parts read may decompress to
	// together, in bytes. 0, the default, and negative values mean no
	// limit, so that large documents open; MaxPartSize applies either way.
	// It counts the bytes that are decompressed, not the sizes the file
	// states, and each part once, however often the document refers to it;
	// parts that are not read, such as images with NoImages, don't
	// count. A document past it fails with an error wrapping ErrFormat.
	//
	// Experimental: new in 1.2.
	MaxTotalSize int64
	// NoImages skips loading image data (Image.Data stays nil).
	NoImages bool
}

// ReadFile reads a DOCX file.
func ReadFile(name string, opt *Options) (*Document, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	return Read(f, st.Size(), opt)
}

// Read reads a DOCX (or DOCM, DOTX) document: the body's paragraphs and
// tables with their formatting resolved through the document's styles,
// lists through its numbering, hyperlinks, images, footnotes and the
// document properties. Tracked insertions are kept and deletions
// dropped; fields show their results.
//
// A file made to cost far more than its size is refused with an error
// wrapping ErrFormat: images that decompress past the total of
// Options.MaxPartSize. Unless MaxPartSize is negative, so is one with
// link targets over 256 bytes that add up to more than 64 MiB, or with
// more XML nodes in all than 524,288 plus 32 for each byte of the file,
// or whose XML parts together decompress to more than MaxPartSize beyond
// 256 times their compressed sizes, or with relationships of over
// 2,097,152 tags. Documents are far below all of these. Options.MaxTotalSize
// can limit what all the parts decompress to together.
func Read(r io.ReaderAt, size int64, opt *Options) (*Document, error) {
	var o Options
	if opt != nil {
		o = *opt
	}
	pkg, err := opc.NewReaderTotal(r, size, o.MaxPartSize, o.MaxTotalSize)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	main, err := pkg.MainPart("/officeDocument")
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	rd := &reader{pkg: pkg, opt: o, main: main, styles: map[string]*style{}, nums: map[string]*numDef{}, spanLeft: maxSpanColumns}
	switch {
	case o.MaxPartSize == 0:
		rd.maxPart = 512 << 20
	case o.MaxPartSize < 0:
		rd.maxPart = math.MaxInt64
	default:
		rd.maxPart = o.MaxPartSize
	}
	rd.imageLeft, rd.hfBytes = rd.maxPart, rd.maxPart
	rels, err := pkg.Rels(main)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	rd.rels = map[string]opc.Rel{}
	for _, rel := range rels {
		rd.rels[rel.ID] = rel
	}
	opc.FirstPart(rels, "/styles", rd.readStyles)
	opc.FirstPart(rels, "/numbering", rd.readNumbering)
	root, err := rd.tree(main)
	if err != nil {
		return nil, err
	}
	body := root.path("document", "body")
	if body == nil {
		return nil, fmt.Errorf("%w: no document body", ErrFormat)
	}
	doc := &Document{}
	rd.doc = doc
	rd.inBody = true
	doc.Blocks = rd.blocks(body, rd.rels)
	rd.inBody = false
	sp := body.child("sectPr")
	if sp != nil {
		doc.Section = rd.section(sp, rd.rels)
	} else {
		doc.Section = rd.section(&elem{name: "sectPr"}, rd.rels)
	}
	evenOdd := false
	for _, rel := range rels {
		if rel.HasType("/settings") && !rel.External {
			evenOdd = rd.readEvenOdd(rel.Target)
			break
		}
	}
	rd.resolveSections(evenOdd)
	if sp != nil {
		if sz := sp.child("pgSz"); sz != nil {
			w, _ := strconv.ParseFloat(sz.attr("w"), 64)
			h, _ := strconv.ParseFloat(sz.attr("h"), 64)
			doc.PageSize = PageSize{w / 20, h / 20}
		}
		if m := sp.child("pgMar"); m != nil {
			l, _ := strconv.ParseFloat(m.attr("left"), 64)
			doc.Margins = l / 20
		}
	}
	opc.FirstPart(rels, "/footnotes", func(part string) (ok bool) {
		doc.Footnotes, ok = rd.readNotes(part, "footnote")
		return ok
	})
	opc.FirstPart(rels, "/endnotes", func(part string) (ok bool) {
		doc.Endnotes, ok = rd.readNotes(part, "endnote")
		return ok
	})
	for _, rel := range rels {
		if rel.HasType("/comments") && !rel.External {
			paraIDs := rd.readComments(rel.Target)
			for _, ex := range rels {
				if ex.HasType("/commentsExtended") && !ex.External && doc.Comments != nil {
					rd.readCommentsExtended(ex.Target, paraIDs)
					break
				}
			}
			break
		}
	}
	rd.readCore()
	// Images and optional parts that cannot be read are passed over, but not
	// those refused for the total.
	if err := pkg.TotalErr(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	if rd.tooLarge != "" {
		return nil, fmt.Errorf("%w: %s", ErrFormat, rd.tooLarge)
	}
	doc.markRead()
	return doc, nil
}

type reader struct {
	pkg    *opc.Reader
	opt    Options
	main   string
	rels   map[string]opc.Rel
	styles map[string]*style
	defRPr *elem // docDefaults run properties
	// defaultPStyle is the style of paragraphs without one (Normal).
	defaultPStyle string
	nums          map[string]*numDef
	doc           *Document
	images        int
	// imageData caches the bytes of each image part, nil for one that
	// cannot be read, so a part referenced many times is read and retained
	// once. imageLeft is what they may still decompress to (see
	// imagePart).
	imageData map[string][]byte
	imageLeft int64

	// maxPart is Options.MaxPartSize with its default applied.
	maxPart int64
	// linkBytes counts the long link targets of the runs read, and
	// spanLeft is the grid columns table cells may still span.
	linkBytes int
	spanLeft  int
	// tooLarge is why the document is refused, or "".
	tooLarge string
	// nodes is the XML nodes of the parts read, all of which come out of
	// one budget (see opc.NodeBudget).
	nodes int

	// inBody is set while the main body is read, tableDepth counts the
	// tables open around the paragraph being read: only body paragraphs
	// outside tables can end a section.
	inBody     bool
	tableDepth int
	// sections and secRefs are the sections read so far, in document
	// order, with their own header and footer references.
	sections []*Section
	secRefs  []sectRefs
	// hdrFtrCache holds each header or footer part's blocks, read once,
	// by part name in lower case (parts are found without regard to
	// case); hfNodes is the XML nodes all of them may still use, and
	// hfBytes the bytes of XML (see opc.Inflation).
	hdrFtrCache map[string][]Block
	hfNodes     int
	hfBytes     int64

	// commentIDs maps the file's comment IDs to Document.Comments IDs,
	// numbered in order of first reference; commentState records what
	// was seen of each (commentStarted, commentEnded). pending holds
	// comment markers met between paragraphs.
	commentIDs   map[string]int
	commentState map[int]uint8
	pending      []Run
	// tbDepth counts the text boxes open around the content being read,
	// blocksDepth the blocks calls.
	tbDepth     int
	blocksDepth int
}

// style is a paragraph, character or table style.
type style struct {
	id, name, typ, basedOn string
	// outlineLvl and numPr are the style's paragraph properties that are
	// read, rPr its run properties (see slim), and heading the level its
	// name gives it, 0 for none.
	outlineLvl, numPr, rPr *elem
	heading                int
}

const (
	// maxStyleName bounds a style's name and ID, in bytes (Word's have at
	// most 253 characters, of up to 4 bytes): every paragraph or run of a
	// style looks at them.
	maxStyleName = 1024
	// maxPropValue bounds the values taken from a style's properties,
	// which every run of the style gets.
	maxPropValue = 256
	// maxLinkBytes bounds the link targets over maxPropValue bytes that
	// the runs of a document may have in all: a file holds a target once,
	// and output repeats it for each link to it.
	maxLinkBytes = 64 << 20
	// maxSpanColumns bounds the grid columns table cells span beyond
	// their own, in all; past it cells span one.
	maxSpanColumns = 1 << 20
)

// slim keeps of a style's properties what is read from them: the first
// child of each of names, with the attributes read. They are looked at for
// every paragraph and run of the style, and a file can give one style any
// number of them.
func slim(e *elem, names ...string) *elem {
	if e == nil {
		return nil
	}
	out := &elem{name: e.name}
	for _, k := range e.kids {
		if !slices.Contains(names, k.name) || out.child(k.name) != nil {
			continue
		}
		c := &elem{name: k.name}
		for _, a := range [...]string{"val", "ascii", "hAnsi"} {
			if v := k.attr(a); v != "" && len(v) <= maxPropValue {
				c.attrs = append(c.attrs, xml.Attr{Name: xml.Name{Local: a}, Value: v})
			}
		}
		if k.name == "numPr" {
			c.kids = slim(k, "numId", "ilvl").kids
		}
		out.kids = append(out.kids, c)
	}
	return out
}

func slimRPr(e *elem) *elem {
	return slim(e, "b", "i", "u", "strike", "dstrike", "vanish", "vertAlign", "rFonts", "color", "highlight", "rStyle")
}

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

// headingName returns N for a style named "heading N", else 0.
func headingName(name string) int {
	n := strings.ToLower(name)
	if strings.HasPrefix(n, "heading ") {
		if l, err := strconv.Atoi(strings.TrimSpace(n[8:])); err == nil && l >= 1 && l <= 9 {
			return l
		}
	}
	return 0
}

// numDef is one numbering instance: its levels' formats.
type numDef struct {
	formats  [9]string
	starts   [9]int
	abstract string
}

// treeBudget is tree with a node budget shared between parts: the part
// may use what is left of *budget, and what it uses is taken off, also
// when it fails: the next part would cost as much again.
func (rd *reader) treeBudget(part string, budget *int) (*elem, error) {
	if *budget <= 0 {
		return nil, fmt.Errorf("%w: %s: node budget used up", ErrFormat, part)
	}
	t, n, err := rd.parse(part, *budget)
	*budget -= n + 1 // the document itself counts
	return t, err
}

// maxPartNodes is the XML nodes one part may hold.
const maxPartNodes = 4 << 20

func (rd *reader) tree(part string) (*elem, error) {
	t, _, err := rd.parse(part, maxPartNodes)
	return t, err
}

// parse reads a part into a tree of at most max nodes, which also come out
// of what all the parts may hold. It returns how many it made.
//
// A part refused because of what the file may cost as a whole fails the
// document (see rd.tooLarge), also an optional one such as the styles:
// content must not go missing without an error.
func (rd *reader) parse(part string, max int) (*elem, int, error) {
	rc, err := rd.pkg.OpenXML(part)
	if err != nil {
		rd.refused(err)
		return nil, 0, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	defer rc.Close()
	limit := min(max, rd.pkg.NodeBudget()-rd.nodes)
	t, n, err := parseTreeCount(rc, limit)
	rd.nodes += min(n, limit)
	if err != nil {
		if errors.Is(err, errTooMany) && limit < max {
			rd.tooLarge = "XML has more nodes than a file of its size may"
		}
		return nil, n, fmt.Errorf("%w: %s: %v", ErrFormat, part, err)
	}
	return t, n, nil
}

// refused records an error of the package for XML that costs more than the
// file's size allows.
func (rd *reader) refused(err error) {
	if errors.Is(err, opc.ErrBudget) {
		rd.tooLarge = err.Error()
	}
}

// partRels returns a part's relationships, none for a broken part.
func (rd *reader) partRels(part string) map[string]opc.Rel {
	rels, err := rd.pkg.Rels(part)
	rd.refused(err)
	m := make(map[string]opc.Rel, len(rels))
	for _, r := range rels {
		m[r.ID] = r
	}
	return m
}

// readStyles reads the styles in part and reports whether it is a styles
// part.
func (rd *reader) readStyles(part string) bool {
	root, err := rd.tree(part)
	if err != nil {
		return false
	}
	st := root.child("styles")
	if st == nil {
		return false
	}
	rd.defRPr = slimRPr(st.path("docDefaults", "rPrDefault", "rPr"))
	for _, s := range st.kids {
		if s.name != "style" {
			continue
		}
		id := s.attr("styleId")
		if len(id) > maxStyleName {
			continue
		}
		if s.attr("type") == "paragraph" && xmlTrue(s.attr("default")) {
			rd.defaultPStyle = id
		}
		basedOn := s.child("basedOn").attr("val")
		if len(basedOn) > maxStyleName {
			basedOn = ""
		}
		name := shortName(s.child("name").attr("val"))
		ppr := slim(s.child("pPr"), "outlineLvl", "numPr")
		rd.styles[id] = &style{
			id: id, typ: s.attr("type"), name: name, basedOn: basedOn,
			outlineLvl: ppr.child("outlineLvl"), numPr: ppr.child("numPr"),
			rPr: slimRPr(s.child("rPr")), heading: headingName(name),
		}
	}
	return true
}

// chain returns a style and the styles it is based on, nearest first.
func (rd *reader) chain(id string) []*style {
	var out []*style
	for i := 0; id != "" && len(id) <= maxStyleName && i < 20; i++ {
		s, ok := rd.styles[id]
		if !ok {
			break
		}
		out = append(out, s)
		id = s.basedOn
	}
	return out
}

// readNumbering reads the lists in part and reports whether it is a
// numbering part.
func (rd *reader) readNumbering(part string) bool {
	root, err := rd.tree(part)
	if err != nil {
		return false
	}
	n := root.child("numbering")
	if n == nil {
		return false
	}
	abstract := map[string]numDef{}
	for _, a := range n.kids {
		if a.name != "abstractNum" {
			continue
		}
		var d numDef
		for _, l := range a.kids {
			if l.name == "lvl" {
				if i, err := strconv.Atoi(l.attr("ilvl")); err == nil && i >= 0 && i < 9 {
					d.formats[i] = l.child("numFmt").attr("val")
					d.starts[i], _ = strconv.Atoi(l.child("start").attr("val"))
				}
			}
		}
		abstract[a.attr("abstractNumId")] = d
	}
	for _, num := range n.kids {
		if num.name != "num" {
			continue
		}
		aid := num.child("abstractNumId").attr("val")
		def := abstract[aid]
		def.abstract = aid
		for _, ov := range num.kids {
			if ov.name != "lvlOverride" {
				continue
			}
			i, err := strconv.Atoi(ov.attr("ilvl"))
			if err != nil || i < 0 || i >= 9 {
				continue
			}
			if l := ov.child("lvl"); l != nil {
				if f := l.child("numFmt").attr("val"); f != "" {
					def.formats[i] = f
				}
				if s := l.child("start"); s != nil {
					def.starts[i], _ = strconv.Atoi(s.attr("val"))
				}
			}
			if s := ov.child("startOverride"); s != nil {
				def.starts[i], _ = strconv.Atoi(s.attr("val"))
			}
		}
		rd.nums[num.attr("numId")] = &def
	}
	return true
}

// readNotes reads the notes of a footnotes or endnotes part; ok reports
// whether part is one.
func (rd *reader) readNotes(part, kind string) (notes map[int][]Block, ok bool) {
	root, err := rd.tree(part)
	if err != nil {
		return nil, false
	}
	out := map[int][]Block{}
	relMap := rd.partRels(part)
	list := root.child(kind + "s")
	if list == nil {
		return out, false
	}
	for _, n := range list.kids {
		if n.name != kind || (n.attr("type") != "" && n.attr("type") != "normal") {
			continue
		}
		id, err := strconv.Atoi(n.attr("id"))
		if err != nil || id <= 0 {
			continue
		}
		blocks := rd.blocks(n, relMap)
		// Word puts a space after the note mark (w:footnoteRef); drop it.
		if len(blocks) > 0 {
			p, ok := blocks[0].(*Paragraph)
			i := 0
			for ok && i < len(p.Runs) && isMarker(p.Runs[i]) {
				i++ // comment markers before the text
			}
			if ok && i < len(p.Runs) && plainRun(p.Runs[i]) {
				p.Runs[i].Text = strings.TrimLeft(p.Runs[i].Text, " \t")
				if p.Runs[i].Text == "" && p.Runs[i].Link == "" {
					p.Runs = append(p.Runs[:i:i], p.Runs[i+1:]...)
				}
			}
		}
		out[id] = blocks
	}
	if len(out) == 0 {
		return nil, true
	}
	return out, true
}

func (rd *reader) readCore() {
	part, err := rd.pkg.MainPart("/core-properties")
	if err != nil {
		return
	}
	root, err := rd.tree(part)
	if err != nil {
		return
	}
	cp := root.child("coreProperties")
	if cp == nil {
		return
	}
	for _, k := range cp.kids {
		v := strings.TrimSpace(k.text)
		switch k.name {
		case "title":
			rd.doc.Title = v
		case "creator":
			rd.doc.Author = v
		case "subject":
			rd.doc.Subject = v
		case "created":
			rd.doc.Created, _ = time.Parse(time.RFC3339, v)
		case "modified":
			rd.doc.Modified, _ = time.Parse(time.RFC3339, v)
		}
	}
}

// blocks reads the block-level content of a body, cell, footnote or
// content control.
func (rd *reader) blocks(e *elem, rels map[string]opc.Rel) []Block {
	return rd.appendBlocks(nil, e, rels)
}

// appendBlocks is blocks appending to out: content controls nest, and
// copying their blocks at each level would cost their number times the
// depth.
func (rd *reader) appendBlocks(out []Block, e *elem, rels map[string]opc.Rel) []Block {
	if e == nil {
		return out
	}
	start := len(out)
	rd.blocksDepth++
	defer func() {
		rd.blocksDepth--
		// Comment markers after the last paragraph go at its end; the
		// rest of a part's markers are dropped, not carried into the
		// next part.
		if len(rd.pending) > 0 {
			if p := lastParagraph(out[start:], 0); p != nil {
				p.Runs = append(p.Runs, rd.pending...)
				rd.pending = rd.pending[:0]
			}
			if rd.blocksDepth == 0 {
				rd.pending = rd.pending[:0]
			}
		}
	}()
	var dropCap []Run
	for _, k := range e.kids {
		switch k.name {
		case "p":
			if dc := k.path("pPr", "framePr").attr("dropCap"); dc != "" && dc != "none" {
				// A drop cap is a framed paragraph holding the first
				// letter(s) of the next one.
				dropCap = append(dropCap, rd.paragraph(k, rels).Runs...)
				continue
			}
			p := rd.paragraph(k, rels)
			if dropCap != nil {
				p.Runs = mergeRuns(append(dropCap, p.Runs...))
				dropCap = nil
			}
			out = append(out, p)
		case "tbl":
			out = append(out, rd.table(k, rels))
		case "sdt":
			out = rd.appendBlocks(out, k.child("sdtContent"), rels)
		case "customXml", "ins", "smartTag":
			out = rd.appendBlocks(out, k, rels)
		case "altChunk":
			// Imported HTML or RTF chunks are not converted.
		case "commentRangeStart", "commentRangeEnd":
			// A range that starts or ends between paragraphs: the
			// marker goes at the start of the next paragraph.
			if r, ok := rd.commentMarker(k); ok && len(rd.pending) < maxPending {
				rd.pending = append(rd.pending, r)
			}
		}
	}
	return out
}

func (rd *reader) table(e *elem, rels map[string]opc.Rel) *Table {
	rd.tableDepth++
	defer func() { rd.tableDepth-- }()
	t := &Table{Style: e.path("tblPr", "tblStyle").attr("val")}
	for _, tr := range e.kids {
		if tr.name != "tr" {
			continue
		}
		row := TableRow{}
		if h, ok := on(tr.path("trPr", "tblHeader")); ok && h {
			row.Header = true
		}
		for _, tc := range tr.kids {
			if tc.name == "sdt" {
				tc = tc.path("sdtContent", "tc")
			}
			if tc == nil || tc.name != "tc" {
				continue
			}
			cell := TableCell{}
			if s, err := strconv.Atoi(tc.path("tcPr", "gridSpan").attr("val")); err == nil && s > 1 {
				cell.Span = min(s, 64)
				if cell.Span-1 > rd.spanLeft {
					cell.Span = 0
				} else {
					rd.spanLeft -= cell.Span - 1
				}
			}
			if vm := tc.path("tcPr", "vMerge"); vm != nil && vm.attr("val") != "restart" {
				cell.Merged = true
			} else {
				cell.Blocks = rd.blocks(tc, rels)
			}
			row.Cells = append(row.Cells, cell)
		}
		t.Rows = append(t.Rows, row)
	}
	return t
}

// lastParagraph returns the last paragraph of blocks in reading order,
// looking into a closing table's last cell.
func lastParagraph(blocks []Block, depth int) *Paragraph {
	for i := len(blocks) - 1; i >= 0 && depth < 64; i-- {
		switch b := blocks[i].(type) {
		case *Paragraph:
			return b
		case *Table:
			for r := len(b.Rows) - 1; r >= 0; r-- {
				cells := b.Rows[r].Cells
				for c := len(cells) - 1; c >= 0; c-- {
					if p := lastParagraph(cells[c].Blocks, depth+1); p != nil {
						return p
					}
				}
			}
		}
	}
	return nil
}

// paraCtx carries paragraph-level state while reading runs.
type paraCtx struct {
	rels   map[string]opc.Rel
	pStyle string
	runs   []Run
	fields []field
	// occ holds, for each run, the occurrence number of the field whose
	// result it is (0 for none), so a result split over several runs is
	// joined into one field run. lastOcc numbers occurrences.
	occ     []int
	lastOcc int
	// dropped counts field begins past the nesting cap, so their ends
	// are not taken for the ends of open fields.
	dropped int
}

// push adds a run that is the result of field occurrence occ (0: none).
func (ctx *paraCtx) push(r Run, occ int) {
	ctx.runs = append(ctx.runs, r)
	ctx.occ = append(ctx.occ, occ)
}

// pushMarker adds a comment marker or text box run. Inside the result of
// a field it carries the field, so Write keeps the field whole.
func (ctx *paraCtx) pushMarker(r Run) {
	occ := 0
	if n := len(ctx.fields); n > 0 && ctx.fields[n-1].separated && ctx.fields[n-1].keyword != "" {
		r.Field = ctx.fields[n-1].keyword
		occ = ctx.fields[n-1].occ
	}
	ctx.push(r, occ)
}

// inInstr reports whether the innermost open field is still in its
// instruction, whose text is not shown.
func (ctx *paraCtx) inInstr() bool {
	n := len(ctx.fields)
	return n > 0 && !ctx.fields[n-1].separated
}

// maxFieldInstr is the longest instruction kept in Run.Field; a longer
// one keeps only its keyword.
const maxFieldInstr = 1024

// fieldRuns joins neighbouring runs of one field result that have the same
// formatting, in one pass. Runs with other formatting stay apart; Write
// takes neighbouring runs with the same Field as one field's result.
func fieldRuns(runs []Run, occ []int) []Run {
	out := runs[:0]
	for i := 0; i < len(runs); {
		r := runs[i]
		j := i + 1
		if occ[i] != 0 {
			n := len(r.Text)
			for j < len(runs) && occ[j] == occ[i] && sameFormat(r, runs[j]) {
				n += len(runs[j].Text)
				j++
			}
			if j > i+1 {
				var b strings.Builder
				b.Grow(n)
				for _, x := range runs[i:j] {
					b.WriteString(x.Text)
				}
				r.Text = b.String()
			}
		}
		out = append(out, r)
		i = j
	}
	return out
}

// maxInstr stops a field instruction growing past 1 MiB (it is only
// parsed for HYPERLINK targets).
const maxInstr = 1 << 20

// field is a complex field being read (fldChar begin ... end).
type field struct {
	instr     []byte // capped at maxInstr
	separated bool
	link      string
	// keyword is the instruction, trimmed, when its keyword is one of
	// FieldNames: the field's result runs carry it in Run.Field. shown
	// records that one did, so a field without a result still gives a
	// run. occ numbers the field's occurrence in the paragraph.
	keyword string
	shown   bool
	occ     int
}

func (rd *reader) paragraph(e *elem, rels map[string]opc.Rel) *Paragraph {
	p := &Paragraph{}
	ppr := e.child("pPr")
	p.Style = ppr.child("pStyle").attr("val")
	styleID := p.Style
	if styleID == "" {
		styleID = rd.defaultPStyle
	}
	chain := rd.chain(styleID)
	if len(chain) > 0 {
		p.StyleName = chain[0].name
	}
	// Heading level: the style's name, else an outline level.
	for _, s := range chain {
		if s.heading != 0 {
			p.Heading = s.heading
			break
		}
	}
	if p.Heading == 0 {
		lvl := ppr.child("outlineLvl")
		for _, s := range chain {
			if lvl != nil {
				break
			}
			lvl = s.outlineLvl
		}
		if l, err := strconv.Atoi(lvl.attr("val")); err == nil && l >= 0 && l < 9 {
			p.Heading = l + 1
		}
	}
	// List: direct numbering, else the style's.
	numPr := ppr.child("numPr")
	for _, s := range chain {
		if numPr != nil {
			break
		}
		numPr = s.numPr
	}
	if numPr != nil {
		numID := numPr.child("numId").attr("val")
		lvl, _ := strconv.Atoi(numPr.child("ilvl").attr("val"))
		if def, ok := rd.nums[numID]; ok && numID != "0" {
			lvl = max(0, min(lvl, 8))
			f := def.formats[lvl]
			if f != "none" {
				id, _ := strconv.Atoi(numID)
				p.List = &List{Level: lvl, Ordered: f != "bullet" && f != "", ID: id}
				if s := def.starts[lvl]; p.List.Ordered && s != 1 && s >= 0 {
					p.List.Start = max(s, 0)
				}
			}
		}
	}
	p.Align = ppr.child("jc").attr("val")
	switch p.Align {
	case "start":
		p.Align = "left"
	case "end":
		p.Align = "right"
	case "left", "center", "right", "both":
	default:
		p.Align = ""
	}
	ctx := &paraCtx{rels: rels, pStyle: styleID}
	for _, r := range rd.pending {
		ctx.push(r, 0)
	}
	rd.pending = rd.pending[:0]
	rd.inline(e, ctx, "")
	p.Runs = mergeRuns(fieldRuns(ctx.runs, ctx.occ))
	rd.countLinks(p.Runs)
	if sp := ppr.child("sectPr"); sp != nil && rd.inBody && rd.tableDepth == 0 && rd.tbDepth == 0 {
		p.SectionEnd = rd.section(sp, rd.rels)
	}
	return p
}

// countLinks adds up the long link targets of a paragraph, once for each
// link output writes: one for neighbouring runs with the same target, which
// a picture ends.
func (rd *reader) countLinks(runs []Run) {
	for i, r := range runs {
		if len(r.Link) <= maxPropValue || i > 0 && runs[i-1].Link == r.Link && runs[i-1].Image == nil && r.Image == nil {
			continue
		}
		if rd.linkBytes += len(r.Link); rd.linkBytes > maxLinkBytes && rd.maxPart != math.MaxInt64 {
			rd.tooLarge = fmt.Sprintf("link targets repeat past %d bytes", maxLinkBytes)
			rd.linkBytes = maxLinkBytes
		}
	}
}

// inline reads the inline content of a paragraph or of a container in it.
func (rd *reader) inline(e *elem, ctx *paraCtx, link string) {
	if e == nil {
		return
	}
	for _, k := range e.kids {
		switch k.name {
		case "r":
			rd.run(k, ctx, link)
		case "hyperlink":
			l := link
			if id := k.attrNS("relationships", "id"); id != "" {
				if rel, ok := ctx.rels[id]; ok {
					l = rel.Target
				}
			}
			if a := k.attr("anchor"); a != "" && l == link {
				l = "#" + a
			}
			rd.inline(k, ctx, l)
		case "ins", "smartTag", "customXml", "fldSimple", "dir", "bdo":
			l := link
			if k.name == "fldSimple" {
				if u := hyperlinkField(k.attr("instr")); u != "" {
					l = u
				}
				if instr := fieldInstr(k.attr("instr")); instr != "" && len(ctx.fields) < 16 && !ctx.inInstr() {
					ctx.lastOcc++
					// Inside a hyperlink field's result the link goes on.
					f := field{separated: true, instr: []byte(instr), keyword: instr, occ: ctx.lastOcc}
					if n := len(ctx.fields); n > 0 {
						f.link = ctx.fields[n-1].link
					}
					ctx.fields = append(ctx.fields, f)
					rd.inline(k, ctx, l)
					n := len(ctx.fields)
					if f := ctx.fields[n-1]; !f.shown {
						rd.emptyField(ctx, f, l)
					}
					ctx.fields = ctx.fields[:n-1]
					continue
				}
			}
			rd.inline(k, ctx, l)
		case "sdt":
			rd.inline(k.child("sdtContent"), ctx, link)
		case "commentRangeStart", "commentRangeEnd":
			if r, ok := rd.commentMarker(k); ok && !ctx.inInstr() {
				r.Link = link
				ctx.pushMarker(r)
			}
		case "oMath", "oMathPara":
			// Equations: keep their text.
			for _, t := range collectText(nil, k) {
				ctx.push(Run{Text: t, Link: link}, 0)
			}
		}
	}
}

func collectText(out []string, e *elem) []string {
	for _, k := range e.kids {
		if k.name == "t" {
			out = append(out, k.text)
		} else {
			out = collectText(out, k)
		}
	}
	return out
}

// hyperlinkField returns the target of a HYPERLINK field instruction.
func hyperlinkField(instr string) string {
	f := strings.Fields(instr)
	if len(f) < 2 || !strings.EqualFold(f[0], "HYPERLINK") {
		return ""
	}
	target, anchor := "", ""
	for i := 1; i < len(f); i++ {
		a := strings.Trim(f[i], `"`)
		switch {
		case f[i] == `\l` && i+1 < len(f):
			anchor = strings.Trim(f[i+1], `"`)
			i++
		case strings.HasPrefix(f[i], `\`):
			if i+1 < len(f) && !strings.HasPrefix(f[i+1], `\`) {
				i++ // switch argument
			}
		case target == "":
			target = a
		}
	}
	if target == "" && anchor != "" {
		return "#" + anchor
	}
	if anchor != "" {
		return target + "#" + anchor
	}
	return target
}

// runProps holds resolved run formatting.
type runProps struct {
	bold, italic, underline, strike, sup, sub, caps bool
	font, color, highlight                          string
	vanish                                          bool
}

func (rp *runProps) apply(rpr *elem) {
	if rpr == nil {
		return
	}
	if v, ok := on(rpr.child("b")); ok {
		rp.bold = v
	}
	if v, ok := on(rpr.child("i")); ok {
		rp.italic = v
	}
	if u := rpr.child("u"); u != nil {
		rp.underline = u.attr("val") != "none" && u.attr("val") != "0"
	}
	if v, ok := on(rpr.child("strike")); ok {
		rp.strike = v
	}
	if v, ok := on(rpr.child("dstrike")); ok && v {
		rp.strike = true
	}
	if v, ok := on(rpr.child("vanish")); ok {
		rp.vanish = v
	}
	if va := rpr.child("vertAlign"); va != nil {
		rp.sup = va.attr("val") == "superscript"
		rp.sub = va.attr("val") == "subscript"
	}
	if f := rpr.child("rFonts"); f != nil {
		if a := f.attr("ascii"); a != "" {
			rp.font = a
		} else if a := f.attr("hAnsi"); a != "" {
			rp.font = a
		}
	}
	if c := rpr.child("color").attr("val"); c != "" {
		rp.color = c
		if c == "auto" {
			rp.color = ""
		}
	}
	if h := rpr.child("highlight").attr("val"); h != "" {
		rp.highlight = h
		if h == "none" {
			rp.highlight = ""
		}
	}
}

// resolve computes a run's formatting: document defaults, the
// paragraph style's chain, the character style's chain, direct.
func (rd *reader) resolve(rpr *elem, pStyle string) runProps {
	var rp runProps
	rp.apply(rd.defRPr)
	ch := rd.chain(pStyle)
	for i := len(ch) - 1; i >= 0; i-- {
		rp.apply(ch[i].rPr)
	}
	cs := rd.chain(rpr.child("rStyle").attr("val"))
	for i := len(cs) - 1; i >= 0; i-- {
		rp.apply(cs[i].rPr)
	}
	rp.apply(rpr)
	return rp
}

// maxFontNameScan is how much of a font name isCodeFont examines. It is
// called for every run (or style), and the name can come from one style
// or table entry shared by all of them, so examining all of a long name
// makes reading quadratic (#385). Real font names are far shorter.
const maxFontNameScan = 256

func isCodeFont(f string) bool {
	if len(f) > maxFontNameScan {
		f = f[:maxFontNameScan]
	}
	l := strings.ToLower(f)
	for _, m := range []string{"courier", "consolas", "menlo", "monaco", "lucida console", "lucida sans typewriter", "inconsolata", "mono", "code", "andale"} {
		if strings.Contains(l, m) {
			return true
		}
	}
	return false
}

func (rd *reader) run(e *elem, ctx *paraCtx, link string) {
	rpr := e.child("rPr")
	rp := rd.resolve(rpr, ctx.pStyle)
	if rp.vanish {
		return // hidden text
	}
	base := Run{
		Bold: rp.bold, Italic: rp.italic, Underline: rp.underline, Strike: rp.strike,
		Superscript: rp.sup, Subscript: rp.sub, Code: isCodeFont(rp.font),
		Font: rpr.path("rFonts").attr("ascii"), Color: rp.color, Highlight: rp.highlight,
		Link: link,
	}
	if n := len(ctx.fields); n > 0 && ctx.fields[n-1].link != "" && base.Link == "" {
		base.Link = ctx.fields[n-1].link
	}
	add := func(r Run) {
		if ctx.inInstr() {
			return // field instructions are not shown
		}
		occ := 0
		if n := len(ctx.fields); n > 0 && ctx.fields[n-1].keyword != "" && r.Text != "" {
			r.Field = ctx.fields[n-1].keyword
			ctx.fields[n-1].shown = true
			occ = ctx.fields[n-1].occ
		}
		ctx.push(r, occ)
	}
	symbol := strings.EqualFold(rp.font, "Symbol")
	text := func(s string) {
		if symbol {
			s = strings.Map(symbolChar, s)
		}
		r := base
		r.Text = s
		add(r)
	}
	// own is rpr cut down to what is read, for the runs made of alternate
	// content: one run can hold any number of them.
	var own *elem
	for _, k := range e.kids {
		switch k.name {
		case "t":
			text(k.text)
		case "tab", "ptab":
			text("\t")
		case "br":
			if k.attr("type") == "page" {
				r := base
				r.PageBreak = true
				add(r)
			} else {
				text("\n")
			}
		case "cr":
			text("\n")
		case "noBreakHyphen":
			text("-")
		case "sym":
			if v, err := strconv.ParseUint(k.attr("char"), 16, 32); err == nil {
				c := rune(v)
				if strings.EqualFold(k.attr("font"), "Symbol") {
					c = symbolChar(c)
				} else if c >= 0xF020 && c <= 0xF0FF {
					c -= 0xF000 // symbol fonts map into the private use area
				}
				if c >= 0x20 {
					r := base
					r.Text = string(c)
					add(r)
				}
			}
		case "instrText":
			if n := len(ctx.fields); n > 0 && !ctx.fields[n-1].separated {
				if f := &ctx.fields[n-1]; len(f.instr) < maxInstr {
					f.instr = append(f.instr, k.text...)
				}
			}
		case "fldChar":
			switch k.attr("fldCharType") {
			case "begin":
				if len(ctx.fields) < 16 {
					ctx.lastOcc++
					ctx.fields = append(ctx.fields, field{occ: ctx.lastOcc})
				} else {
					ctx.dropped++
				}
			case "separate":
				if ctx.dropped > 0 {
					// The separator of a field past the nesting cap.
				} else if n := len(ctx.fields); n > 0 {
					f := &ctx.fields[n-1]
					// The instruction is read once, however often the
					// field is separated.
					if !f.separated {
						f.separated = true
						f.link = hyperlinkField(string(f.instr))
						f.keyword = fieldInstr(string(f.instr))
					}
					if f.link != "" {
						base.Link = f.link
					}
				}
			case "end":
				if ctx.dropped > 0 {
					ctx.dropped--
				} else if n := len(ctx.fields); n > 0 {
					f := ctx.fields[n-1]
					ctx.fields = ctx.fields[:n-1]
					if !f.separated {
						f.keyword = fieldInstr(string(f.instr))
					}
					if f.keyword != "" && !f.shown && !ctx.inInstr() {
						rd.emptyField(ctx, f, base.Link)
					}
				}
			}
		case "drawing":
			if img := rd.drawing(k, ctx.rels); img != nil {
				r := base
				r.Image = img
				add(r)
			}
			rd.textBoxes(k, ctx, base, nil)
		case "pict", "object":
			if img := rd.vml(k, ctx.rels); img != nil {
				r := base
				r.Image = img
				add(r)
			}
			rd.textBoxes(k, ctx, base, nil)
		case "commentReference":
			if !ctx.inInstr() {
				rd.commentReference(k, ctx, base.Link)
			}
		case "footnoteReference", "endnoteReference":
			if id, err := strconv.Atoi(k.attr("id")); err == nil {
				r := base
				if k.name == "footnoteReference" {
					r.Footnote = id
				} else {
					r.Endnote = id
				}
				add(r)
			}
		case "AlternateContent":
			// A text box's drawing says more than its VML fallback.
			if d := wordShapeBox(k.child("Choice")); d != nil && k.child("Fallback") != nil {
				rd.textBoxes(d, ctx, base, k.child("Fallback"))
				continue
			}
			// Prefer the fallback's content when the choice is unknown.
			// The synthetic run carries the outer run's rPr only when it
			// has one: a nil kid would fault in elem.child (#383).
			alt := k.child("Fallback")
			if alt == nil {
				alt = k.child("Choice")
			}
			if alt != nil {
				kids := make([]*elem, 0, len(alt.kids)+1)
				if rpr != nil {
					if own == nil {
						own = slimRPr(rpr)
					}
					kids = append(kids, own)
				}
				rd.run(&elem{name: "r", kids: append(kids, alt.kids...)}, ctx, link)
			}
		}
	}
}

// emptyField adds the run of a field that showed no result, so a PAGE
// field without a cached number is still there.
func (rd *reader) emptyField(ctx *paraCtx, f field, link string) {
	ctx.push(Run{Field: f.keyword, Link: link}, f.occ)
}

// image loads the image of a relationship ID.
func (rd *reader) image(rels map[string]opc.Rel, id string) *Image {
	rel, ok := rels[id]
	if !ok || rel.External {
		return nil
	}
	img := &Image{ContentType: rd.pkg.ContentType(rel.Target), Name: path.Base(rel.Target)}
	if !rd.opt.NoImages {
		if img.Data = rd.imagePart(rel.Target); img.Data == nil {
			return nil
		}
	}
	return img
}

// imagePart returns the bytes of an image part, or nil for one that cannot
// be read. All of a document's images together may decompress to maxPart
// bytes more than their compressed sizes explain: past that the document
// is refused.
func (rd *reader) imagePart(part string) []byte {
	key := strings.ToLower(part) // as the package finds it
	if data, ok := rd.imageData[key]; ok {
		return data
	}
	if rd.imageData == nil {
		rd.imageData = map[string][]byte{}
	}
	rd.imageData[key] = nil
	if rd.pkg.Size(part) > rd.maxPart {
		return nil // over the limit of a part
	}
	n := rd.pkg.Inflation(part)
	if n > rd.imageLeft {
		rd.tooLarge = fmt.Sprintf("images decompress past %d bytes", rd.maxPart)
		rd.imageLeft = 0
		return nil
	}
	rd.imageLeft -= n
	data, err := rd.pkg.Read(part)
	if err != nil {
		return nil
	}
	rd.imageData[key] = data
	return data
}

const emuPerPoint = 12700

// drawing returns the picture of a drawing, nil when it has none. What is
// in the drawing's text boxes stays there.
func (rd *reader) drawing(e *elem, rels map[string]opc.Rel) *Image {
	blip := e.findOutsideBoxes("blip")
	if blip == nil {
		return nil
	}
	return rd.drawingImage(e, blip, rels)
}

func (rd *reader) drawingImage(e, blip *elem, rels map[string]opc.Rel) *Image {
	img := rd.image(rels, blip.attrNS("relationships", "embed"))
	if img == nil {
		return nil
	}
	if ext := e.findOutsideBoxes("extent"); ext != nil {
		cx, _ := strconv.ParseFloat(ext.attr("cx"), 64)
		cy, _ := strconv.ParseFloat(ext.attr("cy"), 64)
		img.Width, img.Height = cx/emuPerPoint, cy/emuPerPoint
	}
	if dp := e.findOutsideBoxes("docPr"); dp != nil {
		img.AltText = dp.attr("descr")
		if n := dp.attr("name"); n != "" {
			img.Name = n
		}
	}
	return img
}

// vml is drawing for a VML picture.
func (rd *reader) vml(e *elem, rels map[string]opc.Rel) *Image {
	data := e.findOutsideBoxes("imagedata")
	if data == nil {
		return nil
	}
	return rd.vmlImage(e, data, rels)
}

func (rd *reader) vmlImage(e, data *elem, rels map[string]opc.Rel) *Image {
	id := data.attrNS("relationships", "id")
	if id == "" {
		return nil
	}
	img := rd.image(rels, id)
	if img == nil {
		return nil
	}
	if sh := e.findOutsideBoxes("shape"); sh != nil {
		for _, decl := range strings.Split(sh.attr("style"), ";") {
			k, v, _ := strings.Cut(decl, ":")
			pt := parseCSSLength(v)
			switch strings.TrimSpace(k) {
			case "width":
				img.Width = pt
			case "height":
				img.Height = pt
			}
		}
		img.AltText = sh.attr("alt")
	}
	return img
}

// parseCSSLength converts a VML length ("72pt", "1in", "2.5cm") to points.
func parseCSSLength(s string) float64 {
	s = strings.TrimSpace(s)
	for unit, f := range map[string]float64{"pt": 1, "in": 72, "cm": 72 / 2.54, "mm": 72 / 25.4, "px": 0.75} {
		if strings.HasSuffix(s, unit) {
			v, _ := strconv.ParseFloat(strings.TrimSuffix(s, unit), 64)
			return v * f
		}
	}
	v, _ := strconv.ParseFloat(s, 64)
	return v * 0.75
}

// mergeRuns joins neighbouring text runs with the same formatting.
func mergeRuns(in []Run) []Run {
	rs := in[:0:0]
	for _, r := range in {
		if r.Text != "" || !plainRun(r) {
			rs = append(rs, r)
		}
	}
	var out []Run
	for i := 0; i < len(rs); {
		r := rs[i]
		if !plainRun(r) {
			out = append(out, r)
			i++
			continue
		}
		// Join a stretch of same-format text runs in one go (repeated +=
		// is quadratic in the number of runs).
		j := i + 1
		n := len(r.Text)
		for j < len(rs) && plainRun(rs[j]) && sameFormat(r, rs[j]) {
			n += len(rs[j].Text)
			j++
		}
		if j > i+1 {
			var b strings.Builder
			b.Grow(n)
			for _, x := range rs[i:j] {
				b.WriteString(x.Text)
			}
			r.Text = b.String()
		}
		out = append(out, r)
		i = j
	}
	return out
}

// plainRun reports a text run (no image, break or note reference).
func plainRun(r Run) bool {
	return r.Image == nil && !r.PageBreak && r.Footnote == 0 && r.Endnote == 0 && r.Field == "" &&
		r.CommentStart == 0 && r.CommentEnd == 0 && r.TextBox == nil
}

// isMarker reports a comment marker or text box run: runs that 0.3 added
// to what Read returns and that output leaves out.
func isMarker(r Run) bool {
	return r.Text == "" && (r.CommentStart != 0 || r.CommentEnd != 0 || r.TextBox != nil)
}

func sameFormat(a, b Run) bool {
	a.Text, b.Text = "", ""
	return a == b
}

func xmlTrue(s string) bool { return s == "1" || s == "true" || s == "on" }
