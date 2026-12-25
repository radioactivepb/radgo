package dwg

import (
	"math"
	"strings"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/internal/fontfile"
	isheet "git.radon.win/radon/radgo/radlib/cad/internal/sheet"
)

// fixedHandles are the handles of the objects every file has.
type fixedHandles struct {
	blockCtl, layerCtl, styleCtl, ltypeCtl, viewCtl, ucsCtl        uint64
	vportCtl, appidCtl, dimstyleCtl, vpentCtl                      uint64
	dictNamed, dictGroup, dictMline, dictLayouts, dictPlotSettings uint64
	dictPlotStyles, placeholder, mlineStd                          uint64
	ltByBlock, ltByLayer, ltContinuous, appidACAD, dimstyle, vport uint64
	msRecord, msBlock, msEndblk, psRecord, psBlock, psEndblk       uint64
	layoutModel, layoutPaper                                       uint64
	layer0                                                         uint64
	dictColors, dictMaterials                                      uint64 // R2004 on
	dictVisuals, visual                                            uint64 // R2007 on
	materials                                                      [len(materialNames)]uint64
}

// tableEntry writes the fields every table entry starts with (e.g.
// LAYER, §20.4.54 p. 161): name, the 64-flag, xrefindex+1 (0: not from
// an xref) and the xref-dependent bit. The 64-flag is set as in every
// R14 table entry example of §20.4.
func tableEntry(w *bitWriter, name []byte) {
	w.text(name)
	w.bit(true)
	if w.ver < r2007 {
		w.bs(0)
	}
	w.bit(false)
}

// control writes a table control object (§20.4.51, .53, .55, .57, .59,
// .61, .63, .65, .67, .69): BL number of entries, then the handles: a
// null owner (soft pointer), a null xdictionary and the entries (soft
// owner), then any extra hard-owned entries.
func (b *builder) control(typ int, handle uint64, entries []uint64, hardOwned ...uint64) {
	o := b.newPlainObject(typ, handle, nil)
	o.main.bl(int32(len(entries)))
	if typ == typeDimstyleCtl {
		// One more byte, 0, which the spec does not list: AutoCAD
		// 2004 writes it in every file (PROVENANCE.md, "Observed").
		o.main.rc(0)
	}
	o.ownerAndXdict(0)
	for _, e := range entries {
		o.hs.handle(softOwner, e)
	}
	for _, e := range hardOwned {
		o.hs.handle(hardOwner, e)
	}
	b.add(o)
}

// layerRec is a layer to write.
type layerRec struct {
	handle uint64
	name   []byte
	aci    int16
	rgb    *drawing.Color // the true colour, or nil
	set    drawing.Layer  // the settings but for its name and colour
	ltype  uint64         // 0 = Continuous
}

// layerFlags returns the flags of a layer (R2000+): frozen 1, off 2,
// frozen in new viewports 4, locked 8, plotting 16, lineweight 0x03E0. The
// spec calls bit 2 "on", but AutoCAD sets it for a layer that is off
// (PROVENANCE.md, "Observed").
func layerFlags(l *drawing.Layer) int16 {
	var flags int16
	if l.Frozen {
		flags |= layerFrozen
	}
	if l.Off {
		flags |= layerOff
	}
	if l.Locked {
		flags |= layerLocked
	}
	if !l.NoPlot {
		flags |= layerPlots
	}
	st := drawing.Style{Lineweight: l.Lineweight, Hairline: l.Hairline}
	switch {
	case st.Lineweight < 0:
		st.Lineweight = -3 // default: a layer has no ByLayer or ByBlock
	case st.Lineweight > 0: // ties as cad/dxf rounds them
		st.Lineweight = drawing.NearestLineweight(float64(st.Lineweight) / 100)
	}
	return flags | int16(lineweightCode(&st))<<layerWeightShift
}

// The flags of a layer; see layerFlags.
const (
	layerFrozen      = 1
	layerOff         = 2
	layerLocked      = 8
	layerPlots       = 16
	layerWeightShift = 5 // five bits
)

// writeLayer writes a LAYER (§20.4.54 pp. 161-162).
func (b *builder) writeLayer(l *layerRec) {
	o := b.newPlainObject(typeLayer, l.handle, nil)
	tableEntry(&o.main, l.name)
	if key(string(l.name)) == key(isheet.ViewportLayer) {
		l.set.NoPlot = true // AutoCAD refuses a DXF that says otherwise
	}
	o.main.bs(layerFlags(&l.set))
	if l.rgb != nil && b.ver >= R2004 {
		o.main.cmcValue(rgbValue(*l.rgb))
	} else {
		o.main.cmc(l.aci)
	}
	o.ownerAndXdict(b.h.layerCtl)
	o.hs.handle(hardPointer, 0)               // external reference block
	o.hs.handle(hardPointer, b.h.placeholder) // plot style
	if b.ver >= r2007 {
		o.hs.handle(hardPointer, b.h.materials[2])
	}
	lt := l.ltype
	if lt == 0 {
		lt = b.h.ltContinuous
	}
	o.hs.handle(hardPointer, lt)
	if b.ver >= r2013 {
		o.hs.handle(hardPointer, 0) // unknown
	}
	b.add(o)
}

// styleRec is a text style to write.
type styleRec struct {
	handle uint64
	ts     drawing.TextStyle
}

// writeStyle writes a text style (SHAPEFILE, §20.4.56 pp. 163-164),
// with the TrueType descriptor in its extended data as §20.4.56
// describes it, for .ttf fonts.
func (b *builder) writeStyle(s *styleRec) {
	var eed []eedApp
	if strings.HasSuffix(strings.ToLower(s.ts.FontFile), ".ttf") {
		fam := s.ts.Family
		if fam == "" {
			fam = s.ts.FontFile[:len(s.ts.FontFile)-4]
		}
		// Flags: pitch 2 and family 0x20 (as cad/dxf writes them),
		// bold 0x02000000, italic 0x01000000 (§20.4.56 p. 163).
		flags := int32(34)
		if s.ts.Bold {
			flags |= 0x2000000
		}
		if s.ts.Italic {
			flags |= 0x1000000
		}
		var items []byte
		if b.ver >= r2007 {
			items = wideEEDString(nil, b.str(fam))
		} else {
			items = eedString(nil, b.str(fam), codePage)
		}
		items = eedLong(items, flags)
		eed = []eedApp{{app: b.h.appidACAD, items: items}}
	}
	o := b.newPlainObject(typeStyle, s.handle, eed)
	m := &o.main
	tableEntry(m, b.str(s.ts.Name))
	m.bit(false) // vertical
	m.bit(false) // shape file
	m.bd(0)      // fixed height
	m.bd(1)      // width factor
	m.bd(0)      // oblique
	m.rc(0)      // generation
	m.bd(2.5)    // last height, as cad/dxf writes
	m.text(b.str(fontfile.Face(s.ts.FontFile, s.ts.Family, s.ts.Bold, s.ts.Italic)))
	m.text(nil) // big font
	o.ownerAndXdict(b.h.styleCtl)
	o.hs.handle(hardPointer, 0) // external reference block
	b.add(o)
}

// writeLtype writes an LTYPE (§20.4.58 pp. 165-166).
func (b *builder) writeLtype(handle uint64, name, desc []byte, pattern []float64) {
	o := b.newPlainObject(typeLtype, handle, nil)
	m := &o.main
	tableEntry(m, name)
	m.text(desc)
	total := 0.0
	for _, v := range pattern {
		total += math.Abs(v)
	}
	m.bd(total)
	m.rc('A') // alignment, always 'A'
	m.rc(byte(len(pattern)))
	for _, v := range pattern {
		m.bd(v) // dash length
		m.bs(0) // complex shape code
		m.rd(0) // x offset
		m.rd(0) // y offset
		m.bd(1) // scale
		m.bd(0) // rotation
		m.bs(0) // shape flag
	}
	if b.ver < r2007 {
		m.rawBytes(make([]byte, 256)) // strings area; later only if there are texts
	}
	o.ownerAndXdict(b.h.ltypeCtl)
	o.hs.handle(hardPointer, 0) // external reference block
	for range pattern {
		o.hs.handle(hardPointer, 0) // shape file per dash
	}
	b.add(o)
}

// writeVport writes the *Active VPORT (§20.4.64 pp. 172-175) showing
// the drawing extents.
func (b *builder) writeVport() {
	d := b.d
	o := b.newPlainObject(typeVport, b.h.vport, nil)
	m := &o.main
	tableEntry(m, []byte("*Active"))
	wd, ht := d.Max.X-d.Min.X, d.Max.Y-d.Min.Y
	const aspect = 1.5
	viewH := math.Max(ht, wd/aspect) * 1.05
	if !(viewH > 0) || math.IsInf(viewH, 0) {
		viewH = 100
	}
	ctr := d.Min.Lerp(d.Max, 0.5)
	if !finitePts(ctr) {
		ctr = drawing.Point{}
	}
	m.bd(viewH)
	m.bd(aspect * viewH) // stored as aspect ratio times view height (p. 173)
	m.rd2(ctr.X, ctr.Y)
	m.bd3(0, 0, 0) // target
	m.bd3(0, 0, 1) // direction
	m.bd(0)        // twist
	m.bd(50)       // lens length
	m.bd(0)        // front clip
	m.bd(0)        // back clip
	// View mode: bits 0, 1, 2 of group 71, then the opposite of its
	// bit 4 (p. 173); group 71 is 0.
	m.bit(false)
	m.bit(false)
	m.bit(false)
	m.bit(true)
	m.rc(0) // render mode
	if b.ver >= r2007 {
		m.lights()
	}
	m.rd2(0, 0)    // lower left
	m.rd2(1, 1)    // upper right
	m.bit(false)   // UCSFOLLOW
	m.bs(1000)     // circle zoom
	m.bit(true)    // fast zoom
	m.bit(true)    // UCSICON bit 0
	m.bit(true)    // UCSICON bit 1
	m.bit(false)   // grid
	m.rd2(10, 10)  // grid spacing
	m.bit(false)   // snap
	m.bit(false)   // snap style
	m.bs(0)        // snap isopair
	m.bd(0)        // snap rotation
	m.rd2(0, 0)    // snap base
	m.rd2(10, 10)  // snap spacing
	m.bit(false)   // unknown
	m.bit(false)   // UCS per viewport
	m.bd3(0, 0, 0) // UCS origin
	m.bd3(1, 0, 0)
	m.bd3(0, 1, 0)
	m.bd(0) // UCS elevation
	m.bs(0) // UCS orthographic type
	if b.ver >= r2007 {
		m.bs(3) // grid flags: beyond the limits, adaptive
		m.bs(5) // major grid lines
	}
	o.ownerAndXdict(b.h.vportCtl)
	o.hs.handle(hardPointer, 0) // external reference block
	if b.ver >= r2007 {
		o.hs.handle(softPointer, 0) // background
		o.hs.handle(hardPointer, b.h.visual)
		o.hs.handle(hardOwner, 0) // sun
	}
	o.hs.handle(hardPointer, 0) // named UCS
	o.hs.handle(hardPointer, 0) // base UCS
	b.add(o)
}

// writeAppid writes the ACAD APPID (§20.4.66 pp. 176-177).
func (b *builder) writeAppid() {
	o := b.newPlainObject(typeAppid, b.h.appidACAD, nil)
	tableEntry(&o.main, []byte("ACAD"))
	o.main.rc(0)
	o.ownerAndXdict(b.h.appidCtl)
	o.hs.handle(hardPointer, 0)
	b.add(o)
}

// writeDimstyle writes the Standard DIMSTYLE (§20.4.68 pp. 178-182)
// with the values of the header's dimension variables.
func (b *builder) writeDimstyle() {
	o := b.newPlainObject(typeDimstyle, b.h.dimstyle, nil)
	m := &o.main
	tableEntry(m, []byte("Standard"))
	m.text(nil) // DIMPOST
	m.text(nil) // DIMAPOST
	for _, d := range []float64{1, 0.18, 0.0625, 0.38, 0.18, 0, 0, 0, 0} {
		m.bd(d) // DIMSCALE .. DIMTM
	}
	if b.ver >= r2007 {
		m.dimFixed()
	}
	for _, v := range []bool{false, false, true, true, false, false} {
		m.bit(v) // DIMTOL DIMLIM DIMTIH DIMTOH DIMSE1 DIMSE2
	}
	m.bs(0) // DIMTAD
	m.bs(0) // DIMZIN
	m.bs(0) // DIMAZIN
	if b.ver >= r2007 {
		m.bs(0) // DIMARCSYM
	}
	for _, d := range []float64{0.18, 0.09, 0, 25.4, 1, 0, 1, 0.09, 0} {
		m.bd(d) // DIMTXT DIMCEN DIMTSZ DIMALTF DIMLFAC DIMTVP DIMTFAC DIMGAP DIMALTRND
	}
	m.bit(false)             // DIMALT
	m.bs(2)                  // DIMALTD
	m.bit(false)             // DIMTOFL
	m.bit(false)             // DIMSAH
	m.bit(false)             // DIMTIX
	m.bit(false)             // DIMSOXD
	for i := 0; i < 3; i++ { // DIMCLRD DIMCLRE DIMCLRT: ByBlock
		m.cmc(0) // from R2004 on not the BS of p. 181 but as in the header
	}
	m.bs(0)      // DIMADEC
	m.bs(4)      // DIMDEC
	m.bs(4)      // DIMTDEC
	m.bs(2)      // DIMALTU
	m.bs(2)      // DIMALTTD
	m.bs(0)      // DIMAUNIT
	m.bs(0)      // DIMFRAC
	m.bs(2)      // DIMLUNIT
	m.bs(46)     // DIMDSEP
	m.bs(0)      // DIMTMOVE
	m.bs(0)      // DIMJUST
	m.bit(false) // DIMSD1
	m.bit(false) // DIMSD2
	m.bs(1)      // DIMTOLJ
	m.bs(0)      // DIMTZIN
	m.bs(0)      // DIMALTZ
	m.bs(0)      // DIMALTTZ
	m.bit(false) // DIMUPT
	m.bs(3)      // DIMFIT
	if b.ver >= r2007 {
		m.dimLate()
	}
	m.bs(-2)     // DIMLWD
	m.bs(-2)     // DIMLWE
	m.bit(false) // unknown
	o.ownerAndXdict(b.h.dimstyleCtl)
	o.hs.handle(hardPointer, 0)         // external reference block
	o.hs.handle(hardPointer, b.stdText) // DIMTXSTY
	for i := 0; i < 4; i++ {
		o.hs.handle(hardPointer, 0) // DIMLDRBLK DIMBLK DIMBLK1 DIMBLK2
	}
	for i := 0; b.ver >= r2007 && i < 3; i++ {
		o.hs.handle(hardPointer, 0) // DIMLTYPE DIMLTEX1 DIMLTEX2
	}
	b.add(o)
}

// writeBlockRecord writes a BLOCK HEADER (§20.4.52 pp. 158-160) for
// *Model_Space or a sheet, with its BLOCK, called block, and ENDBLK
// entities (§20.4.6-7 p. 111), which have the common data c. ents are the
// entities of the block: R2004 lists them all, R2000 the first and last.
func (b *builder) writeBlockRecord(rec, blk, endblk, layout uint64, name, block string, c entityCommon, ents []uint64) {
	o := b.newPlainObject(typeBlockHeader, rec, nil)
	m := &o.main
	tableEntry(m, []byte(name))
	m.bit(false) // anonymous
	m.bit(false) // has attdefs
	m.bit(false) // is xref
	m.bit(false) // xref overlaid
	m.bit(false) // loaded bit
	if b.ver >= R2004 {
		m.bl(int32(len(ents)))
	}
	m.bd3(0, 0, 0) // base point
	m.text(nil)    // xref path
	m.rc(0)        // insert count: none, terminating 0
	m.text(nil)    // description
	m.bl(0)        // preview data size
	if b.ver >= r2007 {
		m.bs(0)     // insert units
		m.bit(true) // explodable
		m.rc(0)     // scaling
	}
	o.ownerAndXdict(b.h.blockCtl)
	o.hs.handle(hardPointer, 0) // NULL (p. 159)
	o.hs.handle(hardOwner, blk)
	b.owned(o, ents)
	o.hs.handle(hardOwner, endblk)
	o.hs.handle(hardPointer, layout)
	b.add(o)

	// BLOCK and ENDBLK of model space and the first sheet carry no owner
	// handle: entity mode 2 (model space) or 1 (paper space) as for the
	// ENDBLK example of §20.4.7.1 p. 111; see PROVENANCE.
	bo := b.newEntity(typeBlock, blk, &c)
	bo.main.text([]byte(block))
	b.add(bo)
	b.add(b.newEntity(typeEndblk, endblk, &c))
}

// owned writes the handles of the objects that o, a block or a polyline,
// holds: for R2004 all of them (hard owner), for R2000 the first and the
// last (soft pointer), or two nulls.
func (b *builder) owned(o *object, hs []uint64) {
	if b.ver >= R2004 {
		for _, h := range hs {
			o.hs.handle(hardOwner, h)
		}
		return
	}
	var first, last uint64
	if n := len(hs); n > 0 {
		first, last = hs[0], hs[n-1]
	}
	o.hs.handle(softPointer, first)
	o.hs.handle(softPointer, last)
}

// dictEntry is one dictionary entry.
type dictEntry struct {
	name   string
	handle uint64
}

// writeDict writes a DICTIONARY (§20.4.44 pp. 147-148): BL count, BS
// cloning flag (1, keep existing, as cad/dxf writes group 281), RC
// hard owner flag 0, the names, then the parent, xdictionary and the
// entries (soft owner).
func (b *builder) writeDict(typ int, handle, parent uint64, entries []dictEntry, def uint64) {
	o := b.newDictObject(typ, handle, parent)
	m := &o.main
	m.bl(int32(len(entries)))
	m.bs(1)
	m.rc(0)
	for _, e := range entries {
		m.text([]byte(e.name))
	}
	o.dictHandles(parent)
	for _, e := range entries {
		o.hs.handle(softOwner, e.handle)
	}
	if typ != typeDictionary {
		// DICTIONARYWDFLT adds the default entry (§20.4.45 p. 148).
		o.hs.handle(hardPointer, def)
	}
	b.add(o)
}

// writePlaceholder writes the plot style placeholder: an object with
// only the common fields.
func (b *builder) writePlaceholder() {
	o := b.newDictObject(b.classType(classPlaceholder), b.h.placeholder, b.h.dictPlotStyles)
	o.dictHandles(b.h.dictPlotStyles)
	b.add(o)
}

// writeMlinestyle writes the Standard MLINESTYLE (§20.4.73 pp. 185-186)
// with two BYLAYER elements at offsets 0.5 and -0.5, as cad/dxf writes
// it. Angles are in radians (π/2 in the R14 example, p. 186).
func (b *builder) writeMlinestyle() {
	o := b.newDictObject(typeMlinestyle, b.h.mlineStd, b.h.dictMline)
	m := &o.main
	m.text([]byte("Standard"))
	m.text(nil) // description
	m.bs(0)     // flags
	m.cmc(256)  // fill colour
	m.bd(math.Pi / 2)
	m.bd(math.Pi / 2)
	m.rc(2)
	for _, off := range []float64{0.5, -0.5} {
		m.bd(off)
		m.cmc(256)
		if b.ver < r2018 {
			m.bs(32767) // linetype index: BYLAYER (PROVENANCE.md, "Observed")
		}
	}
	o.dictHandles(b.h.dictMline)
	for i := 0; b.ver >= r2018 && i < 2; i++ {
		o.hs.handle(hardPointer, b.h.ltByLayer)
	}
	b.add(o)
}

// writeLayout writes a LAYOUT (§20.4.84) with the plot settings and
// layout values cad/dxf writes (plot layout flags 1024 for the model
// layout and 0 for paper space, layout flags 1). s is the sheet, or nil for the model; one that shows
// the model has a paper size, at a scale of 1 to 1.
func (b *builder) writeLayout(handle, record uint64, name []byte, plotFlags int16, tab int32, s *sheet) {
	paper := isheet.Paper{Units: 1, Num: 1, Den: 1}
	device, lo, hi, limits, last := "", b.d.Min, b.d.Max, drawing.Point{X: 420, Y: 297}, uint64(0)
	var viewports []uint64
	if s != nil && s.l != nil {
		paper = isheet.PaperOf(s.l, b.d.Units)
		device, last = isheet.Device, s.model
		lo, hi = drawing.Point{}, drawing.Point{X: s.l.Width, Y: s.l.Height}
		limits = hi
		if tab == 1 {
			// AutoCAD lists those of a sheet only once it was opened. In
			// its files from a DXF that is the first one.
			viewports = s.viewports()
		}
	}
	o := b.newDictObject(b.classType(classLayout), handle, b.h.dictLayouts)
	m := &o.main
	m.text(nil) // page setup name
	m.text([]byte(device))
	m.bs(plotFlags)
	for i := 0; i < 4; i++ {
		m.bd(0) // margins
	}
	m.bd(paper.Width)
	m.bd(paper.Height)
	m.text([]byte(paper.Name))
	m.bd2(0, 0)              // plot origin
	m.bs(int16(paper.Units)) // 0 inches, 1 millimetres
	m.bs(0)                  // plot rotation
	m.bs(5)                  // plot type: layout
	m.bd2(0, 0)              // window min
	m.bd2(0, 0)              // window max
	r2004 := b.ver >= R2004
	if !r2004 {
		m.text(nil) // plot view name, a handle from R2004 on
	}
	m.bd(paper.Num) // real world units
	m.bd(paper.Den) // drawing units
	m.text(nil)     // current style sheet
	m.bs(16)        // scale type
	m.bd(paper.Num / paper.Den)
	m.bd2(0, 0) // paper image origin
	if r2004 {
		m.bs(0)   // shade plot mode, as displayed
		m.bs(2)   // shade plot resolution, normal
		m.bs(300) // shade plot custom DPI
	}
	m.text(name)
	m.bl(tab)
	var flags int16
	if tab == 0 {
		flags = 1 // Model
	}
	m.bs(flags)    // layout flags; 1 is PSLTSCALE, see writeHeaderVars
	m.bd3(0, 0, 0) // UCS origin
	m.rd2(0, 0)    // limits min
	m.rd2(limits.X, limits.Y)
	m.bd3(0, 0, 0) // insertion base
	m.bd3(1, 0, 0) // UCS x axis
	m.bd3(0, 1, 0) // UCS y axis
	m.bd(0)        // elevation
	m.bs(0)        // orthographic view type
	m.bd3(lo.X, lo.Y, 0)
	m.bd3(hi.X, hi.Y, 0)
	if r2004 {
		m.bl(int32(len(viewports))) // the spec has an RL; AutoCAD writes a BL
	}
	o.dictHandles(b.h.dictLayouts)
	if r2004 {
		o.hs.handle(hardPointer, 0) // plot view
	}
	if b.ver >= r2007 {
		o.hs.handle(softPointer, 0) // visual style
	}
	o.hs.handle(softPointer, record)
	o.hs.handle(softPointer, last) // last active viewport
	o.hs.handle(hardPointer, 0)    // base UCS
	o.hs.handle(hardPointer, 0)    // named UCS
	if r2004 {
		for _, h := range viewports {
			o.hs.handle(softPointer, h)
		}
	}
	b.add(o)
}
