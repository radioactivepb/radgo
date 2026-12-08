package dxf

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"

	"git.radon.win/radon/radlib-go/cad/drawing"
)

// Version is a DXF file version, named by its $ACADVER value.
type Version string

// File versions that [Write] can produce.
const (
	R2000 Version = "AC1015"
	R2004 Version = "AC1018"
	R2007 Version = "AC1021"
	R2010 Version = "AC1024"
	R2013 Version = "AC1027"
	R2018 Version = "AC1032"
)

// DefaultVersion is the version [Write] produces when Options.Version is
// empty.
const DefaultVersion = R2013

// Errors returned by this package.
var (
	// ErrUnsupported is returned for a version, entity type or file
	// form this package cannot handle.
	ErrUnsupported = errors.New("dxf: unsupported")
	// ErrInvalid is returned for a drawing that cannot be written, such
	// as one with a NaN or infinite coordinate.
	ErrInvalid = errors.New("dxf: invalid drawing")
)

// ParseVersion returns the version named by a release name such as
// "R2000" or "2013", or by an $ACADVER value such as "AC1015". Case is
// ignored. It returns an error wrapping ErrUnsupported for other names.
func ParseVersion(name string) (Version, error) {
	n := strings.ToUpper(strings.TrimSpace(name))
	for _, v := range []struct {
		r string
		v Version
	}{{"R2000", R2000}, {"R2004", R2004}, {"R2007", R2007}, {"R2010", R2010}, {"R2013", R2013}, {"R2018", R2018}} {
		if n == v.r || n == v.r[1:] || n == string(v.v) {
			return v.v, nil
		}
	}
	return "", fmt.Errorf("%w: version %q", ErrUnsupported, name)
}

// Options are options for [Write]. The zero value and nil are the
// defaults.
type Options struct {
	// Version is the file version. Empty means DefaultVersion.
	Version Version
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

// Write writes d to out as an ASCII DXF file. The file has the header
// variables, tables (layers, linetypes, text styles, block records),
// model and paper space blocks and the objects (root dictionary, layouts,
// plot style placeholder) that AutoCAD needs to open it without a
// recovery prompt; every handle is unique and every owner reference
// resolves.
//
// Write does not modify d. Strings are written as UTF-8 for R2007 and
// later, and with \U+XXXX escapes for non-ASCII characters before that.
// Control characters in strings become spaces.
//
// It returns an error wrapping ErrUnsupported for an unknown version or
// an Entity type not defined in cad/drawing, ErrInvalid for a non-finite
// number, or the error from out.
func Write(out io.Writer, d *drawing.Drawing, opt *Options) error {
	ver := DefaultVersion
	if opt != nil && opt.Version != "" {
		ver = opt.Version
	}
	if _, err := ParseVersion(string(ver)); err != nil {
		return err
	}
	if err := check(d); err != nil {
		return err
	}
	w := &writer{w: bufio.NewWriterSize(out, 1<<16), ver: string(ver), d: d, handle: 0x20}
	// Pre-assign fixed handles for cross references.
	w.msBlockRecord = w.next()
	w.psBlockRecord = w.next()
	w.rootDict = w.next()
	w.layoutDict = w.next()
	w.modelLayout = w.next()
	w.paperLayout = w.next()
	w.plotStyleDict = w.next()
	w.plotStyleNorm = w.next()

	w.header()
	w.classes()
	w.tables()
	w.blocks()
	w.entities()
	w.objects()
	w.pair(0, "EOF")
	if w.err != nil {
		return w.err
	}
	return w.w.Flush()
}

// check rejects non-finite numbers and entity types it cannot write.
func check(d *drawing.Drawing) error {
	bad := func(f ...float64) bool {
		for _, x := range f {
			if math.IsNaN(x) || math.IsInf(x, 0) {
				return true
			}
		}
		return false
	}
	pts := func(ps ...drawing.Point) bool {
		for _, p := range ps {
			if bad(p.X, p.Y) {
				return true
			}
		}
		return false
	}
	verts := func(vs []drawing.Vertex) bool {
		for _, v := range vs {
			if bad(v.P.X, v.P.Y, v.Bulge) {
				return true
			}
		}
		return false
	}
	if pts(d.Min, d.Max) {
		return fmt.Errorf("%w: non-finite extents", ErrInvalid)
	}
	for i, e := range d.Entities {
		var nf bool
		switch v := e.(type) {
		case *drawing.Line:
			nf = pts(v.P1, v.P2)
		case *drawing.Circle:
			nf = pts(v.Center) || bad(v.Radius)
		case *drawing.Arc:
			nf = pts(v.Center) || bad(v.Radius, v.StartAngle, v.EndAngle)
		case *drawing.Polyline:
			nf = verts(v.Vertices)
		case *drawing.Ellipse:
			nf = pts(v.Center, v.MajorAxis) || bad(v.Ratio, v.StartParam, v.EndParam)
		case *drawing.Spline:
			nf = pts(v.ControlPoints...) || bad(v.Knots...)
		case *drawing.Text:
			nf = pts(v.Insert, v.Align) || bad(v.Height, v.Rotation, v.WidthScale, v.Oblique)
		case *drawing.Hatch:
			for _, l := range v.Loops {
				nf = nf || verts(l)
			}
		case nil:
			return fmt.Errorf("%w: entity %d is nil", ErrInvalid, i)
		default:
			return fmt.Errorf("%w: entity type %T", ErrUnsupported, e)
		}
		if nf || bad(e.EntityStyle().LineWidth) {
			return fmt.Errorf("%w: entity %d has a non-finite number", ErrInvalid, i)
		}
	}
	return nil
}

type writer struct {
	w      *bufio.Writer
	ver    string
	handle uint64
	err    error
	d      *drawing.Drawing

	msBlockRecord string
	psBlockRecord string
	layoutDict    string
	modelLayout   string
	paperLayout   string
	rootDict      string
	plotStyleDict string
	plotStyleNorm string
}

func (w *writer) next() string {
	w.handle++
	return strings.ToUpper(strconv.FormatUint(w.handle, 16))
}

func (w *writer) unicode() bool { return w.ver >= "AC1021" }

func (w *writer) pair(code int, v any) {
	if w.err != nil {
		return
	}
	var s string
	switch x := v.(type) {
	case string:
		s = x
	case int:
		s = strconv.Itoa(x)
	case float64:
		s = fmtFloat(x)
	default:
		s = fmt.Sprint(x)
	}
	_, w.err = fmt.Fprintf(w.w, "%3d\n%s\n", code, s)
}

func fmtFloat(f float64) string {
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if len(s) > 18 {
		s = strconv.FormatFloat(f, 'f', 10, 64)
		s = strings.TrimRight(s, "0")
	}
	if !strings.ContainsAny(s, ".e") {
		s += ".0"
	}
	if strings.HasSuffix(s, ".") {
		s += "0"
	}
	return s
}

// text encodes a string for the target version: UTF-8 for R2007+, and \U+XXXX
// escapes for non-ASCII characters in older versions.
func (w *writer) text(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r < 32 {
			return ' '
		}
		return r
	}, s)
	if w.unicode() {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if r < 128 {
			b.WriteRune(r)
		} else {
			fmt.Fprintf(&b, "\\U+%04X", r)
		}
	}
	return b.String()
}

func (w *writer) point(code int, p drawing.Point) {
	w.pair(code, p.X)
	w.pair(code+10, p.Y)
	w.pair(code+20, 0.0)
}

// ---------- HEADER ----------

func (w *writer) header() {
	d := w.d
	w.pair(0, "SECTION")
	w.pair(2, "HEADER")
	w.pair(9, "$ACADVER")
	w.pair(1, w.ver)
	w.pair(9, "$ACADMAINTVER")
	w.pair(70, 0)
	w.pair(9, "$DWGCODEPAGE")
	w.pair(3, "ANSI_1252")
	w.pair(9, "$INSBASE")
	w.point(10, drawing.Point{})
	w.pair(9, "$EXTMIN")
	w.point(10, d.Min)
	w.pair(9, "$EXTMAX")
	w.point(10, d.Max)
	w.pair(9, "$LIMMIN")
	w.pair(10, d.Min.X)
	w.pair(20, d.Min.Y)
	w.pair(9, "$LIMMAX")
	w.pair(10, d.Max.X)
	w.pair(20, d.Max.Y)
	w.pair(9, "$LTSCALE")
	w.pair(40, 1.0)
	w.pair(9, "$CELTSCALE")
	w.pair(40, 1.0)
	w.pair(9, "$PSLTSCALE")
	w.pair(70, 0)
	w.pair(9, "$LWDISPLAY")
	w.pair(290, 1)
	w.pair(9, "$TEXTSTYLE")
	w.pair(7, "Standard")
	w.pair(9, "$CLAYER")
	w.pair(8, "0")
	insunits, measurement := 4, 1
	switch d.Units {
	case drawing.Inches:
		insunits, measurement = 1, 0
	case drawing.Points:
		insunits, measurement = 0, 0 // unitless: DXF has no point unit
	}
	w.pair(9, "$INSUNITS")
	w.pair(70, insunits)
	w.pair(9, "$MEASUREMENT")
	w.pair(70, measurement)
	w.pair(9, "$HANDSEED")
	w.pair(5, "FFFFFF") // must exceed every handle used in the file
	w.pair(0, "ENDSEC")
}

func (w *writer) classes() {
	w.pair(0, "SECTION")
	w.pair(2, "CLASSES")
	w.pair(0, "ENDSEC")
}

// ---------- TABLES ----------

func (w *writer) tableStart(name string, count int) string {
	h := w.next()
	w.pair(0, "TABLE")
	w.pair(2, name)
	w.pair(5, h)
	w.pair(330, "0")
	w.pair(100, "AcDbSymbolTable")
	w.pair(70, count)
	return h
}

func (w *writer) recordStart(kind, owner, subclass string) {
	w.pair(0, kind)
	w.pair(5, w.next())
	w.pair(330, owner)
	w.pair(100, "AcDbSymbolTableRecord")
	w.pair(100, subclass)
}

func (w *writer) tables() {
	d := w.d
	w.pair(0, "SECTION")
	w.pair(2, "TABLES")

	// VPORT: zoom to extents
	h := w.tableStart("VPORT", 1)
	w.recordStart("VPORT", h, "AcDbViewportTableRecord")
	w.pair(2, "*Active")
	w.pair(70, 0)
	w.pair(10, 0.0)
	w.pair(20, 0.0)
	w.pair(11, 1.0)
	w.pair(21, 1.0)
	ctr := d.Min.Lerp(d.Max, 0.5)
	w.pair(12, ctr.X)
	w.pair(22, ctr.Y)
	w.pair(13, 0.0)
	w.pair(23, 0.0)
	w.pair(14, 10.0)
	w.pair(24, 10.0)
	w.pair(15, 10.0)
	w.pair(25, 10.0)
	w.pair(16, 0.0)
	w.pair(26, 0.0)
	w.pair(36, 1.0)
	w.pair(17, 0.0)
	w.pair(27, 0.0)
	w.pair(37, 0.0)
	wd, ht := d.Max.X-d.Min.X, d.Max.Y-d.Min.Y
	aspect := 1.5
	viewH := math.Max(ht, wd/aspect) * 1.05
	if viewH <= 0 {
		viewH = 100
	}
	w.pair(40, viewH)
	w.pair(41, aspect)
	w.pair(42, 50.0)
	w.pair(43, 0.0)
	w.pair(44, 0.0)
	w.pair(50, 0.0)
	w.pair(51, 0.0)
	w.pair(71, 0)
	w.pair(72, 1000)
	w.pair(73, 1)
	w.pair(74, 3)
	w.pair(75, 0)
	w.pair(76, 0)
	w.pair(77, 0)
	w.pair(78, 0)
	w.pair(0, "ENDTAB")

	// LTYPE
	h = w.tableStart("LTYPE", 3+len(d.Linetypes))
	for _, n := range []string{"ByBlock", "ByLayer", "Continuous"} {
		w.recordStart("LTYPE", h, "AcDbLinetypeTableRecord")
		w.pair(2, n)
		w.pair(70, 0)
		w.pair(3, map[string]string{"Continuous": "Solid line"}[n])
		w.pair(72, 65)
		w.pair(73, 0)
		w.pair(40, 0.0)
	}
	for _, lt := range d.Linetypes {
		w.recordStart("LTYPE", h, "AcDbLinetypeTableRecord")
		w.pair(2, w.text(lt.Name))
		w.pair(70, 0)
		w.pair(3, w.text(lt.Description))
		w.pair(72, 65)
		w.pair(73, len(lt.Pattern))
		total := 0.0
		for _, v := range lt.Pattern {
			total += math.Abs(v)
		}
		w.pair(40, total)
		for _, v := range lt.Pattern {
			w.pair(49, v)
			w.pair(74, 0)
		}
	}
	w.pair(0, "ENDTAB")

	// LAYER
	layers := d.Layers
	has0 := false
	for _, l := range layers {
		if l.Name == "0" {
			has0 = true
		}
	}
	if !has0 {
		layers = append([]drawing.Layer{{Name: "0", Color: drawing.Color{R: 255, G: 255, B: 255}}}, layers...)
	}
	h = w.tableStart("LAYER", len(layers))
	for _, l := range layers {
		w.recordStart("LAYER", h, "AcDbLayerTableRecord")
		w.pair(2, w.text(l.Name))
		w.pair(70, 0)
		w.pair(62, drawing.NearestACI(l.Color))
		w.pair(6, "Continuous")
		w.pair(370, -3)
		w.pair(390, w.plotStyleNorm)
	}
	w.pair(0, "ENDTAB")

	// STYLE
	styles := append([]drawing.TextStyle{{Name: "Standard", FontFile: "arial.ttf"}}, d.TextStyles...)
	h = w.tableStart("STYLE", len(styles))
	for _, s := range styles {
		w.recordStart("STYLE", h, "AcDbTextStyleTableRecord")
		w.pair(2, w.text(s.Name))
		w.pair(70, 0)
		w.pair(40, 0.0)
		w.pair(41, 1.0)
		w.pair(50, 0.0)
		w.pair(71, 0)
		w.pair(42, 2.5)
		w.pair(3, w.text(s.FontFile))
		w.pair(4, "")
		if strings.HasSuffix(strings.ToLower(s.FontFile), ".ttf") {
			// Font family + style flags so AutoCAD picks the right TrueType face.
			w.pair(1001, "ACAD")
			fam := strings.TrimSuffix(s.FontFile, ".ttf")
			if s.Family != "" {
				fam = s.Family
			}
			w.pair(1000, w.text(fam))
			flags := 34
			if s.Bold {
				flags |= 0x2000000
			}
			if s.Italic {
				flags |= 0x1000000
			}
			w.pair(1071, flags)
		}
	}
	w.pair(0, "ENDTAB")

	w.tableStart("VIEW", 0)
	w.pair(0, "ENDTAB")
	w.tableStart("UCS", 0)
	w.pair(0, "ENDTAB")

	h = w.tableStart("APPID", 1)
	w.recordStart("APPID", h, "AcDbRegAppTableRecord")
	w.pair(2, "ACAD")
	w.pair(70, 0)
	w.pair(0, "ENDTAB")

	// DIMSTYLE
	h = w.next()
	w.pair(0, "TABLE")
	w.pair(2, "DIMSTYLE")
	w.pair(5, h)
	w.pair(330, "0")
	w.pair(100, "AcDbSymbolTable")
	w.pair(70, 1)
	w.pair(100, "AcDbDimStyleTable")
	w.pair(0, "DIMSTYLE")
	w.pair(105, w.next())
	w.pair(330, h)
	w.pair(100, "AcDbSymbolTableRecord")
	w.pair(100, "AcDbDimStyleTableRecord")
	w.pair(2, "Standard")
	w.pair(70, 0)
	w.pair(0, "ENDTAB")

	// BLOCK_RECORD
	h = w.tableStart("BLOCK_RECORD", 2)
	for _, br := range []struct{ h, name, layout string }{
		{w.msBlockRecord, "*Model_Space", w.modelLayout},
		{w.psBlockRecord, "*Paper_Space", w.paperLayout},
	} {
		w.pair(0, "BLOCK_RECORD")
		w.pair(5, br.h)
		w.pair(330, h)
		w.pair(100, "AcDbSymbolTableRecord")
		w.pair(100, "AcDbBlockTableRecord")
		w.pair(2, br.name)
		w.pair(340, br.layout)
		w.pair(70, 0)
		w.pair(280, 1)
		w.pair(281, 0)
	}
	w.pair(0, "ENDTAB")
	w.pair(0, "ENDSEC")
}

// ---------- BLOCKS ----------

func (w *writer) blocks() {
	w.pair(0, "SECTION")
	w.pair(2, "BLOCKS")
	for _, b := range []struct{ owner, name string }{{w.msBlockRecord, "*Model_Space"}, {w.psBlockRecord, "*Paper_Space"}} {
		w.pair(0, "BLOCK")
		w.pair(5, w.next())
		w.pair(330, b.owner)
		w.pair(100, "AcDbEntity")
		w.pair(8, "0")
		w.pair(100, "AcDbBlockBegin")
		w.pair(2, b.name)
		w.pair(70, 0)
		w.point(10, drawing.Point{})
		w.pair(3, b.name)
		w.pair(1, "")
		w.pair(0, "ENDBLK")
		w.pair(5, w.next())
		w.pair(330, b.owner)
		w.pair(100, "AcDbEntity")
		w.pair(8, "0")
		w.pair(100, "AcDbBlockEnd")
	}
	w.pair(0, "ENDSEC")
}

// ---------- ENTITIES ----------

func (w *writer) entityStart(kind string, st *drawing.Style) {
	w.pair(0, kind)
	w.pair(5, w.next())
	w.pair(330, w.msBlockRecord)
	w.pair(100, "AcDbEntity")
	layer := st.Layer
	if layer == "" {
		layer = "0"
	}
	w.pair(8, w.text(layer))
	if st.Linetype != "" {
		w.pair(6, w.text(st.Linetype))
	}
	aci := st.ACI
	switch {
	case aci == drawing.ACIByBlock:
		aci = 0
	case aci <= 0 || aci > 256:
		aci = drawing.NearestACI(st.Color)
	}
	w.pair(62, aci)
	if st.TrueColor && w.ver >= "AC1018" && aci != 7 {
		w.pair(420, int(st.Color.R)<<16|int(st.Color.G)<<8|int(st.Color.B))
	}
	w.pair(370, lineweight(st))
}

func (w *writer) entities() {
	w.pair(0, "SECTION")
	w.pair(2, "ENTITIES")
	for _, e := range w.d.Entities {
		switch v := e.(type) {
		case *drawing.Line:
			w.entityStart("LINE", &v.Style)
			w.pair(100, "AcDbLine")
			w.point(10, v.P1)
			w.point(11, v.P2)
		case *drawing.Circle:
			w.entityStart("CIRCLE", &v.Style)
			w.pair(100, "AcDbCircle")
			w.point(10, v.Center)
			w.pair(40, v.Radius)
		case *drawing.Arc:
			w.entityStart("ARC", &v.Style)
			w.pair(100, "AcDbCircle")
			w.point(10, v.Center)
			w.pair(40, v.Radius)
			w.pair(100, "AcDbArc")
			w.pair(50, normDeg(v.StartAngle))
			w.pair(51, normDeg(v.EndAngle))
		case *drawing.Polyline:
			w.entityStart("LWPOLYLINE", &v.Style)
			w.pair(100, "AcDbPolyline")
			w.pair(90, len(v.Vertices))
			flags := 128
			if v.Closed {
				flags |= 1
			}
			w.pair(70, flags)
			w.pair(43, 0.0)
			for _, vx := range v.Vertices {
				w.pair(10, vx.P.X)
				w.pair(20, vx.P.Y)
				if vx.Bulge != 0 {
					w.pair(42, vx.Bulge)
				}
			}
		case *drawing.Ellipse:
			w.entityStart("ELLIPSE", &v.Style)
			w.pair(100, "AcDbEllipse")
			w.point(10, v.Center)
			w.point(11, v.MajorAxis)
			w.pair(40, v.Ratio)
			w.pair(41, v.StartParam)
			w.pair(42, v.EndParam)
		case *drawing.Spline:
			w.entityStart("SPLINE", &v.Style)
			w.pair(100, "AcDbSpline")
			w.pair(210, 0.0)
			w.pair(220, 0.0)
			w.pair(230, 1.0)
			flags := 8
			if v.Closed {
				flags |= 1
			}
			w.pair(70, flags)
			w.pair(71, v.Degree)
			w.pair(72, len(v.Knots))
			w.pair(73, len(v.ControlPoints))
			w.pair(74, 0)
			w.pair(42, 1e-10)
			w.pair(43, 1e-10)
			for _, k := range v.Knots {
				w.pair(40, k)
			}
			for _, p := range v.ControlPoints {
				w.point(10, p)
			}
		case *drawing.Text:
			w.entityStart("TEXT", &v.Style)
			w.pair(100, "AcDbText")
			w.point(10, v.Insert)
			w.pair(40, v.Height)
			w.pair(1, w.text(v.Value))
			if v.Rotation != 0 {
				w.pair(50, normDeg(v.Rotation))
			}
			if v.WidthScale != 0 && v.WidthScale != 1 {
				w.pair(41, v.WidthScale)
			}
			if v.Oblique != 0 {
				w.pair(51, normDeg(v.Oblique))
			}
			style := v.TextStyle
			if style == "" {
				style = "Standard"
			}
			w.pair(7, w.text(style))
			if v.HAlign != drawing.AlignLeft {
				w.pair(72, int(v.HAlign))
				w.point(11, v.Align)
			}
			w.pair(100, "AcDbText")
			if v.VAlign != 0 {
				w.pair(73, int(v.VAlign))
			}
		case *drawing.Hatch:
			w.entityStart("HATCH", &v.Style)
			w.pair(100, "AcDbHatch")
			w.point(10, drawing.Point{})
			w.pair(210, 0.0)
			w.pair(220, 0.0)
			w.pair(230, 1.0)
			w.pair(2, "SOLID")
			w.pair(70, 1)
			w.pair(71, 0)
			w.pair(91, len(v.Loops))
			for i, loop := range v.Loops {
				flag := 2 // polyline
				if i == 0 {
					flag |= 1 // external
				}
				w.pair(92, flag)
				hasBulge := 0
				for _, vx := range loop {
					if vx.Bulge != 0 {
						hasBulge = 1
						break
					}
				}
				w.pair(72, hasBulge)
				w.pair(73, 1)
				w.pair(93, len(loop))
				for _, vx := range loop {
					w.pair(10, vx.P.X)
					w.pair(20, vx.P.Y)
					if hasBulge == 1 {
						w.pair(42, vx.Bulge)
					}
				}
				w.pair(97, 0)
			}
			w.pair(75, 0)
			w.pair(76, 1)
			w.pair(98, 0)
		}
	}
	w.pair(0, "ENDSEC")
}

// lineweight returns the group 370 value for st.
func lineweight(st *drawing.Style) int {
	switch {
	case st.Lineweight == 0 && st.Hairline:
		return 0
	case st.Lineweight == 0 || st.Lineweight < -3:
		return -3
	}
	return st.Lineweight
}

func normDeg(a float64) float64 {
	a = math.Mod(a, 360)
	if a < 0 {
		a += 360
	}
	return a
}

// ---------- OBJECTS ----------

func (w *writer) objects() {
	w.pair(0, "SECTION")
	w.pair(2, "OBJECTS")
	group := w.next()
	mline := w.next()
	mlineStd := w.next()

	w.pair(0, "DICTIONARY")
	w.pair(5, w.rootDict)
	w.pair(330, "0")
	w.pair(100, "AcDbDictionary")
	w.pair(281, 1)
	w.pair(3, "ACAD_GROUP")
	w.pair(350, group)
	w.pair(3, "ACAD_LAYOUT")
	w.pair(350, w.layoutDict)
	w.pair(3, "ACAD_MLINESTYLE")
	w.pair(350, mline)
	w.pair(3, "ACAD_PLOTSTYLENAME")
	w.pair(350, w.plotStyleDict)

	dict := func(h string, entries ...string) {
		w.pair(0, "DICTIONARY")
		w.pair(5, h)
		w.pair(330, w.rootDict)
		w.pair(100, "AcDbDictionary")
		w.pair(281, 1)
		for i := 0; i+1 < len(entries); i += 2 {
			w.pair(3, entries[i])
			w.pair(350, entries[i+1])
		}
	}
	dict(group)
	dict(w.layoutDict, "Model", w.modelLayout, "Layout1", w.paperLayout)
	dict(mline, "Standard", mlineStd)

	w.pair(0, "ACDBDICTIONARYWDFLT")
	w.pair(5, w.plotStyleDict)
	w.pair(330, w.rootDict)
	w.pair(100, "AcDbDictionary")
	w.pair(281, 1)
	w.pair(3, "Normal")
	w.pair(350, w.plotStyleNorm)
	w.pair(100, "AcDbDictionaryWithDefault")
	w.pair(340, w.plotStyleNorm)

	w.pair(0, "ACDBPLACEHOLDER")
	w.pair(5, w.plotStyleNorm)
	w.pair(330, w.plotStyleDict)

	// MLINESTYLE Standard
	w.pair(0, "MLINESTYLE")
	w.pair(5, mlineStd)
	w.pair(330, mline)
	w.pair(100, "AcDbMlineStyle")
	w.pair(2, "Standard")
	w.pair(70, 0)
	w.pair(3, "")
	w.pair(62, 256)
	w.pair(51, 90.0)
	w.pair(52, 90.0)
	w.pair(71, 2)
	w.pair(49, 0.5)
	w.pair(62, 256)
	w.pair(6, "BYLAYER")
	w.pair(49, -0.5)
	w.pair(62, 256)
	w.pair(6, "BYLAYER")

	d := w.d
	for _, l := range []struct {
		h, name, br string
		flag, tab   int
	}{
		{w.modelLayout, "Model", w.msBlockRecord, 1024, 0},
		{w.paperLayout, "Layout1", w.psBlockRecord, 0, 1},
	} {
		w.pair(0, "LAYOUT")
		w.pair(5, l.h)
		w.pair(330, w.layoutDict)
		w.pair(100, "AcDbPlotSettings")
		w.pair(1, "")
		w.pair(4, "")
		w.pair(6, "")
		for _, c := range []int{40, 41, 42, 43, 44, 45, 46, 47, 48, 49, 140, 141} {
			w.pair(c, 0.0)
		}
		w.pair(142, 1.0)
		w.pair(143, 1.0)
		w.pair(70, l.flag)
		w.pair(72, 1)
		w.pair(73, 0)
		w.pair(74, 5)
		w.pair(7, "")
		w.pair(75, 16)
		w.pair(76, 0)
		w.pair(77, 2)
		w.pair(78, 300)
		w.pair(147, 1.0)
		w.pair(148, 0.0)
		w.pair(149, 0.0)
		w.pair(100, "AcDbLayout")
		w.pair(1, l.name)
		w.pair(70, 1)
		w.pair(71, l.tab)
		w.pair(10, 0.0)
		w.pair(20, 0.0)
		w.pair(11, 420.0)
		w.pair(21, 297.0)
		w.point(12, drawing.Point{})
		w.point(14, d.Min)
		w.point(15, d.Max)
		w.pair(146, 0.0)
		w.point(13, drawing.Point{})
		w.pair(16, 1.0)
		w.pair(26, 0.0)
		w.pair(36, 0.0)
		w.pair(17, 0.0)
		w.pair(27, 1.0)
		w.pair(37, 0.0)
		w.pair(76, 1)
		w.pair(330, l.br)
	}
	w.pair(0, "ENDSEC")
}
