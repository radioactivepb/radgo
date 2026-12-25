package dwg

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"sort"
	"strings"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	isheet "git.radon.win/radon/radgo/radlib/cad/internal/sheet"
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

// codePage is the DWGCODEPAGE value written in the file header
// (§3.2.5 p. 20). 30 is the value in the R14 header dump (§9 p. 80);
// this package writes only ASCII strings (see str), which every ANSI
// code page reads the same way.
const codePage = 30

// Classes used by this package. DWG gives these object types numbers
// from 500 up through the class section (§20.3 pp. 105-106).
const (
	classDictWdflt = iota
	classPlaceholder
	classLayout
	numClasses // of R2000 and R2004

	classMaterial    = numClasses
	classVisualStyle = numClasses + 1
)

// classDef is a class section record (§10.1 p. 84). The spec does not
// list these classes; AutoCAD writes the same names (PROVENANCE.md,
// "Observed").
type classDef struct {
	dxf, cpp string
	flags    int16 // what a proxy may do
	// The version of the application's DWG code, which AutoCAD writes with
	// each class.
	version, maintenance int16
}

var classDefs = [...]classDef{
	classDictWdflt:   {"ACDBDICTIONARYWDFLT", "AcDbDictionaryWithDefault", 0, classDwgVersion, classMaintenance},
	classPlaceholder: {"ACDBPLACEHOLDER", "AcDbPlaceHolder", 0, classDwgVersion, classMaintenance},
	classLayout:      {"LAYOUT", "AcDbLayout", 0, classDwgVersion, classMaintenance},
	classMaterial:    {"MATERIAL", "AcDbMaterial", 0x481, 23, 14},
	classVisualStyle: {"VISUALSTYLE", "AcDbVisualStyle", 0xFFF, 26, 0},
}

// builder collects the objects of one file.
type builder struct {
	d   *drawing.Drawing
	ver Version
	// vertices makes a polyline a 2D POLYLINE with a VERTEX for each vertex,
	// not an LWPOLYLINE. Only R2000 files have it so, and tests.
	vertices bool
	h        fixedHandles
	next     uint64
	objs     []objRec
	err      error

	layers  map[string]uint64
	layerL  []*layerRec
	ltypes  map[string]uint64
	ltypeL  []ltypeRec
	styles  map[string]uint64
	keys    map[string]string    // see builder.key
	styleOf map[uint64]*styleRec // the entries of styleL by handle
	styleL  []*styleRec
	stdText uint64
	sheets  []sheet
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

// classType is the type number of the objects of a class. The placeholder and
// the layout have fixed numbers too (§20.3 p. 105): AutoCAD 2004 writes those
// in R2004 files, and the numbers of the classes in R2000 ones.
func (b *builder) classType(c int) int {
	if b.ver >= R2004 {
		switch c {
		case classPlaceholder:
			return typePlaceholder
		case classLayout:
			return typeLayout
		}
	}
	return 500 + c
}

// str encodes s for an R2000 string: printable ASCII as is, other
// characters as \U+XXXX (a surrogate pair of escapes beyond U+FFFF),
// control characters as spaces, as cad/dxf does for R2000 DXF. U+FFFD,
// and each byte of s that is not UTF-8, is stored as \U+FFFD, as
// cad/dxf stores it.
func (b *builder) str(s string) []byte {
	out, err := b.strLimit(s)
	if err != nil && b.err == nil {
		b.err = err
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

// strLimit is str with an error for a string that is too long: over
// maxString bytes, or from R2007 on UTF-16 units.
func (b *builder) strLimit(s string) ([]byte, error) {
	out := escape(s)
	n, unit := len(out), "bytes"
	if n > maxString && b.ver >= r2007 {
		n, unit = len(utf16Of(out)), "UTF-16 units"
	}
	if n > maxString {
		return out, fmt.Errorf("%w: string of %d %s, more than %d", ErrInvalid, n, unit, maxString)
	}
	return out, nil
}

// key is the table lookup key of a name: names are compared as they are
// stored (cleaned by isheet.CleanName and escaped, see str) and
// case-insensitively, so two names that would be stored alike share one
// table record.
func key(name string) string { return strings.ToUpper(string(escape(isheet.CleanName(name)))) }

// key is key for the name that an entity has. It keeps those of long names,
// which many entities of a drawing from a file can share: each costs as long
// as the name is.
func (b *builder) key(name string) string {
	if len(name) <= 256 {
		return key(name)
	}
	k, ok := b.keys[name]
	if !ok {
		if b.keys == nil {
			b.keys = map[string]string{}
		}
		k = key(name)
		b.keys[name] = k
	}
	return k
}

// layerFor returns the layer handle for name, adding the layer (white,
// ACI 7) if the drawing does not list it.
func (b *builder) layerFor(name string) uint64 {
	// By the name as it is first: many entities can share a long one, and
	// cleaning it costs as long as it is.
	if h, ok := b.layers[b.key(name)]; ok {
		return h
	}
	if name = isheet.CleanName(name); name == "" {
		name = "0"
	}
	if h, ok := b.layers[b.key(name)]; ok {
		return h
	}
	l := &layerRec{handle: b.alloc(), name: b.str(name), aci: 7}
	b.layers[b.key(name)] = l.handle
	b.layerL = append(b.layerL, l)
	return l.handle
}

// validACI reports whether a is an index a layer can have.
func validACI(a int) bool { return a >= 1 && a <= 255 }

// layerACI returns the colour index of a layer, as cad/dxf writes it: an
// index out of 1..255 means the index nearest to Color.
func layerACI(l *drawing.Layer) int16 {
	if validACI(l.ACI) {
		return int16(l.ACI)
	}
	return int16(drawing.NearestACI(l.Color))
}

// layerRGB returns the true colour of a layer, or nil.
func layerRGB(l *drawing.Layer) *drawing.Color {
	if !l.TrueColor {
		return nil
	}
	c := l.Color
	return &c
}

// ltypeFor returns the linetype flags (§20.4.1 p. 107) and handle for
// a Style.Linetype. A name that the drawing does not list means ByLayer.
func (b *builder) ltypeFor(name string) (int, uint64) {
	switch b.key(name) {
	case "", "BYLAYER":
		return 0, 0
	case "BYBLOCK":
		return 1, 0
	case "CONTINUOUS":
		return 2, 0
	}
	if h, ok := b.ltypes[b.key(name)]; ok {
		return 3, h
	}
	return 0, 0
}

// styleFor returns the text style handle for name: Standard if the drawing
// does not list it.
func (b *builder) styleFor(name string) uint64 {
	if h, ok := b.styles[b.key(name)]; ok {
		return h
	}
	return b.stdText
}

func (b *builder) addStyle(s *styleRec) {
	b.styleL = append(b.styleL, s)
	b.styleOf[s.handle] = s
}

// build encodes d as a complete file.
func build(d *drawing.Drawing, ver Version) ([]byte, error) {
	return buildWith(d, ver, ver < R2004)
}

// buildWith is build with the form of the polylines, see builder.vertices.
func buildWith(d *drawing.Drawing, ver Version, vertices bool) ([]byte, error) {
	b := &builder{
		d: d, ver: ver, vertices: vertices,
		layers: map[string]uint64{}, ltypes: map[string]uint64{}, styles: map[string]uint64{}, styleOf: map[uint64]*styleRec{},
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
	if ver >= r2007 {
		h.dictMaterials, h.dictVisuals, h.visual = b.alloc(), b.alloc(), b.alloc()
		for i := range h.materials {
			h.materials[i] = b.alloc()
		}
	}

	// Tables listed in the drawing.
	h.layer0 = b.layerFor("0")
	zero := b.layerL[0]
	zeroSet := false // an entry for layer "0" was seen
	for _, l := range d.Layers {
		if l.Name == "" {
			return nil, fmt.Errorf("%w: layer with empty name", ErrInvalid)
		}
		k := key(l.Name)
		if k == "" { // nothing is left of it
			continue
		}
		if k == "0" {
			// The first entry gives the settings. Its colour counts if it
			// has an index or a true colour, otherwise the last entry's
			// Color does, as before there were settings.
			if !zeroSet {
				zeroSet = true
				zero.set = l
				if l.Frozen { // it is the current layer, which cannot be
					zero.set.Frozen, zero.set.Off = false, true
				}
			}
			if !validACI(zero.set.ACI) && !zero.set.TrueColor {
				zero.set.Color = l.Color
			}
			zero.aci, zero.rgb = layerACI(&zero.set), layerRGB(&zero.set)
			continue
		}
		if _, ok := b.layers[k]; ok {
			continue
		}
		b.layerFor(l.Name)
		rec := b.layerL[len(b.layerL)-1]
		rec.set, rec.aci, rec.rgb = l, layerACI(&l), layerRGB(&l)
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
	b.addStyle(&styleRec{handle: b.stdText, ts: std})
	for _, s := range d.TextStyles {
		if s.Name == "" {
			return nil, fmt.Errorf("%w: text style with empty name", ErrInvalid)
		}
		k := key(s.Name)
		if _, ok := b.styles[k]; ok || k == "" {
			continue
		}
		hs := b.alloc()
		b.styles[k] = hs
		s.Name = isheet.CleanName(s.Name)
		b.addStyle(&styleRec{handle: hs, ts: s})
	}
	for _, lt := range d.Linetypes {
		if lt.Name == "" {
			return nil, fmt.Errorf("%w: linetype with empty name", ErrInvalid)
		}
		k := key(lt.Name)
		switch k {
		case "", "BYLAYER", "BYBLOCK", "CONTINUOUS":
			continue
		}
		if _, ok := b.ltypes[k]; ok {
			continue
		}
		hl := b.alloc()
		b.ltypes[k] = hl
		b.ltypeL = append(b.ltypeL, ltypeRec{hl, isheet.CleanName(lt.Name), lt.Description, lt.Pattern})
	}
	// A layer uses only listed linetypes, as in cad/dxf. ByLayer, ByBlock
	// and Continuous are never in the map.
	for _, l := range b.layerL {
		l.ltype = b.ltypes[key(l.set.Linetype)]
	}

	b.prepareSheets()

	// Entities: model space list in drawing order. Handles are given
	// out first so each entity can refer to the next one.
	starts := make([]uint64, len(d.Entities))
	for i, e := range d.Entities {
		starts[i] = b.next + 1
		b.next += uint64(b.objectsFor(e))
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
	var more []uint64 // the sheets after the first
	for _, s := range b.sheets[1:] {
		more = append(more, s.record)
	}
	b.control(typeBlockControl, h.blockCtl, more, h.msRecord, h.psRecord)
	b.control(typeLayerControl, h.layerCtl, layerHs)
	b.control(typeStyleControl, h.styleCtl, styleHs)
	b.control(typeLtypeControl, h.ltypeCtl, ltypeHs, h.ltByBlock, h.ltByLayer)
	b.control(typeViewControl, h.viewCtl, nil)
	b.control(typeUCSControl, h.ucsCtl, nil)
	b.control(typeVportControl, h.vportCtl, []uint64{h.vport})
	b.control(typeAppidControl, h.appidCtl, []uint64{h.appidACAD})
	b.control(typeDimstyleCtl, h.dimstyleCtl, []uint64{h.dimstyle})

	b.writeVport()
	b.writeAppid()
	b.writeDimstyle()
	b.writeBlockRecord(h.msRecord, h.msBlock, h.msEndblk, h.layoutModel, "*Model_Space", "*Model_Space",
		entityCommon{mode: entMspace, color: 256, layer: h.layer0, lweight: lwCodeByLayer}, starts)
	b.writeSheets()

	// Dictionaries, as cad/dxf writes them, plus an empty
	// ACAD_PLOTSETTINGS for the header's PLOTSETTINGS handle.
	named := []dictEntry{
		{"ACAD_GROUP", h.dictGroup},
		{"ACAD_LAYOUT", h.dictLayouts},
		{"ACAD_MLINESTYLE", h.dictMline},
		{"ACAD_PLOTSETTINGS", h.dictPlotSettings},
		{"ACAD_PLOTSTYLENAME", h.dictPlotStyles},
	}
	if ver >= R2004 { // empty, as AutoCAD writes them for the header
		h.dictColors = b.alloc()
		if ver < r2007 {
			h.dictMaterials = b.alloc()
			b.writeDict(typeDictionary, h.dictMaterials, h.dictNamed, nil, 0)
		} else {
			named = append(named, dictEntry{"ACAD_VISUALSTYLE", h.dictVisuals})
			b.writeStyles()
		}
		named = slices.Insert(named, 2, dictEntry{"ACAD_MATERIAL", h.dictMaterials})
		named = slices.Insert(named, 0, dictEntry{"ACAD_COLOR", h.dictColors})
		b.writeDict(typeDictionary, h.dictColors, h.dictNamed, nil, 0)
	}
	b.writeDict(typeDictionary, h.dictNamed, 0, named, 0)
	b.writeDict(typeDictionary, h.dictGroup, h.dictNamed, nil, 0)
	b.writeDict(typeDictionary, h.dictMline, h.dictNamed, []dictEntry{{"Standard", h.mlineStd}}, 0)
	b.writeDict(typeDictionary, h.dictLayouts, h.dictNamed, b.tabEntries(), 0)
	b.writeDict(typeDictionary, h.dictPlotSettings, h.dictNamed, nil, 0)
	b.writeDict(b.classType(classDictWdflt), h.dictPlotStyles, h.dictNamed, []dictEntry{{"Normal", h.placeholder}}, h.placeholder)
	b.writePlaceholder()
	b.writeMlinestyle()
	b.writeLayout(h.layoutModel, h.msRecord, []byte("Model"), 1024, 0, nil)

	if b.err != nil {
		return nil, b.err
	}
	return b.assemble()
}

// guid formats 16 bytes of a hash as a registry-style GUID string.
func guid(p []byte) string {
	return fmt.Sprintf("{%X-%X-%X-%X-%X}", p[0:4], p[4:6], p[6:8], p[8:10], p[10:16])
}

// assemble encodes the sections that are not objects and lays the file out
// as its version has it.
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
	hv := bitWriter{ver: b.ver}
	if b.ver >= r2007 {
		hv.rl(0) // the count of bits, see section
	}
	hvHandles := writeHeaderVars(&hv, &headerVars{
		handseed: b.next + 1,
		h:        &b.h,
		textStd:  b.stdText,
		ext:      [2]drawing.Point{d.Min, d.Max},
		insunits: insunits,
		sheet:    &b.sheets[0],
		lwCode:   lwCodeByLayer,
		guidFP:   guid(sum[:16]),
		guidVer:  guid(sum[16:]),
	})
	header := b.section(sentHeaderStart, sentHeaderEnd, &hv, hvHandles)

	// Classes section (§10.1 p. 84, §10.2 pp. 84-85).
	r2004 := b.ver >= R2004
	cw := bitWriter{ver: b.ver}
	if b.ver >= r2007 {
		cw.rl(0)
	}
	used := []int{classDictWdflt: 1, classPlaceholder: 1, classLayout: 1 + len(b.sheets)}
	if b.ver >= r2007 {
		used = append(used, len(materialNames), 1)
	}
	if r2004 {
		cw.bs(int16(500 + len(used) - 1)) // the highest number
		cw.rc(0)
		cw.rc(0)
		cw.bit(true)
	}
	for i, n := range used {
		c := &classDefs[i]
		cw.bs(int16(500 + i))
		cw.bs(c.flags) // version / proxy flags
		cw.text([]byte("ObjectDBX Classes"))
		cw.text([]byte(c.cpp))
		cw.text([]byte(c.dxf))
		cw.bit(false) // was a zombie
		cw.bs(0x1F3)  // not an entity class
		if r2004 {
			cw.bl(int32(n))
			if b.ver >= r2007 {
				cw.bl(int32(c.version))
				cw.bl(int32(c.maintenance))
			} else {
				cw.bs(c.version)
				cw.bs(c.maintenance)
			}
			cw.bl(0) // unknown
			cw.bl(0) // unknown
		}
	}
	classes := b.section(sentClassesStart, sentClassesEnd, &cw, nil)

	// Template data (§22 p. 242): a zero-length description and
	// MEASUREMENT.
	tmpl := []byte{0, 0}
	if b.ver >= r2007 {
		tmpl = b.noString() // its length counts a zero
	}
	tmpl = append(tmpl, byte(measurement), byte(measurement>>8))
	if r2004 {
		return b.assembleR2004(header, classes, tmpl)
	}
	return b.assembleR2000(header, classes, tmpl)
}

// previewArea is the preview area (§14.2 pp. 90-91) holding no images. The
// size counts the bytes from the end of the size to the end sentinel.
func previewArea() []byte {
	p := append([]byte{}, sentImageStart[:]...)
	p = binaryLE32(p, 1)
	p = append(p, 0) // images present
	return append(p, sentImageEnd[:]...)
}

// objectLoc is where an object starts, in the file or the objects section.
type objectLoc struct {
	handle uint64
	at     int
}

// placeObjects returns the locations of the objects when the first is at
// pos, and the end of the last.
func (b *builder) placeObjects(pos int) ([]objectLoc, int, error) {
	locs := make([]objectLoc, len(b.objs))
	for i, o := range b.objs {
		locs[i] = objectLoc{o.handle, pos}
		pos += len(o.data)
	}
	if int64(pos) > 1<<31-1 {
		return nil, 0, errFileSize
	}
	return locs, pos, nil
}

var errFileSize = fmt.Errorf("%w: file larger than 2 GB", ErrInvalid)

// assembleR2000 lays the sections out in the R13C3-R15 order (§3.1 p. 19):
// file header, header variables, classes, objects, object map, second
// file header, template (MEASUREMENT) data and preview area.
func (b *builder) assembleR2000(header, classes, tmpl []byte) ([]byte, error) {
	const fileHeaderSize = 0x15 + 4 + 5*9 + 2 + 16
	pos := fileHeaderSize
	headerAt := pos
	pos += len(header)
	classesAt := pos
	pos += len(classes)
	pos += 4 // the long 0x0DCA, see below

	locs, pos, err := b.placeObjects(pos)
	if err != nil {
		return nil, err
	}
	omap := encodeObjectMap(locs)
	omapAt := pos
	pos += len(omap)

	// Second file header (§26). The first header's locators and the
	// start of the file are needed for it, so both come first. Like
	// AutoCAD 2004, leave locator 3 (the unknown section, §25) empty,
	// and in the second header locator 4 (the template) too.
	recs := [][2]int{{headerAt, len(header)}, {classesAt, len(classes)}, {omapAt, len(omap)}, {0, 0}, {0, 0}}
	start := append([]byte("AC1015"), 0, 0, 0, 0, 0, 0, 1) // six zeros and a one (§3.2.1)
	start = append(start, 0, 0, 0, 0)                      // image seeker, set below
	start = append(start, 0, 0)                            // maintenance version
	start = append(start, codePage&0xFF, codePage>>8)
	h := &b.h
	second := secondHeader(pos, start, recs, [14]uint64{b.next + 1, h.blockCtl, h.layerCtl, h.styleCtl, h.ltypeCtl, h.viewCtl, h.ucsCtl,
		h.vportCtl, h.appidCtl, h.dimstyleCtl, h.vpentCtl, h.dictNamed, h.dictMline, h.dictGroup})
	pos += len(second)

	tmplAt := pos
	pos += len(tmpl)

	imageAt := pos
	image := previewArea()
	pos += len(image)

	// File header (§3.2 pp. 19-21).
	recs[4] = [2]int{tmplAt, len(tmpl)}
	out := append(make([]byte, 0, pos), start...)
	putLE32(out[0x0D:], uint32(imageAt)) // image seeker
	out = binaryLE32(out, uint32(len(recs)))
	for i, r := range recs {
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
	// §11 p. 86 has 0x200 bytes of padding here; AutoCAD 2004 writes one
	// long, 0x0DCA in every file seen (PROVENANCE.md, "Observed").
	out = binaryLE32(out, 0x0DCA)
	for _, o := range b.objs {
		out = append(out, o.data...)
	}
	out = append(out, omap...)
	out = append(out, second...)
	out = append(out, tmpl...)
	out = append(out, image...)
	return out, nil
}

// encodeObjectMap encodes the object map (§23.1 p. 243): sections of
// handle and location offsets as modular chars, each led by a big-endian
// size and closed by a big-endian CRC, then an empty section. The offsets
// start again from 0 in each section: AutoCAD 2004 does not open a file
// whose offsets go on from the section before.
func encodeObjectMap(locs []objectLoc) []byte {
	var omap []byte
	var lastH uint64
	lastLoc := 0
	sec := make([]byte, 0, 2032)
	flush := func() {
		size := len(sec) + 2
		s := []byte{byte(size >> 8), byte(size)}
		s = append(s, sec...)
		crc := crc8(crcSeedSection, s)
		omap = append(omap, s...)
		omap = append(omap, byte(crc>>8), byte(crc))
		sec = sec[:0]
		lastH, lastLoc = 0, 0
	}
	for _, l := range locs {
		entry := func() []byte { return appendMC(appendUMC(nil, l.handle-lastH), int64(l.at-lastLoc)) }
		e := entry()
		// The size field counts the data and two bytes and may not
		// exceed 2032 (§23.1 p. 243).
		if len(sec)+len(e)+2 > 2032 {
			flush()
			e = entry()
		}
		sec = append(sec, e...)
		lastH, lastLoc = l.handle, l.at
	}
	if len(sec) > 0 {
		flush()
	}
	flush() // the empty last section
	return omap
}

// sizedSection frames data as the header and classes sections are
// framed: start sentinel, RL size of the data, the data, a CRC seeded
// with 0xC0C1 over the size and data (§9 p. 80; the spec does not say
// that the classes section works the same way, but AutoCAD's does, see
// PROVENANCE.md), end sentinel.
func sizedSection(start, end [16]byte, data []byte, long bool) []byte {
	out := append([]byte{}, start[:]...)
	body := binaryLE32(nil, uint32(len(data)))
	if long { // the high half of the size
		body = binaryLE32(body, 0)
	}
	body = append(body, data...)
	crc := crc8(crcSeedSection, body)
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

// secondHeader encodes the second file header (§26 pp. 256-258) to be
// placed at file offset at, in the form AutoCAD 2004 gives it in R2000
// files (PROVENANCE.md, "Observed"): a bit stream holding the offset,
// the first 13 bytes of the file, the maintenance version and code
// page, the section locators, and the handles of the main objects. The
// size counts everything between the sentinels, itself included. The
// CRC is seeded 0xC0C1 and covers the size and the bit stream. The
// eight bytes after it are written as zero: AutoCAD's differ from file
// to file and what they hold is not known.
func secondHeader(at int, start []byte, recs [][2]int, handles [14]uint64) []byte {
	var w bitWriter
	w.bl(int32(at))
	w.rawBytes(start[:13])
	w.bs(int16(start[0x11])) // maintenance version
	w.rawBytes(start[0x13:0x15])
	w.bl(int32(len(recs)))
	for i, r := range recs {
		w.rc(byte(i))
		w.bl(int32(r[0]))
		w.bl(int32(r[1]))
	}
	w.bs(int16(len(handles)))
	for i, h := range handles {
		var hb []byte
		for v := h; v != 0; v >>= 8 {
			hb = append([]byte{byte(v)}, hb...)
		}
		w.rc(byte(len(hb)))
		w.rc(byte(i))
		w.rawBytes(hb)
	}
	body := w.bytes()
	sized := binaryLE32(nil, uint32(4+len(body)+2+8))
	sized = append(sized, body...)
	crc := crc8(crcSeedSection, sized)
	out := append([]byte{}, sentSecondStart[:]...)
	out = append(out, sized...)
	out = append(out, byte(crc), byte(crc>>8))
	out = append(out, make([]byte, 8)...)
	return append(out, sentSecondEnd[:]...)
}
