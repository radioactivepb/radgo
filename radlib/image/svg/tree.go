package svg

import (
	"image"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/image/gfx/colorglyph"
	"git.radon.win/radon/radgo/radlib/image/gfx/filtergraph"
)

// A Document is a parsed and resolved SVG image: a tree of groups,
// paths and images in which styles, units, references (use, paint
// servers, clip paths, masks, markers) and text have been resolved, so
// that rendering only draws. Callers may walk or change the tree, or
// render it with their own backend.
//
// What several shapes refer to can be in the tree once: a ClipPath, Mask,
// Pattern or gradient, its Stops, and the picture of an Image. To change it
// for one shape, give that shape a changed copy.
//
// A new Group needs a Transform (gfx.Identity) and an Opacity, a new Fill or
// Stroke an Opacity, and a new gradient or Pattern a Transform: with their
// zero values nothing is drawn.
//
// Rendering doesn't change a document, so several goroutines may render one
// at a time, as long as none changes it.
type Document struct {
	// Width and Height are the image's intrinsic size in CSS px: that of the
	// <svg>'s width and height. Without them it is the viewBox's, or, if only
	// one is missing, follows from the other by the viewBox's ratio. Without a
	// viewBox a missing one is 300 or 150, as in browsers. Percentages are of
	// the viewBox's size, or of 300 by 150.
	Width, Height float64
	// Root holds the content, in a coordinate system of Width by Height
	// px (the viewBox transform is part of Root's Transform).
	//
	// Experimental: the render tree may still change.
	Root *Group
	// Source is the parsed document the tree was built from. The tree
	// doesn't follow edits of it; Build makes a new one.
	//
	// Experimental: how elements are edited may still change.
	Source *Element
}

// A Node is a *Group, *Path, *Image or *Glyph. Later versions may add
// kinds, so a type switch needs a default.
//
// Experimental: the render tree may still change.
type Node interface {
	isNode()
}

// A Group is a container whose children are drawn in order and then
// composited together, possibly through an offscreen layer.
//
// Experimental: the render tree may still change.
type Group struct {
	ID string
	// Transform maps the group's coordinates to its parent's.
	Transform gfx.Affine
	// Opacity is the group opacity, from 0 to 1.
	Opacity float64
	// BlendMode composites the group onto what is below it.
	BlendMode gfx.BlendMode
	// Isolate creates an isolated group (isolation: isolate).
	Isolate bool
	// ClipPath, Mask and Filters, when set, apply to the group as a
	// whole, in the order filter, clip, mask.
	ClipPath *ClipPath
	Mask     *Mask
	// Filters are applied one after another.
	//
	// Experimental: as package filtergraph is.
	Filters []*Filter

	Children []Node
	// Text holds, for a group made from a <text> element, its
	// characters in logical order, after white space handling, for
	// search and accessibility; "" for other groups. The group's
	// children draw the text as outlines, and colour glyphs (emoji) as
	// Glyph nodes.
	Text string

	// markerAt is where a marker is whose size is in stroke widths, in the
	// coordinates of the parent.
	markerAt *gfx.Point
}

func (*Group) isNode() {}

// needsLayer reports whether the group must be drawn offscreen.
func (g *Group) needsLayer() bool {
	return g.Opacity < 1 || g.BlendMode != gfx.SrcOver || g.Isolate || g.ClipPath != nil || g.Mask != nil || len(g.Filters) > 0
}

// A Path is a filled and stroked shape.
//
// Experimental: the render tree may still change.
type Path struct {
	ID string
	// Data is the outline in the parent group's coordinates.
	Data *gfx.Path
	// Fill and Stroke are nil when the shape is not filled or stroked.
	Fill   *Fill
	Stroke *Stroke
	// Markers holds the shape's markers, in the same coordinates as
	// Data, or nil.
	Markers *Group
	// Order is the order fill, stroke and markers are painted in
	// (paint-order).
	Order PaintOrder
	// Aliased turns anti-aliasing off (shape-rendering: crispEdges or
	// optimizeSpeed).
	Aliased bool

	// fixedStroke is vector-effect: non-scaling-stroke, and fixedDash that
	// the dashes are in parts of the path's length. The finished tree has
	// the path in coordinates where the stroke is right.
	fixedStroke, fixedDash bool
}

func (*Path) isNode() {}

// A PaintOrder is an order in which a shape's fill, stroke and markers
// are painted, from the paint-order property. The zero value is the
// default: fill, then stroke, then markers.
//
// Experimental: the render tree may still change.
type PaintOrder uint8

// The paint orders.
const (
	FillStrokeMarkers PaintOrder = iota
	FillMarkersStroke
	StrokeFillMarkers
	StrokeMarkersFill
	MarkersFillStroke
	MarkersStrokeFill
)

// A PaintPart is the fill, stroke or markers of a shape.
//
// Experimental: the render tree may still change.
type PaintPart uint8

// The parts of a shape, as PaintOrder.Parts lists them.
const (
	PartFill PaintPart = iota
	PartStroke
	PartMarkers
)

var paintOrders = [...][3]PaintPart{
	{PartFill, PartStroke, PartMarkers},
	{PartFill, PartMarkers, PartStroke},
	{PartStroke, PartFill, PartMarkers},
	{PartStroke, PartMarkers, PartFill},
	{PartMarkers, PartFill, PartStroke},
	{PartMarkers, PartStroke, PartFill},
}

// Parts returns the parts in painting order.
func (o PaintOrder) Parts() [3]PaintPart {
	if int(o) >= len(paintOrders) {
		o = 0
	}
	return paintOrders[o]
}

// A Fill paints the inside of a path.
//
// Experimental: the render tree may still change.
type Fill struct {
	Paint   Paint
	Opacity float64
	Rule    gfx.FillRule
}

// A Stroke paints the outline of a path.
//
// Experimental: the render tree may still change.
type Stroke struct {
	Paint   Paint
	Opacity float64
	gfx.StrokeStyle
}

// A Paint is a Color, *LinearGradient, *RadialGradient or *Pattern. Later
// versions may add kinds, so a type switch needs a default.
//
// Experimental: the render tree may still change.
type Paint interface {
	isPaint()
}

// Color is a solid color paint.
//
// Experimental: the render tree may still change.
type Color struct{ gfx.Color }

func (Color) isPaint() {}

// A Stop is a gradient stop: an offset from 0 to 1 and a color, with
// stop-opacity already applied.
//
// Experimental: the render tree may still change.
type Stop struct {
	Offset float64
	Color  gfx.Color
}

// A LinearGradient paints along the line from (X1, Y1) to (X2, Y2),
// in the coordinates given by Transform applied to the user space of
// the painted element (objectBoundingBox units are resolved into
// Transform).
//
// Experimental: the render tree may still change.
type LinearGradient struct {
	ID             string
	X1, Y1, X2, Y2 float64
	Transform      gfx.Affine
	Spread         gfx.Spread
	Stops          []Stop
	// LinearRGB interpolates the stops in linear light
	// (color-interpolation: linearRGB).
	LinearRGB bool
}

func (*LinearGradient) isPaint() {}

// A RadialGradient paints between the focal circle (FX, FY, FR) and
// the end circle (CX, CY, R).
//
// Experimental: the render tree may still change.
type RadialGradient struct {
	ID         string
	CX, CY, R  float64
	FX, FY, FR float64
	Transform  gfx.Affine
	Spread     gfx.Spread
	Stops      []Stop
	LinearRGB  bool // as in LinearGradient
}

func (*RadialGradient) isPaint() {}

// A Pattern paints a tile repeated across the plane. The tile covers
// Rect in pattern coordinates, which Transform maps to the painted
// element's user space; Root is drawn in pattern coordinates.
//
// Experimental: the render tree may still change.
type Pattern struct {
	ID        string
	Rect      gfx.Rect
	Transform gfx.Affine
	Root      *Group
}

func (*Pattern) isPaint() {}

// An Image draws a raster image or a nested SVG document into View.
//
// Experimental: the render tree may still change.
type Image struct {
	ID string
	// View is the area the image is fitted into, in the parent group's
	// coordinates, after preserveAspectRatio: the image's full size is
	// drawn at View, and Clip, when not empty, clips it.
	View gfx.Rect
	Clip gfx.Rect
	// Box is the element's x, y, width and height: its bounding box.
	Box gfx.Rect
	// Raster or SVG holds the image.
	Raster image.Image
	SVG    *Document
	// Pixelated selects nearest-neighbour scaling (image-rendering).
	Pixelated bool

	src *loaded // the loaded file, shared by the images that show it
}

func (*Image) isNode() {}

// A Glyph is one colour glyph of a text element, such as an emoji: a
// COLR paint or a bitmap from the font, painted at the resolution it is
// drawn at.
//
// Experimental: new in 0.4.
//
// Experimental: the render tree may still change.
type Glyph struct {
	// Font and ID name the glyph. Font.Draw paints it; Font.Color and
	// Font.Sfnt give a renderer of its own what it needs.
	Font *colorglyph.Font
	ID   sfnt.GlyphID
	// Size is the em size of the glyph in its own coordinates, where the
	// pen is at the origin on the baseline and y points down.
	Size float64
	// Transform maps the glyph's coordinates to the parent group's.
	Transform gfx.Affine
	// Foreground is the text colour, which a font can use in a colour
	// glyph; most emoji do not.
	Foreground gfx.Color
	// Opacity, from 0 to 1, is that of the text's fill or stroke.
	Opacity float64
}

func (*Glyph) isNode() {}

// A ClipPath clips a group to the union of its shapes.
//
// Experimental: the render tree may still change.
type ClipPath struct {
	ID string
	// Transform maps the clip path's coordinates to the clipped group's.
	Transform gfx.Affine
	// ClipPath, when set, clips the clip path itself.
	ClipPath *ClipPath
	// Root holds paths (filled with their clip-rule), glyphs (which
	// clip to their coverage) and groups.
	Root *Group
}

// A Mask modulates a group by the luminance or alpha of its content.
//
// Experimental: the render tree may still change.
type Mask struct {
	ID string
	// Rect bounds the mask in the masked group's coordinates.
	Rect gfx.Rect
	// Alpha selects mask-type: alpha instead of luminance.
	Alpha bool
	// LinearRGB computes luminance from linear-light values
	// (color-interpolation: linearRGB on the mask).
	LinearRGB bool
	// Mask, when set, masks the mask itself.
	Mask *Mask
	Root *Group
}

// A Filter is an SVG filter or a CSS filter function, applied to the
// group's rendering.
//
// Experimental: as package filtergraph is.
//
// Experimental: the render tree may still change.
type Filter struct {
	// ID is the <filter> element's id; "" for a filter function.
	ID string
	// Rect is the filter region in the filtered group's coordinates. For
	// a filter function, which has none, it is a box large enough for
	// everything the function draws.
	Rect gfx.Rect
	// Graph holds the primitives, in the group's coordinates. Its
	// feImage ops that draw an element do so with RenderNode when the
	// graph is applied directly; Document.Render instead draws what their
	// Content refers to within its own budgets and nesting limit, which
	// untrusted input needs. An op of your own is a new filtergraph.Image
	// without that Content.
	Graph *filtergraph.Graph

	// grow is, for a filter function, the box that its result stays in for
	// content in a box.
	grow func(gfx.Rect) gfx.Rect
}

// moveTo makes a filter function's box that for content in box.
func (f *Filter) moveTo(box gfx.Rect) {
	f.Rect = f.grow(box)
	g := *f.Graph
	g.Region = f.Rect
	f.Graph = &g
}
