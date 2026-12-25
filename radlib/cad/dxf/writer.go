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
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/internal/arcsweep"
	isheet "git.radon.win/radon/radgo/radlib/cad/internal/sheet"
	"git.radon.win/radon/radgo/radlib/internal/errs"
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

// DefaultVersion is the version [Write] produces when
// WriteOptions.Version is empty.
const DefaultVersion = R2013

// Errors returned by this package.
var (
	// ErrUnsupported is returned for a version, entity type or file
	// form this package cannot handle.
	ErrUnsupported = errs.Unsupported("dxf: unsupported")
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

// WriteOptions are options for [Write] and [WriteFile]. The zero value
// and nil are the defaults. They pair with [ReadOptions] for [Read].
type WriteOptions struct {
	// Version is the file version. Empty means DefaultVersion.
	Version Version
	// TextHeight is the height, in drawing units, written for TEXT whose
	// Height is 0 (the text style's height, which [drawing.TextStyle]
	// does not record). Zero means AutoCAD's default $TEXTSIZE for the
	// drawing's units: 2.5 mm, 0.2 in, or 2.5 mm in points. Negative or
	// non-finite values are ErrInvalid.
	TextHeight float64
}

// Options is the old name of [WriteOptions].
//
// Deprecated: use WriteOptions instead.
type Options = WriteOptions

// textHeight returns the height Write gives TEXT of height 0 (see
// WriteOptions.TextHeight).
func textHeight(u drawing.Units, opt float64) float64 {
	if opt > 0 {
		return opt
	}
	switch u {
	case drawing.Inches:
		return 0.2
	case drawing.Points:
		return 2.5 * 72 / 25.4
	}
	return 2.5
}

// WriteFile writes d to a new file at path, as [Write] does.
//
// The drawing is checked before the file is created, so an invalid
// drawing leaves an existing file alone; a file left incomplete by a
// failed write is removed.
func WriteFile(path string, d *drawing.Drawing, opt *WriteOptions) error {
	w, err := newWriter(io.Discard, d, opt)
	if err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	w.w = bufio.NewWriterSize(f, 1<<16)
	if err := w.run(); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(path)
		return err
	}
	return nil
}

// Write writes d to out as an ASCII DXF file. The file has the header
// variables, tables (layers, linetypes, text styles, block records),
// model and paper space blocks and the objects (root dictionary, layouts,
// plot style placeholder) that AutoCAD needs to open it without a
// recovery prompt; every handle is unique and every owner reference
// resolves.
//
// Write does not modify d. Strings are written as UTF-8 for R2007 and
// later, and with \U+XXXX escapes for non-ASCII characters before that
// (a surrogate pair for a character beyond U+FFFF). Control characters in
// strings become spaces, and a TEXT value is cut at 255 characters. A ^ is
// written as "^ ", because DXF reads a ^ as the start of a control character.
//
// The file is valid for every drawing Write accepts: names of layers,
// linetypes and styles lose the characters DXF forbids (they become
// underscores), duplicates (names compare without regard to case) and
// empty names are dropped, and a layer an entity uses that the drawing does
// not list is added. An entity that names a linetype or text style the
// drawing does not list is written with the ByLayer linetype or the
// Standard style, and a layer that does so is Continuous. Lineweights
// become the nearest standard weight, and a polyline's Style.LineWidth is
// its constant width. Layers "0" and DEFPOINTS follow the
// rules in [drawing.Layer]: set ACI to colour layer "0". A layer's true
// colour is written for R2004 and later, whatever its index. An
// arc whose angles differ by 360 degrees or more either way, or that is
// a full turn to within a rounding step of the written angles, is
// written as a circle, and an
// ellipse with a ratio over 1 with its axes swapped. Entities that have
// no valid form are left out: polylines with fewer than two vertices,
// hatches with no loop of three vertices, circles and arcs without a
// positive radius or a sweep, ellipses with no axis, ratio or sweep,
// splines whose degree, point count or knots do not fit, and text with
// no characters or a negative height. TEXT with height 0 (the text
// style's height; [Read] gives it the style's fixed height where the
// file has one) is written at [WriteOptions.TextHeight], since the styles
// Write emits have no fixed height.
//
// It returns an error wrapping ErrUnsupported for an unknown version or
// an Entity type not defined in cad/drawing, ErrInvalid for a non-finite
// number, a polyline with a negative width or a sheet whose sizes are out of range (see [drawing.Layout]),
// or the error from out.
func Write(out io.Writer, d *drawing.Drawing, opt *WriteOptions) error {
	w, err := newWriter(out, d, opt)
	if err != nil {
		return err
	}
	return w.run()
}

// newWriter validates d and prepares the tables; it writes nothing.
func newWriter(out io.Writer, d *drawing.Drawing, opt *WriteOptions) (*writer, error) {
	ver := DefaultVersion
	if opt != nil && opt.Version != "" {
		ver = opt.Version
	}
	ver, err := ParseVersion(string(ver))
	if err != nil {
		return nil, err
	}
	if d == nil {
		return nil, fmt.Errorf("%w: nil drawing", ErrInvalid)
	}
	th := 0.0
	if opt != nil {
		th = opt.TextHeight
	}
	if th < 0 || math.IsNaN(th) || math.IsInf(th, 0) {
		return nil, fmt.Errorf("%w: text height %v", ErrInvalid, th)
	}
	if err := check(d); err != nil {
		return nil, err
	}
	w := &writer{w: bufio.NewWriterSize(out, 1<<16), ver: string(ver), d: d, handle: 0x20, textHeight: textHeight(d.Units, th)}
	w.prepare()
	// Pre-assign fixed handles for cross references.
	w.msBlockRecord = w.next()
	w.sheets[0].br = w.next()
	w.rootDict = w.next()
	w.layoutDict = w.next()
	w.modelLayout = w.next()
	w.sheets[0].layout = w.next()
	w.plotStyleDict = w.next()
	w.plotStyleNorm = w.next()
	for i := 1; i < len(w.sheets); i++ {
		w.sheets[i].br = w.next()
		w.sheets[i].layout = w.next()
	}
	return w, nil
}

func (w *writer) run() error {
	// The fixed part of the file uses fewer than 0x80 handles.
	w.seed = w.handle + 0x80 + w.extra
	w.header()
	w.classes()
	w.tables()
	w.blocks()
	w.entities()
	w.objects()
	w.pair(0, "EOF")
	if w.err == nil && w.handle >= w.seed {
		w.err = errors.New("dxf: internal error: handles exceed $HANDSEED")
	}
	if w.err != nil {
		return w.err
	}
	return w.w.Flush()
}

// check rejects non-finite numbers and entity types it cannot write.
func check(d *drawing.Drawing) error {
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
	for _, lt := range d.Linetypes {
		if bad(lt.Pattern...) {
			return fmt.Errorf("%w: linetype %q has a non-finite element", ErrInvalid, lt.Name)
		}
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
			if v.LineWidth < 0 {
				return fmt.Errorf("%w: entity %d: negative line width", ErrInvalid, i)
			}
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
	if err := isheet.Check(d.Layouts); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return nil
}

type writer struct {
	w   *bufio.Writer
	ver string
	// textHeight is written for TEXT of height 0.
	textHeight float64
	handle     uint64
	err        error
	d          *drawing.Drawing

	layers   []drawing.Layer
	layerIdx map[string]int // upper-case name to index in layers
	ltypes   []drawing.Linetype
	ltypeIdx map[string]string // upper-case name to name
	styles   []drawing.TextStyle
	styleIdx map[string]bool
	names    map[string]string // see name
	extra    uint64            // handles the file needs besides the fixed ones
	seed     uint64            // above every handle the file uses
	lo, hi   drawing.Point     // the extents, lo the smaller

	sheets []sheet // paper space, at least one

	msBlockRecord string
	layoutDict    string
	modelLayout   string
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

// fmtFloat formats a finite number for a group value: plain decimal from
// 1e-5 to 1e15, and the exponent form ("1.5E+300") outside that range, so
// that no value is rounded to zero or runs to hundreds of digits. A
// non-finite number, which Write rejects before this, is written as 0.
func fmtFloat(f float64) string {
	if f == 0 || math.IsNaN(f) || math.IsInf(f, 0) {
		return "0.0"
	}
	if m := math.Abs(f); m < 1e-5 || m > 1e15 {
		return strconv.FormatFloat(f, 'E', -1, 64)
	}
	// Plain decimal, the shortest digits that read back exactly (at most
	// 17 significant), which every reader accepts.
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

// Limits on strings in a DXF file: a TEXT value is at most 255
// characters, and a group value at most 2049 bytes; names are at most 255
// bytes.
const (
	maxTextRunes = 255
	maxValueLen  = 2049
	maxNameLen   = 255
)

// enc encodes s for the target version: UTF-8 for R2007+, and \U+XXXX
// escapes for non-ASCII characters in older versions. Control characters
// become spaces. The result has at most maxRunes characters and maxLen
// bytes, cut between characters (an escape is never cut).
func (w *writer) enc(s string, maxRunes, maxLen int) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n == maxRunes {
			break
		}
		if r < 32 || r == 0x7f {
			r = ' '
		}
		var piece string
		switch {
		case r == '^': // alone it starts a control character
			piece = "^ "
		case r < 128 || w.unicode():
			if r == utf8.RuneError {
				r = '?'
			}
			piece = string(r)
		case r >= 0x10000: // a surrogate pair, as in UTF-16
			r -= 0x10000
			piece = fmt.Sprintf("\\U+%04X\\U+%04X", 0xD800+(r>>10), 0xDC00+(r&0x3FF))
		default:
			piece = fmt.Sprintf("\\U+%04X", r)
		}
		if b.Len()+len(piece) > maxLen {
			break
		}
		b.WriteString(piece)
		n++
	}
	return b.String()
}

// text encodes a string value, such as a TEXT, a description or a font file
// name.
func (w *writer) text(s string) string { return w.enc(s, maxTextRunes, maxValueLen) }

// name encodes a layer, linetype or style name: characters that DXF and
// AutoCAD do not allow in a name (< > / \ " : ; ? * | , = and `) become
// underscores and surrounding spaces are dropped. It returns "" for a name
// with nothing left. It keeps those of long names, which many entities of a
// drawing from a file can share: each costs as long as the name is.
func (w *writer) name(s string) string {
	if len(s) <= maxNameLen {
		return trimName(w.enc(isheet.CleanName(s), maxNameLen, maxNameLen))
	}
	n, ok := w.names[s]
	if !ok {
		if w.names == nil {
			w.names = map[string]string{}
		}
		n = trimName(w.enc(isheet.CleanName(s), maxNameLen, maxNameLen))
		w.names[s] = n
	}
	return n
}

// trimName drops the spaces around an encoded name, but not the one that belongs
// to a ^ at its end.
func trimName(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasSuffix(s, "^") {
		s += " "
	}
	return s
}

// Names that DXF predefines in the linetype table.
func reservedLinetype(upper string) string {
	switch upper {
	case "BYBLOCK":
		return "ByBlock"
	case "BYLAYER":
		return "ByLayer"
	case "CONTINUOUS":
		return "Continuous"
	}
	return ""
}

// prepare builds the tables the file writes: the table entries given in
// the drawing, cleaned up (illegal characters, duplicates, empty names),
// plus an entry for every layer a written entity uses.
func (w *writer) prepare() {
	d := w.d
	w.lo = drawing.Point{X: math.Min(d.Min.X, d.Max.X), Y: math.Min(d.Min.Y, d.Max.Y)}
	w.hi = drawing.Point{X: math.Max(d.Min.X, d.Max.X), Y: math.Max(d.Min.Y, d.Max.Y)}
	w.layerIdx = map[string]int{}
	w.styleIdx = map[string]bool{"STANDARD": true}
	w.ltypeIdx = map[string]string{}
	w.useLayer("0")
	zero := false // an entry for layer "0" was seen
	for _, l := range d.Layers {
		if w.name(l.Name) != "0" {
			w.addLayer(l)
		} else if !zero {
			zero = true
			w.layers[0] = layerZero(l)
		}
	}
	for _, lt := range d.Linetypes {
		n := w.name(lt.Name)
		u := strings.ToUpper(n)
		if n == "" || reservedLinetype(u) != "" || w.ltypeIdx[u] != "" {
			continue
		}
		w.ltypeIdx[u] = n
		if len(lt.Pattern) > 12 { // AutoCAD allows 12 elements
			lt.Pattern = lt.Pattern[:12]
		}
		total := 0.0
		for _, v := range lt.Pattern {
			total += math.Abs(v)
		}
		if total == 0 || math.IsInf(total, 0) {
			lt.Pattern = nil // a pattern with no length is a solid line
		}
		lt.Name = n
		w.ltypes = append(w.ltypes, lt)
	}
	for _, s := range d.TextStyles {
		n := w.name(s.Name)
		u := strings.ToUpper(n)
		if n == "" || w.styleIdx[u] {
			continue
		}
		w.styleIdx[u] = true
		s.Name = n
		w.styles = append(w.styles, s)
	}
	// Each entity uses one handle and each table record one.
	w.extra = uint64(len(d.Entities)) + 2*uint64(len(w.layers)+len(w.ltypes)+len(w.styles))
	for _, e := range d.Entities {
		if !writable(e) {
			continue
		}
		w.useLayer(e.EntityStyle().Layer)
	}
	w.prepareSheets()
}

// layerZero returns layer "0" with the settings of l, an entry of that
// name. Color counts only with ACI or TrueColor, as [drawing.Layer] says:
// it was ignored before those existed. The layer is the current one
// ($CLAYER), which cannot be frozen, so it is turned off instead.
func layerZero(l drawing.Layer) drawing.Layer {
	l.Name = "0"
	if !validACI(l.ACI) && !l.TrueColor {
		l.Color = drawing.Color{R: 255, G: 255, B: 255}
	}
	if l.Frozen {
		l.Frozen, l.Off = false, true
	}
	return l
}

// validACI reports whether a is an index a layer can have.
func validACI(a int) bool { return a >= 1 && a <= 255 }

// useLayer adds a plain white layer unless there is one of that name.
func (w *writer) useLayer(raw string) {
	w.addLayer(drawing.Layer{Name: raw, Color: drawing.Color{R: 255, G: 255, B: 255}})
}

func (w *writer) addLayer(l drawing.Layer) {
	n := w.name(l.Name)
	if n == "" {
		return
	}
	u := strings.ToUpper(n)
	if _, ok := w.layerIdx[u]; ok {
		return
	}
	w.layerIdx[u] = len(w.layers)
	l.Name = n
	w.layers = append(w.layers, l)
	w.extra += 2
}

// layer returns the table name for an entity's layer name.
func (w *writer) layer(raw string) string {
	if i, ok := w.layerIdx[strings.ToUpper(w.name(raw))]; ok {
		return w.layers[i].Name
	}
	return "0"
}

// linetype returns the table name for an entity's linetype and whether
// group 6 is written: a name that is not in the table is written as
// ByLayer (omitted).
func (w *writer) linetype(raw string) (string, bool) {
	u := strings.ToUpper(w.name(raw))
	if r := reservedLinetype(u); r != "" {
		return r, r != "ByLayer"
	}
	n, ok := w.ltypeIdx[u]
	return n, ok
}

// style returns the table name for a TEXT entity's style.
func (w *writer) style(raw string) string {
	n := w.name(raw)
	u := strings.ToUpper(n)
	if u == "" || u == "STANDARD" || !w.styleIdx[u] {
		return "Standard"
	}
	return n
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
	w.point(10, w.lo)
	w.pair(9, "$EXTMAX")
	w.point(10, w.hi)
	w.pair(9, "$LIMMIN")
	w.pair(10, w.lo.X)
	w.pair(20, w.lo.Y)
	w.pair(9, "$LIMMAX")
	w.pair(10, w.hi.X)
	w.pair(20, w.hi.Y)
	if l := w.sheets[0].l; l != nil {
		size := drawing.Point{X: l.Width, Y: l.Height}
		w.pair(9, "$PEXTMIN")
		w.point(10, drawing.Point{})
		w.pair(9, "$PEXTMAX")
		w.point(10, size)
		w.pair(9, "$PLIMMIN")
		w.pair(10, 0.0)
		w.pair(20, 0.0)
		w.pair(9, "$PLIMMAX")
		w.pair(10, size.X)
		w.pair(20, size.Y)
	}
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
	w.pair(9, "$CECOLOR")
	w.pair(62, 256)
	w.pair(9, "$CELTYPE")
	w.pair(6, "ByLayer")
	w.pair(9, "$CELWEIGHT")
	w.pair(370, -1)
	w.pair(9, "$TILEMODE")
	w.pair(70, 1)
	w.pair(9, "$LUNITS")
	w.pair(70, 2)
	w.pair(9, "$LUPREC")
	w.pair(70, 4)
	w.pair(9, "$AUNITS")
	w.pair(70, 0)
	w.pair(9, "$AUPREC")
	w.pair(70, 0)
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
	w.pair(5, strings.ToUpper(strconv.FormatUint(w.seed, 16))) // above every handle in the file
	w.pair(0, "ENDSEC")
}

// classes declares the object types in OBJECTS that are classes rather
// than built-in types, as AutoCAD and ezdxf write them: record name, C++
// class name, application, proxy flags 0, instance count (group 91, R2004
// and later; 0 as ezdxf writes it), not a former proxy, not an entity.
func (w *writer) classes() {
	w.pair(0, "SECTION")
	w.pair(2, "CLASSES")
	for _, c := range [][2]string{
		{"ACDBDICTIONARYWDFLT", "AcDbDictionaryWithDefault"},
		{"ACDBPLACEHOLDER", "AcDbPlaceHolder"},
		{"LAYOUT", "AcDbLayout"},
	} {
		w.pair(0, "CLASS")
		w.pair(1, c[0])
		w.pair(2, c[1])
		w.pair(3, "ObjectDBX Classes")
		w.pair(90, 0)
		if w.ver >= string(R2004) {
			w.pair(91, 0)
		}
		w.pair(280, 0)
		w.pair(281, 0)
	}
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
	ctr := drawing.Point{X: w.lo.X/2 + w.hi.X/2, Y: w.lo.Y/2 + w.hi.Y/2} // no overflow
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
	wd, ht := math.Abs(w.hi.X-w.lo.X), math.Abs(w.hi.Y-w.lo.Y)
	aspect := 1.5
	viewH := math.Max(ht, wd/aspect) * 1.05
	switch {
	case math.IsInf(viewH, 0):
		viewH = math.MaxFloat64 / 2
	case !(viewH > 0):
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
	h = w.tableStart("LTYPE", 3+len(w.ltypes))
	for _, n := range []string{"ByBlock", "ByLayer", "Continuous"} {
		w.recordStart("LTYPE", h, "AcDbLinetypeTableRecord")
		w.pair(2, n)
		w.pair(70, 0)
		w.pair(3, map[string]string{"Continuous": "Solid line"}[n])
		w.pair(72, 65)
		w.pair(73, 0)
		w.pair(40, 0.0)
	}
	for _, lt := range w.ltypes {
		w.recordStart("LTYPE", h, "AcDbLinetypeTableRecord")
		w.pair(2, lt.Name)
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
	h = w.tableStart("LAYER", len(w.layers))
	for _, l := range w.layers {
		w.layerRecord(h, &l)
	}
	w.pair(0, "ENDTAB")

	// STYLE
	styles := append([]drawing.TextStyle{{Name: "Standard", FontFile: "arial.ttf"}}, w.styles...)
	h = w.tableStart("STYLE", len(styles))
	for _, s := range styles {
		w.recordStart("STYLE", h, "AcDbTextStyleTableRecord")
		w.pair(2, s.Name)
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
	records := []struct{ h, name, layout string }{{w.msBlockRecord, "*Model_Space", w.modelLayout}}
	for _, s := range w.sheets {
		records = append(records, struct{ h, name, layout string }{s.br, s.block, s.layout})
	}
	h = w.tableStart("BLOCK_RECORD", len(records))
	for _, br := range records {
		w.pair(0, "BLOCK_RECORD")
		w.pair(5, br.h)
		w.pair(330, h)
		w.pair(100, "AcDbSymbolTableRecord")
		w.pair(100, "AcDbBlockTableRecord")
		w.pair(2, br.name)
		w.pair(340, br.layout)
		if w.ver >= string(R2007) {
			// insertion units, explodability, scalability: R2007 and later
			w.pair(70, 0)
			w.pair(280, 1)
			w.pair(281, 0)
		}
	}
	w.pair(0, "ENDTAB")
	w.pair(0, "ENDSEC")
}

// layerRecord writes a LAYER table entry of the table with handle owner.
func (w *writer) layerRecord(owner string, l *drawing.Layer) {
	w.recordStart("LAYER", owner, "AcDbLayerTableRecord")
	w.pair(2, l.Name)
	flags := 0
	if l.Frozen {
		flags |= layerFrozen
	}
	if l.Locked {
		flags |= layerLocked
	}
	w.pair(70, flags)
	aci := l.ACI
	if !validACI(aci) {
		aci = drawing.NearestACI(l.Color)
	}
	if l.Off {
		w.pair(62, -aci)
	} else {
		w.pair(62, aci)
	}
	if l.TrueColor && w.ver >= string(R2004) {
		w.pair(420, int(l.Color.R)<<16|int(l.Color.G)<<8|int(l.Color.B))
	}
	lt, ok := w.linetype(l.Linetype)
	if !ok || lt == "ByBlock" { // ByLayer is not ok either
		lt = "Continuous"
	}
	w.pair(6, lt)
	if l.NoPlot || strings.EqualFold(l.Name, isheet.ViewportLayer) {
		w.pair(290, 0) // AutoCAD refuses the file if ViewportLayer plots
	}
	st := drawing.Style{Lineweight: l.Lineweight, Hairline: l.Hairline}
	if st.Lineweight < 0 {
		st.Lineweight = -3 // default: a layer has no ByLayer or ByBlock
	}
	w.pair(370, lineweight(&st))
	w.pair(390, w.plotStyleNorm)
}

// Bits of a LAYER's group 70.
const (
	layerFrozen = 1
	layerLocked = 4
)

// ---------- BLOCKS ----------

func (w *writer) blocks() {
	w.pair(0, "SECTION")
	w.pair(2, "BLOCKS")
	blocks := []struct {
		owner, name string
		sheet       *sheet
	}{{w.msBlockRecord, "*Model_Space", nil}}
	for i := range w.sheets {
		s := &w.sheets[i]
		blocks = append(blocks, struct {
			owner, name string
			sheet       *sheet
		}{s.br, s.block, s})
	}
	for i, b := range blocks {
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
		if i > 1 { // the first sheet's entities are in ENTITIES
			w.viewports(b.sheet)
		}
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
	w.pair(8, w.layer(st.Layer))
	if lt, ok := w.linetype(st.Linetype); ok {
		w.pair(6, lt)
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
		if !writable(e) {
			continue
		}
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
			kind, a, b := arcAngles(v)
			if kind == arcsweep.Circle {
				// A full turn: an ARC with equal angles is nothing, a
				// CIRCLE is what was meant.
				w.entityStart("CIRCLE", &v.Style)
				w.pair(100, "AcDbCircle")
				w.point(10, v.Center)
				w.pair(40, v.Radius)
				continue
			}
			w.entityStart("ARC", &v.Style)
			w.pair(100, "AcDbCircle")
			w.point(10, v.Center)
			w.pair(40, v.Radius)
			w.pair(100, "AcDbArc")
			w.pair(50, a)
			w.pair(51, b)
		case *drawing.Polyline:
			w.entityStart("LWPOLYLINE", &v.Style)
			w.pair(100, "AcDbPolyline")
			w.pair(90, len(v.Vertices))
			flags := 128
			if v.Closed {
				flags |= 1
			}
			w.pair(70, flags)
			w.pair(43, math.Abs(v.LineWidth)) // not -0
			for _, vx := range v.Vertices {
				w.pair(10, vx.P.X)
				w.pair(20, vx.P.Y)
				if vx.Bulge != 0 {
					w.pair(42, vx.Bulge)
				}
			}
		case *drawing.Ellipse:
			major, ratio, p0, p1 := normEllipse(v)
			w.entityStart("ELLIPSE", &v.Style)
			w.pair(100, "AcDbEllipse")
			w.point(10, v.Center)
			w.point(11, major)
			w.pair(40, ratio)
			w.pair(41, p0)
			w.pair(42, p1)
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
			height := v.Height
			if height == 0 {
				height = w.textHeight
			}
			w.pair(40, height)
			w.pair(1, w.text(v.Value))
			if v.Rotation != 0 {
				w.pair(50, normDeg(v.Rotation))
			}
			if v.WidthScale > 0 && v.WidthScale != 1 {
				w.pair(41, v.WidthScale)
			}
			if v.Oblique != 0 {
				w.pair(51, normDeg(v.Oblique))
			}
			w.pair(7, w.style(v.TextStyle))
			if v.Backwards || v.UpsideDown {
				gen := 0
				if v.Backwards {
					gen |= 2
				}
				if v.UpsideDown {
					gen |= 4
				}
				w.pair(71, gen)
			}
			h, va := int(v.HAlign), int(v.VAlign)
			if h < 0 || h > 5 {
				h = 0
			}
			if va < 0 || va > 3 {
				va = 0
			}
			if h != 0 || va != 0 { // the alignment point goes with either
				w.pair(72, h)
				w.point(11, v.Align)
			}
			w.pair(100, "AcDbText")
			if va != 0 {
				w.pair(73, va)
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
			loops := hatchLoops(v.Loops)
			w.pair(91, len(loops))
			for i, loop := range loops {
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
	w.viewports(&w.sheets[0])
	w.pair(0, "ENDSEC")
}

// writable reports whether e makes a valid entity. The writer leaves out
// the ones that cannot: polylines with fewer than two vertices, hatches
// with no usable loop, circles and arcs with no positive radius, arcs
// that sweep nothing, ellipses and splines that are not well formed, and
// text with no characters or a negative height (height 0 is written at
// WriteOptions.TextHeight).
func writable(e drawing.Entity) bool {
	switch v := e.(type) {
	case *drawing.Line:
		return true
	case *drawing.Circle:
		return v.Radius > 0
	case *drawing.Arc:
		kind, _, _ := arcAngles(v)
		return v.Radius > 0 && kind != arcsweep.Empty
	case *drawing.Polyline:
		return len(v.Vertices) >= 2
	case *drawing.Ellipse:
		_, ratio, p0, p1 := normEllipse(v)
		return ratio > 0 && p0 != p1
	case *drawing.Spline:
		n := len(v.ControlPoints)
		if v.Degree < 1 || v.Degree > 25 || n < v.Degree+1 || len(v.Knots) != n+v.Degree+1 {
			return false
		}
		for i := 1; i < len(v.Knots); i++ {
			if v.Knots[i] < v.Knots[i-1] {
				return false
			}
		}
		return v.Knots[len(v.Knots)-1] > v.Knots[0]
	case *drawing.Text:
		return v.Height >= 0 && !math.IsInf(v.Height, 0) && strings.TrimSpace(v.Value) != ""
	case *drawing.Hatch:
		return len(hatchLoops(v.Loops)) > 0
	}
	return false
}

// hatchLoops returns the loops of a hatch that can bound an area: three
// or more vertices, or two with a bulge (a circle).
func hatchLoops(loops [][]drawing.Vertex) [][]drawing.Vertex {
	var out [][]drawing.Vertex
	for _, l := range loops {
		if len(l) >= 3 || (len(l) == 2 && (l[0].Bulge != 0 || l[1].Bulge != 0)) {
			out = append(out, l)
		}
	}
	return out
}

// normEllipse returns the major axis, ratio and start and end parameters
// of e as the ELLIPSE entity needs them: ratio at most 1 (a larger one
// swaps the axes), parameters in [0, 2π), and a full turn as 0 to 2π. A
// ratio of 0 means the ellipse is not valid.
func normEllipse(e *drawing.Ellipse) (major drawing.Point, ratio, p0, p1 float64) {
	major, ratio, p0, p1 = e.MajorAxis, e.Ratio, e.StartParam, e.EndParam
	if !(ratio >= 1e-10) || (major.X == 0 && major.Y == 0) {
		return major, 0, 0, 0
	}
	if ratio > 1 {
		// The minor axis is the longer one: make it the major axis, which
		// moves the parameter by a quarter turn.
		major = drawing.Point{X: -major.Y * ratio, Y: major.X * ratio}
		if math.IsInf(major.X, 0) || math.IsInf(major.Y, 0) {
			return major, 0, 0, 0
		}
		ratio = 1 / ratio
		p0 -= math.Pi / 2
		p1 -= math.Pi / 2
	}
	const turn = 2 * math.Pi
	if span := p1 - p0; span >= turn || span <= -turn {
		return major, ratio, 0, turn
	}
	p0, p1 = math.Mod(p0, turn), math.Mod(p1, turn)
	if p0 < 0 {
		p0 += turn
	}
	if p1 < 0 {
		p1 += turn
	}
	return major, ratio, p0, p1
}

// lineweight returns the group 370 value for st.
func lineweight(st *drawing.Style) int {
	switch {
	case st.Lineweight == 0 && st.Hairline:
		return 0
	case st.Lineweight == 0 || st.Lineweight < -3:
		return -3
	case st.Lineweight > 0:
		// Only the standard weights are valid; round to the nearest.
		return drawing.NearestLineweight(float64(st.Lineweight) / 100)
	}
	return st.Lineweight
}

// normDeg maps degrees to [0, 360).
func normDeg(a float64) float64 { return arcsweep.Reduce(a, 360) }

// arcAngles returns how v is written and its group 50 and 51 angles in
// [0, 360). The sweep comes from the angle difference before either
// angle is reduced (see cad/internal/arcsweep), so a near-full turn is
// not collapsed to nothing, nor a sliver turned into a full turn.
func arcAngles(v *drawing.Arc) (arcsweep.Kind, float64, float64) {
	a, b := normDeg(v.StartAngle), normDeg(v.EndAngle)
	return arcsweep.Classify(arcsweep.Sweep(v.StartAngle, v.EndAngle), a, b, 360), a, b
}

// ---------- OBJECTS ----------

// entryOf writes the handle of an object that is an entry of the
// dictionary dict: the dictionary is its reactor and its owner. AUDIT in
// AutoCAD 2004 reports "Dictionary Reactor Missing" without the first.
func (w *writer) entryOf(h, dict string) {
	w.pair(5, h)
	w.pair(102, "{ACAD_REACTORS")
	w.pair(330, dict)
	w.pair(102, "}")
	w.pair(330, dict)
}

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
		w.entryOf(h, w.rootDict)
		w.pair(100, "AcDbDictionary")
		w.pair(281, 1)
		for i := 0; i+1 < len(entries); i += 2 {
			w.pair(3, entries[i])
			w.pair(350, entries[i+1])
		}
	}
	dict(group)
	tabs := []string{"Model", w.modelLayout}
	for _, s := range w.sheets {
		tabs = append(tabs, s.name, s.layout)
	}
	dict(w.layoutDict, tabs...)
	dict(mline, "Standard", mlineStd)

	w.pair(0, "ACDBDICTIONARYWDFLT")
	w.entryOf(w.plotStyleDict, w.rootDict)
	w.pair(100, "AcDbDictionary")
	w.pair(281, 1)
	w.pair(3, "Normal")
	w.pair(350, w.plotStyleNorm)
	w.pair(100, "AcDbDictionaryWithDefault")
	w.pair(340, w.plotStyleNorm)

	w.pair(0, "ACDBPLACEHOLDER")
	w.entryOf(w.plotStyleNorm, w.plotStyleDict)

	// MLINESTYLE Standard
	w.pair(0, "MLINESTYLE")
	w.entryOf(mlineStd, mline)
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

	w.layoutObject(w.modelLayout, "Model", w.msBlockRecord, 1024, 0, nil)
	for i := range w.sheets {
		s := &w.sheets[i]
		w.layoutObject(s.layout, s.name, s.br, 0, i+1, s)
	}
	w.pair(0, "ENDSEC")
}
