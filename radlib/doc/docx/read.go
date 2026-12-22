package docx

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/doc/internal/opc"
)

// ErrFormat reports a file that is not a readable DOCX document.
var ErrFormat = errors.New("docx: not a valid document")

// Options configure reading.
type Options struct {
	// MaxPartSize limits the decompressed size of each part (the main
	// document, images), in bytes; 0 means 512 MiB. A negative value means
	// no limit, for trusted files only: a zip entry of a few KiB can then
	// decompress to more bytes than memory holds.
	MaxPartSize int64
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
func Read(r io.ReaderAt, size int64, opt *Options) (*Document, error) {
	var o Options
	if opt != nil {
		o = *opt
	}
	pkg, err := opc.NewReader(r, size, o.MaxPartSize)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	main, err := pkg.MainPart("/officeDocument")
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	rd := &reader{pkg: pkg, opt: o, main: main, styles: map[string]*style{}, nums: map[string]*numDef{}}
	rels, err := pkg.Rels(main)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	rd.rels = map[string]opc.Rel{}
	for _, rel := range rels {
		rd.rels[rel.ID] = rel
	}
	firstPart(rels, "/styles", rd.readStyles)
	firstPart(rels, "/numbering", rd.readNumbering)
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
	firstPart(rels, "/footnotes", func(part string) (ok bool) {
		doc.Footnotes, ok = rd.readNotes(part, "footnote")
		return ok
	})
	firstPart(rels, "/endnotes", func(part string) (ok bool) {
		doc.Endnotes, ok = rd.readNotes(part, "endnote")
		return ok
	})
	for _, rel := range rels {
		if rel.HasType("/comments") && !rel.External {
			rd.readComments(rel.Target)
			break
		}
	}
	rd.readCore()
	return doc, nil
}

// maxPartTries bounds how many missing or broken parts firstPart passes
// over: each can cost as much to parse as a good one.
const maxPartTries = 4

// firstPart calls read with the internal targets of the relationships of
// one kind until it reports that it read the part. A document has one part
// of each kind, but a file can repeat its relationship many times: no part
// is tried twice, and at most maxPartTries are.
func firstPart(rels []opc.Rel, kind string, read func(part string) bool) {
	tried := map[string]bool{}
	for _, rel := range rels {
		if !rel.HasType(kind) || rel.External {
			continue
		}
		key := strings.ToLower(rel.Target) // part names ignore case
		if tried[key] {
			continue
		}
		tried[key] = true
		if read(rel.Target) || len(tried) == maxPartTries {
			return
		}
	}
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
	// imageData caches the bytes of each image part, so a part referenced
	// many times is read and retained once.
	imageData map[string][]byte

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
	// case); hfNodes is the XML nodes all of them may still use.
	hdrFtrCache map[string][]Block
	hfNodes     int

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
	// pictures records the blip and imagedata elements read. A picture
	// inside a text box is already the image of the drawing that anchors
	// the box (as before text boxes were read), so the box's content
	// leaves it out.
	pictures map[*elem]bool
}

// style is a paragraph, character or table style.
type style struct {
	id, name, typ, basedOn string
	pPr, rPr               *elem
}

// numDef is one numbering instance: its levels' formats.
type numDef struct {
	formats  [9]string
	starts   [9]int
	abstract string
}

// treeBudget is tree with a node budget shared between parts: the part
// may use what is left of *budget, and what it uses is taken off.
func (rd *reader) treeBudget(part string, budget *int) (*elem, error) {
	if *budget <= 0 {
		return nil, fmt.Errorf("%w: %s: node budget used up", ErrFormat, part)
	}
	rc, err := rd.pkg.Open(part)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	defer rc.Close()
	t, err := parseTree(rc, *budget)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrFormat, part, err)
	}
	*budget -= countNodes(t)
	return t, nil
}

// countNodes counts the elements of a tree.
func countNodes(e *elem) int {
	n := 1
	stack := []*elem{e}
	for len(stack) > 0 {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n += len(e.kids)
		stack = append(stack, e.kids...)
	}
	return n
}

func (rd *reader) tree(part string) (*elem, error) {
	rc, err := rd.pkg.Open(part)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	defer rc.Close()
	t, err := parseTree(rc, 4<<20)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrFormat, part, err)
	}
	return t, nil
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
	rd.defRPr = st.path("docDefaults", "rPrDefault", "rPr")
	for _, s := range st.kids {
		if s.name != "style" {
			continue
		}
		if s.attr("type") == "paragraph" && xmlTrue(s.attr("default")) {
			rd.defaultPStyle = s.attr("styleId")
		}
		rd.styles[s.attr("styleId")] = &style{
			id: s.attr("styleId"), typ: s.attr("type"),
			name:    s.child("name").attr("val"),
			basedOn: s.child("basedOn").attr("val"),
			pPr:     s.child("pPr"), rPr: s.child("rPr"),
		}
	}
	return true
}

// chain returns a style and the styles it is based on, nearest first.
func (rd *reader) chain(id string) []*style {
	var out []*style
	for i := 0; id != "" && i < 20; i++ {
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
	rels, _ := rd.pkg.Rels(part)
	relMap := map[string]opc.Rel{}
	for _, r := range rels {
		relMap[r.ID] = r
	}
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
	if e == nil {
		return nil
	}
	var out []Block
	rd.blocksDepth++
	defer func() {
		rd.blocksDepth--
		// Comment markers after the last paragraph go at its end; the
		// rest of a part's markers are dropped, not carried into the
		// next part.
		if len(rd.pending) > 0 {
			if p := lastParagraph(out, 0); p != nil {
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
			out = append(out, rd.blocks(k.child("sdtContent"), rels)...)
		case "customXml", "ins", "smartTag":
			out = append(out, rd.blocks(k, rels)...)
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
		n := strings.ToLower(s.name)
		if strings.HasPrefix(n, "heading ") {
			if l, err := strconv.Atoi(strings.TrimSpace(n[8:])); err == nil && l >= 1 && l <= 9 {
				p.Heading = l
				break
			}
		}
	}
	if p.Heading == 0 {
		lvl := ppr.child("outlineLvl")
		for _, s := range chain {
			if lvl != nil {
				break
			}
			lvl = s.pPr.child("outlineLvl")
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
		numPr = s.pPr.child("numPr")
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
	if sp := ppr.child("sectPr"); sp != nil && rd.inBody && rd.tableDepth == 0 && rd.tbDepth == 0 {
		p.SectionEnd = rd.section(sp, rd.rels)
	}
	return p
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
			for _, t := range collectText(k) {
				ctx.push(Run{Text: t, Link: link}, 0)
			}
		}
	}
}

func collectText(e *elem) []string {
	var out []string
	for _, k := range e.kids {
		if k.name == "t" {
			out = append(out, k.text)
		} else {
			out = append(out, collectText(k)...)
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
	rp := rd.resolve(e.child("rPr"), ctx.pStyle)
	if rp.vanish {
		return // hidden text
	}
	base := Run{
		Bold: rp.bold, Italic: rp.italic, Underline: rp.underline, Strike: rp.strike,
		Superscript: rp.sup, Subscript: rp.sub, Code: isCodeFont(rp.font),
		Font: e.path("rPr", "rFonts").attr("ascii"), Color: rp.color, Highlight: rp.highlight,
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
					f.separated = true
					f.link = hyperlinkField(string(f.instr))
					if f.link != "" {
						base.Link = f.link
					}
					f.keyword = fieldInstr(string(f.instr))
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
			rd.textBoxes(k, ctx, base)
		case "pict", "object":
			if img := rd.vml(k, ctx.rels); img != nil {
				r := base
				r.Image = img
				add(r)
			}
			rd.textBoxes(k, ctx, base)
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
			// Prefer the fallback's content when the choice is unknown.
			// The synthetic run carries the outer run's rPr only when it
			// has one: a nil kid would fault in elem.child (#383).
			alt := k.child("Fallback")
			if alt == nil {
				alt = k.child("Choice")
			}
			if alt != nil {
				kids := make([]*elem, 0, len(alt.kids)+1)
				if rpr := e.child("rPr"); rpr != nil {
					kids = append(kids, rpr)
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
		data, ok := rd.imageData[rel.Target]
		if !ok {
			var err error
			data, err = rd.pkg.Read(rel.Target)
			if err != nil {
				return nil
			}
			if rd.imageData == nil {
				rd.imageData = map[string][]byte{}
			}
			rd.imageData[rel.Target] = data
		}
		img.Data = data
	}
	return img
}

const emuPerPoint = 12700

func (rd *reader) drawing(e *elem, rels map[string]opc.Rel) *Image {
	blip := e.find("blip")
	if blip == nil {
		return nil
	}
	if rd.pictures[blip] {
		return nil
	}
	if rd.pictures == nil {
		rd.pictures = map[*elem]bool{}
	}
	rd.pictures[blip] = true
	return rd.drawingImage(e, blip, rels)
}

func (rd *reader) drawingImage(e, blip *elem, rels map[string]opc.Rel) *Image {
	img := rd.image(rels, blip.attrNS("relationships", "embed"))
	if img == nil {
		return nil
	}
	if ext := e.find("extent"); ext != nil {
		cx, _ := strconv.ParseFloat(ext.attr("cx"), 64)
		cy, _ := strconv.ParseFloat(ext.attr("cy"), 64)
		img.Width, img.Height = cx/emuPerPoint, cy/emuPerPoint
	}
	if dp := e.find("docPr"); dp != nil {
		img.AltText = dp.attr("descr")
		if n := dp.attr("name"); n != "" {
			img.Name = n
		}
	}
	return img
}

func (rd *reader) vml(e *elem, rels map[string]opc.Rel) *Image {
	data := e.find("imagedata")
	if data == nil || rd.pictures[data] {
		return nil
	}
	if rd.pictures == nil {
		rd.pictures = map[*elem]bool{}
	}
	rd.pictures[data] = true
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
	if sh := e.find("shape"); sh != nil {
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
