package dwg

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/text/textenc"
)

// This file compares DWG files with the DXF files beside them, object by
// object, by handle. It has its own DXF parser and its own idea of what a
// value should be, so that it shares nothing with cad/dxf's Read or with the
// tests that the reader's author wrote.

type dxfTag struct {
	code int
	val  string
}

// dxfRec is one record: what follows a group 0 up to the next one.
type dxfRec struct {
	typ     string
	section string
	block   string // the name of the block it is in
	tags    []dxfTag
	subs    []*dxfRec // of a POLYLINE its vertices
}

// first returns the first value of the code outside extended data.
func (r *dxfRec) first(code int) (string, bool) {
	for _, t := range r.tags {
		if t.code >= 1000 {
			break
		}
		if t.code == code {
			return t.val, true
		}
	}
	return "", false
}

func (r *dxfRec) str(code int) string { s, _ := r.first(code); return s }

func (r *dxfRec) num(code int, def float64) float64 {
	if s, ok := r.first(code); ok {
		return dxfNum(s)
	}
	return def
}

func (r *dxfRec) all(code int) (v []float64) {
	for _, t := range r.tags {
		if t.code >= 1000 {
			break
		}
		if t.code == code {
			v = append(v, dxfNum(t.val))
		}
	}
	return
}

func (r *dxfRec) handle() uint64 {
	code := 5
	if r.typ == "DIMSTYLE" {
		code = 105
	}
	h, _ := strconv.ParseUint(r.str(code), 16, 64)
	return h
}

func dxfNum(s string) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return math.NaN()
	}
	return f
}

type dxfDoc struct {
	vars map[string][]dxfTag
	recs []*dxfRec
	byH  map[uint64]*dxfRec
}

func parseDXF(b []byte) (*dxfDoc, error) {
	lines := strings.Split(string(b), "\n")
	d := &dxfDoc{vars: map[string][]dxfTag{}, byH: map[uint64]*dxfRec{}}
	var tags []dxfTag
	for i := 0; i+1 < len(lines); i += 2 {
		c, err := strconv.Atoi(strings.TrimSpace(lines[i]))
		if err != nil {
			return nil, fmt.Errorf("line %d: %v", i+1, err)
		}
		tags = append(tags, dxfTag{c, strings.TrimSuffix(lines[i+1], "\r")})
	}
	enc := ""
	for i, t := range tags {
		if t.code == 9 && t.val == "$DWGCODEPAGE" {
			enc = strings.ToLower(tags[i+1].val)
		}
		if t.code == 9 && t.val == "$ACADVER" && tags[i+1].val >= "AC1021" {
			enc = "utf8"
			break
		}
	}
	dec := textenc.Lookup(strings.Replace(enc, "ansi_", "windows-", 1))
	for i := range tags {
		if enc != "utf8" && dec != nil {
			tags[i].val = dec.DecodeString([]byte(tags[i].val))
		}
	}
	section, block, name := "", "", ""
	var cur, poly *dxfRec
	for i, t := range tags {
		if t.code == 0 {
			cur = nil
			switch t.val {
			case "SECTION":
				section = tags[i+1].val
			case "ENDSEC":
				section, block = "", ""
			default:
				cur = &dxfRec{typ: t.val, section: section, block: block}
				d.recs = append(d.recs, cur)
				switch t.val {
				case "BLOCK":
					for _, u := range tags[i+1:] {
						if u.code == 0 {
							break
						}
						if u.code == 2 {
							block = u.val
							break
						}
					}
				case "ENDBLK":
					block = ""
				case "POLYLINE":
					poly = cur
				case "VERTEX":
					if poly != nil {
						poly.subs = append(poly.subs, cur)
					}
				case "SEQEND":
					poly = nil
				}
			}
			continue
		}
		if section == "HEADER" {
			if t.code == 9 {
				name = t.val
			} else {
				d.vars[name] = append(d.vars[name], t)
			}
			continue
		}
		if cur != nil {
			cur.tags = append(cur.tags, t)
		}
	}
	for _, r := range d.recs {
		if h := r.handle(); h != 0 {
			d.byH[h] = r
		}
	}
	return d, nil
}

// openAny parses a file as parseFile does, R2007 too, whose container and
// objects are not joined in Read.
func openAny(b []byte) (*rdFile, error) {
	lim := readLimits(nil)
	if Version(b[:6]) != r2007 {
		return parseFile(b, lim, false)
	}
	c, err := open2007(b, lim.MaxFileSize)
	if err != nil {
		return nil, err
	}
	f := &rdFile{lim: lim, ver: r2007, classes: map[int]rdClass{}, recs: map[int][2]int{}, vertsMax: lim.MaxVertices}
	var header, classes, omap []byte
	for _, s := range []struct {
		n string
		p *[]byte
	}{{secHeader, &header}, {secClasses, &classes}, {secHandles, &omap}, {secObjects, &f.b}} {
		if *s.p, err = c.section(s.n); err != nil {
			return nil, err
		}
	}
	f.backed = int64(len(f.b))
	f.work, f.verts = 4*f.backed+1<<20, f.vertsMax
	hd, err := f.sentinelSection(header, sentHeaderStart, sentHeaderEnd, true)
	if err != nil {
		return nil, fmt.Errorf("header: %w", err)
	}
	if f.hdr, err = f.readHeaderVars(hd); err != nil {
		return nil, err
	}
	if err = f.readClasses(classes); err != nil {
		return nil, err
	}
	f.omap = map[uint64]int{}
	_, err = f.objectMap(omap, f.omap)
	return f, err
}

// eq compares numbers as a DXF file can give them: 16 digits.
func eq(a, b float64) bool {
	return a == b || math.Abs(a-b) <= 2e-13*math.Max(math.Max(math.Abs(a), math.Abs(b)), 1)
}

func eqAngle(a, b float64) bool {
	d := math.Mod(math.Abs(a-b), 360)
	return d < 1e-9 || d > 360-1e-9
}

type diffs struct {
	n   int
	msg map[string]int
	ex  map[string]string
}

func (d *diffs) add(kind, format string, a ...any) {
	d.n++
	d.msg[kind]++
	if d.msg[kind] == 1 {
		d.ex[kind] = fmt.Sprintf(format, a...)
	}
}

func dxfText(s string) string { return controlCodes(expandEscapes(s)) }

func (d *diffs) num(kind string, h uint64, got, want float64) {
	if !eq(got, want) {
		d.add(kind, "%X: DWG %v, DXF %v", h, got, want)
	}
}

func (d *diffs) pt(kind string, h uint64, got drawing.Point, x, y float64) {
	if !eq(got.X, x) || !eq(got.Y, y) {
		d.add(kind, "%X: DWG %v, DXF %v %v", h, got, x, y)
	}
}

var dxfTypes = map[int]string{0x01: "TEXT", 0x02: "ATTRIB", 0x03: "ATTDEF", 0x04: "BLOCK", 0x05: "ENDBLK", 0x06: "SEQEND",
	0x07: "INSERT", 0x08: "INSERT", 0x0A: "VERTEX", 0x0B: "VERTEX", 0x0C: "VERTEX", 0x0D: "VERTEX", 0x0E: "VERTEX", 0x0F: "POLYLINE", 0x10: "POLYLINE",
	0x11: "ARC", 0x12: "CIRCLE", 0x13: "LINE", 0x14: "DIMENSION", 0x15: "DIMENSION", 0x16: "DIMENSION", 0x17: "DIMENSION", 0x18: "DIMENSION",
	0x19: "DIMENSION", 0x1A: "DIMENSION", 0x1B: "POINT", 0x1C: "3DFACE", 0x1D: "POLYLINE", 0x1E: "POLYLINE", 0x1F: "SOLID",
	0x20: "TRACE", 0x21: "SHAPE", 0x22: "VIEWPORT", 0x23: "ELLIPSE", 0x24: "SPLINE", 0x25: "REGION", 0x26: "3DSOLID", 0x27: "BODY",
	0x28: "RAY", 0x29: "XLINE", 0x2A: "DICTIONARY", 0x2B: "OLEFRAME", 0x2C: "MTEXT", 0x2D: "LEADER", 0x2E: "TOLERANCE", 0x2F: "MLINE",
	0x31: "BLOCK_RECORD", 0x33: "LAYER", 0x35: "STYLE", 0x39: "LTYPE", 0x3D: "VIEW", 0x3F: "UCS", 0x41: "VPORT", 0x43: "APPID",
	0x45: "DIMSTYLE", 0x48: "GROUP", 0x49: "MLINESTYLE", 0x4A: "OLE2FRAME", 0x4D: "LWPOLYLINE", 0x4E: "HATCH", 0x4F: "XRECORD",
	0x50: "ACDBPLACEHOLDER", 0x51: "VBA_PROJECT", 0x52: "LAYOUT"}

// compareDXF compares every object of f that this package knows with x.
func compareDXF(f *rdFile, x *dxfDoc, d *diffs, stats map[string]int) error {
	f.work, f.lim.SkipUnsupported = math.MaxInt64, true
	dr, err := f.toDrawing()
	f.lim.SkipUnsupported = false // entities as they are stored
	if err != nil {
		return err
	}
	t := f.tab
	layerRec := map[string]*dxfRec{}
	for _, r := range x.recs {
		if r.typ == "LAYER" && r.section == "TABLES" {
			layerRec[strings.ToUpper(dxfText(r.str(2)))] = r
		}
	}
	checkTables(dr, x, d)
	checkLayouts(dr, x, d)
	if u, ok := x.vars["$INSUNITS"]; ok {
		n := int(dxfNum(u[0].val))
		want := drawing.Millimeters
		if n == 1 {
			want = drawing.Inches
		} else if n == 0 {
			want = drawing.Points
		}
		if dr.Units != want {
			d.add("header INSUNITS", "DWG %v, DXF %d", dr.Units, n)
		}
	}
	for n, p := range map[string]drawing.Point{"$EXTMIN": dr.Min, "$EXTMAX": dr.Max} {
		if v := x.vars[n]; len(v) >= 2 && !(eq(p.X, dxfNum(v[0].val)) && eq(p.Y, dxfNum(v[1].val))) {
			d.add("header "+n, "DWG %v, DXF %s %s", p, v[0].val, v[1].val)
		}
	}
	// The model space, in order.
	var order []uint64
	ms, err := f.modelSpace()
	if err != nil {
		return err
	}
	f.claimed = nil
	if err := f.walk(ms, func(o *rdObj) error { order = append(order, o.handle); return nil }); err != nil {
		return err
	}
	var want []uint64
	for _, r := range x.recs {
		if r.section == "ENTITIES" && r.num(67, 0) == 0 && r.typ != "VERTEX" && r.typ != "SEQEND" && r.typ != "ATTRIB" {
			want = append(want, r.handle())
		}
	}
	if !reflect.DeepEqual(order, want) {
		d.add("model space list", "%d in the DWG, %d in the DXF", len(order), len(want))
	}

	handles := make([]uint64, 0, len(f.omap))
	for h := range f.omap {
		handles = append(handles, h)
	}
	sort.Slice(handles, func(i, j int) bool { return handles[i] < handles[j] })
	for _, h := range handles {
		o, err := f.obj(h, -1)
		if err != nil {
			if errors.Is(err, ErrUnsupported) {
				d.add("object refused", "%v", err)
			} else {
				d.add("object fails", "%v", err)
			}
			continue
		}
		name := dxfTypes[o.typ]
		if o.typ >= 500 {
			name = f.classes[o.typ].dxf
		}
		r := x.byH[h]
		if r == nil {
			if o.entity && name != "BLOCK" && name != "ENDBLK" && name != "SEQEND" {
				d.add("not in the DXF: "+name, "%X", h)
			}
			continue
		}
		stats["objects"]++
		if r.typ != name && name != "" {
			d.add("type", "%X: DWG %#x %s, DXF %s", h, o.typ, name, r.typ)
			continue
		}
		if !o.entity {
			continue
		}
		stats["entities"]++
		checkCommon(f, o, r, t, d)
		switch name {
		case "LINE", "CIRCLE", "ARC", "ELLIPSE", "SPLINE", "TEXT", "LWPOLYLINE", "POLYLINE", "HATCH":
		default:
			continue
		}
		f.claimed, f.verts = nil, f.vertsMax
		e, err := f.entity(o, t)
		why := reasons(r)
		switch {
		case errors.Is(err, ErrUnsupported):
			stats["refused"]++
			if why == "" {
				d.add("refused without a reason: "+name, "%v", err)
			}
		case err != nil:
			d.add("entity fails: "+name, "%X: %v", h, err)
		default:
			stats["compared"]++
			if why != "" {
				d.add("read in spite of: "+name+" "+why, "%X", h)
			}
			checkEntity(h, e, r, d)
		}
	}
	for h, r := range x.byH {
		if _, ok := f.omap[h]; !ok {
			if r.section == "ENTITIES" || r.section == "BLOCKS" {
				d.add("not in the DWG: "+r.typ, "%X", h)
			}
		}
	}
	return nil
}

func checkCommon(f *rdFile, o *rdObj, r *dxfRec, t *tables, d *diffs) {
	h := o.handle
	if o.typ == typeVertex2D || o.typ == typeSeqend || r.typ == "VERTEX" || r.typ == "SEQEND" {
		return
	}
	if n, ok := t.layers[o.layer]; !ok {
		d.add("entity layer not in the table", "%X %s: %X", h, r.typ, o.layer)
	} else if want := dxfText(r.str(8)); !strings.EqualFold(n, want) {
		d.add("entity layer", "%X %s: DWG %q, DXF %q", h, r.typ, n, want)
	}
	st, err := f.style(o, t)
	if err != nil {
		d.add("entity style fails", "%X: %v", h, err)
		return
	}
	aci := int(r.num(62, 256))
	switch aci {
	case 0:
		aci = drawing.ACIByBlock
	case 256:
		aci = drawing.ACIByLayer
	}
	if _, ok := r.first(420); ok {
		v := uint32(r.num(420, 0))
		c := drawing.Color{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v)}
		if !st.TrueColor || st.Color != c {
			d.add("entity true colour", "%X %s: DWG %+v, DXF %06x index %d name %q", h, r.typ, st, v, aci, r.str(430))
		}
		if st.ACI != aci {
			d.add("entity index beside a true colour", "%X %s: DWG %d, DXF %d", h, r.typ, st.ACI, aci)
		}
	} else {
		if st.TrueColor {
			d.add("entity true colour not in the DXF", "%X %s: %+v", h, r.typ, st)
		}
		got := st.ACI
		if got != aci {
			d.add("entity colour", "%X %s: DWG %d, DXF %d", h, r.typ, got, aci)
		}
	}
	lt := st.Linetype
	if lt == "" {
		lt = "ByLayer"
	}
	want := "ByLayer"
	if s, ok := r.first(6); ok {
		want = dxfText(s)
	}
	if !strings.EqualFold(lt, want) {
		d.add("entity linetype", "%X %s: DWG %q, DXF %q", h, r.typ, lt, want)
	}
	w := int(r.num(370, -1))
	g := st.Lineweight
	switch {
	case g == 0 && !st.Hairline:
		g = -3
	}
	if g != w && r.typ != "BLOCK" && r.typ != "ENDBLK" { // whose weight a DXF file leaves out
		d.add("entity lineweight", "%X %s: DWG %d, DXF %d", h, r.typ, g, w)
	}
	d.num("entity linetype scale", h, o.ltscale, r.num(48, 1))
	if inv := int(r.num(60, 0)); o.invis&1 != inv {
		d.add("entity invisible", "%X %s: DWG %d, DXF %d", h, r.typ, o.invis, inv)
	}
	if s, ok := r.first(284); ok { // shadows: read past, so no value to compare
		_ = s
	}
	if o.mode == 0 && o.owner != 0 {
		if own, err := strconv.ParseUint(r.str(330), 16, 64); err == nil && len(r.all(330)) >= 0 && r.str(102) == "" && own != o.owner {
			d.add("entity owner", "%X %s: DWG %X, DXF %X", h, r.typ, o.owner, own)
		}
	}
}

// reasons says why Read may refuse the entity r: "" if nothing in the DXF
// record is outside what Read's documentation takes.
func reasons(r *dxfRec) string {
	var w []string
	add := func(c bool, s string) {
		if c {
			w = append(w, s)
		}
	}
	add(r.num(39, 0) != 0, "thickness")
	add(!(math.Abs(r.num(210, 0)) < 1e-12 && math.Abs(r.num(220, 0)) < 1e-12 && math.Abs(r.num(230, 1)-1) < 1e-12), "extrusion")
	switch r.typ {
	case "LINE":
		add(r.num(30, 0) != 0 || r.num(31, 0) != 0, "Z")
	case "CIRCLE", "ARC", "TEXT":
		add(r.num(30, 0) != 0, "Z")
		add(r.typ == "TEXT" && r.num(71, 0) != 0, "mirrored")
	case "ELLIPSE":
		add(r.num(30, 0) != 0 || r.num(31, 0) != 0, "Z")
	case "SPLINE":
		add(int(r.num(70, 0))&4 != 0 && len(r.all(41)) > 0, "rational")
		add(len(r.all(11)) > 0 || int(r.num(70, 0))&1024 != 0, "fit points") // 1024: made from fit points, which a DXF of R2013 leaves out
		for _, z := range r.all(30) {
			if z != 0 {
				w = append(w, "Z")
				break
			}
		}
	case "LWPOLYLINE":
		add(r.num(38, 0) != 0, "elevation")
		a, b, c := r.all(40), r.all(41), r.num(43, 0)
		for i := range min(len(a), len(b)) {
			if len(a) > 0 && (a[i] != a[0] || b[i] != a[0]) {
				w = append(w, "widths")
				break
			}
		}
		_ = c
	case "POLYLINE":
		fl := int(r.num(70, 0))
		add(fl&^(1|128) != 0 || r.num(75, 0) != 0, "flags")
		add(r.num(30, 0) != 0, "elevation")
		add(r.num(40, 0) != r.num(41, 0), "widths")
		for _, v := range r.subs {
			if v.num(70, 0) != 0 {
				w = append(w, "vertex flags")
				break
			}
			if v.num(40, r.num(40, 0)) != r.num(40, 0) || v.num(41, r.num(41, 0)) != r.num(40, 0) {
				w = append(w, "vertex widths")
				break
			}
		}
	case "HATCH":
		add(r.num(70, 0) != 1, "pattern")
		add(r.num(71, 0) != 0, "associative")
		add(r.num(450, 0) != 0, "gradient")
		add(r.num(98, 0) != 0, "seeds")
		add(r.num(97, 0) != 0, "boundary objects")
		for _, v := range r.all(97) {
			if v != 0 {
				w = append(w, "boundary objects")
				break
			}
		}
		for _, v := range r.all(92) {
			if int(v)&2 == 0 {
				w = append(w, "edges")
				break
			}
		}
	}
	return strings.Join(w, ",")
}

func checkEntity(h uint64, e drawing.Entity, r *dxfRec, d *diffs) {
	switch e := e.(type) {
	case *drawing.Line:
		d.pt("LINE start", h, e.P1, r.num(10, 0), r.num(20, 0))
		d.pt("LINE end", h, e.P2, r.num(11, 0), r.num(21, 0))
	case *drawing.Circle:
		d.pt("CIRCLE centre", h, e.Center, r.num(10, 0), r.num(20, 0))
		d.num("CIRCLE radius", h, e.Radius, r.num(40, 0))
	case *drawing.Arc:
		d.pt("ARC centre", h, e.Center, r.num(10, 0), r.num(20, 0))
		d.num("ARC radius", h, e.Radius, r.num(40, 0))
		if !eqAngle(e.StartAngle, r.num(50, 0)) || !eqAngle(e.EndAngle, r.num(51, 0)) {
			d.add("ARC angles", "%X: DWG %v %v, DXF %s %s", h, e.StartAngle, e.EndAngle, r.str(50), r.str(51))
		}
	case *drawing.Ellipse:
		d.pt("ELLIPSE centre", h, e.Center, r.num(10, 0), r.num(20, 0))
		d.pt("ELLIPSE axis", h, e.MajorAxis, r.num(11, 0), r.num(21, 0))
		d.num("ELLIPSE ratio", h, e.Ratio, r.num(40, 0))
		d.num("ELLIPSE start", h, e.StartParam, r.num(41, 0))
		d.num("ELLIPSE end", h, e.EndParam, r.num(42, 0))
	case *drawing.Spline:
		d.num("SPLINE degree", h, float64(e.Degree), r.num(71, 0))
		if cl := int(r.num(70, 0))&1 != 0; cl != e.Closed {
			d.add("SPLINE closed", "%X: DWG %v, DXF %v", h, e.Closed, cl)
		}
		k := r.all(40)
		if len(k) != len(e.Knots) {
			d.add("SPLINE knots", "%X: DWG %d, DXF %d", h, len(e.Knots), len(k))
		} else {
			for i := range k {
				d.num("SPLINE knot", h, e.Knots[i], k[i])
			}
		}
		xs, ys := r.all(10), r.all(20)
		if len(xs) != len(e.ControlPoints) {
			d.add("SPLINE points", "%X: DWG %d, DXF %d", h, len(e.ControlPoints), len(xs))
		} else {
			for i := range xs {
				d.pt("SPLINE point", h, e.ControlPoints[i], xs[i], ys[i])
			}
		}
	case *drawing.Text:
		if want := dxfText(r.str(1)); e.Value != want {
			d.add("TEXT value", "%X: DWG %q, DXF %q", h, e.Value, want)
		}
		d.pt("TEXT insert", h, e.Insert, r.num(10, 0), r.num(20, 0))
		if r.num(72, 0) != 0 || r.num(73, 0) != 0 {
			d.pt("TEXT align point", h, e.Align, r.num(11, 0), r.num(21, 0))
		}
		d.num("TEXT height", h, e.Height, r.num(40, 0))
		if !eqAngle(e.Rotation, r.num(50, 0)) {
			d.add("TEXT rotation", "%X: DWG %v, DXF %v", h, e.Rotation, r.num(50, 0))
		}
		if !eqAngle(e.Oblique, r.num(51, 0)) {
			d.add("TEXT oblique", "%X: DWG %v, DXF %v", h, e.Oblique, r.num(51, 0))
		}
		d.num("TEXT width factor", h, e.WidthScale, r.num(41, 1))
		d.num("TEXT horizontal", h, float64(e.HAlign), r.num(72, 0))
		d.num("TEXT vertical", h, float64(e.VAlign), r.num(73, 0))
		s := e.TextStyle
		if s == "" {
			s = "Standard"
		}
		want := "Standard"
		if v, ok := r.first(7); ok {
			want = dxfText(v)
		}
		if !strings.EqualFold(s, want) {
			d.add("TEXT style", "%X: DWG %q, DXF %q", h, s, want)
		}
	case *drawing.Polyline:
		var vs []drawing.Vertex
		width := 0.0
		closed := int(r.num(70, 0))&1 != 0
		if r.typ == "LWPOLYLINE" {
			width = r.num(43, 0)
			if w := r.all(40); len(w) > 0 {
				width = w[0]
			}
			for _, t := range r.tags {
				if t.code >= 1000 {
					break
				}
				switch t.code {
				case 10:
					vs = append(vs, drawing.Vertex{P: drawing.Point{X: dxfNum(t.val)}})
				case 20:
					vs[len(vs)-1].P.Y = dxfNum(t.val)
				case 42:
					vs[len(vs)-1].Bulge = dxfNum(t.val)
				}
			}
		} else {
			width = r.num(40, 0)
			for _, v := range r.subs {
				vs = append(vs, drawing.Vertex{P: drawing.Point{X: v.num(10, 0), Y: v.num(20, 0)}, Bulge: v.num(42, 0)})
			}
		}
		if closed != e.Closed {
			d.add(r.typ+" closed", "%X: DWG %v, DXF %v", h, e.Closed, closed)
		}
		d.num(r.typ+" width", h, e.LineWidth, width)
		if len(vs) != len(e.Vertices) {
			d.add(r.typ+" vertices", "%X: DWG %d, DXF %d", h, len(e.Vertices), len(vs))
			return
		}
		for i, v := range vs {
			d.pt(r.typ+" vertex", h, e.Vertices[i].P, v.P.X, v.P.Y)
			d.num(r.typ+" bulge", h, e.Vertices[i].Bulge, v.Bulge)
		}
	case *drawing.Hatch:
		if n := int(r.num(91, 0)); n != len(e.Loops) {
			d.add("HATCH paths", "%X: DWG %d, DXF %d", h, len(e.Loops), n)
			return
		}
		var loops [][]drawing.Vertex
		in := false
		for _, t := range r.tags {
			switch t.code {
			case 92:
				loops, in = append(loops, nil), true
			case 97, 75:
				in = false
			case 10:
				if in {
					loops[len(loops)-1] = append(loops[len(loops)-1], drawing.Vertex{P: drawing.Point{X: dxfNum(t.val)}})
				}
			case 20, 42:
				if in {
					l := loops[len(loops)-1]
					if t.code == 20 {
						l[len(l)-1].P.Y = dxfNum(t.val)
					} else {
						l[len(l)-1].Bulge = dxfNum(t.val)
					}
				}
			}
		}
		for i, l := range loops {
			if len(l) != len(e.Loops[i]) {
				d.add("HATCH vertices", "%X: DWG %d, DXF %d", h, len(e.Loops[i]), len(l))
				continue
			}
			for k, v := range l {
				d.pt("HATCH vertex", h, e.Loops[i][k].P, v.P.X, v.P.Y)
				d.num("HATCH bulge", h, e.Loops[i][k].Bulge, v.Bulge)
			}
		}
	}
}

func checkTables(dr *drawing.Drawing, x *dxfDoc, d *diffs) {
	var ls, ss, ts []*dxfRec
	for _, r := range x.recs {
		if r.section != "TABLES" {
			continue
		}
		switch r.typ {
		case "LAYER":
			ls = append(ls, r)
		case "STYLE":
			if n := r.str(2); int(r.num(70, 0))&1 == 0 && n != "" && !strings.EqualFold(n, "Standard") {
				ss = append(ss, r)
			}
		case "LTYPE":
			switch strings.ToUpper(r.str(2)) {
			case "BYLAYER", "BYBLOCK", "CONTINUOUS", "":
			default:
				ts = append(ts, r)
			}
		}
	}
	if len(ls) != len(dr.Layers) {
		d.add("LAYER count", "DWG %d, DXF %d", len(dr.Layers), len(ls))
	} else {
		for i, r := range ls {
			l := dr.Layers[i]
			fl, aci := int(r.num(70, 0)), int(r.num(62, 7))
			name := dxfText(r.str(2))
			bad := func(k string, g, w any) { d.add("LAYER "+k, "%q: DWG %v, DXF %v", name, g, w) }
			if l.Name != name {
				bad("name", l.Name, name)
			}
			if l.Off != (aci < 0) {
				bad("off", l.Off, aci)
			}
			if l.Frozen != (fl&1 != 0) {
				bad("frozen", l.Frozen, fl)
			}
			if l.Locked != (fl&4 != 0) {
				bad("locked", l.Locked, fl)
			}
			if l.NoPlot != (r.num(290, 1) == 0) && !strings.EqualFold(name, "DEFPOINTS") {
				bad("plot", l.NoPlot, r.str(290))
			}
			if aci < 0 {
				aci = -aci
			}
			if v, ok := r.first(420); ok {
				n := uint32(dxfNum(v))
				if c := (drawing.Color{R: uint8(n >> 16), G: uint8(n >> 8), B: uint8(n)}); !l.TrueColor || l.Color != c {
					bad("true colour", l.Color, c)
				}
				if l.ACI != aci {
					bad("index beside a true colour", l.ACI, aci)
				}
			} else if l.TrueColor || l.ACI != aci {
				bad("colour", l, aci)
			}
			lt := l.Linetype
			if lt == "" {
				lt = "Continuous"
			}
			if w := dxfText(r.str(6)); !strings.EqualFold(lt, w) {
				bad("linetype", lt, w)
			}
			g := l.Lineweight
			if g == 0 && !l.Hairline {
				g = -3
			}
			if w := int(r.num(370, -3)); g != w {
				bad("lineweight", g, w)
			}
		}
	}
	if len(ss) != len(dr.TextStyles) {
		var a, b []string
		for _, s := range dr.TextStyles {
			a = append(a, s.Name)
		}
		for _, r := range ss {
			b = append(b, r.str(2))
		}
		d.add("STYLE count", "DWG %q, DXF %q", a, b)
	} else {
		for i, r := range ss {
			s := dr.TextStyles[i]
			if s.Name != dxfText(r.str(2)) {
				d.add("STYLE name", "DWG %q, DXF %q", s.Name, r.str(2))
			}
			if !strings.EqualFold(s.FontFile, dxfText(r.str(3))) {
				d.add("STYLE font", "%q: DWG %q, DXF %q", s.Name, s.FontFile, r.str(3))
			}
			fam, fl, app := "", uint32(0), ""
			for _, t := range r.tags {
				if t.code == 1001 {
					app = t.val
				}
				if app != "ACAD" {
					continue
				}
				if t.code == 1000 && fam == "" {
					fam = dxfText(t.val)
				}
				if t.code == 1071 {
					fl = uint32(int64(dxfNum(t.val)))
				}
			}
			if s.Family != fam || s.Bold != (fl&0x2000000 != 0) || s.Italic != (fl&0x1000000 != 0) {
				d.add("STYLE family", "DWG %+v, DXF %q %#x", s, fam, fl)
			}
		}
	}
	if len(ts) != len(dr.Linetypes) {
		d.add("LTYPE count", "DWG %d, DXF %d", len(dr.Linetypes), len(ts))
		return
	}
	for i, r := range ts {
		l := dr.Linetypes[i]
		if l.Name != dxfText(r.str(2)) {
			d.add("LTYPE name", "DWG %q, DXF %q", l.Name, r.str(2))
		}
		if strings.TrimSpace(l.Description) != strings.TrimSpace(expandEscapes(r.str(3))) {
			d.add("LTYPE description", "%q: DWG %q, DXF %q", l.Name, l.Description, r.str(3))
		}
		p := r.all(49)
		if len(p) != len(l.Pattern) {
			d.add("LTYPE dashes", "%q: DWG %v, DXF %v", l.Name, l.Pattern, p)
			continue
		}
		for k := range p {
			d.num("LTYPE dash", 0, l.Pattern[k], p[k])
		}
	}
}

// afterMark returns the tags of r after the subclass mark.
func (r *dxfRec) afterMark(mark string) *dxfRec {
	for i, t := range r.tags {
		if t.code == 100 && t.val == mark {
			n := &dxfRec{typ: r.typ}
			for _, u := range r.tags[i+1:] {
				if u.code == 100 {
					break
				}
				n.tags = append(n.tags, u)
			}
			return n
		}
	}
	return &dxfRec{}
}

func checkLayouts(dr *drawing.Drawing, x *dxfDoc, d *diffs) {
	type sheet struct {
		tab  float64
		name string
		w, h float64
		// the window
		x0, y0, x1, y1 float64
	}
	var want []sheet
	owner := map[string]string{} // block name of an entity's section
	_ = owner
	recOf := map[string]string{} // handle of a block record: name
	for _, r := range x.recs {
		if r.typ == "BLOCK_RECORD" {
			recOf[strings.ToUpper(r.str(5))] = r.str(2)
		}
	}
	for _, r := range x.recs {
		if r.typ != "LAYOUT" {
			continue
		}
		p, l := r.afterMark("AcDbPlotSettings"), r.afterMark("AcDbLayout")
		tab := l.num(71, 0)
		if tab <= 0 {
			continue
		}
		rec := strings.ToUpper(l.str(330))
		if rec == "" {
			continue
		}
		// paper in mm; units 0 inches, 1 mm
		pw, ph := p.num(44, 0), p.num(45, 0)
		if p.num(72, 0) == 0 {
			pw, ph = pw/25.4, ph/25.4
		}
		if r := int(p.num(73, 0)); r == 1 || r == 3 {
			pw, ph = ph, pw
		}
		if n, m := p.num(142, 1), p.num(143, 1); n > 0 && m > 0 {
			pw, ph = pw*m/n, ph*m/n
		}
		var best *dxfRec
		first := true
		for _, v := range x.recs {
			if v.typ != "VIEWPORT" {
				continue
			}
			in := strings.ToUpper(v.str(330)) == rec || strings.EqualFold(v.block, recOf[rec])
			if !in {
				continue
			}
			if first {
				first = false
				continue
			}
			if int(v.num(90, 0))&0x20000 != 0 || v.num(51, 0) != 0 || v.num(16, 0) != 0 || v.num(26, 0) != 0 || v.num(36, 1) <= 0 {
				continue
			}
			if best == nil || v.num(40, 0)*v.num(41, 0) > best.num(40, 0)*best.num(41, 0) {
				best = v
			}
		}
		if best == nil {
			continue
		}
		s := best.num(45, 0) / best.num(41, 1)
		n := sheet{tab: tab, name: dxfText(l.str(1)), w: pw, h: ph}
		n.x0 = best.num(12, 0) + best.num(17, 0) + (l.num(10, 0)-best.num(10, 0))*s
		n.y0 = best.num(22, 0) + best.num(27, 0) + (l.num(20, 0)-best.num(20, 0))*s
		n.x1, n.y1 = n.x0+pw*s, n.y0+ph*s
		if pw > 0 && ph > 0 {
			want = append(want, n)
		}
	}
	sort.SliceStable(want, func(i, j int) bool { return want[i].tab < want[j].tab })
	if len(want) != len(dr.Layouts) {
		d.add("LAYOUT count", "DWG %+v, DXF %+v", dr.Layouts, want)
		return
	}
	near := func(a, b float64) bool { return math.Abs(a-b) <= 1e-9*math.Max(1, math.Abs(a)) }
	for i, w := range want {
		g := dr.Layouts[i]
		if g.Name != w.name || !near(g.Width, w.w) || !near(g.Height, w.h) || !near(g.Min.X, w.x0) || !near(g.Min.Y, w.y0) || !near(g.Max.X, w.x1) || !near(g.Max.Y, w.y1) {
			d.add("LAYOUT", "DWG %+v, DXF %+v", g, w)
		}
	}
}

// TestFindingsDXF compares each DWG file under $DWG_SAMPLES_NEWER, in a
// directory for each version, with the DXF file beside it.
func TestFindingsDXF(t *testing.T) {
	dir := os.Getenv("DWG_SAMPLES_NEWER")
	if dir == "" {
		t.Skip("DWG_SAMPLES_NEWER is not set")
	}
	for _, v := range []Version{R2000, R2004, r2007, r2010, r2013, r2018} {
		files, _ := filepath.Glob(filepath.Join(dir, string(v), "*.dwg"))
		stats, kinds, exs, clean, pairs := map[string]int{}, map[string]int{}, map[string]string{}, 0, 0
		for _, name := range files {
			xb, err := os.ReadFile(strings.TrimSuffix(name, ".dwg") + ".dxf")
			if err != nil {
				continue
			}
			pairs++
			base := filepath.Base(name)
			fail := func(kind, ex string) {
				kinds[kind]++
				if kinds[kind] <= 3 {
					exs[kind] += "\n      " + base + ": " + ex
				}
			}
			b, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			x, err := parseDXF(xb)
			if err != nil {
				fail("DXF unreadable", err.Error())
				continue
			}
			f, err := openAny(b)
			if err != nil {
				fail("file refused", err.Error())
				continue
			}
			d := &diffs{msg: map[string]int{}, ex: map[string]string{}}
			if err := compareDXF(f, x, d, stats); err != nil {
				fail("reading fails", err.Error())
				continue
			}
			if d.n == 0 {
				clean++
			}
			for k, n := range d.msg {
				fail(k, fmt.Sprintf("%d x %.420s", n, d.ex[k]))
			}
			switch _, err := Read(bytes.NewReader(b), nil); {
			case err == nil:
				stats["files Read takes"]++
			case errors.Is(err, ErrUnsupported):
				stats["files Read refuses"]++
			default:
				fail("Read fails", err.Error())
			}
			if _, err := Read(bytes.NewReader(b), &ReadOptions{SkipUnsupported: true}); err != nil {
				fail("Read fails with SkipUnsupported", err.Error())
			}
		}
		var ks []string
		for k := range kinds {
			ks = append(ks, k)
		}
		sort.Strings(ks)
		t.Logf("%s: %d pairs, %d without a difference, %v", v, pairs, clean, stats)
		for _, k := range ks {
			t.Logf("  %s in %d files%s", k, kinds[k], exs[k])
		}
	}
}
