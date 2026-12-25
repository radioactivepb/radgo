package rtf

import (
	"encoding/hex"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/doc/docx"
	"git.radon.win/radon/radgo/radlib/doc/internal/pagehook"
	"git.radon.win/radon/radgo/radlib/text/textenc"
)

// skipDests are destinations whose content is not part of the text.
var skipDests = map[string]bool{
	"header": true, "headerl": true, "headerr": true, "headerf": true,
	"footer": true, "footerl": true, "footerr": true, "footerf": true,
	"pntext": true, "pntxta": true, "pntxtb": true, "listtext": true,
	"nonshppict": true, "themedata": true, "colorschememapping": true,
	"latentstyles": true, "datastore": true, "xmlnstbl": true, "rsidtbl": true,
	"generator": true, "mmathPr": true, "annotation": true, "atnid": true,
	"atnauthor": true, "atndate": true, "atnref": true, "xe": true, "tc": true, "tcn": true,
	"txe": true, "ftnsep": true, "ftnsepc": true, "aftnsep": true, "aftnsepc": true,
	"ftncn": true, "aftncn": true, "revtbl": true, "filetbl": true, "upr": true,
	"leveltext": true, "levelnumbers": true, "listname": true, "shprslt": true, "shptxt": true,
	"objdata": true, "objclass": true, "template": true, "docvar": true,
	"keywords": true, "operator": true, "comment": true, "doccomm": true,
	"company": true, "manager": true, "category": true, "hlinkbase": true,
	"printim": true, "buptim": true, "bkmkstart": true, "bkmkend": true,
	"pict0": true, "do": true, "macpict": true, "fchars": true, "lchars": true,
	"pgdsctbl": true, "nonesttables": true, "pnseclvl": true, "background": true,
}

// inBody reports a destination whose text is document content.
func (p *parser) inBody() bool {
	switch p.st.dest {
	case dText, dFldRslt, dFootnote:
		return true
	}
	return false
}

// openGroup runs after '{' pushed the state: groups inside the font table
// and style sheet are one entry each.
func (p *parser) openGroup() {
	switch p.st.dest {
	case dFontTable:
		p.st.dest = dFont
		p.curFont.id, p.curFont.charset, p.curFont.cpg = -1, -1, 0
		p.info.text.Reset()
	case dStyleSheet:
		p.st.dest = dStyle
		p.curStyle.id, p.curStyle.para, p.curStyle.done, p.curStyle.outline = 0, true, false, 0
		p.info.text.Reset()
	}
}

func (p *parser) fontID() int {
	if p.st.cp.font < 0 {
		return p.deff
	}
	return p.st.cp.font
}

// word handles a control word.
func (p *parser) word(w string, n int, has bool) {
	if p.st.dest == dSkip {
		return
	}
	on := !has || n != 0
	if skipDests[w] {
		p.st.dest = dSkip
		return
	}
	switch w {
	// Character set.
	case "ansi":
		p.ansi = textenc.Lookup("windows-1252")
	case "mac":
		p.ansi = textenc.Lookup("macintosh")
	case "pc":
		p.ansi = &cp437
	case "pca":
		p.ansi = &cp850
	case "ansicpg":
		if e := codePage(n); e != nil {
			p.ansi = e
		}
	case "deff":
		p.deff = n

	// Destinations.
	case "fonttbl":
		p.st.dest = dFontTable
		p.curFont.id, p.curFont.charset, p.curFont.cpg = -1, -1, 0
		p.info.text.Reset()
	case "colortbl":
		p.st.dest = dColorTable
		p.curColor.set = false
		p.curColor.r, p.curColor.g, p.curColor.b = 0, 0, 0
	case "stylesheet":
		p.st.dest = dStyleSheet
	case "info":
		p.st.dest = dInfo
	case "title", "author", "subject":
		if p.st.dest == dInfo {
			p.st.dest = dInfoText
			p.st.infoKey = w
			p.info.text.Reset()
		} else {
			p.st.dest = dSkip
		}
	case "creatim", "revtim":
		if p.st.dest == dInfo {
			p.st.dest = dInfoTime
			p.st.infoKey = w
		} else {
			p.st.dest = dSkip
		}
	case "yr":
		p.info.yr = n
	case "mo":
		p.info.mo = n
	case "dy":
		p.info.dy = n
	case "hr":
		p.info.hr = n
	case "min":
		p.info.min = n
	case "pict":
		if !p.inBody() && !(p.st.dest == dShapeValue && p.shapeProp == "pib") {
			p.st.dest = dSkip
			return
		}
		p.pict.out = p.out
		p.pict.link = p.st.link
		if p.st.cp.hidden {
			p.pict.out = nil
		}
		dest := p.st.dest
		p.st.dest = dPict
		p.pict.kind = ""
		p.pict.w, p.pict.h, p.pict.sx, p.pict.sy, p.pict.goalW, p.pict.goalH = 0, 0, 100, 100, 0, 0
		p.pict.binary = false
		p.pict.data.Reset()
		if dest == dShapeValue {
			// A picture shape: its size is the shape's.
			p.pict.goalW, p.pict.goalH = p.shape[2]-p.shape[0], p.shape[3]-p.shape[1]
		}
	case "pngblip":
		p.pict.kind = "image/png"
	case "jpegblip":
		p.pict.kind = "image/jpeg"
	case "emfblip":
		p.pict.kind = "image/x-emf"
	case "wmetafile":
		p.pict.kind = "image/x-wmf"

	// Drawing objects: only a picture shape's picture is read.
	case "shpleft":
		p.shape[0] = n
	case "shptop":
		p.shape[1] = n
	case "shpright":
		p.shape[2] = n
	case "shpbottom":
		p.shape[3] = n
	case "shp":
		if p.inBody() {
			p.st.dest = dShape
			p.shape = [4]int{}
		} else {
			p.st.dest = dSkip
		}
	case "sn":
		if p.st.dest == dShape {
			p.st.dest = dShapeName
			p.info.text.Reset()
		} else {
			p.st.dest = dSkip
		}
	case "sv":
		if p.st.dest == dShape {
			p.st.dest = dShapeValue
		} else {
			p.st.dest = dSkip
		}
	case "picw":
		p.pict.w = n
	case "pich":
		p.pict.h = n
	case "picwgoal":
		p.pict.goalW = n
	case "pichgoal":
		p.pict.goalH = n
	case "picscalex":
		p.pict.sx = n
	case "picscaley":
		p.pict.sy = n
	case "field":
		if !p.inBody() {
			p.st.dest = dSkip
			return
		}
		if len(p.fields) > 1<<20 {
			p.st.dest = dSkip
			return
		}
		p.fields = append(p.fields, &field{})
		p.st.fieldIdx = len(p.fields)
		p.st.dest = dField
	case "fldinst":
		if p.st.dest == dField {
			p.st.dest = dFldInst
		} else {
			p.st.dest = dSkip
		}
	case "fldrslt":
		if p.st.dest == dField {
			p.st.dest = dFldRslt
			if f := p.field(p.st.fieldIdx); f != nil && f.link != "" {
				p.st.link = f.link
			}
		} else {
			p.st.dest = dSkip
		}
	case "footnote":
		if !p.inBody() {
			p.st.dest = dSkip
			return
		}
		p.flushBytes()
		nb := &builder{}
		p.noteStack = append(p.noteStack, &noteCtx{b: nb})
		p.out = nb
		p.st.dest = dFootnote
		p.st.pp = paraProps{}
		p.st.link = ""
	case "ftnalt":
		if p.st.dest == dFootnote && len(p.noteStack) > 0 {
			p.noteStack[len(p.noteStack)-1].endnote = true
		}
	case "listtable":
		p.st.dest = dListTable
	case "list":
		if p.st.dest == dListTable {
			p.st.dest = dList
			p.curList.id, p.curList.n = 0, 0
			p.curList.levels = [9]listLevel{}
		}
	case "listlevel":
		if p.st.dest == dList {
			p.st.dest = dListLevel
			if p.curList.n < 9 {
				p.curList.levels[p.curList.n] = listLevel{start: 1}
			}
		}
	case "levelnfc", "levelnfcn":
		if p.st.dest == dListLevel && p.curList.n < 9 {
			p.curList.levels[p.curList.n].ordered = n != 23 && n != 255
		}
	case "levelstartat":
		if p.st.dest == dListLevel && p.curList.n < 9 {
			p.curList.levels[p.curList.n].start = n
		}
	case "listid":
		switch p.st.dest {
		case dList:
			p.curList.id = n
		case dListOverride:
			p.curOverride.listID = n
		}
	case "listoverridetable":
		p.st.dest = dListOverrideTable
	case "listoverride":
		if p.st.dest == dListOverrideTable {
			p.st.dest = dListOverride
			p.curOverride.ls, p.curOverride.listID = 0, 0
		}

	// Font table entries.
	case "f":
		switch p.st.dest {
		case dFont, dFontTable:
			p.curFont.id = n
		case dStyle:
		default:
			p.st.cp.font = n
		}
	case "fcharset":
		p.curFont.charset = n
	case "cpg":
		p.curFont.cpg = n

	// Colour table entries.
	case "red":
		p.curColor.r, p.curColor.set = n, true
	case "green":
		p.curColor.g, p.curColor.set = n, true
	case "blue":
		p.curColor.b, p.curColor.set = n, true

	// Style sheet entries and paragraph styles.
	case "s":
		if p.st.dest == dStyle {
			p.curStyle.id, p.curStyle.para = n, true
		} else {
			p.st.pp.style = n
		}
	case "cs", "ds", "ts", "tsrowd":
		if p.st.dest == dStyle {
			p.curStyle.para = false
		}
	case "outlinelevel":
		lv := 0
		if n >= 0 && n < 9 {
			lv = n + 1
		}
		if p.st.dest == dStyle {
			p.curStyle.outline = lv
		} else {
			p.st.pp.outline = lv
		}

	// Unicode.
	case "uc":
		if n >= 0 && n < 16 {
			p.st.uc = n
		}
	case "u":
		if has {
			p.unicode(n)
		}

	// Character formatting.
	case "plain":
		p.st.cp = charProps{font: -1}
	case "b":
		p.st.cp.bold = on
	case "i":
		p.st.cp.italic = on
	case "ul", "uld", "uldash", "uldashd", "uldashdd", "uldb", "ulhwave", "ulldash",
		"ulth", "ulthd", "ulthdash", "ulthdashd", "ulthdashdd", "ulthldash", "ululdbwave",
		"ulw", "ulwave":
		p.st.cp.underline = on
	case "ulnone":
		p.st.cp.underline = false
	case "strike", "striked":
		p.st.cp.strike = on
	case "super":
		p.st.cp.sup, p.st.cp.sub = on, false
	case "sub":
		p.st.cp.sub, p.st.cp.sup = on, false
	case "nosupersub":
		p.st.cp.sup, p.st.cp.sub = false, false
	case "v", "deleted":
		p.st.cp.hidden = on
	case "cf":
		p.st.cp.color = n

	// Paragraph formatting.
	case "pard":
		p.st.pp = paraProps{}
	case "ls":
		switch p.st.dest {
		case dListOverride:
			p.curOverride.ls = n
		default:
			p.st.pp.ls = n
		}
	case "pn":
		if p.inBody() {
			p.st.dest = dPn
			p.pn.kind, p.pn.start = 0, 1
		} else {
			p.st.dest = dSkip
		}
	case "pnlvlblt":
		p.pn.kind = 1
	case "pnlvlbody":
		p.pn.kind = 2
	case "pnstart":
		p.pn.start = n
	case "pntxta", "pntxtb":
		if p.st.dest == dPn {
			p.st.dest = dSkip
		}
	case "ilvl":
		p.st.pp.ilvl = n
	case "ql":
		p.st.pp.align = ""
	case "qc":
		p.st.pp.align = "center"
	case "qr":
		p.st.pp.align = "right"
	case "qj", "qd":
		p.st.pp.align = "both"
	case "intbl":
		p.st.pp.intbl = true
	case "itap":
		p.st.pp.intbl = n > 0

	// Breaks and special characters.
	case "par":
		p.par(p.st.pp)
	case "sect":
		if p.inBody() && len(p.out.runs) > 0 {
			p.par(p.st.pp)
		}
	case "line":
		p.text("\n")
	case "tab":
		p.text("\t")
	case "page":
		if p.inBody() && !p.st.cp.hidden {
			p.out.runs = append(p.out.runs, docx.Run{PageBreak: true})
		}
	case "emdash":
		p.text("—")
	case "endash":
		p.text("–")
	case "bullet":
		p.text("•")
	case "lquote":
		p.text("‘")
	case "rquote":
		p.text("’")
	case "ldblquote":
		p.text("“")
	case "rdblquote":
		p.text("”")
	case "emspace":
		p.text(" ")
	case "enspace":
		p.text(" ")
	case "qmspace":
		p.text(" ")
	case "zwj":
		p.text("‍")
	case "zwnj":
		p.text("‌")

	// Tables.
	case "trowd":
		p.cellDefs = p.cellDefs[:0]
		p.nextDef = cellDef{}
		p.header = false
	case "trhdr":
		p.header = true
	case "clmgf":
		p.nextDef.hfirst = true
	case "clmrg":
		p.nextDef.hmrg = true
	case "clvmgf":
		p.nextDef.vfirst = true
	case "clvmrg":
		p.nextDef.vmrg = true
	case "cellx":
		if len(p.cellDefs) < 1000 {
			p.cellDefs = append(p.cellDefs, p.nextDef)
		}
		p.nextDef = cellDef{}
	case "cell":
		p.endCell()
	case "row":
		p.endRow()
	case "nestcell", "nestrow":
		// Nested tables are flattened into the outer cell.
		if p.inBody() {
			p.par(p.st.pp)
		}

	// Page setup.
	case "paperw":
		p.paperW = n
	case "paperh":
		p.paperH = n
	case "margl":
		p.margL = n
	case "pgwsxn":
		p.paperW = n
	case "pghsxn":
		p.paperH = n
	case "marglsxn":
		p.margL = n
	}
}

// codePage returns the decoder of a Windows code page number, nil for
// one this reader does not know.
func codePage(n int) charset {
	name := ""
	switch {
	case n == 437:
		return &cp437
	case n == 850:
		return &cp850
	case n == 932:
		name = "shift_jis"
	case n == 936:
		name = "gbk"
	case n == 949:
		name = "euc-kr"
	case n == 950:
		name = "big5"
	case n == 866:
		name = "ibm866"
	case n == 10000:
		name = "macintosh"
	case n == 10007:
		name = "x-mac-cyrillic"
	case n == 65001:
		name = "utf-8"
	case n == 874 || n >= 1250 && n <= 1258:
		name = "windows-" + strconv.Itoa(n)
	}
	if e := textenc.Lookup(name); e != nil {
		return e
	}
	return nil
}

// charsetEncoding maps a font's \fcharset to its code page.
func charsetEncoding(cs int) charset {
	cp := map[int]int{
		77: 10000, 128: 932, 129: 949, 134: 936, 136: 950, 161: 1253, 162: 1254,
		163: 1258, 177: 1255, 178: 1256, 186: 1257, 204: 1251, 222: 874, 238: 1250,
		254: 437, 255: 850,
	}[cs]
	if cp == 0 {
		return nil
	}
	return codePage(cp)
}

func (p *parser) finishFont() {
	if p.curFont.id < 0 {
		return
	}
	name := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(p.info.text.String()), ";"))
	f := &font{name: name}
	if p.curFont.cpg > 0 {
		f.enc = codePage(p.curFont.cpg)
	} else if p.curFont.charset == 0 {
		// ANSI_CHARSET is Windows-1252 whatever \ansicpg says
		// (LibreOffice and Word agree).
		f.enc = textenc.Lookup("windows-1252")
	} else if p.curFont.charset > 0 {
		f.enc = charsetEncoding(p.curFont.charset)
	}
	if len(p.fonts) < 1<<16 {
		p.fonts[p.curFont.id] = f
	}
	p.curFont.id, p.curFont.charset, p.curFont.cpg = -1, -1, 0
	p.info.text.Reset()
}

func (p *parser) finishStyle() {
	if p.curStyle.done {
		return
	}
	p.curStyle.done = true
	name := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(p.info.text.String()), ";"))
	p.info.text.Reset()
	if !p.curStyle.para || len(p.styles) >= 1<<16 {
		return
	}
	s := &styleDef{name: name, outline: p.curStyle.outline}
	if s.outline == 0 {
		l := strings.ToLower(name)
		if rest, ok := strings.CutPrefix(l, "heading "); ok {
			if v, err := strconv.Atoi(rest); err == nil && v >= 1 && v <= 9 {
				s.outline = v
			}
		}
	}
	p.styles[p.curStyle.id] = s
}

func (p *parser) endColor() {
	c := ""
	if p.curColor.set {
		c = hex.EncodeToString([]byte{byte(p.curColor.r), byte(p.curColor.g), byte(p.curColor.b)})
		c = strings.ToUpper(c)
	}
	if len(p.colors) < 1<<16 {
		p.colors = append(p.colors, c)
	}
	p.curColor.set = false
	p.curColor.r, p.curColor.g, p.curColor.b = 0, 0, 0
}

func (p *parser) finishPict() {
	if p.pict.kind == "" || p.pict.out == nil {
		p.pict.data.Reset()
		return
	}
	img := &docx.Image{ContentType: p.pict.kind}
	if !p.opt.NoImages {
		raw := p.pict.data.Bytes()
		if p.pict.binary {
			img.Data = append([]byte(nil), raw...)
		} else {
			if len(raw)%2 == 1 {
				raw = raw[:len(raw)-1]
			}
			img.Data = make([]byte, len(raw)/2)
			hex.Decode(img.Data, raw)
		}
	}
	sx, sy := float64(p.pict.sx)/100, float64(p.pict.sy)/100
	if sx <= 0 {
		sx = 1
	}
	if sy <= 0 {
		sy = 1
	}
	if p.pict.goalW > 0 && p.pict.goalH > 0 {
		img.Width, img.Height = float64(p.pict.goalW)/20*sx, float64(p.pict.goalH)/20*sy
	} else if p.pict.w > 0 && p.pict.h > 0 {
		// picw/pich are pixels for bitmaps; assume 96 dpi.
		img.Width, img.Height = float64(p.pict.w)*0.75*sx, float64(p.pict.h)*0.75*sy
	}
	p.pict.data.Reset()
	p.pict.out.runs = append(p.pict.out.runs, docx.Run{Image: img, Link: p.pict.link})
	p.pict.out = nil
}

// finishNote ends a footnote or endnote and puts its reference in the
// text that holds it.
func (p *parser) finishNote(pp paraProps) {
	if len(p.noteStack) == 0 {
		return
	}
	nc := p.noteStack[len(p.noteStack)-1]
	p.noteStack = p.noteStack[:len(p.noteStack)-1]
	p.closeBuilder(nc.b, pp)
	if len(p.noteStack) > 0 {
		p.out = p.noteStack[len(p.noteStack)-1].b
	} else {
		p.out = p.body
	}
	blocks := nc.b.blocks
	// The note mark is usually followed by a space; drop it.
	if len(blocks) > 0 {
		if para, ok := blocks[0].(*docx.Paragraph); ok && len(para.Runs) > 0 {
			para.Runs[0].Text = strings.TrimLeft(para.Runs[0].Text, " ")
			if para.Runs[0].Text == "" && plainRun(para.Runs[0]) {
				para.Runs = para.Runs[1:]
			}
		}
	}
	if nc.endnote {
		p.end++
		if p.doc.Endnotes == nil {
			p.doc.Endnotes = map[int][]docx.Block{}
		}
		p.doc.Endnotes[p.end] = blocks
		p.out.runs = append(p.out.runs, docx.Run{Endnote: p.end})
	} else {
		p.foot++
		if p.doc.Footnotes == nil {
			p.doc.Footnotes = map[int][]docx.Block{}
		}
		p.doc.Footnotes[p.foot] = blocks
		p.out.runs = append(p.out.runs, docx.Run{Footnote: p.foot})
	}
}

// paragraph makes a paragraph of the pending runs.
func (p *parser) paragraph(pp paraProps) *docx.Paragraph {
	para := &docx.Paragraph{Align: pp.align, Runs: mergeRuns(p.out.runs)}
	p.out.runs = p.out.runs[:0:0]
	if s := p.styles[pp.style]; s != nil {
		if pp.style != 0 {
			para.Style = s.name
			para.StyleName = s.name
		}
		para.Heading = s.outline
	}
	if pp.outline > 0 {
		para.Heading = pp.outline
	}
	if pp.ls == 0 && pp.pn != 0 && para.Heading == 0 {
		// Word 95 lists have no list IDs: the list is the run of
		// paragraphs.
		para.List = &docx.List{Ordered: pp.pn == 2, ID: -1}
		if pp.pn == 2 && pp.pnStart > 1 {
			para.List.Start = pp.pnStart
		}
	}
	if pp.ls > 0 && para.Heading == 0 {
		lv := min(max(pp.ilvl, 0), 8)
		l := listLevel{start: 1}
		if id, ok := p.overrides[pp.ls]; ok {
			if lvs, ok := p.lists[id]; ok {
				l = lvs[lv]
			}
		}
		para.List = &docx.List{Level: lv, Ordered: l.ordered, ID: pp.ls}
		if l.ordered && l.start > 1 {
			para.List.Start = l.start
		}
	}
	return para
}

// par ends a paragraph.
func (p *parser) par(pp paraProps) {
	if !p.inBody() {
		return
	}
	p.flushBytes()
	b := p.out
	para := p.paragraph(pp)
	if pp.intbl {
		b.cell = append(b.cell, para)
		return
	}
	p.closeTable(b)
	b.blocks = append(b.blocks, para)
}

func (p *parser) endCell() {
	if !p.inBody() {
		return
	}
	p.flushBytes()
	b := p.out
	if len(b.runs) > 0 {
		b.cell = append(b.cell, p.paragraph(p.st.pp))
	}
	if b.row == nil {
		b.row = &docx.TableRow{}
	}
	if len(b.row.Cells) < 1000 {
		b.row.Cells = append(b.row.Cells, docx.TableCell{Blocks: b.cell})
	}
	b.cell = nil
}

func (p *parser) endRow() {
	if !p.inBody() {
		return
	}
	b := p.out
	if len(b.runs) > 0 || len(b.cell) > 0 {
		p.endCell()
	}
	if b.row == nil {
		return
	}
	row := docx.TableRow{Header: p.header}
	for i, c := range b.row.Cells {
		var d cellDef
		if i < len(p.cellDefs) {
			d = p.cellDefs[i]
		}
		switch {
		case d.hmrg && len(row.Cells) > 0:
			last := &row.Cells[len(row.Cells)-1]
			last.Span = max(last.Span, 1) + 1
			continue
		case d.vmrg:
			c = docx.TableCell{Merged: true}
		}
		row.Cells = append(row.Cells, c)
	}
	if b.table == nil {
		b.table = &docx.Table{}
	}
	b.table.Rows = append(b.table.Rows, row)
	b.row = nil
}

// closeTable ends an open table before text outside it.
func (p *parser) closeTable(b *builder) {
	if b.row != nil || len(b.cell) > 0 {
		if len(b.cell) > 0 {
			if b.row == nil {
				b.row = &docx.TableRow{}
			}
			b.row.Cells = append(b.row.Cells, docx.TableCell{Blocks: b.cell})
			b.cell = nil
		}
		if b.table == nil {
			b.table = &docx.Table{}
		}
		b.table.Rows = append(b.table.Rows, *b.row)
		b.row = nil
	}
	if b.table != nil {
		b.blocks = append(b.blocks, b.table)
		b.table = nil
	}
}

// closeBuilder ends whatever b still has open.
func (p *parser) closeBuilder(b *builder, pp paraProps) {
	if len(b.runs) > 0 {
		para := p.paragraphFrom(b, pp)
		if pp.intbl {
			b.cell = append(b.cell, para)
		} else {
			p.closeTable(b)
			b.blocks = append(b.blocks, para)
		}
	}
	p.closeTable(b)
}

func (p *parser) paragraphFrom(b *builder, pp paraProps) *docx.Paragraph {
	old := p.out
	p.out = b
	para := p.paragraph(pp)
	p.out = old
	return para
}

// finish ends reading and returns the document.
func (p *parser) finish() *docx.Document {
	p.flushBytes()
	for len(p.noteStack) > 0 {
		p.finishNote(paraProps{})
	}
	p.out = p.body
	p.closeBuilder(p.body, p.st.pp)
	p.doc.Blocks = p.body.blocks
	if p.paperW > 0 && p.paperH > 0 {
		p.doc.PageSize = docx.PageSize{Width: float64(p.paperW) / 20, Height: float64(p.paperH) / 20}
	}
	if p.margL > 0 {
		p.doc.Margins = float64(p.margL) / 20
	}
	pagehook.MarkRead(p.doc)
	return p.doc
}

// mergeRuns joins neighbouring runs with the same formatting, in linear
// time.
func mergeRuns(in []docx.Run) []docx.Run {
	var out []docx.Run
	for i := 0; i < len(in); {
		r := in[i]
		if !plainRun(r) {
			out = append(out, r)
			i++
			continue
		}
		if r.Text == "" {
			i++
			continue
		}
		j := i + 1
		n := len(r.Text)
		for j < len(in) && plainRun(in[j]) && (in[j].Text == "" || sameFormat(r, in[j])) {
			n += len(in[j].Text)
			j++
		}
		if j > i+1 {
			var b strings.Builder
			b.Grow(n)
			for _, x := range in[i:j] {
				b.WriteString(x.Text)
			}
			r.Text = b.String()
		}
		out = append(out, r)
		i = j
	}
	return out
}

func plainRun(r docx.Run) bool {
	return r.Image == nil && !r.PageBreak && r.Footnote == 0 && r.Endnote == 0
}

func sameFormat(a, b docx.Run) bool {
	a.Text, b.Text = "", ""
	return a == b
}
