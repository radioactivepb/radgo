package dwg

import (
	"fmt"
	"math"

	"git.radon.win/radon/radlib-go/cad/drawing"
)

// rad converts degrees to radians in [0, 2π). DWG stores arc and text
// angles in radians: the R14 ARC example (§20.4.18.1 p. 118) decodes to
// 2.11 and 3.91, and SHAPE (§20.4.37 p. 132) states radians for the
// same DXF groups 50 and 51 that TEXT uses.
func rad(deg float64) float64 {
	a := math.Mod(deg, 360)
	if a < 0 {
		a += 360
	}
	r := a * math.Pi / 180
	if r >= 2*math.Pi {
		r = 0
	}
	return r
}

// normDeg maps degrees to [0, 360]; it is cad/dxf's normalisation, so
// arcIsCircle can make the same decision cad/dxf's writer makes.
func normDeg(a float64) float64 {
	a = math.Mod(a, 360)
	if a < 0 {
		a += 360
	}
	return a
}

// arcIsCircle reports whether an arc from start to end degrees is stored
// as a CIRCLE. It follows cad/dxf's writer, so both formats store the
// same geometry for the same Arc:
//
//   - a sweep of 360 degrees or more either way (|end-start| >= 360) is a
//     circle, as in cad/dxf. The test is on the difference, not on
//     math.Mod(sweep, 360), so float rounding (152.2 to 512.2 sweeps
//     360.00000000000006) cannot turn a full turn into a sliver.
//   - angles that are equal once stored in radians, where the ARC
//     cad/dxf writes (from normDeg(start) counterclockwise to
//     normDeg(end)) is a whole turn bar a sliver, are a circle: 0 to
//     -1e-15 is written by cad/dxf as 0 to 360, and a zero-length arc
//     would lose it.
//
// Everything else is an ARC. Angles that are equal once stored and that
// cad/dxf writes as a sliver or leaves out (10 to 10, -1e-15 to 0, 0 to
// 5e-324) give an ARC with equal angles.
func arcIsCircle(start, end float64) bool {
	if math.Abs(end-start) >= 360 {
		return true
	}
	if rad(start) != rad(end) {
		return false
	}
	ccw := normDeg(end) - normDeg(start)
	if ccw < 0 {
		ccw += 360
	}
	return ccw > 180
}

// common returns the Common Entity Data for a model space entity.
func (b *builder) common(st *drawing.Style) *entityCommon {
	c := &entityCommon{mode: entMspace, color: aci(st), layer: b.layerFor(st.Layer), lweight: lineweightCode(st)}
	c.ltypeCode, c.ltype = b.ltypeFor(st.Linetype)
	return c
}

// aci returns the colour index to store, as cad/dxf does: ByBlock is 0,
// ByLayer 256, and an index out of 1..256 means the index nearest to
// Color. R2000 colours are indexes only (CMC, §2.11 p. 13), so
// TrueColor is not stored.
func aci(st *drawing.Style) int16 {
	a := st.ACI
	switch {
	case a == drawing.ACIByBlock:
		a = 0
	case a <= 0 || a > 256:
		a = drawing.NearestACI(st.Color)
	}
	return int16(a)
}

// entity writes one drawing entity as one or more objects. It returns
// the handle the owner's entity list refers to.
func (b *builder) entity(i int, e drawing.Entity, prev, handle, next uint64) error {
	st := e.EntityStyle()
	c := b.common(st)
	c.prev, c.next = prev, next
	if b.lay.entityLw != nil {
		if code, ok := b.lay.entityLw(i); ok {
			c.lweight = code
		}
	}
	switch e := e.(type) {
	case *drawing.Line:
		// LINE, §20.4.21 p. 120 (R2000+ form).
		o := newEntity(typeLine, handle, c)
		m := &o.main
		m.bit(true) // Z's are zero
		m.rd(e.P1.X)
		m.dd(e.P2.X, e.P1.X)
		m.rd(e.P1.Y)
		m.dd(e.P2.Y, e.P1.Y)
		m.bt(0)
		m.beDefault()
		b.add(o)
	case *drawing.Circle:
		// CIRCLE, §20.4.20 pp. 119-120.
		if !(e.Radius > 0) {
			return fmt.Errorf("%w: entity %d: circle radius %v", ErrInvalid, i, e.Radius)
		}
		o := newEntity(typeCircle, handle, c)
		o.main.bd3(e.Center.X, e.Center.Y, 0)
		o.main.bd(e.Radius)
		o.main.bt(0)
		o.main.beDefault()
		b.add(o)
	case *drawing.Arc:
		// ARC, §20.4.18 p. 118.
		if !(e.Radius > 0) {
			return fmt.Errorf("%w: entity %d: arc radius %v", ErrInvalid, i, e.Radius)
		}
		typ := typeArc
		if arcIsCircle(e.StartAngle, e.EndAngle) {
			typ = typeCircle
		}
		o := newEntity(typ, handle, c)
		o.main.bd3(e.Center.X, e.Center.Y, 0)
		o.main.bd(e.Radius)
		o.main.bt(0)
		o.main.beDefault()
		if typ == typeArc {
			o.main.bd(rad(e.StartAngle))
			o.main.bd(rad(e.EndAngle))
		}
		b.add(o)
	case *drawing.Ellipse:
		// ELLIPSE, §20.4.39 p. 136. The extrusion is a 3BD here.
		if !(e.Ratio > 0 && e.Ratio <= 1) || e.MajorAxis.Len() == 0 {
			return fmt.Errorf("%w: entity %d: ellipse ratio %v or zero major axis", ErrInvalid, i, e.Ratio)
		}
		o := newEntity(typeEllipse, handle, c)
		m := &o.main
		m.bd3(e.Center.X, e.Center.Y, 0)
		m.bd3(e.MajorAxis.X, e.MajorAxis.Y, 0)
		m.bd3(0, 0, 1)
		m.bd(e.Ratio)
		m.bd(e.StartParam)
		m.bd(e.EndParam)
		b.add(o)
	case *drawing.Spline:
		// SPLINE, §20.4.40 pp. 136-138, scenario 1 (control points and
		// knots); the layout was checked by decoding both R14 examples.
		o := newEntity(typeSpline, handle, c)
		m := &o.main
		m.bl(1) // scenario
		m.bl(int32(e.Degree))
		m.bit(false)    // rational
		m.bit(e.Closed) // closed
		m.bit(false)    // periodic
		m.bd(1e-10)     // knot tolerance, as cad/dxf writes
		m.bd(1e-10)     // control point tolerance
		m.bl(int32(len(e.Knots)))
		m.bl(int32(len(e.ControlPoints)))
		m.bit(false) // weights
		for _, k := range e.Knots {
			m.bd(k)
		}
		for _, p := range e.ControlPoints {
			m.bd3(p.X, p.Y, 0)
		}
		b.add(o)
	case *drawing.Text:
		return b.text(i, e, c, handle)
	case *drawing.Polyline:
		return b.polyline(i, e, c, handle)
	case *drawing.Hatch:
		if b.lay.noHatch {
			return fmt.Errorf("%w: entity %d: HATCH is disabled", ErrUnsupported, i)
		}
		return b.hatch(i, e, c, handle)
	default:
		return fmt.Errorf("%w: entity %d of type %T", ErrUnsupported, i, e)
	}
	return nil
}

// objectsFor returns how many handles entity e uses: a polyline has its
// vertices and a SEQEND after it.
func objectsFor(e drawing.Entity) int {
	if p, ok := e.(*drawing.Polyline); ok {
		return 1 + len(p.Vertices) + 1
	}
	return 1
}

// text writes a TEXT (§20.4.3 pp. 108-109, R2000+ form).
func (b *builder) text(i int, e *drawing.Text, c *entityCommon, handle uint64) error {
	if !(e.Height > 0) {
		return fmt.Errorf("%w: entity %d: text height %v", ErrInvalid, i, e.Height)
	}
	width := e.WidthScale
	if width == 0 {
		width = 1
	}
	if !(width > 0) {
		return fmt.Errorf("%w: entity %d: text width factor %v", ErrInvalid, i, width)
	}
	if e.HAlign < 0 || e.HAlign > 5 || e.VAlign < 0 || e.VAlign > 3 {
		return fmt.Errorf("%w: entity %d: text alignment %d/%d", ErrInvalid, i, e.HAlign, e.VAlign)
	}
	value, err := b.strLimit(e.Value)
	if err != nil {
		return fmt.Errorf("entity %d: %w", i, err)
	}
	oblique, rot := rad(e.Oblique), rad(e.Rotation)
	aligned := e.HAlign != drawing.AlignLeft || e.VAlign != drawing.VAlignBaseline
	var flags byte = 0x01 | 0x20 // elevation 0, generation 0
	if !aligned {
		flags |= 0x02
	}
	if oblique == 0 {
		flags |= 0x04
	}
	if rot == 0 {
		flags |= 0x08
	}
	if width == 1 {
		flags |= 0x10
	}
	if e.HAlign == 0 {
		flags |= 0x40
	}
	if e.VAlign == 0 {
		flags |= 0x80
	}
	o := newEntity(typeText, handle, c)
	m := &o.main
	m.rc(flags)
	m.rd2(e.Insert.X, e.Insert.Y)
	if aligned {
		m.dd(e.Align.X, e.Insert.X)
		m.dd(e.Align.Y, e.Insert.Y)
	}
	m.beDefault()
	m.bt(0)
	if flags&0x04 == 0 {
		m.rd(oblique)
	}
	if flags&0x08 == 0 {
		m.rd(rot)
	}
	m.rd(e.Height)
	if flags&0x10 == 0 {
		m.rd(width)
	}
	m.text(value)
	if flags&0x40 == 0 {
		m.bs(int16(e.HAlign))
	}
	if flags&0x80 == 0 {
		m.bs(int16(e.VAlign))
	}
	o.hs.handle(hardPointer, b.styleFor(e.TextStyle))
	b.add(o)
	return nil
}

// polyline writes a 2D POLYLINE (§20.4.16 pp. 116-117), its VERTEX (2D)
// entities (§20.4.11 p. 114) and a SEQEND (§20.4.8 p. 112). The
// vertices and the SEQEND are owned by the polyline (entity mode 0);
// vertices are linked to each other by previous and next handles, as
// in the R14 examples of pp. 115 and 117.
func (b *builder) polyline(i int, e *drawing.Polyline, c *entityCommon, handle uint64) error {
	n := len(e.Vertices)
	if n < 2 {
		return fmt.Errorf("%w: entity %d: polyline with %d vertices", ErrInvalid, i, n)
	}
	if e.LineWidth < 0 {
		return fmt.Errorf("%w: entity %d: negative line width", ErrInvalid, i)
	}
	first, last, seqend := handle+1, handle+uint64(n), handle+uint64(n)+1
	o := newEntity(typePolyline2D, handle, c)
	m := &o.main
	// Flags (DXF group 70): 1 closed, 128 linetype generated
	// continuously, as cad/dxf sets for LWPOLYLINE.
	flags := int16(128)
	if e.Closed {
		flags |= 1
	}
	m.bs(flags)
	m.bs(0) // curve type
	m.bd(e.LineWidth)
	m.bd(e.LineWidth)
	m.bt(0)
	m.bd(0) // elevation
	m.beDefault()
	o.hs.handle(softPointer, first)
	o.hs.handle(softPointer, last)
	o.hs.handle(hardOwner, seqend)
	b.add(o)

	for k, v := range e.Vertices {
		vc := *c
		vc.mode, vc.owner = entOwned, handle
		vc.prev, vc.next = 0, 0
		h := first + uint64(k)
		if k > 0 {
			vc.prev = h - 1
		}
		if k < n-1 {
			vc.next = h + 1
		}
		vo := newEntity(typeVertex2D, h, &vc)
		vm := &vo.main
		vm.rc(0) // flags, a raw char
		vm.bd3(v.P.X, v.P.Y, 0)
		if e.LineWidth != 0 {
			// A negative start width means start = end = |w| (p. 114).
			vm.bd(-e.LineWidth)
		} else {
			vm.bd(0)
			vm.bd(0)
		}
		vm.bd(v.Bulge)
		vm.bd(0) // tangent direction
		b.add(vo)
	}
	sc := *c
	sc.mode, sc.owner, sc.prev, sc.next = entOwned, handle, 0, 0
	b.add(newEntity(typeSeqend, seqend, &sc))
	return nil
}

// hatch writes a solid HATCH (§20.4.75 pp. 188-191) with polyline
// boundary paths, filled with the odd parity rule.
func (b *builder) hatch(i int, e *drawing.Hatch, c *entityCommon, handle uint64) error {
	if len(e.Loops) == 0 {
		return fmt.Errorf("%w: entity %d: hatch without loops", ErrInvalid, i)
	}
	for _, l := range e.Loops {
		if len(l) < 2 {
			return fmt.Errorf("%w: entity %d: hatch loop with %d vertices", ErrInvalid, i, len(l))
		}
	}
	o := newEntity(b.classType(classHatch), handle, c)
	m := &o.main
	m.bd(0)        // Z
	m.bd3(0, 0, 1) // extrusion
	m.text([]byte("SOLID"))
	m.bit(true)  // solid fill
	m.bit(false) // associative
	m.bl(int32(len(e.Loops)))
	for k, loop := range e.Loops {
		// Path flags (DXF group 92): 2 polyline, 1 external for the
		// first loop, as cad/dxf writes them.
		flag := int32(2)
		if k == 0 {
			flag |= 1
		}
		m.bl(flag)
		bulges := false
		for _, v := range loop {
			if v.Bulge != 0 {
				bulges = true
				break
			}
		}
		m.bit(bulges)
		m.bit(true) // closed
		m.bl(int32(len(loop)))
		for _, v := range loop {
			m.rd2(v.P.X, v.P.Y)
			if bulges {
				m.bd(v.Bulge)
			}
		}
		m.bl(0) // boundary object handles
	}
	m.bs(0) // style: odd parity
	m.bs(1) // pattern type: predefined
	m.bl(0) // seed points
	b.add(o)
	return nil
}
