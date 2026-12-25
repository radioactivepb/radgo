// Package drawing is a neutral 2D CAD drawing model: entities (lines,
// polylines with bulges, arcs, circles, ellipses, splines, single-line
// text and solid hatches) with their layer, colour and line style, plus
// the layer, linetype and text style tables they refer to.
//
// Use it to build a drawing in memory and hand it to a writer, such as
// [git.radon.win/radon/radgo/radlib/cad/dxf.Write], or to inspect what
// [git.radon.win/radon/radgo/radlib/cad/dxf.Read] returns. It is plain data
// with a few helpers. It does not render, measure, transform or validate
// geometry, and it does not read or write files. Do not use it as a
// general vector graphics model. To draw pictures on screen or into an
// image, use image/gfx (paths, fills, transforms, rasterisation), or
// image/svg to read and render SVG. To turn raw geometry, such as PDF paths, into clean
// lines, arcs and polylines first, use cad/cleanup.
//
// # Conventions
//
// The model follows DXF and DWG, so cad/dxf stores it without conversion:
//
//   - Coordinates and lengths are in drawing units, which [Drawing.Units]
//     names (millimetres by default). The y axis points up and angles grow
//     counter-clockwise, as in CAD and unlike screen coordinates.
//   - Arc, text rotation and oblique angles are in degrees, counter-clockwise
//     from +X. Ellipse parameters are in radians.
//   - A polyline bulge is tan(sweep/4) of the arc to the next vertex:
//     positive counter-clockwise, zero straight, 1 a half circle. [BulgeArc]
//     converts one segment to centre, radius and angles.
//   - Text alignment uses the DXF TEXT group 72/73 values ([HAlign], [VAlign]).
//   - Colours are 24-bit RGB ([Color]) plus an AutoCAD Color Index ([Style].ACI).
//     The ACI palette ([ACIColor], [NearestACI], [BaseACI]) and the standard
//     lineweights in 1/100 mm ([Lineweights], [NearestLineweight]) are here.
//
// # Quick start
//
// Make a Drawing, add the layers you use, then append entities. Every
// entity type is a pointer that implements [Entity] and embeds a [Style]:
//
//	d := &drawing.Drawing{Units: drawing.Millimeters}
//	d.EnsureLayer("WIRES", drawing.Color{R: 255})
//	d.Entities = append(d.Entities,
//		&drawing.Line{Style: drawing.Style{Layer: "WIRES"}, P2: drawing.Point{X: 100}},
//		&drawing.Circle{Style: drawing.Style{Layer: "WIRES"}, Center: drawing.Point{X: 50, Y: 50}, Radius: 10},
//	)
//	fmt.Println(len(d.Layers), len(d.Entities), d.Units) // 1 2 mm
//
// Then write it, for example with dxf.WriteFile("out.dxf", d, nil).
//
// # Validity
//
// The model does not check its values. A writer decides what to do with
// values it cannot store. cad/dxf returns an error for NaN or infinite
// numbers. It leaves out entities with no valid form, such as a polyline
// with fewer than two vertices or a circle with no positive radius. The
// field docs below give those rules.
//
// # Concurrency and ownership
//
// The package-level functions and the [Point], [Color] and [Units]
// methods are pure and safe for concurrent use. A [Drawing] is a plain
// value with exported slices, so use it from one goroutine at a time, or
// only read it from several. The Drawing holds the entity pointers and
// slices you put in it and does not copy them.
//
// # Status
//
// Experimental: the model covers what cad/dxf writes. Blocks, inserts,
// MTEXT, dimensions, 3D entities, and layers frozen in only some viewports
// are missing.
package drawing

import "math"

// Point is a 2D point or vector in drawing units, y up. The zero Point is
// the origin. The methods are pure and do not check for overflow or NaN.
type Point struct{ X, Y float64 }

// Add returns p+q.
func (p Point) Add(q Point) Point { return Point{p.X + q.X, p.Y + q.Y} }

// Sub returns p-q.
func (p Point) Sub(q Point) Point { return Point{p.X - q.X, p.Y - q.Y} }

// Scale returns p scaled by s.
func (p Point) Scale(s float64) Point { return Point{p.X * s, p.Y * s} }

// Dot returns the dot product of p and q.
func (p Point) Dot(q Point) float64 { return p.X*q.X + p.Y*q.Y }

// Cross returns the z component of the cross product of p and q: positive
// when q is counter-clockwise from p.
func (p Point) Cross(q Point) float64 { return p.X*q.Y - p.Y*q.X }

// Len returns the length of p as a vector. It uses [math.Hypot], so it
// does not overflow for large components.
func (p Point) Len() float64 { return math.Hypot(p.X, p.Y) }

// Dist returns the distance from p to q.
func (p Point) Dist(q Point) float64 { return math.Hypot(p.X-q.X, p.Y-q.Y) }

// Lerp returns the point a fraction t of the way from p to q: p at 0, q
// at 1. A t outside [0, 1] extrapolates.
func (p Point) Lerp(q Point, t float64) Point {
	return Point{p.X + (q.X-p.X)*t, p.Y + (q.Y-p.Y)*t}
}

// Style carries the attributes every entity has. The zero Style is layer
// "0", the colour index nearest to black (7, which CAD programs show as
// black or white to contrast with the background), the default
// lineweight and the ByLayer linetype.
type Style struct {
	// Layer is the layer name. Empty means "0". A name with no entry in
	// [Drawing.Layers] still works: cad/dxf adds the layer, white (ACI 7).
	Layer string
	// Color is the entity's RGB colour. It is used when ACI is zero (to
	// choose the index) and when TrueColor is set. Otherwise it is not
	// written.
	Color Color
	// ACI is the AutoCAD Color Index written to the file: 1 to 255, or
	// ACIByBlock or ACIByLayer. Zero, and any other value outside those,
	// means the index nearest to Color ([NearestACI]).
	ACI int
	// TrueColor also writes Color as a 24-bit colour (DXF group 420), in
	// DXF and DWG files of R2004 and later. It is ignored when the index is 7.
	TrueColor bool
	// LineWidth is the constant width of a [Polyline], in drawing units: it
	// is drawn that wide, whatever its Lineweight. Zero means a line drawn
	// by its Lineweight, and a negative width is an error. Entities of
	// other types ignore it, but it must be finite.
	LineWidth float64
	// Lineweight is the plotted line weight in 1/100 mm. Positive values
	// that are not one of [Lineweights] are written as the nearest
	// standard one. LineweightByLayer and LineweightByBlock are kept.
	// -3 (the DXF "default" code) and values below it mean the default
	// weight. Zero means the default weight too, or 0.00 mm when
	// Hairline is set.
	Lineweight int
	// Hairline makes a zero Lineweight the 0.00 mm weight instead of the
	// default. It has no effect on other values.
	Hairline bool
	// Linetype is a linetype name from [Drawing.Linetypes], or "ByLayer",
	// "ByBlock" or "Continuous" (any case). Empty, or a name with no
	// table entry, means ByLayer.
	Linetype string
}

// Special colour indexes and lineweights for [Style].
const (
	// ACIByBlock gives the entity the colour of the block that holds it.
	// It is written as index 0.
	ACIByBlock = -1
	// ACIByLayer gives the entity its layer's colour.
	ACIByLayer = 256

	// LineweightByLayer gives the entity its layer's lineweight.
	LineweightByLayer = -1
	// LineweightByBlock gives the entity the lineweight of its block.
	LineweightByBlock = -2
)

// Entity is any drawable object. Every entity type in this package (Line,
// Polyline, Arc, Circle, Ellipse, Spline, Text and Hatch) is a pointer
// type that implements it. Writers switch on the concrete type and reject
// others: cad/dxf returns an error for a nil entity or a type it does not
// know. A typed nil pointer (for example (*Line)(nil)) is not a nil
// entity to it: cad/dxf panics on it, so do not put one in a Drawing.
type Entity interface {
	// EntityStyle returns a pointer to the entity's own style, which the
	// caller may change in place.
	EntityStyle() *Style
}

// Line is a straight segment from P1 to P2. A zero-length line is
// allowed and written as is.
type Line struct {
	Style
	P1, P2 Point
}

// Vertex is a polyline vertex. Bulge is tan(sweep/4) of the arc from this
// vertex to the next one, positive counter-clockwise; zero is a straight
// segment, 1 a half circle and -1 a clockwise half circle. This is the
// DXF and DWG LWPOLYLINE convention. [BulgeArc] gives the arc's centre,
// radius and angles.
type Vertex struct {
	P     Point
	Bulge float64
}

// Polyline is a 2D polyline with optional arc segments. cad/dxf writes
// it as an LWPOLYLINE and leaves out polylines with fewer than two
// vertices. The Bulge of the last vertex is used only when Closed is set.
type Polyline struct {
	Style
	Vertices []Vertex
	// Closed joins the last vertex to the first, using the last
	// vertex's bulge. Do not repeat the first vertex at the end.
	Closed bool
}

// Arc is a circular arc drawn counter-clockwise from StartAngle to
// EndAngle. EndAngle may be less than StartAngle: the arc then passes
// through 0 degrees. The sweep is EndAngle-StartAngle, plus 360 when
// negative. cad/dxf writes an arc whose angles differ by 360 or more
// either way, or whose sweep is a full turn to within rounding, as a
// CIRCLE, and leaves out arcs with no positive Radius or that sweep
// nothing (equal angles, or a sliver lost to rounding).
type Arc struct {
	Style
	Center Point
	// Radius is in drawing units.
	Radius float64
	// StartAngle and EndAngle are in degrees counter-clockwise from +X.
	StartAngle, EndAngle float64
}

// Circle is a full circle. cad/dxf leaves out circles with no positive
// Radius.
type Circle struct {
	Style
	Center Point
	// Radius is in drawing units.
	Radius float64
}

// Ellipse is an ellipse or elliptical arc, drawn counter-clockwise from
// StartParam to EndParam. A point at parameter t is
// Center + MajorAxis·cos t + MinorAxis·sin t, where MinorAxis is MajorAxis
// turned 90 degrees counter-clockwise and scaled by Ratio.
//
// cad/dxf leaves out ellipses with a zero MajorAxis, a Ratio below 1e-10
// or NaN, or parameters that are equal after reducing them to [0, 2π).
// The zero Ellipse is therefore not written:
// use 0 and 2π for a full ellipse.
type Ellipse struct {
	Style
	Center Point
	// MajorAxis is the vector from Center to the end of the major axis,
	// in drawing units.
	MajorAxis Point
	// Ratio is the minor axis length divided by the major, in (0, 1].
	// cad/dxf swaps the axes (and shifts the parameters by π/2) when it
	// is greater than 1.
	Ratio float64
	// StartParam and EndParam are the eccentric anomaly in radians, not
	// the polar angle of the end points. 0 and 2π make a full ellipse, as
	// does any span of 2π or more.
	StartParam, EndParam float64
}

// Spline is a non-rational B-spline. cad/dxf leaves out splines that do
// not satisfy 1 <= Degree <= 25, len(ControlPoints) >= Degree+1,
// len(Knots) == len(ControlPoints)+Degree+1, non-decreasing knots and a
// last knot greater than the first.
//
// A chain of n cubic Bézier segments is stored with Degree 3, the 3n+1
// control points in order (shared end points once) and the clamped knots
// 0,0,0,0, 1,1,1, 2,2,2, ..., n,n,n,n.
type Spline struct {
	Style
	// Degree is the polynomial degree, 3 for cubic.
	Degree int
	// ControlPoints are in drawing units.
	ControlPoints []Point
	// Knots has len(ControlPoints)+Degree+1 values.
	Knots []float64
	// Closed sets the DXF closed flag. It does not add control points or
	// knots: they must already describe the closed curve.
	Closed bool
}

// HAlign is a horizontal text alignment, the value of DXF TEXT group 72.
// The DXF values 3 (aligned) and 4 (middle) have no constant here but are
// written as given; cad/dxf writes values outside 0 to 5 as AlignLeft.
type HAlign int

// VAlign is a vertical text alignment, the value of DXF TEXT group 73.
// cad/dxf writes values outside 0 to 3 as VAlignBaseline.
type VAlign int

// Horizontal alignments. Every one but AlignLeft positions the text by
// [Text].Align.
const (
	AlignLeft   HAlign = 0
	AlignCenter HAlign = 1
	AlignRight  HAlign = 2
	// AlignFit stretches the text between Insert and Align at its Height.
	AlignFit HAlign = 5
)

// Vertical alignments. Every one but VAlignBaseline positions the text by
// [Text].Align.
const (
	VAlignBaseline VAlign = 0
	VAlignBottom   VAlign = 1
	VAlignMiddle   VAlign = 2
	VAlignTop      VAlign = 3
)

// Text is a single line of text (a DXF TEXT entity). The DXF writer cuts
// Value at 255 characters (the limit of a TEXT entity), so split longer
// runs into several Text entities. cad/dxf leaves out text with no
// positive, finite Height or with a Value that is empty or only white
// space.
type Text struct {
	Style
	// Insert is the start of the baseline. It places left/baseline text;
	// AlignFit (and the DXF value 3, aligned) also use it as the first
	// of the two points.
	Insert Point
	// Align is the second alignment point, used when HAlign or VAlign is
	// not left/baseline. Set it to where the alignment puts the text, for
	// example the centre of the baseline for AlignCenter.
	Align Point
	// Height is the text height (DXF group 40) in drawing units; for most
	// fonts CAD programs draw capitals about this tall. Zero means the
	// height of the text style, as in DXF: the cad/dxf reader replaces it
	// with the style's fixed height when the file gives one and otherwise
	// keeps 0 (which the cad/dxf writer writes at its Options.TextHeight),
	// so code that scales or divides by Height must allow for zero.
	Height float64
	// Rotation is in degrees counter-clockwise from +X.
	Rotation float64
	// WidthScale is the width factor. Zero or negative means 1.
	WidthScale float64
	// Oblique is the slant in degrees from vertical, positive leaning
	// right.
	Oblique float64
	// Value is the text, in UTF-8.
	Value string
	// TextStyle names an entry of [Drawing.TextStyles]. Empty, or a name
	// with no entry, means "Standard".
	TextStyle string
	HAlign    HAlign
	VAlign    VAlign
	// Backwards mirrors the text left to right, and UpsideDown top to
	// bottom, each about the point that places it: left text that is
	// Backwards starts at Insert and runs against its Rotation. Between the
	// two points of AlignFit it starts at Align. A slant is mirrored too.
	// (DXF group 71, bits 2 and 4.)
	Backwards  bool
	UpsideDown bool
}

// Hatch is a solid fill bounded by one or more closed loops, filled with
// the even-odd rule, so a loop inside another makes a hole. Each loop is a
// ring of vertices like a closed [Polyline]: the last vertex joins the
// first using its bulge, and the first vertex is not repeated. cad/dxf
// drops loops with fewer than three vertices (two are allowed when one
// has a bulge, as for a circle) and leaves out a hatch with no loop left.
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

// Layer is a layer table entry. Entities refer to it by Name through
// [Style].Layer, and take its colour, lineweight and linetype where theirs
// are ByLayer ([ACIByLayer], [LineweightByLayer], an empty linetype). The
// fields after Color are zero for a plain layer: the default lineweight,
// a solid line, and on, thawed, unlocked and plotted.
//
// Layer names are case-insensitive in CAD files, and the writers keep the
// first of names that differ only in case. Two layers are special:
//
//   - Every file has a layer "0". Without an entry of that name it is
//     white and plain. The first entry named "0" gives its settings, and
//     its colour if ACI or TrueColor is set. If neither is, cad/dxf leaves
//     the layer white, and cad/dwg takes Color from the last entry named
//     "0". Layer 0 is the current layer of the
//     files, which CAD programs do not let anyone freeze, so Frozen is
//     written as Off for it.
//   - DEFPOINTS (in any case) never plots, whatever NoPlot is: AutoCAD
//     refuses a DXF file where it does. The readers report it as NoPlot,
//     in files of other programs too.
//
// The readers set ACI, so to give a layer that was read another colour,
// set ACI to zero (or to the new index) as well as changing Color.
type Layer struct {
	// Name is what [Style].Layer refers to.
	Name string
	// Color is the layer's RGB colour. It is used when ACI is zero (to
	// choose the index) and when TrueColor is set. The readers give the
	// palette colour of the index ([ACIColor]), or the true colour of a
	// DXF layer that has one.
	Color Color
	// ACI is the AutoCAD Color Index of the layer, 1 to 255. Zero, and any
	// other value outside that range (ACIByLayer and ACIByBlock, too),
	// means the index nearest to Color ([NearestACI]). The readers give the
	// index of the file, and zero when the file's is not from 1 to 255.
	ACI int
	// TrueColor also writes Color as a 24-bit colour, in DXF files of
	// R2004 and later. Unlike [Style].TrueColor, it is written with every
	// index, 7 too. An R2004 DWG file holds only the true colour, and an
	// R2000 one only the index.
	TrueColor bool
	// Lineweight is the plotted line weight in 1/100 mm of the entities
	// whose weight is LineweightByLayer. Values that are not one of
	// [Lineweights] are written as the nearest standard one
	// ([NearestLineweight]). Zero means the default weight, or 0.00 mm when
	// Hairline is set. Negative values mean the default weight:
	// LineweightByLayer and LineweightByBlock have no sense on a layer.
	Lineweight int
	// Hairline makes a zero Lineweight the 0.00 mm weight instead of the
	// default. It has no effect on other values.
	Hairline bool
	// Linetype is a linetype name from [Drawing.Linetypes] (any case) for
	// the entities whose linetype is ByLayer. Empty, "ByLayer", "ByBlock"
	// and a name with no table entry mean Continuous, a solid line. The
	// readers give the first three as empty. For a name that a file of
	// another program does not define, [git.radon.win/radon/radgo/radlib/cad/dxf.Read]
	// keeps the name and [git.radon.win/radon/radgo/radlib/cad/dwg.Read]
	// gives empty.
	Linetype string
	// Off hides the layer's entities and keeps them out of plots.
	Off bool
	// Frozen hides the layer's entities as Off does, and also takes them
	// out of regeneration, so CAD programs skip them.
	Frozen bool
	// Locked keeps the entities visible but guards them against editing.
	Locked bool
	// NoPlot keeps the entities visible on screen but out of plots.
	NoPlot bool
}

// Linetype is a linetype table entry: a repeating dash pattern.
// cad/dxf writes at most the first 12 elements, writes a pattern whose
// total length is zero as a solid line, ignores entries named ByLayer,
// ByBlock or Continuous, and returns an error if an element is NaN or
// infinite.
type Linetype struct {
	// Name is what [Style].Linetype refers to.
	Name        string
	Description string
	// Pattern is in drawing units: positive values are dashes, negative
	// values gaps and zero a dot.
	Pattern []float64
}

// TextStyle is a text style table entry. Every drawing written by
// cad/dxf also has "Standard" (arial.ttf); an entry here with that name
// is ignored.
type TextStyle struct {
	// Name is what [Text].TextStyle refers to.
	Name string
	// FontFile is the font file name, such as "arial.ttf" or "txt.shx".
	// For a bold or italic style with the regular face's file of Arial,
	// Times New Roman, Courier New, Calibri, Consolas or Verdana, the
	// writers store the file of that face, as AutoCAD does: "arialbd.ttf"
	// for "arial.ttf" and Bold.
	FontFile string
	// Family is the TrueType family name, such as "Arial". It is used
	// only when FontFile ends in ".ttf", ".ttc" or ".otf" (in any case);
	// empty means FontFile without that ending. Set it for a ".ttc", which
	// holds more than one face.
	Family string
	// Bold and Italic choose the TrueType face. They are used only when
	// FontFile ends in ".ttf", ".ttc" or ".otf".
	Bold   bool
	Italic bool
}

// Drawing is one drawing: its entities and the tables they use. The zero
// Drawing is an empty drawing in millimetres. Entities are drawn in
// order; the tables need not list every name an entity uses (see
// [Style]). Use the Ensure methods to add table entries without
// duplicates, or append to the slices directly.
type Drawing struct {
	Units      Units
	Entities   []Entity
	Layers     []Layer
	Linetypes  []Linetype
	TextStyles []TextStyle
	// Min and Max are the drawing extents in drawing units, written as
	// the file's limits and extents and used for the initial view. The
	// writer does not compute them: leave both zero for zero extents, or
	// set them from your geometry. Swapped corners are put in order.
	Min, Max Point
	// Layouts are the sheets of the drawing, in tab order after the model.
	// With none, the writers add one empty sheet named Layout1.
	Layouts []Layout
}

// Layout is a sheet (a paper space layout tab): a page of the given paper
// size that shows a window of the model at the scale that fits the window
// to the page. The entities stay in the model. A sheet that shows its
// page at full size has a window as large as its paper.
type Layout struct {
	// Name is the text on the tab. The writers replace the characters
	// AutoCAD does not allow in a name (<>/\":;?*|,=`) with underscores, cut
	// it to 255 bytes as stored, and put a number after a name that is
	// taken, without regard to case: "Page (2)".
	Name string
	// Width and Height are the paper size in drawing units, each from
	// 0.0001 to 1e9.
	Width, Height float64
	// Min and Max are the corners of the window of the model shown, in
	// any order. The window must have a width and a height.
	Min, Max Point
}

// Units names the drawing unit. The zero value is Millimeters. Values
// other than the constants below behave as Millimeters.
type Units int

// Drawing units.
const (
	Millimeters Units = iota // the zero value
	Inches
	// Points are PostScript points, 1/72 inch. DXF has no such unit, so
	// cad/dxf writes them as unitless.
	Points
)

// PerPoint returns how many drawing units one PostScript point (1/72
// inch) is: 25.4/72 for Millimeters, 1/72 for Inches and 1 for Points.
// Multiply a length in points, such as a PDF coordinate, by it to get
// drawing units.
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

// EnsureLayer appends a layer named name with colour c to d.Layers
// unless a layer with exactly that name (case-sensitive) exists; an
// existing layer keeps its colour. It takes linear time in the number of
// layers. To give a layer other settings, append a [Layer] to d.Layers, or
// change the entry. d must not be nil.
func (d *Drawing) EnsureLayer(name string, c Color) {
	for _, l := range d.Layers {
		if l.Name == name {
			return
		}
	}
	d.Layers = append(d.Layers, Layer{Name: name, Color: c})
}

// EnsureLinetype appends lt to d.Linetypes unless a linetype with
// exactly its name (case-sensitive) exists. The new entry shares
// lt.Pattern with the caller. d must not be nil.
func (d *Drawing) EnsureLinetype(lt Linetype) {
	for _, l := range d.Linetypes {
		if l.Name == lt.Name {
			return
		}
	}
	d.Linetypes = append(d.Linetypes, lt)
}

// EnsureTextStyle appends ts to d.TextStyles unless a text style with
// exactly its name (case-sensitive) exists. d must not be nil.
func (d *Drawing) EnsureTextStyle(ts TextStyle) {
	for _, s := range d.TextStyles {
		if s.Name == ts.Name {
			return
		}
	}
	d.TextStyles = append(d.TextStyles, ts)
}

// BulgeArc returns the centre c, radius r and start and end angles a1
// and a2 of the polyline arc segment from p1 to p2 with the given bulge
// (see [Vertex]). The angles are in degrees in [-180, 180], and the arc
// runs counter-clockwise from a1 to a2, as an [Arc] does. For a negative
// bulge (a clockwise segment) a1 is therefore the angle of p2 and a2 that
// of p1.
//
// The bulge must not be zero and p1 must differ from p2. BulgeArc does
// not check this: a zero bulge gives an infinite radius and equal points
// give NaN. It does not panic.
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
