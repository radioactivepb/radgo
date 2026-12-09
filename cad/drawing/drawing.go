// Package drawing is a neutral 2D CAD drawing model: entities (lines,
// polylines with bulges, arcs, circles, ellipses, splines, text and solid
// hatches) with their layer, colour and line style, plus the layer,
// linetype and text style tables they refer to.
//
// The model follows the conventions of DXF and DWG, so the writer in
// cad/dxf can store it without conversion: angles of arcs and
// text are in degrees counter-clockwise from +X, ellipse parameters are in
// radians, polyline bulges are tan(sweep/4), and text alignment uses the
// DXF TEXT group 72/73 values. Coordinates are in drawing units, which
// [Drawing.Units] names.
//
//	d := &drawing.Drawing{Units: drawing.Millimeters}
//	d.EnsureLayer("WIRES", drawing.Color{R: 255})
//	d.Entities = append(d.Entities, &drawing.Line{
//		Style: drawing.Style{Layer: "WIRES", ACI: 1},
//		P1:    drawing.Point{X: 0, Y: 0},
//		P2:    drawing.Point{X: 100, Y: 0},
//	})
//
// The package also has the AutoCAD Color Index (ACI) palette and the
// standard lineweights, with nearest-match helpers.
//
// A Drawing is a plain value: use it from one goroutine at a time.
//
// # Status
//
// Experimental: the model covers what cad/dxf writes; blocks,
// inserts, MTEXT, dimensions and 3D entities are missing.
package drawing

import "math"

// Point is a 2D point or vector in drawing units.
type Point struct{ X, Y float64 }

// Add returns p+q.
func (p Point) Add(q Point) Point { return Point{p.X + q.X, p.Y + q.Y} }

// Sub returns p-q.
func (p Point) Sub(q Point) Point { return Point{p.X - q.X, p.Y - q.Y} }

// Scale returns p scaled by s.
func (p Point) Scale(s float64) Point { return Point{p.X * s, p.Y * s} }

// Dot returns the dot product of p and q.
func (p Point) Dot(q Point) float64 { return p.X*q.X + p.Y*q.Y }

// Cross returns the z component of the cross product of p and q.
func (p Point) Cross(q Point) float64 { return p.X*q.Y - p.Y*q.X }

// Len returns the length of p as a vector.
func (p Point) Len() float64 { return math.Hypot(p.X, p.Y) }

// Dist returns the distance from p to q.
func (p Point) Dist(q Point) float64 { return math.Hypot(p.X-q.X, p.Y-q.Y) }

// Lerp returns the point a fraction t of the way from p to q.
func (p Point) Lerp(q Point, t float64) Point {
	return Point{p.X + (q.X-p.X)*t, p.Y + (q.Y-p.Y)*t}
}

// Style carries the attributes every entity has. The zero Style is layer
// "0", ByLayer colour, default lineweight and the ByLayer linetype.
type Style struct {
	// Layer is the layer name. Empty means "0".
	Layer string
	// Color is the entity's RGB colour, written as a true colour when
	// TrueColor is set.
	Color Color
	// ACI is the AutoCAD Color Index written to the file: 1 to 255, or
	// ACIByBlock or ACIByLayer. Zero means the index nearest to Color
	// ([NearestACI]).
	ACI int
	// TrueColor also writes Color as a 24-bit colour.
	TrueColor bool
	// LineWidth is a constant width for polylines, in drawing units.
	// Zero means a hairline.
	LineWidth float64
	// Lineweight is the plotted line weight in 1/100 mm, one of
	// [Lineweights], or LineweightByLayer or LineweightByBlock. Zero
	// means the default weight, unless Hairline is set.
	Lineweight int
	// Hairline makes a zero Lineweight the 0.00 mm weight instead of the
	// default.
	Hairline bool
	// Linetype is a linetype name from [Drawing.Linetypes]. Empty means
	// ByLayer.
	Linetype string
}

// Special colour indexes and lineweights for [Style].
const (
	ACIByBlock = -1 // written as 0
	ACIByLayer = 256

	LineweightByLayer = -1
	LineweightByBlock = -2
)

// Entity is any drawable object. Every entity type in this package is a
// pointer type that implements it.
type Entity interface {
	// EntityStyle returns the entity's style, which the caller may change.
	EntityStyle() *Style
}

// Line is a straight segment from P1 to P2.
type Line struct {
	Style
	P1, P2 Point
}

// Vertex is a polyline vertex. Bulge is tan(sweep/4) of the arc from this
// vertex to the next one, positive counter-clockwise; zero is a straight
// segment. This is the DXF and DWG LWPOLYLINE convention.
type Vertex struct {
	P     Point
	Bulge float64
}

// Polyline is a 2D polyline with optional arc segments.
type Polyline struct {
	Style
	Vertices []Vertex
	// Closed joins the last vertex to the first, using the last
	// vertex's bulge.
	Closed bool
}

// Arc is a circular arc drawn counter-clockwise from StartAngle to
// EndAngle.
type Arc struct {
	Style
	Center Point
	Radius float64
	// StartAngle and EndAngle are in degrees counter-clockwise from +X.
	StartAngle, EndAngle float64
}

// Circle is a full circle.
type Circle struct {
	Style
	Center Point
	Radius float64
}

// Ellipse is an ellipse or elliptical arc.
type Ellipse struct {
	Style
	Center Point
	// MajorAxis is the vector from Center to the end of the major axis.
	MajorAxis Point
	// Ratio is the minor axis length divided by the major, in (0, 1].
	Ratio float64
	// StartParam and EndParam are the eccentric anomaly in radians; 0 and
	// 2π make a full ellipse.
	StartParam, EndParam float64
}

// Spline is a non-rational B-spline. Cubic Bézier chains are stored with
// clamped knots.
type Spline struct {
	Style
	Degree        int
	ControlPoints []Point
	// Knots has len(ControlPoints)+Degree+1 values.
	Knots  []float64
	Closed bool
}

// HAlign is a horizontal text alignment, the value of DXF TEXT group 72.
type HAlign int

// VAlign is a vertical text alignment, the value of DXF TEXT group 73.
type VAlign int

// Horizontal alignments.
const (
	AlignLeft   HAlign = 0
	AlignCenter HAlign = 1
	AlignRight  HAlign = 2
	AlignFit    HAlign = 5
)

// Vertical alignments.
const (
	VAlignBaseline VAlign = 0
	VAlignBottom   VAlign = 1
	VAlignMiddle   VAlign = 2
	VAlignTop      VAlign = 3
)

// Text is a single line of text. The DXF writer cuts Value at 255
// characters (the limit of a TEXT entity), so split longer runs into
// several Text entities.
type Text struct {
	Style
	// Insert is the start of the baseline.
	Insert Point
	// Align is the second alignment point, used when HAlign or VAlign is
	// not left/baseline.
	Align Point
	// Height is the cap height in drawing units. Zero means the height
	// of the text style, as in DXF: the cad/dxf reader replaces it with
	// the style's fixed height when the file gives one and otherwise
	// keeps 0 (which the cad/dxf writer writes at its Options.TextHeight),
	// so code that scales or divides by Height must allow for zero.
	Height float64
	// Rotation is in degrees counter-clockwise.
	Rotation float64
	// WidthScale is the width factor. Zero means 1.
	WidthScale float64
	// Oblique is the slant in degrees.
	Oblique float64
	Value   string
	// TextStyle names an entry of [Drawing.TextStyles]. Empty means
	// "Standard".
	TextStyle string
	HAlign    HAlign
	VAlign    VAlign
}

// Hatch is a solid fill bounded by one or more closed loops, filled with
// the even-odd rule.
type Hatch struct {
	Style
	Loops [][]Vertex
}

// EntityStyle implements [Entity].
func (e *Line) EntityStyle() *Style { return &e.Style }

// EntityStyle implements [Entity].
func (e *Polyline) EntityStyle() *Style { return &e.Style }

// EntityStyle implements [Entity].
func (e *Arc) EntityStyle() *Style { return &e.Style }

// EntityStyle implements [Entity].
func (e *Circle) EntityStyle() *Style { return &e.Style }

// EntityStyle implements [Entity].
func (e *Ellipse) EntityStyle() *Style { return &e.Style }

// EntityStyle implements [Entity].
func (e *Spline) EntityStyle() *Style { return &e.Style }

// EntityStyle implements [Entity].
func (e *Text) EntityStyle() *Style { return &e.Style }

// EntityStyle implements [Entity].
func (e *Hatch) EntityStyle() *Style { return &e.Style }

// Layer is a layer table entry.
type Layer struct {
	Name  string
	Color Color
}

// Linetype is a dash pattern in drawing units: positive values are
// dashes, negative values gaps and zero a dot.
type Linetype struct {
	Name        string
	Description string
	Pattern     []float64
}

// TextStyle is a text style table entry.
type TextStyle struct {
	Name string
	// FontFile is the font file name, such as "arial.ttf" or "txt.shx".
	FontFile string
	// Family is the TrueType family name, such as "Arial".
	Family string
	Bold   bool
	Italic bool
}

// Drawing is one drawing: its entities and the tables they use. The zero
// Drawing is an empty drawing in millimetres.
type Drawing struct {
	Units      Units
	Entities   []Entity
	Layers     []Layer
	Linetypes  []Linetype
	TextStyles []TextStyle
	// Min and Max are the drawing extents, written as the file's limits
	// and extents. Both zero means the writer computes nothing and
	// writes zero extents.
	Min, Max Point
}

// Units names the drawing unit.
type Units int

// Drawing units.
const (
	Millimeters Units = iota // the zero value
	Inches
	Points // PostScript points, 1/72 inch
)

// PerPoint returns how many drawing units one PostScript point (1/72
// inch) is.
func (u Units) PerPoint() float64 {
	switch u {
	case Inches:
		return 1.0 / 72
	case Points:
		return 1
	default:
		return 25.4 / 72
	}
}

// String returns "mm", "in" or "pt".
func (u Units) String() string {
	switch u {
	case Inches:
		return "in"
	case Points:
		return "pt"
	default:
		return "mm"
	}
}

// EnsureLayer adds a layer named name with colour c unless one with that
// name exists.
func (d *Drawing) EnsureLayer(name string, c Color) {
	for _, l := range d.Layers {
		if l.Name == name {
			return
		}
	}
	d.Layers = append(d.Layers, Layer{Name: name, Color: c})
}

// EnsureLinetype adds lt unless a linetype with its name exists.
func (d *Drawing) EnsureLinetype(lt Linetype) {
	for _, l := range d.Linetypes {
		if l.Name == lt.Name {
			return
		}
	}
	d.Linetypes = append(d.Linetypes, lt)
}

// EnsureTextStyle adds ts unless a text style with its name exists.
func (d *Drawing) EnsureTextStyle(ts TextStyle) {
	for _, s := range d.TextStyles {
		if s.Name == ts.Name {
			return
		}
	}
	d.TextStyles = append(d.TextStyles, ts)
}

// BulgeArc returns the centre, radius and start and end angles in degrees
// of the arc from p1 to p2 with the given bulge, drawn counter-clockwise
// from a1 to a2. The bulge must not be zero and p1 must differ from p2.
func BulgeArc(p1, p2 Point, bulge float64) (c Point, r, a1, a2 float64) {
	theta := 4 * math.Atan(bulge)
	chord := p1.Dist(p2)
	r = chord / (2 * math.Sin(math.Abs(theta)/2))
	mid := p1.Lerp(p2, 0.5)
	d := p2.Sub(p1).Scale(1 / chord)
	n := Point{-d.Y, d.X}
	h := r * math.Cos(theta/2)
	if bulge > 0 {
		c = mid.Add(n.Scale(h))
	} else {
		c = mid.Sub(n.Scale(h))
	}
	if bulge < 0 {
		p1, p2 = p2, p1
	}
	a1 = math.Atan2(p1.Y-c.Y, p1.X-c.X) * 180 / math.Pi
	a2 = math.Atan2(p2.Y-c.Y, p2.X-c.X) * 180 / math.Pi
	return
}
