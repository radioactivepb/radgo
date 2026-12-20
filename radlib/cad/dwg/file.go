package dwg

import (
	"crypto/sha256"
	"fmt"
	"sort"
	"strings"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// Sentinels (ODA spec, 16 bytes each).
var (
	sentFileHeader   = [16]byte{0x95, 0xA0, 0x4E, 0x28, 0x99, 0x82, 0x1A, 0xE5, 0x5E, 0x41, 0xE0, 0x5F, 0x9D, 0x3A, 0x4D, 0x00} // §3.2.6 p. 21
	sentHeaderStart  = [16]byte{0xCF, 0x7B, 0x1F, 0x23, 0xFD, 0xDE, 0x38, 0xA9, 0x5F, 0x7C, 0x68, 0xB8, 0x4E, 0x6D, 0x33, 0x5F} // §9 p. 70
	sentHeaderEnd    = [16]byte{0x30, 0x84, 0xE0, 0xDC, 0x02, 0x21, 0xC7, 0x56, 0xA0, 0x83, 0x97, 0x47, 0xB1, 0x92, 0xCC, 0xA0} // §9 p. 80
	sentClassesStart = [16]byte{0x8D, 0xA1, 0xC4, 0xB8, 0xC4, 0xA9, 0xF8, 0xC5, 0xC0, 0xDC, 0xF4, 0x5F, 0xE7, 0xCF, 0xB6, 0x8A} // §10.1 p. 84
	sentClassesEnd   = [16]byte{0x72, 0x5E, 0x3B, 0x47, 0x3B, 0x56, 0x07, 0x3A, 0x3F, 0x23, 0x0B, 0xA0, 0x18, 0x30, 0x49, 0x75} // §10.1 p. 84
	sentImageStart   = [16]byte{0x1F, 0x25, 0x6D, 0x07, 0xD4, 0x36, 0x28, 0x28, 0x9D, 0x57, 0xCA, 0x3F, 0x9D, 0x44, 0x10, 0x2B} // §14.2 p. 90
	sentImageEnd     = [16]byte{0xE0, 0xDA, 0x92, 0xF8, 0x2B, 0xC9, 0xD7, 0xD7, 0x62, 0xA8, 0x35, 0xC0, 0x62, 0xBB, 0xEF, 0xD4} // §14.2 p. 91
)

// unknownSectionData is the 45 bytes of "known to be valid data" of the
// R13C3+ unknown section (§25 p. 255).
var unknownSectionData = [45]byte{
	0xA7, 0x62, 0x25, 0x00, 0xF6, 0xAF, 0x25, 0x02,
	0x3B, 0x04, 0x00, 0x00, 0x04, 0x32, 0x00, 0x00,
	0x00, 0x00, 0x00, 0x00, 0x00, 0x64, 0x00, 0x00,
	0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x02, 0x00,
	0x00, 0x00, 0x00, 0x00, 0x00, 0xFF, 0xFF, 0xFF,
	0xFF, 0x00, 0x00, 0x00, 0x00,
}

// codePage is the DWGCODEPAGE value written in the file header
// (§3.2.5 p. 20). 30 is the value in the R14 header dump (§9 p. 80);
// this package writes only ASCII strings (see str), which every ANSI
// code page reads the same way.
const codePage = 30

// fileLayout holds the choices the spec leaves open. The calibration
// test writes files with other values so that a black-box check in
// AutoCAD can settle them; see PROVENANCE.md.
type fileLayout struct {
	// objMapSeed seeds each object map section's CRC, computed over
	// the section's size and data (§23.1 p. 243 gives neither).
	objMapSeed uint16
	// imageSize is the "overall size" written in the empty preview
	// area (§14.2 p. 90 does not say what it counts); negative means
	// no preview area and an image seeker of 0.
	imageSize int
	// layerOnBits is the value of the layer's "on" bit (2) for a layer
	// that is on. §20.4.54 p. 161 says the R2000 field "contains ...
	// on (2 bit)", so the bit is set by default; the R14 LAYER example
	// (p. 162), whose separate "On" field is 0 for a visible layer, is
	// the reason the calibration set has a variant with it clear.
	layerOnBits int
	// layerUnknownHandle writes the trailing "Unknown handle (hard
	// pointer)" of LAYER (§20.4.54 p. 162) as a null handle; the R14
	// example has none, and no R2000 example exists.
	layerUnknownHandle bool
	// classesSeed seeds the classes section CRC; §10.1 p. 84 does not
	// give it (0xC0C1 by analogy with the header section).
	classesSeed uint16
	// secondHeader writes the R13-R15 second file header (§26
	// pp. 256-258) with the assumptions listed at secondHeader.
	secondHeader bool
	// noHatch rejects HATCH entities (ErrUnsupported), the fallback if
	// the HATCH class record proves wrong.
	noHatch bool
	// mlineLtIndex is the MLINESTYLE element linetype index for
	// BYLAYER (§20.4.73 p. 186 does not give the indexing).
	mlineLtIndex int
	// entityLw and layerLw, when set, replace the lineweight code of
	// entity i or of a layer; only the calibration test sets them.
	entityLw func(i int) (byte, bool)
	layerLw  func(name string) (int, bool)
}

var defaultLayout = fileLayout{
	objMapSeed:   crcSeedSection,
	imageSize:    1,
	layerOnBits:  2,
	classesSeed:  crcSeedSection,
	mlineLtIndex: 0,
}

// Classes used by this package. DWG gives these object types numbers
// from 500 up through the class section (§20.3 pp. 105-106).
const (
	classDictWdflt = iota
	classPlaceholder
	classLayout
	classHatch
	numClasses
)

// classDef is a class section record (§10.1 p. 84). The DXF names are
// the object names of Autodesk's DXF Reference and the C++ names its
// subclass markers; the spec does not list these classes (see
// PROVENANCE.md).
type classDef struct {
	dxf, cpp string
	entity   bool
}

var classDefs = [numClasses]classDef{
	classDictWdflt:   {"ACDBDICTIONARYWDFLT", "AcDbDictionaryWithDefault", false},
	classPlaceholder: {"ACDBPLACEHOLDER", "AcDbPlaceHolder", false},
	classLayout:      {"LAYOUT", "AcDbLayout", false},
	classHatch:       {"HATCH", "AcDbHatch", true},
}

// builder collects the objects of one file.
type builder struct {
	d    *drawing.Drawing
	lay  fileLayout
	h    fixedHandles
	next uint64
	objs []objRec
	err  error

	layers  map[string]uint64
	layerL  []*layerRec
	ltypes  map[string]uint64
	ltypeL  []ltypeRec
	styles  map[string]uint64
	styleL  []*styleRec
	stdText uint64
}

type objRec struct {
	handle uint64
	data   []byte
}

type ltypeRec struct {
	handle  uint64
	name    string
	desc    string
	pattern []float64
}

func (b *builder) alloc() uint64 {
	b.next++
	return b.next
}

func (b *builder) add(o *object) {
	b.objs = append(b.objs, objRec{o.handle, o.finish()})
}

func (b *builder) classType(c int) int { return 500 + c }

// str encodes s for an R2000 string: printable ASCII as is, other
// characters as \U+XXXX (a surrogate pair of escapes beyond U+FFFF),
// control characters as spaces, as cad/dxf does for R2000 DXF. U+FFFD,
// and each byte of s that is not UTF-8, is stored as \U+FFFD, as
// cad/dxf stores it.
func (b *builder) str(s string) []byte {
	out := escape(s)
	if len(out) > maxString && b.err == nil {
		b.err = fmt.Errorf("%w: string of %d bytes, more than %d", ErrInvalid, len(out), maxString)
	}
	return out
}

func escape(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		switch {
		case r < 32 || r == 127:
			out = append(out, ' ')
		case r < 128:
			out = append(out, byte(r))
		case r >= 0x10000: // a surrogate pair, as in UTF-16 and cad/dxf
			r -= 0x10000
			out = fmt.Appendf(out, "\\U+%04X\\U+%04X", 0xD800+(r>>10), 0xDC00+(r&0x3FF))
		default:
			out = fmt.Appendf(out, "\\U+%04X", r)
		}
	}
	return out
}

func (b *builder) strLimit(s string) ([]byte, error) {
	out := b.str(s)
	if len(out) > maxString {
		return nil, fmt.Errorf("%w: string of %d bytes, more than %d", ErrInvalid, len(out), maxString)
	}
	return out, nil
}

// key is the table lookup key of a name: names are compared as they are
// stored (after escaping, see str) and case-insensitively, so two names
// that would be stored alike share one table record.
func key(name string) string { return strings.ToUpper(string(escape(name))) }

// layerFor returns the layer handle for name, adding the layer (white,
// ACI 7) if the drawing does not list it.
func (b *builder) layerFor(name string) uint64 {
	if name == "" {
		name = "0"
	}
	if h, ok := b.layers[key(name)]; ok {
		return h
	}
	l := &layerRec{handle: b.alloc(), name: b.str(name), aci: 7}
	b.layers[key(name)] = l.handle
	b.layerL = append(b.layerL, l)
	return l.handle
}

// ltypeFor returns the linetype flags (§20.4.1 p. 107) and handle for
// a Style.Linetype, adding an unknown linetype as a continuous one.
func (b *builder) ltypeFor(name string) (int, uint64) {
	switch key(name) {
	case "", "BYLAYER":
		return 0, 0
	case "BYBLOCK":
		return 1, 0
	case "CONTINUOUS":
		return 2, 0
	}
	if h, ok := b.ltypes[key(name)]; ok {
		return 3, h
	}
	h := b.alloc()
	b.ltypes[key(name)] = h
	b.ltypeL = append(b.ltypeL, ltypeRec{handle: h, name: name})
	return 3, h
}

// styleFor returns the text style handle for name, adding a style with
// the Standard font if the drawing does not list it.
func (b *builder) styleFor(name string) uint64 {
	if name == "" {
		name = "Standard"
	}
	if h, ok := b.styles[key(name)]; ok {
		return h
	}
	s := &styleRec{handle: b.alloc(), ts: drawing.TextStyle{Name: name, FontFile: "arial.ttf"}}
	b.styles[key(name)] = s.handle
	b.styleL = append(b.styleL, s)
	return s.handle
}

// build encodes d as a complete R2000 file.
func build(d *drawing.Drawing, lay fileLayout) ([]byte, error) {
	b := &builder{
		d: d, lay: lay,
		layers: map[string]uint64{}, ltypes: map[string]uint64{}, styles: map[string]uint64{},
	}
	h := &b.h
	for _, p := range []*uint64{
		&h.blockCtl, &h.layerCtl, &h.styleCtl, &h.ltypeCtl, &h.viewCtl, &h.ucsCtl,
		&h.vportCtl, &h.appidCtl, &h.dimstyleCtl, &h.vpentCtl,
		&h.dictNamed, &h.dictGroup, &h.dictMline, &h.dictLayouts, &h.dictPlotSettings,
		&h.dictPlotStyles, &h.placeholder, &h.mlineStd,
		&h.ltByBlock, &h.ltByLayer, &h.ltContinuous, &h.appidACAD, &h.dimstyle, &h.vport,
		&h.msRecord, &h.msBlock, &h.msEndblk, &h.psRecord, &h.psBlock, &h.psEndblk,
		&h.layoutModel, &h.layoutPaper,
	} {
		*p = b.alloc()
	}

	// Tables listed in the drawing.
	h.layer0 = b.layerFor("0")
	for _, l := range d.Layers {
		if l.Name == "" {
			return nil, fmt.Errorf("%w: layer with empty name", ErrInvalid)
		}
		if l.Name == "0" || key(l.Name) == "0" {
			b.layerL[0].aci = int16(drawing.NearestACI(l.Color))
			continue
		}
		if _, ok := b.layers[key(l.Name)]; ok {
			continue
		}
		hl := b.layerFor(l.Name)
		b.layerL[len(b.layerL)-1].aci = int16(drawing.NearestACI(l.Color))
		_ = hl
	}
	std := drawing.TextStyle{Name: "Standard", FontFile: "arial.ttf"}
	for _, s := range d.TextStyles {
		if key(s.Name) == "STANDARD" {
			std = s
			std.Name = "Standard"
		}
	}
	b.stdText = b.alloc()
	b.styles["STANDARD"] = b.stdText
	b.styleL = append(b.styleL, &styleRec{handle: b.stdText, ts: std})
	for _, s := range d.TextStyles {
		if s.Name == "" {
			return nil, fmt.Errorf("%w: text style with empty name", ErrInvalid)
		}
		if _, ok := b.styles[key(s.Name)]; ok {
			continue
		}
		hs := b.alloc()
		b.styles[key(s.Name)] = hs
		b.styleL = append(b.styleL, &styleRec{handle: hs, ts: s})
	}
	for _, lt := range d.Linetypes {
		switch key(lt.Name) {
		case "":
			return nil, fmt.Errorf("%w: linetype with empty name", ErrInvalid)
		case "BYLAYER", "BYBLOCK", "CONTINUOUS":
			continue
		}
		if _, ok := b.ltypes[key(lt.Name)]; ok {
			continue
		}
		hl := b.alloc()
		b.ltypes[key(lt.Name)] = hl
		b.ltypeL = append(b.ltypeL, ltypeRec{hl, lt.Name, lt.Description, lt.Pattern})
	}

	// Entities: model space list in drawing order. Handles are given
	// out first so each entity can refer to the next one.
	starts := make([]uint64, len(d.Entities))
	for i, e := range d.Entities {
		starts[i] = b.next + 1
		b.next += uint64(objectsFor(e))
	}
	for i, e := range d.Entities {
		var prev, next uint64
		if i > 0 {
			prev = starts[i-1]
		}
		if i < len(d.Entities)-1 {
			next = starts[i+1]
		}
		if err := b.entity(i, e, prev, starts[i], next); err != nil {
			return nil, err
		}
		if b.err != nil {
			return nil, fmt.Errorf("entity %d: %w", i, b.err)
		}
	}
	var first, last uint64
	if n := len(starts); n > 0 {
		first, last = starts[0], starts[n-1]
	}

	// Table entries (after the entities, which may have added layers,
	// linetypes and styles).
	var layerHs, styleHs, ltypeHs []uint64
	for _, l := range b.layerL {
		b.writeLayer(l)
		layerHs = append(layerHs, l.handle)
	}
	for _, s := range b.styleL {
		b.writeStyle(s)
		styleHs = append(styleHs, s.handle)
	}
	b.writeLtype(h.ltByBlock, []byte("ByBlock"), nil, nil)
	b.writeLtype(h.ltByLayer, []byte("ByLayer"), nil, nil)
	b.writeLtype(h.ltContinuous, []byte("Continuous"), []byte("Solid line"), nil)
	ltypeHs = append(ltypeHs, h.ltContinuous)
	for _, lt := range b.ltypeL {
		b.writeLtype(lt.handle, b.str(lt.name), b.str(lt.desc), lt.pattern)
		ltypeHs = append(ltypeHs, lt.handle)
	}
	if b.err != nil {
		return nil, b.err
	}

	// Control objects. The LTYPE control lists BYBLOCK then BYLAYER as
	// hard owners after the counted entries (order of the R14 example,
	// §20.4.57.1 p. 165, whose handles match the header's BYBLOCK and
	// BYLAYER).
	b.control(typeBlockControl, h.blockCtl, nil, h.msRecord, h.psRecord)
	b.control(typeLayerControl, h.layerCtl, layerHs)
	b.control(typeStyleControl, h.styleCtl, styleHs)
	b.control(typeLtypeControl, h.ltypeCtl, ltypeHs, h.ltByBlock, h.ltByLayer)
	b.control(typeViewControl, h.viewCtl, nil)
	b.control(typeUCSControl, h.ucsCtl, nil)
	b.control(typeVportControl, h.vportCtl, []uint64{h.vport})
	b.control(typeAppidControl, h.appidCtl, []uint64{h.appidACAD})
	b.control(typeDimstyleCtl, h.dimstyleCtl, []uint64{h.dimstyle})
	b.control(typeVpEntCtl, h.vpentCtl, nil)

	b.writeVport()
	b.writeAppid()
	b.writeDimstyle()
	b.writeBlockRecord(h.msRecord, h.msBlock, h.msEndblk, h.layoutModel, "*Model_Space", entMspace, first, last)
	b.writeBlockRecord(h.psRecord, h.psBlock, h.psEndblk, h.layoutPaper, "*Paper_Space", entPspace, 0, 0)

	// Dictionaries, as cad/dxf writes them, plus an empty
	// ACAD_PLOTSETTINGS for the header's PLOTSETTINGS handle.
	b.writeDict(typeDictionary, h.dictNamed, 0, []dictEntry{
		{"ACAD_GROUP", h.dictGroup},
		{"ACAD_LAYOUT", h.dictLayouts},
		{"ACAD_MLINESTYLE", h.dictMline},
		{"ACAD_PLOTSETTINGS", h.dictPlotSettings},
		{"ACAD_PLOTSTYLENAME", h.dictPlotStyles},
	}, 0)
	b.writeDict(typeDictionary, h.dictGroup, h.dictNamed, nil, 0)
	b.writeDict(typeDictionary, h.dictMline, h.dictNamed, []dictEntry{{"Standard", h.mlineStd}}, 0)
	b.writeDict(typeDictionary, h.dictLayouts, h.dictNamed, []dictEntry{{"Layout1", h.layoutPaper}, {"Model", h.layoutModel}}, 0)
	b.writeDict(typeDictionary, h.dictPlotSettings, h.dictNamed, nil, 0)
	b.writeDict(b.classType(classDictWdflt), h.dictPlotStyles, h.dictNamed, []dictEntry{{"Normal", h.placeholder}}, h.placeholder)
	b.writePlaceholder()
	b.writeMlinestyle()
	b.writeLayout(h.layoutModel, h.msRecord, "Model", 1024, 0)
	b.writeLayout(h.layoutPaper, h.psRecord, "Layout1", 0, 1)

	if b.err != nil {
		return nil, b.err
	}
	return b.assemble()
}

// guid formats 16 bytes of a hash as a registry-style GUID string.
func guid(p []byte) string {
	return fmt.Sprintf("{%X-%X-%X-%X-%X}", p[0:4], p[4:6], p[6:8], p[8:10], p[10:16])
}

// assemble lays the sections out in the R13C3-R15 order (§3.1 p. 19):
// file header, header variables, classes, padding, objects, object
// map, the unknown section, the template (MEASUREMENT) data and the
// preview area. The second file header (§26) is written only when
// fileLayout.secondHeader is set; see PROVENANCE.md.
func (b *builder) assemble() ([]byte, error) {
	d := b.d
	sort.Slice(b.objs, func(i, j int) bool { return b.objs[i].handle < b.objs[j].handle })

	// GUIDs derived from the object data, so equal drawings give equal
	// files.
	hash := sha256.New()
	for _, o := range b.objs {
		hash.Write(o.data)
	}
	sum := hash.Sum(nil)

	var insunits int16 = 4 // millimetres (DXF $INSUNITS)
	var measurement uint16 = 1
	switch d.Units {
	case drawing.Inches:
		insunits, measurement = 1, 0
	case drawing.Points:
		insunits, measurement = 0, 0 // unitless: there is no point unit
	}

	// Header variables section (§9 pp. 70, 80).
	var hv bitWriter
	writeHeaderVars(&hv, &headerVars{
		handseed: b.next + 1,
		h:        &b.h,
		textStd:  b.stdText,
		ext:      [2]drawing.Point{d.Min, d.Max},
		insunits: insunits,
		lwCode:   lwCodeByLayer,
		guidFP:   guid(sum[:16]),
		guidVer:  guid(sum[16:]),
	})
	header := sizedSection(sentHeaderStart, sentHeaderEnd, hv.bytes(), crcSeedSection)

	// Classes section (§10.1 p. 84).
	var cw bitWriter
	for i, c := range classDefs {
		cw.bs(int16(500 + i))
		cw.bs(0) // version / proxy flags (see PROVENANCE)
		cw.text([]byte("ObjectDBX Classes"))
		cw.text([]byte(c.cpp))
		cw.text([]byte(c.dxf))
		cw.bit(false) // was a zombie
		if c.entity {
			cw.bs(0x1F2)
		} else {
			cw.bs(0x1F3)
		}
	}
	classes := sizedSection(sentClassesStart, sentClassesEnd, cw.bytes(), b.lay.classesSeed)

	const fileHeaderSize = 0x15 + 4 + 5*9 + 2 + 16
	pos := fileHeaderSize
	headerAt := pos
	pos += len(header)
	classesAt := pos
	pos += len(classes)
	pos += 0x200 // padding (§11 p. 86), zeros
	objectsAt := pos

	type loc struct {
		handle uint64
		at     int
	}
	locs := make([]loc, len(b.objs))
	for i, o := range b.objs {
		locs[i] = loc{o.handle, pos}
		pos += len(o.data)
	}
	if int64(pos) > 1<<31-1 {
		return nil, fmt.Errorf("%w: file larger than 2 GB", ErrInvalid)
	}

	// Object map (§23.1 p. 243): sections of handle and location
	// offsets as modular chars, each led by a big-endian size and
	// closed by a big-endian CRC, then an empty section.
	var omap []byte
	var lastH uint64
	lastLoc := 0
	sec := make([]byte, 0, 2032)
	flush := func() {
		size := len(sec) + 2
		s := []byte{byte(size >> 8), byte(size)}
		s = append(s, sec...)
		crc := crc8(b.lay.objMapSeed, s)
		omap = append(omap, s...)
		omap = append(omap, byte(crc>>8), byte(crc))
		sec = sec[:0]
	}
	for _, l := range locs {
		var e []byte
		e = appendUMC(e, l.handle-lastH)
		e = appendMC(e, int64(l.at-lastLoc))
		// The size field counts the data and two bytes and may not
		// exceed 2032 (§23.1 p. 243).
		if len(sec)+len(e)+2 > 2032 {
			flush()
		}
		sec = append(sec, e...)
		lastH, lastLoc = l.handle, l.at
	}
	if len(sec) > 0 {
		flush()
	}
	flush() // the empty last section
	omapAt := pos
	pos += len(omap)

	// Unknown section (§25 p. 255): a zero long, the object map entry
	// count + 3, the 45 known bytes, with the objects' start address
	// poked in at offset 16.
	unk := make([]byte, 53)
	putLE32(unk[4:], uint32(len(locs)+3))
	copy(unk[8:], unknownSectionData[:])
	putLE32(unk[16:], uint32(objectsAt))
	unkAt := pos
	pos += len(unk)

	var second []byte
	if b.lay.secondHeader {
		h := &b.h
		second = secondHeader(pos, [4][2]int{
			{headerAt, len(header)}, {classesAt, len(classes)}, {omapAt, len(omap)}, {unkAt, len(unk)},
		}, [14]uint64{b.next + 1, h.blockCtl, h.layerCtl, h.styleCtl, h.ltypeCtl, h.viewCtl, h.ucsCtl,
			h.vportCtl, h.appidCtl, h.dimstyleCtl, h.vpentCtl, h.dictNamed, h.mlineStd, h.dictGroup})
		pos += len(second)
	}

	// Template data (§22 p. 242): a zero-length description and
	// MEASUREMENT.
	tmpl := []byte{0, 0, byte(measurement), byte(measurement >> 8)}
	tmplAt := pos
	pos += len(tmpl)

	// Preview area (§14.2 pp. 90-91) holding no images.
	var image []byte
	imageAt := 0
	if b.lay.imageSize >= 0 {
		imageAt = pos
		image = append(image, sentImageStart[:]...)
		image = binaryLE32(image, uint32(b.lay.imageSize))
		image = append(image, 0) // images present
		image = append(image, sentImageEnd[:]...)
		pos += len(image)
	}

	// File header (§3.2 pp. 19-21).
	out := make([]byte, 0, pos)
	out = append(out, "AC1015"...)
	out = append(out, 0, 0, 0, 0, 0, 0, 1) // six zeros and a one (§3.2.1)
	out = binaryLE32(out, uint32(imageAt)) // image seeker at 0x0D
	out = append(out, 0, 0)                // 0x11-0x12, not described; zero as in the R14 dump
	out = append(out, codePage&0xFF, codePage>>8)
	out = binaryLE32(out, 5)
	for i, r := range [][2]int{
		{headerAt, len(header)},
		{classesAt, len(classes)},
		{omapAt, len(omap)},
		{unkAt, len(unk)},
		{tmplAt, len(tmpl)},
	} {
		out = append(out, byte(i))
		out = binaryLE32(out, uint32(r[0]))
		out = binaryLE32(out, uint32(r[1]))
	}
	crc := crc8(0, out) ^ crcXor5
	out = append(out, byte(crc), byte(crc>>8))
	out = append(out, sentFileHeader[:]...)
	if len(out) != fileHeaderSize {
		panic("dwg: file header size")
	}
	out = append(out, header...)
	out = append(out, classes...)
	out = append(out, make([]byte, 0x200)...)
	for _, o := range b.objs {
		out = append(out, o.data...)
	}
	out = append(out, omap...)
	out = append(out, unk...)
	out = append(out, second...)
	out = append(out, tmpl...)
	out = append(out, image...)
	return out, nil
}

// sizedSection frames data as the header and classes sections are
// framed: start sentinel, RL size of the data, the data, a CRC seeded
// with 0xC0C1 over the size and data (§9 p. 80; the classes section
// is taken to work the same way, see PROVENANCE.md), end sentinel.
func sizedSection(start, end [16]byte, data []byte, seed uint16) []byte {
	out := append([]byte{}, start[:]...)
	body := binaryLE32(nil, uint32(len(data)))
	body = append(body, data...)
	crc := crc8(seed, body)
	out = append(out, body...)
	out = append(out, byte(crc), byte(crc>>8))
	return append(out, end[:]...)
}

func binaryLE32(dst []byte, v uint32) []byte {
	return append(dst, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
}

func putLE32(p []byte, v uint32) {
	p[0], p[1], p[2], p[3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
}

// Second file header sentinels (§26.1 p. 256, p. 258).
var (
	sentSecondStart = [16]byte{0xD4, 0x7B, 0x21, 0xCE, 0x28, 0x93, 0x9F, 0xBF, 0x53, 0x24, 0x40, 0x09, 0x12, 0x3C, 0xAA, 0x01}
	sentSecondEnd   = [16]byte{0x2B, 0x84, 0xDE, 0x31, 0xD7, 0x6C, 0x60, 0x40, 0xAC, 0xDB, 0xBF, 0xF6, 0xED, 0xC3, 0x55, 0xFE}
)

// secondHeader encodes the R13-R15 second file header (§26 pp.
// 256-258) to be placed at file offset at. UNVERIFIED, off by default:
// §26 gives the layout for R13 and R14 only. Assumptions: every field is
// byte aligned (the "4 bits of 0" are written as one zero byte); the
// four magic bytes take the R14 values; handle bytes are most
// significant first, as in handle references (§2.13); the size counts
// the bytes after the size field up to and including the CRC (the R14
// junk after the CRC is "counted in the size"); the CRC is seeded
// 0xC0C1 over the size field and the data, as the header section's.
func secondHeader(at int, recs [4][2]int, handles [14]uint64) []byte {
	var body []byte
	body = binaryLE32(body, uint32(at))
	body = append(body, "AC1015"...)
	body = append(body, 0, 0, 0, 0, 0, 0)
	body = append(body, 0)
	body = append(body, 0x18, 0x78, 0x01, 0x05)
	for i, r := range recs {
		body = append(body, byte(i))
		body = binaryLE32(body, uint32(r[0]))
		body = binaryLE32(body, uint32(r[1]))
	}
	body = append(body, 14, 0)
	for i, h := range handles {
		var hb []byte
		for v := h; v != 0; v >>= 8 {
			hb = append([]byte{byte(v)}, hb...)
		}
		body = append(body, byte(len(hb)), byte(i))
		body = append(body, hb...)
	}
	sized := binaryLE32(nil, uint32(len(body)+2))
	sized = append(sized, body...)
	crc := crc8(crcSeedSection, sized)
	out := append([]byte{}, sentSecondStart[:]...)
	out = append(out, sized...)
	out = append(out, byte(crc), byte(crc>>8))
	return append(out, sentSecondEnd[:]...)
}
