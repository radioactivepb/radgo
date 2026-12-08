package dwg

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strings"
	"time"

	"git.radon.win/radon/radlib-go/cad/drawing"
)

// Fixed handles of the base document structure.
const (
	hBlockControl    = 0x1
	hLayerControl    = 0x2
	hStyleControl    = 0x3
	hLtypeControl    = 0x5
	hViewControl     = 0x6
	hUcsControl      = 0x7
	hVportControl    = 0x8
	hAppidControl    = 0x9
	hDimstyleControl = 0xA
	hVxControl       = 0xB
	hNOD             = 0xC
	hGroupDict       = 0xD
	hPlotStyleDict   = 0xE
	hPlotStyleNormal = 0xF
	hLayer0          = 0x10
	hStyleStandard   = 0x11
	hAppidACAD       = 0x12
	hLtypeByBlock    = 0x14
	hLtypeByLayer    = 0x15
	hLtypeContinuous = 0x16
	hMlineDict       = 0x17
	hMlineStandard   = 0x18
	hPlotSettingDict = 0x19
	hLayoutDict      = 0x1A
	hDimstyleStd     = 0x1D
	hMSBlockHeader   = 0x1F
	hPSBlockHeader   = 0x20
	hPSBlock         = 0x21
	hPSEndblk        = 0x22
	hMSBlock         = 0x24
	hMSEndblk        = 0x25
	hVportActive     = 0x26
	hLayoutModel     = 0x27
	hLayoutPaper     = 0x29
	hFirstFree       = 0x2A
)

var (
	sentinelHeaderEnd = []byte{0x95, 0xA0, 0x4E, 0x28, 0x99, 0x82, 0x1A, 0xE5, 0x5E, 0x41, 0xE0, 0x5F, 0x9D, 0x3A, 0x4D, 0x00}
	sentinelVarsBegin = []byte{0xCF, 0x7B, 0x1F, 0x23, 0xFD, 0xDE, 0x38, 0xA9, 0x5F, 0x7C, 0x68, 0xB8, 0x4E, 0x6D, 0x33, 0x5F}
	sentinelVarsEnd   = []byte{0x30, 0x84, 0xE0, 0xDC, 0x02, 0x21, 0xC7, 0x56, 0xA0, 0x83, 0x97, 0x47, 0xB1, 0x92, 0xCC, 0xA0}
	sentinelClsBegin  = []byte{0x8D, 0xA1, 0xC4, 0xB8, 0xC4, 0xA9, 0xF8, 0xC5, 0xC0, 0xDC, 0xF4, 0x5F, 0xE7, 0xCF, 0xB6, 0x8A}
	sentinelClsEnd    = []byte{0x72, 0x5E, 0x3B, 0x47, 0x3B, 0x56, 0x07, 0x3A, 0x3F, 0x23, 0x0B, 0xA0, 0x18, 0x30, 0x49, 0x75}
)

// Errors returned by this package.
var (
	// ErrUnsupported is returned for an entity type this package cannot
	// write.
	ErrUnsupported = errors.New("dwg: unsupported")
	// ErrInvalid is returned for a drawing that cannot be written, such
	// as one with a NaN or infinite coordinate.
	ErrInvalid = errors.New("dwg: invalid drawing")
)

// Options are options for [Write]. The zero value and nil are the
// defaults.
type Options struct {
	// Time is the creation and update time stored in the file, and the
	// seed of its GUIDs. Zero means the current time; set it for
	// reproducible output.
	Time time.Time
}

// WriteFile writes d to a new file at path, as [Write] does.
func WriteFile(path string, d *drawing.Drawing, opt *Options) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := Write(f, d, opt); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

type doc struct {
	d        *drawing.Drawing
	next     uint64
	objs     map[uint64][]byte
	layers   map[string]uint64
	layerOrd []uint64
	styles   map[string]uint64
	styleOrd []uint64
	ltypes   map[string]uint64
	ltypeOrd []uint64
	ents     []uint64
	now      time.Time
}

func (w *doc) alloc() uint64 {
	h := w.next
	w.next++
	return h
}

// Write writes d to out as an AutoCAD R2000 (AC1015) DWG file: the file
// header, header variables, classes, the object map and every object
// AutoCAD expects (tables, dictionaries, layouts, model and paper space
// blocks), then d's layers, text styles, linetypes and model space
// entities. Each section and object carries its CRC.
//
// Write does not modify d. TrueType text styles are stored with their
// font file name. It returns an error wrapping ErrUnsupported for an
// Entity type not defined in cad/drawing, ErrInvalid for a non-finite
// number, or the error from out.
func Write(out io.Writer, d *drawing.Drawing, opt *Options) error {
	if err := check(d); err != nil {
		return err
	}
	now := time.Now()
	if opt != nil && !opt.Time.IsZero() {
		now = opt.Time
	}
	w := &doc{d: d, next: hFirstFree, objs: map[uint64][]byte{},
		layers: map[string]uint64{"0": hLayer0}, styles: map[string]uint64{"Standard": hStyleStandard},
		ltypes: map[string]uint64{}, now: now.UTC()}
	w.layerOrd = []uint64{hLayer0}
	w.styleOrd = []uint64{hStyleStandard}

	// Allocate table records first so their handles precede entities.
	layerColor := map[uint64]int{hLayer0: 7}
	for _, l := range d.Layers {
		if _, ok := w.layers[l.Name]; ok || l.Name == "" {
			continue
		}
		h := w.alloc()
		w.layers[l.Name] = h
		w.layerOrd = append(w.layerOrd, h)
		layerColor[h] = drawing.NearestACI(l.Color)
	}
	for _, s := range d.TextStyles {
		if _, ok := w.styles[s.Name]; ok {
			continue
		}
		h := w.alloc()
		w.styles[s.Name] = h
		w.styleOrd = append(w.styleOrd, h)
	}
	for _, lt := range d.Linetypes {
		if _, ok := w.ltypes[lt.Name]; ok {
			continue
		}
		h := w.alloc()
		w.ltypes[lt.Name] = h
		w.ltypeOrd = append(w.ltypeOrd, h)
	}
	// Entity handles: allocate all, then encode with prev/next links.
	for range d.Entities {
		w.ents = append(w.ents, w.alloc())
	}

	w.baseObjects()
	for _, l := range d.Layers {
		if h := w.layers[l.Name]; h != hLayer0 && l.Name != "" {
			w.layer(h, l.Name, layerColor[h])
		}
	}
	w.layer(hLayer0, "0", 7)
	for _, s := range d.TextStyles {
		w.style(w.styles[s.Name], s)
	}
	for _, lt := range d.Linetypes {
		w.ltype(w.ltypes[lt.Name], lt.Name, lt.Description, lt.Pattern)
	}
	for i, e := range d.Entities {
		var prev, next uint64
		if i > 0 {
			prev = w.ents[i-1]
		}
		if i+1 < len(w.ents) {
			next = w.ents[i+1]
		}
		if err := w.entity(w.ents[i], e, prev, next); err != nil {
			return err
		}
	}
	return w.assemble(out)
}

// ---- sections ----

func (w *doc) assemble(out io.Writer) error {
	const nLocators = 6
	headerLen := 0x19 + 9*nLocators + 2 + 16

	vars := w.headerVars()
	classes := w.classes()

	// objects in handle order
	handles := make([]uint64, 0, len(w.objs))
	for h := range w.objs {
		handles = append(handles, h)
	}
	sort.Slice(handles, func(i, j int) bool { return handles[i] < handles[j] })

	pos := headerLen
	varsAddr := pos
	pos += len(vars)
	clsAddr := pos
	pos += len(classes)
	pos += 4 // RL 0x0DCA
	var objData []byte
	addrs := make([]int, len(handles))
	for i, h := range handles {
		addrs[i] = pos + len(objData)
		objData = append(objData, w.objs[h]...)
	}
	pos += len(objData)
	mapAddr := pos
	objMap := buildObjectMap(handles, addrs)
	pos += len(objMap)
	tmplAddr := pos
	template := []byte{0, 0, 0, 0}
	if w.d.Units != drawing.Inches {
		template[2] = 1 // MEASUREMENT metric
	}
	pos += len(template)
	auxAddr := pos
	aux := w.auxHeader()

	// file header
	hdr := make([]byte, 0, headerLen)
	hdr = append(hdr, []byte("AC1015")...)
	hdr = append(hdr, 0, 0, 0, 0, 0)                // 0x06..0x0A
	hdr = append(hdr, 0x0F)                         // maint release
	hdr = append(hdr, 1)                            // 0x0C
	hdr = binary.LittleEndian.AppendUint32(hdr, 0)  // preview address
	hdr = append(hdr, 0x17, 0)                      // dwg version, maint version
	hdr = binary.LittleEndian.AppendUint16(hdr, 30) // codepage ANSI_1252
	hdr = binary.LittleEndian.AppendUint32(hdr, nLocators)
	loc := func(n byte, addr, size int) {
		hdr = append(hdr, n)
		hdr = binary.LittleEndian.AppendUint32(hdr, uint32(addr))
		hdr = binary.LittleEndian.AppendUint32(hdr, uint32(size))
	}
	loc(0, varsAddr, len(vars))
	loc(1, clsAddr, len(classes))
	loc(2, mapAddr, len(objMap))
	loc(3, 0, 0)
	loc(4, tmplAddr, len(template))
	loc(5, auxAddr, len(aux))
	crc := crc16(0xC0C1, hdr)
	hdr = binary.LittleEndian.AppendUint16(hdr, crc)
	hdr = append(hdr, sentinelHeaderEnd...)
	if len(hdr) != headerLen {
		return fmt.Errorf("dwg: header length %d != %d", len(hdr), headerLen)
	}

	var file bytes.Buffer
	file.Write(hdr)
	file.Write(vars)
	file.Write(classes)
	file.Write([]byte{0xCA, 0x0D, 0, 0})
	file.Write(objData)
	file.Write(objMap)
	file.Write(template)
	file.Write(aux)
	_, err := out.Write(file.Bytes())
	return err
}

// section wraps a bit stream: begin sentinel, RL size, data, CRC, end sentinel.
func section(begin, end []byte, body *bitWriter) []byte {
	data := body.bytes()
	inner := binary.LittleEndian.AppendUint32(nil, uint32(len(data)))
	inner = append(inner, data...)
	crc := crc16(0xC0C1, inner)
	out := append([]byte{}, begin...)
	out = append(out, inner...)
	out = binary.LittleEndian.AppendUint16(out, crc)
	return append(out, end...)
}

func (w *doc) classes() []byte {
	var b bitWriter
	cls := []struct{ dxf, cpp string }{
		{"ACDBDICTIONARYWDFLT", "AcDbDictionaryWithDefault"},
		{"ACDBPLACEHOLDER", "AcDbPlaceHolder"},
		{"LAYOUT", "AcDbLayout"},
	}
	for i, c := range cls {
		b.BS(500 + i)
		b.BS(0) // proxy flags
		b.TV("AutoCAD 2000")
		b.TV(c.cpp)
		b.TV(c.dxf)
		b.B(false) // was a zombie
		b.BS(0x1F3)
	}
	return section(sentinelClsBegin, sentinelClsEnd, &b)
}

func buildObjectMap(handles []uint64, addrs []int) []byte {
	var out []byte
	i := 0
	for i < len(handles) {
		start := len(out)
		out = append(out, 0, 0) // size placeholder (big-endian)
		var lastH uint64
		lastA := 0
		for i < len(handles) {
			before := len(out)
			out = appendUMC(out, handles[i]-lastH)
			out = appendMC(out, int64(addrs[i]-lastA))
			if len(out)-start > 2032 {
				out = out[:before]
				break
			}
			lastH, lastA = handles[i], addrs[i]
			i++
		}
		size := len(out) - start
		binary.BigEndian.PutUint16(out[start:], uint16(size))
		crc := crc16(0xC0C1, out[start:])
		out = binary.BigEndian.AppendUint16(out, crc)
	}
	// terminator page
	t := []byte{0, 2}
	crc := crc16(0xC0C1, t)
	out = append(out, t...)
	return binary.BigEndian.AppendUint16(out, crc)
}

func julian(t time.Time) (days, ms int) {
	unixDays := t.Unix() / 86400
	days = int(unixDays) + 2440588
	ms = int((t.Unix()%86400)*1000) + t.Nanosecond()/1e6
	return
}

func (w *doc) auxHeader() []byte {
	b := []byte{0xFF, 0x77, 0x01}
	rs := func(v uint16) { b = binary.LittleEndian.AppendUint16(b, v) }
	rl := func(v uint32) { b = binary.LittleEndian.AppendUint32(b, v) }
	rs(0x17)
	rs(0)
	rl(1)          // numsaves
	rl(0xFFFFFFFF) // -1
	rs(1)
	rs(0)
	rl(0)
	rs(0x17)
	rs(0)
	rs(0x17)
	rs(0)
	for _, v := range []uint16{4, 0x565, 0, 0, 2, 1} {
		rs(v)
	}
	for i := 0; i < 5; i++ {
		rl(0)
	}
	days, ms := julian(w.now)
	rl(uint32(days))
	rl(uint32(ms))
	rl(uint32(days))
	rl(uint32(ms))
	b = binary.LittleEndian.AppendUint64(b, w.next)
	rs(0)
	rs(1)
	rl(0)
	rl(0)
	rl(0)
	rl(1)
	rl(0)
	rl(0)
	rl(0)
	rl(0)
	return b
}

// ---- header variables ----

func (w *doc) extents() (drawing.Point, drawing.Point) {
	mn, mx := w.d.Min, w.d.Max
	if mx.X <= mn.X || mx.Y <= mn.Y {
		return drawing.Point{}, drawing.Point{X: 420, Y: 297}
	}
	return mn, mx
}

func (w *doc) headerVars() []byte {
	var b bitWriter
	mn, mx := w.extents()
	metric := w.d.Units != drawing.Inches

	b.BD(412148564080.0)
	b.BD(1)
	b.BD(1)
	b.BD(1)
	b.TV("m")
	b.TV("")
	b.TV("")
	b.TV("")
	b.BL(24)
	b.BL(0)
	b.H(hHardPointer, 0) // current viewport entity header
	for _, v := range []bool{
		true,  // DIMASO
		false, // DIMSHO
		false, // PLINEGEN
		false, // ORTHOMODE
		true,  // REGENMODE
		true,  // FILLMODE
		false, // QTEXTMODE
		true,  // PSLTSCALE
		false, // LIMCHECK
		true,  // USRTIMER
		false, // SKPOLY
		false, // ANGDIR
		false, // SPLFRAME
		false, // MIRRTEXT
		true,  // WORLDVIEW
		true,  // TILEMODE
		false, // PLIMCHECK
		true,  // VISRETAIN
		false, // DISPSILH
		false, // PELLIPSE
	} {
		b.B(v)
	}
	for _, v := range []int{
		1,             // PROXYGRAPHICS
		3020,          // TREEDEPTH
		2,             // LUNITS
		4,             // LUPREC
		0,             // AUNITS
		0,             // AUPREC
		1,             // ATTMODE
		0,             // PDMODE
		0, 0, 0, 0, 0, // USERI1-5
		8,  // SPLINESEGS
		6,  // SURFU
		6,  // SURFV
		6,  // SURFTYPE
		6,  // SURFTAB1
		6,  // SURFTAB2
		6,  // SPLINETYPE
		3,  // SHADEDGE
		70, // SHADEDIF
		0,  // UNITMODE
		64, // MAXACTVP
		4,  // ISOLINES
		0,  // CMLJUST
		50, // TEXTQLTY
	} {
		b.BS(v)
	}
	textsize, cmlscale := 0.2, 1.0
	if metric {
		textsize, cmlscale = 2.5, 20.0
	}
	for _, v := range []float64{
		1,             // LTSCALE
		textsize,      // TEXTSIZE
		0.05,          // TRACEWID
		0.1,           // SKETCHINC
		0,             // FILLETRAD
		0,             // THICKNESS
		0,             // ANGBASE
		0,             // PDSIZE
		0,             // PLINEWID
		0, 0, 0, 0, 0, // USERR1-5
		0, 0, 0, 0, // CHAMFERA-D
		0.5,      // FACETRES
		cmlscale, // CMLSCALE
		1,        // CELTSCALE
	} {
		b.BD(v)
	}
	b.TV("acad") // MENU
	days, ms := julian(w.now)
	b.BL(days) // TDCREATE
	b.BL(ms)
	b.BL(days) // TDUPDATE
	b.BL(ms)
	b.BL(0) // TDINDWG
	b.BL(0)
	b.BL(0) // TDUSRTIMER
	b.BL(0)
	b.CMC(256)     // CECOLOR
	b.H(0, w.next) // HANDSEED
	b.H(hHardPointer, hLayer0)
	b.H(hHardPointer, hStyleStandard)
	b.H(hHardPointer, hLtypeByLayer)
	b.H(hHardPointer, hDimstyleStd)
	b.H(hHardPointer, hMlineStandard)
	b.BD(0)                    // PSVPSCALE
	b.BD3(0, 0, 0)             // PINSBASE
	b.BD3(1e20, 1e20, 1e20)    // PEXTMIN
	b.BD3(-1e20, -1e20, -1e20) // PEXTMAX
	b.RD2(0, 0)                // PLIMMIN
	if metric {
		b.RD2(420, 297) // PLIMMAX
	} else {
		b.RD2(12, 9)
	}
	b.BD(0)              // PELEVATION
	b.BD3(0, 0, 0)       // PUCSORG
	b.BD3(1, 0, 0)       // PUCSXDIR
	b.BD3(0, 1, 0)       // PUCSYDIR
	b.H(hHardPointer, 0) // PUCSNAME
	b.H(hHardPointer, 0) // PUCSORTHOREF
	b.BS(0)              // PUCSORTHOVIEW
	b.H(hHardPointer, 0) // PUCSBASE
	for i := 0; i < 6; i++ {
		b.BD3(0, 0, 0) // PUCSORG TOP..BACK
	}
	b.BD3(0, 0, 0)       // INSBASE
	b.BD3(mn.X, mn.Y, 0) // EXTMIN
	b.BD3(mx.X, mx.Y, 0) // EXTMAX
	b.RD2(mn.X, mn.Y)    // LIMMIN
	b.RD2(mx.X, mx.Y)    // LIMMAX
	b.BD(0)              // ELEVATION
	b.BD3(0, 0, 0)       // UCSORG
	b.BD3(1, 0, 0)       // UCSXDIR
	b.BD3(0, 1, 0)       // UCSYDIR
	b.H(hHardPointer, 0) // UCSNAME
	b.H(hHardPointer, 0) // UCSORTHOREF
	b.BS(0)              // UCSORTHOVIEW
	b.H(hHardPointer, 0) // UCSBASE
	for i := 0; i < 6; i++ {
		b.BD3(0, 0, 0)
	}
	w.dimVars(&b, true)
	// control objects
	b.H(hHardOwner, hBlockControl)
	b.H(hHardOwner, hLayerControl)
	b.H(hHardOwner, hStyleControl)
	b.H(hHardOwner, hLtypeControl)
	b.H(hHardOwner, hViewControl)
	b.H(hHardOwner, hUcsControl)
	b.H(hHardOwner, hVportControl)
	b.H(hHardOwner, hAppidControl)
	b.H(hHardOwner, hDimstyleControl)
	b.H(hHardOwner, hVxControl)
	b.H(hHardPointer, hGroupDict)
	b.H(hHardPointer, hMlineDict)
	b.H(hHardPointer, hNOD)
	b.BS(1)  // TSTACKALIGN
	b.BS(70) // TSTACKSIZE
	b.TV("") // HYPERLINKBASE
	b.TV("") // STYLESHEET
	b.H(hHardPointer, hLayoutDict)
	b.H(hHardPointer, hPlotSettingDict)
	b.H(hHardPointer, hPlotStyleDict)
	// FLAGS: CELWEIGHT ByLayer (0x1D), ENDCAPS/JOINSTYLE 0, LWDISPLAY on, XEDIT on,
	// EXTNAMES on, PSTYLEMODE color-dependent.
	b.BL(0x1D | 0x800 | 0x2000)
	if metric {
		b.BS(4) // INSUNITS mm
	} else {
		b.BS(1)
	}
	b.BS(0) // CEPSNTYPE ByLayer
	b.TV(guid(w.now, 1))
	b.TV(guid(w.now, 2))
	b.H(hHardPointer, hPSBlockHeader)
	b.H(hHardPointer, hMSBlockHeader)
	b.H(hHardPointer, hLtypeByLayer)
	b.H(hHardPointer, hLtypeByBlock)
	b.H(hHardPointer, hLtypeContinuous)
	b.BS(0)
	b.BS(0)
	b.BS(0)
	b.BS(0)
	return section(sentinelVarsBegin, sentinelVarsEnd, &b)
}

// dimVars writes the R2000 dimension variables (header) or DIMSTYLE fields.
// In the header the handles are written inline; for the DIMSTYLE record the
// caller writes them to the handle stream.
func (w *doc) dimVars(b *bitWriter, header bool) {
	metric := w.d.Units != drawing.Inches
	sc := 1.0
	if metric {
		sc = 25.4 / 2 // classic ISO-25-ish sizes
	}
	if header {
		b.TV("") // DIMPOST
		b.TV("") // DIMAPOST
	} else {
		b.TV("")
		b.TV("")
	}
	b.BD(1)           // DIMSCALE
	b.BD(0.18 * sc)   // DIMASZ
	b.BD(0.0625 * sc) // DIMEXO
	b.BD(0.38 * sc)   // DIMDLI
	b.BD(0.18 * sc)   // DIMEXE
	b.BD(0)           // DIMRND
	b.BD(0)           // DIMDLE
	b.BD(0)           // DIMTP
	b.BD(0)           // DIMTM
	b.B(false)        // DIMTOL
	b.B(false)        // DIMLIM
	b.B(true)         // DIMTIH
	b.B(true)         // DIMTOH
	b.B(false)        // DIMSE1
	b.B(false)        // DIMSE2
	b.BS(0)           // DIMTAD
	b.BS(0)           // DIMZIN
	b.BS(0)           // DIMAZIN
	b.BD(0.18 * sc)   // DIMTXT
	b.BD(0.09 * sc)   // DIMCEN
	b.BD(0)           // DIMTSZ
	b.BD(25.4)        // DIMALTF
	b.BD(1)           // DIMLFAC
	b.BD(0)           // DIMTVP
	b.BD(1)           // DIMTFAC
	b.BD(0.09 * sc)   // DIMGAP
	b.BD(0)           // DIMALTRND
	b.B(false)        // DIMALT
	b.BS(2)           // DIMALTD
	b.B(false)        // DIMTOFL
	b.B(false)        // DIMSAH
	b.B(false)        // DIMTIX
	b.B(false)        // DIMSOXD
	b.CMC(0)          // DIMCLRD
	b.CMC(0)          // DIMCLRE
	b.CMC(0)          // DIMCLRT
	b.BS(0)           // DIMADEC
	b.BS(4)           // DIMDEC
	b.BS(4)           // DIMTDEC
	b.BS(2)           // DIMALTU
	b.BS(2)           // DIMALTTD
	b.BS(0)           // DIMAUNIT
	b.BS(0)           // DIMFRAC
	b.BS(2)           // DIMLUNIT
	b.BS('.')         // DIMDSEP
	b.BS(0)           // DIMTMOVE
	b.BS(0)           // DIMJUST
	b.B(false)        // DIMSD1
	b.B(false)        // DIMSD2
	b.BS(1)           // DIMTOLJ
	b.BS(0)           // DIMTZIN
	b.BS(0)           // DIMALTZ
	b.BS(0)           // DIMALTTZ
	b.B(false)        // DIMUPT
	b.BS(3)           // DIMATFIT
	if header {
		b.H(hHardPointer, hStyleStandard) // DIMTXSTY
		b.H(hHardPointer, 0)              // DIMLDRBLK
		b.H(hHardPointer, 0)              // DIMBLK
		b.H(hHardPointer, 0)              // DIMBLK1
		b.H(hHardPointer, 0)              // DIMBLK2
	}
	b.BS(-2) // DIMLWD
	b.BS(-2) // DIMLWE
}

func guid(t time.Time, salt int) string {
	n := uint64(t.UnixNano()) ^ uint64(salt)*0x9E3779B97F4A7C15
	return fmt.Sprintf("{%08X-%04X-%04X-%04X-%012X}", uint32(n>>32), uint16(n>>16), uint16(n), uint16(n>>48)^0x4000, n&0xFFFFFFFFFFFF)
}

// ---- base objects ----

func (w *doc) put(o *objBuilder) { w.objs[o.handle] = o.finish() }

func (w *doc) control(typ int, h uint64, entries []uint64, extra func(o *objBuilder)) {
	o := newNonEntity(typ, h, 0)
	o.d.BL(len(entries))
	if typ == tDimstyleControl {
		o.d.RC(0) // num morehandles
	}
	for _, e := range entries {
		o.h.H(hSoftOwner, e)
	}
	if extra != nil {
		extra(o)
	}
	w.put(o)
}

func (w *doc) dictionary(h, owner uint64, keys []string, vals []uint64) {
	o := newNonEntity(tDictionary, h, owner, reactorOf(owner)...)
	o.d.BL(len(keys))
	o.d.BS(1) // cloning
	o.d.RC(0) // hard owner flag
	for _, k := range keys {
		o.d.TV(k)
	}
	for _, v := range vals {
		o.h.H(hSoftOwner, v)
	}
	w.put(o)
}

func reactorOf(owner uint64) []uint64 {
	if owner == 0 {
		return nil
	}
	return []uint64{owner}
}

func (w *doc) baseObjects() {
	ltypeEntries := append([]uint64{hLtypeContinuous}, w.ltypeOrd...)
	w.control(tBlockControl, hBlockControl, nil, func(o *objBuilder) {
		o.h.H(hHardOwner, hMSBlockHeader)
		o.h.H(hHardOwner, hPSBlockHeader)
	})
	w.control(tLayerControl, hLayerControl, w.layerOrd, nil)
	w.control(tStyleControl, hStyleControl, w.styleOrd, nil)
	w.control(tLtypeControl, hLtypeControl, ltypeEntries, func(o *objBuilder) {
		o.h.H(hHardOwner, hLtypeByBlock)
		o.h.H(hHardOwner, hLtypeByLayer)
	})
	w.control(tViewControl, hViewControl, nil, nil)
	w.control(tUcsControl, hUcsControl, nil, nil)
	w.control(tVportControl, hVportControl, []uint64{hVportActive}, nil)
	w.control(tAppidControl, hAppidControl, []uint64{hAppidACAD}, nil)
	w.control(tDimstyleControl, hDimstyleControl, []uint64{hDimstyleStd}, nil)
	w.control(tVxControl, hVxControl, nil, nil)

	w.dictionary(hNOD, 0,
		[]string{"ACAD_GROUP", "ACAD_LAYOUT", "ACAD_MLINESTYLE", "ACAD_PLOTSETTINGS", "ACAD_PLOTSTYLENAME"},
		[]uint64{hGroupDict, hLayoutDict, hMlineDict, hPlotSettingDict, hPlotStyleDict})
	w.dictionary(hGroupDict, hNOD, nil, nil)
	w.dictionary(hMlineDict, hNOD, []string{"Standard"}, []uint64{hMlineStandard})
	w.dictionary(hPlotSettingDict, hNOD, nil, nil)
	w.dictionary(hLayoutDict, hNOD, []string{"Layout1", "Model"}, []uint64{hLayoutPaper, hLayoutModel})

	// ACAD_PLOTSTYLENAME (dictionary with default) + Normal placeholder
	o := newNonEntity(tDictionaryWDflt, hPlotStyleDict, hNOD, hNOD)
	o.d.BL(1)
	o.d.BS(1)
	o.d.RC(0)
	o.d.TV("Normal")
	o.h.H(hSoftOwner, hPlotStyleNormal)
	o.h.H(hHardPointer, hPlotStyleNormal)
	w.put(o)
	w.put(newNonEntity(tPlaceholder, hPlotStyleNormal, hPlotStyleDict, hPlotStyleDict))

	// STYLE Standard
	w.style(hStyleStandard, drawing.TextStyle{Name: "Standard", FontFile: "txt"})

	// APPID ACAD
	o = newNonEntity(tAppid, hAppidACAD, hAppidControl)
	o.tableRecord("ACAD")
	o.d.RC(0)
	w.put(o)

	// LTYPEs
	w.ltype(hLtypeByBlock, "ByBlock", "", nil)
	w.ltype(hLtypeByLayer, "ByLayer", "", nil)
	w.ltype(hLtypeContinuous, "Continuous", "Solid line", nil)

	// MLINESTYLE Standard
	o = newNonEntity(tMlinestyle, hMlineStandard, hMlineDict, hMlineDict)
	o.d.TV("Standard")
	o.d.TV("")
	o.d.BS(0)
	o.d.CMC(256)
	o.d.BD(math.Pi / 2)
	o.d.BD(math.Pi / 2)
	o.d.RC(2)
	o.d.BD(0.5)
	o.d.CMC(256)
	o.d.BS(32767)
	o.d.BD(-0.5)
	o.d.CMC(256)
	o.d.BS(32767)
	w.put(o)

	// DIMSTYLE Standard
	o = newNonEntity(tDimstyle, hDimstyleStd, hDimstyleControl)
	o.tableRecord("Standard")
	w.dimVars(&o.d, false)
	o.d.B(false)                        // flag0
	o.h.H(hHardPointer, hStyleStandard) // DIMTXSTY
	o.h.H(hHardPointer, 0)
	o.h.H(hHardPointer, 0)
	o.h.H(hHardPointer, 0)
	o.h.H(hHardPointer, 0)
	w.put(o)

	// Block headers, blocks, layouts
	var first, last uint64
	if len(w.ents) > 0 {
		first, last = w.ents[0], w.ents[len(w.ents)-1]
	}
	w.blockHeader(hMSBlockHeader, "*Model_Space", hMSBlock, hMSEndblk, first, last, hLayoutModel)
	w.blockHeader(hPSBlockHeader, "*Paper_Space", hPSBlock, hPSEndblk, 0, 0, hLayoutPaper)
	w.blockEnts(hMSBlock, hMSEndblk, "*Model_Space", 2)
	w.blockEnts(hPSBlock, hPSEndblk, "*Paper_Space", 1)
	w.layout(hLayoutModel, "Model", 0, hMSBlockHeader)
	w.layout(hLayoutPaper, "Layout1", 1, hPSBlockHeader)
	w.vport()
}

func (w *doc) blockHeader(h uint64, name string, blk, endblk, first, last, layout uint64) {
	o := newNonEntity(tBlockHeader, h, hBlockControl)
	o.tableRecord(name)
	o.d.B(false) // anonymous
	o.d.B(false) // has attributes
	o.d.B(false) // is xref
	o.d.B(false) // xref overlaid
	o.d.B(false) // xref loaded
	o.d.BD3(0, 0, 0)
	o.d.TV("") // xref path
	o.d.RC(0)  // no inserts
	o.d.TV("") // description
	o.d.BL(0)  // preview size
	o.h.H(hHardOwner, blk)
	o.h.H(hSoftPointer, first)
	o.h.H(hSoftPointer, last)
	o.h.H(hHardOwner, endblk)
	o.h.H(hHardPointer, layout)
	w.put(o)
}

func (w *doc) blockEnts(blk, endblk uint64, name string, entmode uint) {
	c := entityCommon{entmode: entmode, color: 256, lineweight: 29, layer: hLayer0}
	o := newEntity(tBlock, blk, c)
	o.d.TV(name)
	w.put(o)
	w.put(newEntity(tEndblk, endblk, c))
}

func (w *doc) layout(h uint64, name string, tab int, blockHeader uint64) {
	mn, mx := w.extents()
	o := newNonEntity(tLayout, h, hLayoutDict, hLayoutDict)
	// plot settings
	o.d.TV("none_device")
	o.d.TV("")
	o.d.BS(688) // plot flags (DXF 70 default)
	o.d.BD(0)
	o.d.BD(0)
	o.d.BD(0)
	o.d.BD(0)
	o.d.BD(420)
	o.d.BD(297)
	o.d.TV("ISO_A3_(420.00_x_297.00_MM)")
	o.d.BD2(0, 0)
	o.d.BS(1) // paper units mm
	o.d.BS(0) // rotation
	o.d.BS(5) // plot type: layout
	o.d.BD2(0, 0)
	o.d.BD2(0, 0)
	o.d.TV("")
	o.d.BD(1)
	o.d.BD(1)
	o.d.TV("")
	o.d.BS(0)
	o.d.BD(1)
	o.d.BD2(0, 0)
	// layout
	o.d.TV(name)
	o.d.BS(tab)
	o.d.BS(1)
	o.d.BD3(0, 0, 0)
	o.d.RD2(mn.X, mn.Y)
	o.d.RD2(mx.X, mx.Y)
	o.d.BD3(0, 0, 0)
	o.d.BD3(1, 0, 0)
	o.d.BD3(0, 1, 0)
	o.d.BD(0)
	o.d.BS(0)
	o.d.BD3(mn.X, mn.Y, 0)
	o.d.BD3(mx.X, mx.Y, 0)
	o.h.H(hSoftPointer, blockHeader)
	o.h.H(hSoftPointer, 0) // active viewport
	o.h.H(hHardPointer, 0) // base ucs
	o.h.H(hHardPointer, 0) // named ucs
	w.put(o)
}

func (w *doc) vport() {
	mn, mx := w.extents()
	o := newNonEntity(tVport, hVportActive, hVportControl)
	o.tableRecord("*Active")
	height := (mx.Y - mn.Y) * 1.05
	width := (mx.X - mn.X) * 1.05
	aspect := 1.5
	if height < width/aspect {
		height = width / aspect
	}
	o.d.BD(height)
	o.d.BD(height * aspect)
	o.d.RD2((mn.X+mx.X)/2, (mn.Y+mx.Y)/2)
	o.d.BD3(0, 0, 0)
	o.d.BD3(0, 0, 1)
	o.d.BD(0)
	o.d.BD(50)
	o.d.BD(0)
	o.d.BD(0)
	o.d.writeBits(0, 4) // VIEWMODE
	o.d.RC(0)
	o.d.RD2(0, 0)
	o.d.RD2(1, 1)
	o.d.B(false) // UCSFOLLOW
	o.d.BS(1000)
	o.d.B(true) // FASTZOOM
	o.d.BB(3)   // UCSICON
	o.d.B(false)
	o.d.RD2(10, 10)
	o.d.B(false)
	o.d.B(false)
	o.d.BS(0)
	o.d.BD(0)
	o.d.RD2(0, 0)
	o.d.RD2(10, 10)
	o.d.B(false)
	o.d.B(true)
	o.d.BD3(0, 0, 0)
	o.d.BD3(1, 0, 0)
	o.d.BD3(0, 1, 0)
	o.d.BD(0)
	o.d.BS(0)
	o.h.H(hHardPointer, 0)
	o.h.H(hHardPointer, 0)
	w.put(o)
}

// ---- table records ----

func (w *doc) layer(h uint64, name string, color int) {
	o := newNonEntity(tLayer, h, hLayerControl)
	o.tableRecord(name)
	o.d.BS(0x10 | 0x1F<<5) // plot, default lineweight
	if color <= 0 || color > 255 {
		color = 7
	}
	o.d.CMC(color)
	o.h.H(hHardPointer, hPlotStyleNormal)
	o.h.H(hHardPointer, hLtypeContinuous)
	w.put(o)
}

func ttfFile(s drawing.TextStyle) string {
	f := s.FontFile
	low := strings.ToLower(f)
	if !strings.HasSuffix(low, ".ttf") || (!s.Bold && !s.Italic) {
		return f
	}
	variants := map[string][3]string{
		"arial.ttf":   {"arialbd.ttf", "ariali.ttf", "arialbi.ttf"},
		"times.ttf":   {"timesbd.ttf", "timesi.ttf", "timesbi.ttf"},
		"cour.ttf":    {"courbd.ttf", "couri.ttf", "courbi.ttf"},
		"calibri.ttf": {"calibrib.ttf", "calibrii.ttf", "calibriz.ttf"},
		"verdana.ttf": {"verdanab.ttf", "verdanai.ttf", "verdanaz.ttf"},
		"tahoma.ttf":  {"tahomabd.ttf", "tahoma.ttf", "tahomabd.ttf"},
		"segoeui.ttf": {"segoeuib.ttf", "segoeuii.ttf", "segoeuiz.ttf"},
	}
	v, ok := variants[low]
	if !ok {
		return f
	}
	switch {
	case s.Bold && s.Italic:
		return v[2]
	case s.Bold:
		return v[0]
	default:
		return v[1]
	}
}

func (w *doc) style(h uint64, s drawing.TextStyle) {
	o := newNonEntity(tStyle, h, hStyleControl)
	o.tableRecord(s.Name)
	o.d.B(false) // shape file
	o.d.B(false) // vertical
	o.d.BD(0)    // fixed height
	o.d.BD(1)    // width factor
	o.d.BD(0)    // oblique
	o.d.RC(0)    // generation
	o.d.BD(2.5)  // last height
	o.d.TV(ttfFile(s))
	o.d.TV("")
	w.put(o)
}

func (w *doc) ltype(h uint64, name, desc string, pattern []float64) {
	o := newNonEntity(tLtype, h, hLtypeControl)
	o.tableRecord(name)
	o.d.TV(desc)
	total := 0.0
	for _, v := range pattern {
		total += math.Abs(v)
	}
	o.d.BD(total)
	o.d.RC('A')
	o.d.RC(byte(len(pattern)))
	for _, v := range pattern {
		o.d.BD(v)
		o.d.BS(0) // shape code
		o.d.RD(0) // x offset
		o.d.RD(0) // y offset
		o.d.BD(1) // scale
		o.d.BD(0) // rotation
		o.d.BS(0) // shape flag
		o.h.H(hHardPointer, 0)
	}
	for i := 0; i < 256; i++ {
		o.d.RC(0) // strings area
	}
	w.put(o)
}

// ---- entities ----

var lwIndex = map[int]byte{0: 0, 5: 1, 9: 2, 13: 3, 15: 4, 18: 5, 20: 6, 25: 7, 30: 8, 35: 9, 40: 10, 50: 11,
	53: 12, 60: 13, 70: 14, 80: 15, 90: 16, 100: 17, 106: 18, 120: 19, 140: 20, 158: 21, 200: 22, 211: 23}

func (w *doc) common(st *drawing.Style, prev, next uint64) entityCommon {
	c := entityCommon{entmode: 2, prev: prev, next: next, lineweight: 31}
	layer := st.Layer
	if layer == "" {
		layer = "0"
	}
	c.layer = w.layers[layer]
	if c.layer == 0 {
		c.layer = hLayer0
	}
	c.color = st.ACI
	switch {
	case c.color == drawing.ACIByBlock:
		c.color = 0
	case c.color <= 0 || c.color > 256:
		c.color = drawing.NearestACI(st.Color)
	}
	if st.Linetype != "" {
		c.ltype = w.ltypes[st.Linetype]
	}
	switch {
	case st.Lineweight == -1:
		c.lineweight = 29
	case st.Lineweight == -2:
		c.lineweight = 30
	case st.Lineweight < 0, st.Lineweight == 0 && !st.Hairline:
		c.lineweight = 31
	default:
		if i, ok := lwIndex[st.Lineweight]; ok {
			c.lineweight = i
		}
	}
	return c
}

func rad(deg float64) float64 { return deg * math.Pi / 180 }

func (w *doc) entity(h uint64, e drawing.Entity, prev, next uint64) error {
	switch v := e.(type) {
	case *drawing.Line:
		o := newEntity(tLine, h, w.common(&v.Style, prev, next))
		o.d.B(true) // z is zero
		o.d.RD(v.P1.X)
		o.d.DD(v.P2.X, v.P1.X)
		o.d.RD(v.P1.Y)
		o.d.DD(v.P2.Y, v.P1.Y)
		o.d.BT(0)
		o.d.BEDefault()
		w.put(o)
	case *drawing.Circle:
		o := newEntity(tCircle, h, w.common(&v.Style, prev, next))
		o.d.BD3(v.Center.X, v.Center.Y, 0)
		o.d.BD(v.Radius)
		o.d.BT(0)
		o.d.BEDefault()
		w.put(o)
	case *drawing.Arc:
		o := newEntity(tArc, h, w.common(&v.Style, prev, next))
		o.d.BD3(v.Center.X, v.Center.Y, 0)
		o.d.BD(v.Radius)
		o.d.BT(0)
		o.d.BEDefault()
		o.d.BD(normRad(rad(v.StartAngle)))
		o.d.BD(normRad(rad(v.EndAngle)))
		w.put(o)
	case *drawing.Ellipse:
		o := newEntity(tEllipse, h, w.common(&v.Style, prev, next))
		o.d.BD3(v.Center.X, v.Center.Y, 0)
		o.d.BD3(v.MajorAxis.X, v.MajorAxis.Y, 0)
		o.d.BD3(0, 0, 1)
		o.d.BD(v.Ratio)
		o.d.BD(v.StartParam)
		o.d.BD(v.EndParam)
		w.put(o)
	case *drawing.Polyline:
		o := newEntity(tLwpolyline, h, w.common(&v.Style, prev, next))
		flag := 256 // plinegen
		hasBulge := false
		for _, vx := range v.Vertices {
			if vx.Bulge != 0 {
				hasBulge = true
			}
		}
		if hasBulge {
			flag |= 16
		}
		if v.Closed {
			flag |= 512
		}
		o.d.BS(flag)
		o.d.BL(len(v.Vertices))
		if hasBulge {
			o.d.BL(len(v.Vertices))
		}
		for i, vx := range v.Vertices {
			if i == 0 {
				o.d.RD2(vx.P.X, vx.P.Y)
			} else {
				p := v.Vertices[i-1].P
				o.d.DD(vx.P.X, p.X)
				o.d.DD(vx.P.Y, p.Y)
			}
		}
		if hasBulge {
			for _, vx := range v.Vertices {
				o.d.BD(vx.Bulge)
			}
		}
		w.put(o)
	case *drawing.Spline:
		o := newEntity(tSpline, h, w.common(&v.Style, prev, next))
		o.d.BL(1) // scenario: control points
		o.d.BL(v.Degree)
		o.d.B(false) // rational
		o.d.B(v.Closed)
		o.d.B(false) // periodic
		o.d.BD(1e-10)
		o.d.BD(1e-10)
		o.d.BL(len(v.Knots))
		o.d.BL(len(v.ControlPoints))
		o.d.B(false) // weighted
		for _, k := range v.Knots {
			o.d.BD(k)
		}
		for _, p := range v.ControlPoints {
			o.d.BD3(p.X, p.Y, 0)
		}
		w.put(o)
	case *drawing.Text:
		o := newEntity(tText, h, w.common(&v.Style, prev, next))
		ws := v.WidthScale
		if ws == 0 {
			ws = 1
		}
		rot := normRad(rad(v.Rotation))
		obl := rad(v.Oblique)
		var df byte = 0xFF
		if v.HAlign != 0 || v.VAlign != 0 {
			df &^= 0x02 | 0x40
			if v.VAlign != 0 {
				df &^= 0x80
			}
		}
		if obl != 0 {
			df &^= 0x04
		}
		if rot != 0 {
			df &^= 0x08
		}
		if ws != 1 {
			df &^= 0x10
		}
		o.d.RC(df)
		o.d.RD2(v.Insert.X, v.Insert.Y)
		if df&0x02 == 0 {
			o.d.DD(v.Align.X, v.Insert.X)
			o.d.DD(v.Align.Y, v.Insert.Y)
		}
		o.d.BEDefault()
		o.d.BT(0)
		if df&0x04 == 0 {
			o.d.RD(obl)
		}
		if df&0x08 == 0 {
			o.d.RD(rot)
		}
		o.d.RD(v.Height)
		if df&0x10 == 0 {
			o.d.RD(ws)
		}
		o.d.TV(v.Value)
		if df&0x40 == 0 {
			o.d.BS(int(v.HAlign))
		}
		if df&0x80 == 0 {
			o.d.BS(int(v.VAlign))
		}
		style := w.styles[v.TextStyle]
		if style == 0 {
			style = hStyleStandard
		}
		o.h.H(hHardPointer, style)
		w.put(o)
	case *drawing.Hatch:
		o := newEntity(tHatch, h, w.common(&v.Style, prev, next))
		o.d.BD(0)
		o.d.BD3(0, 0, 1)
		o.d.TV("SOLID")
		o.d.B(true)  // solid fill
		o.d.B(false) // associative
		o.d.BL(len(v.Loops))
		for i, loop := range v.Loops {
			flag := 2
			if i == 0 {
				flag |= 1
			}
			o.d.BL(flag)
			hasBulge := false
			for _, vx := range loop {
				if vx.Bulge != 0 {
					hasBulge = true
				}
			}
			o.d.B(hasBulge)
			o.d.B(true) // closed
			o.d.BL(len(loop))
			for _, vx := range loop {
				o.d.RD2(vx.P.X, vx.P.Y)
				if hasBulge {
					o.d.BD(vx.Bulge)
				}
			}
			o.d.BL(0) // boundary handles
		}
		o.d.BS(0) // style normal
		o.d.BS(1) // predefined
		o.d.BL(0) // seeds
		w.put(o)
	default:
		return fmt.Errorf("%w: entity type %T", ErrUnsupported, e)
	}
	return nil
}

func normRad(a float64) float64 {
	a = math.Mod(a, 2*math.Pi)
	if a < 0 {
		a += 2 * math.Pi
	}
	return a
}
