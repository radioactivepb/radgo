// Package displaylist records what a web page or a widget tree paints, as
// data that a renderer draws later, possibly in another process.
//
// EXPERIMENTAL, WORK IN PROGRESS: unimplemented API sketch; every function panics, so do not use it in applications.
//
// Status: API SKETCH under review. Every function panics; nothing may
// import the package until the sketch is approved. DESIGN.md in this
// directory is the canonical description of the display list, which
// web/layout, niton and radui-go gfx/gpu link to.
//
// # What it is for
//
// A producer (a page's paint phase, later radui widgets) records drawing
// commands into immutable Pictures, places them with a flat paint-ordered
// list of Layers that point into three property trees (spatial: transforms
// and scrolling; clip; effect: opacity, blend, filters), and keeps the
// images, fonts and paths they use in a Store. It sends changes as
// Transactions. A renderer draws the resulting Scene: radui-go gfx/gpu is
// the product renderer, and Replay onto a gfx.Canvas is the CPU test
// oracle whose output defines what every command means.
//
// Use it when drawing must be retained (re-composited on scroll or
// animation without repainting), sent across a process boundary, or drawn
// by the GPU renderer. Do not use it for one-off CPU drawing into an
// image: draw on a gfx.Surface directly.
//
// # Quick start
//
//	scene := displaylist.NewScene()
//	scene.SetViewport(image.Pt(800, 600), 2) // device px, device px per CSS px
//	c := scene.NewClient(displaylist.DefaultQuota)
//	rec := displaylist.NewRecorder(c.Store())
//	rec.FillRect(gfx.Rect{X: 10, Y: 10, W: 100, H: 50}, displaylist.Solid(gfx.RGB(200, 40, 40)))
//	pic, _ := rec.Finish()
//	tx := &displaylist.Transaction{
//		Pictures: map[displaylist.PictureID]*displaylist.Picture{1: pic},
//		Layers:   []displaylist.Layer{{ID: 1, Content: 1}},
//	}
//	damage, _ := c.Apply(tx)        // device-pixel rectangles that changed
//	want := gfx.NewSurface(800, 600)
//	_ = displaylist.Replay(want, scene) // the oracle
//	// got := a renderer's output; then:
//	// diff, ok := displaylist.Compare(want, got, displaylist.DefaultTolerance)
//
// # Units and spaces
//
// Pictures, nodes and hit regions are in CSS px, in the space of the
// Layer's spatial node. The Scene's viewport scale (device px per CSS
// px, owned by the browser through SetViewport) maps the root spatial
// space to device px. Viewport size, damage rectangles, HitTest points and
// DrawMask offsets are device px. Angles are radians.
//
// # Concurrency
//
// A Recorder, a Client and a Store are used by one goroutine at a time.
// A finished Picture is immutable and may be shared and read by any
// number of goroutines. A Scene may be read (Replay, HitTest, a
// renderer's frame) while no Client.Apply runs; callers serialise the two.
//
// Experimental: API sketch under review; every function panics. DESIGN.md is the specification of intent.
package displaylist

import (
	"image"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

const sketch = "displaylist: API sketch, not implemented"

// Version is the binary encoding version. DecodeTransaction rejects
// other values.
const Version = 1

// ClientID names one producer in a Scene, such as a tab's renderer
// process or the browser's own UI. Every other ID is local to its client:
// two clients may both use ImageID 1 without conflict.
type ClientID uint32

// Identifiers, local to a client. Zero means none (or, for SpatialID,
// ClipID and EffectID, the client's root node). An ID is unique per kind
// and must not be reused while a Transaction naming the old object may
// still be in flight.
type (
	ImageID   uint32
	FontID    uint32
	PathID    uint32
	PictureID uint32
	LayerID   uint32
	SpatialID uint32
	ClipID    uint32
	EffectID  uint32
)

// HitTag is the producer's name for a hit region, such as a DOM node id in
// the low 48 bits and a part (border box, scrollbar thumb) above. It is
// opaque to this package.
type HitTag uint64

// Matrix is a 4×4 transform in column-major order, mapping a point
// (x, y, 0, 1) of a child space to its parent space. The zero value is the
// identity. Version 1 accepts only 2D affine matrices (see Affine);
// decoding rejects others, so 3D transforms can come later without an
// encoding change.
type Matrix [16]float64

// MatrixOf returns the Matrix of a 2D affine transform.
func MatrixOf(a gfx.Affine) Matrix { panic(sketch) }

// Affine returns m as a 2D affine transform, and false if m has a 3D or
// perspective part. The zero Matrix gives the identity.
func (m Matrix) Affine() (gfx.Affine, bool) { panic(sketch) }

// RRect is a rectangle with per-corner elliptical radii in CSS order
// (top-left, top-right, bottom-right, bottom-left), in the current user
// space. Radii are already scaled down so that adjacent corners do not
// overlap (CSS Backgrounds 3, 5.5); zero Radii make a plain rectangle.
type RRect struct {
	Rect  gfx.Rect
	Radii [4]gfx.Point
}

// Paint is what a primitive is filled with. Kind chooses the form; the
// other forms' fields are ignored. The zero value is transparent black,
// which paints nothing. Unlike gfx.Paint it holds no pixels, so it can be
// encoded.
type Paint struct {
	Kind     PaintKind
	Color    gfx.Color // PaintColor: straight 8-bit sRGB
	Gradient *Gradient // PaintLinear, PaintRadial, PaintConic; not modified after recording
	Image    ImagePaint
}

// Solid returns a Paint of one colour.
func Solid(c gfx.Color) Paint { return Paint{Kind: PaintColor, Color: c} }

// PaintKind selects the form of a Paint.
type PaintKind uint8

// Paint kinds.
const (
	PaintColor PaintKind = iota
	PaintLinear
	PaintRadial
	PaintConic
	PaintImage
)

// Gradient is a linear (Start to End), radial (two circles, gfx's model)
// or conic (Center, Angle radians from +x, clockwise) gradient in user
// space. Stops are interpolated in premultiplied sRGB, as CSS and gfx do.
type Gradient struct {
	Start, End gfx.Point
	C0, C1     gfx.Point
	R0, R1     float64
	Center     gfx.Point
	Angle      float64
	Stops      []gfx.Stop
	Spread     gfx.Spread
}

// ImagePaint paints an image. Transform maps image pixels to user space
// (the zero value is the identity). Repeat tiles it as CSS
// background-repeat does; Spacing adds gaps between tiles
// (background-repeat: space), in user space.
type ImagePaint struct {
	Image            ImageID
	Transform        gfx.Affine
	RepeatX, RepeatY bool
	Spacing          gfx.Point
	Sampling         Sampling
}

// Sampling is image filtering (CSS image-rendering).
type Sampling uint8

// Sampling modes. The zero value is Linear.
const (
	// Linear is bilinear filtering, clamped to the image edge.
	Linear Sampling = iota
	// Nearest picks the nearest pixel (image-rendering: pixelated).
	Nearest
	// Smooth is Linear on the mipmap level MipLevel chooses from the
	// draw's device scale; both the oracle and the GPU use MipChain's
	// levels, so they agree exactly.
	Smooth
)

// Stroke describes a stroked path. Width and dash lengths are in user
// space; the zero value strokes nothing (width 0).
type Stroke struct {
	Width      float64
	Join       gfx.Join
	Cap        gfx.Cap
	MiterLimit float64 // 0 means 10, as in gfx
	Dash       []float64
	DashOffset float64
}

// BorderStyle is a CSS border-style.
type BorderStyle uint8

// Border styles; the zero value paints nothing.
const (
	BorderNone BorderStyle = iota
	BorderSolid
	BorderDashed
	BorderDotted
	BorderDouble
	BorderGroove
	BorderRidge
	BorderInset
	BorderOutset
)

// Border is a CSS border: the ring between Outer and Outer shrunk by
// Widths (top, right, bottom, left), each side with its own colour and
// style, sides meeting on the corner diagonals as in browsers.
type Border struct {
	Outer  RRect
	Widths [4]float64
	Colors [4]gfx.Color
	Styles [4]BorderStyle
}

// BoxShadow is a CSS box-shadow. Outer shadows paint only outside Box,
// inset ones only inside it. Blur is the CSS blur radius (sigma =
// Blur/2), clamped to the client's Quota.MaxBlurSigma.
type BoxShadow struct {
	Box    RRect
	Offset gfx.Point
	Blur   float64
	Spread float64
	Color  gfx.Color
	Inset  bool
}

// Glyph is one positioned glyph: the pen position on the baseline, in
// user space (CSS px).
type Glyph struct {
	ID   uint16 // sfnt.GlyphID
	X, Y float64
}

// GlyphRun is shaped text in one font, size and colour. The run's Glyphs
// slice is owned by the Recorder after DrawGlyphs.
type GlyphRun struct {
	Font   FontID
	Size   float64 // em size in user space (CSS px)
	Glyphs []Glyph
	Color  gfx.Color // fill, and the foreground of COLR glyphs
	Flags  GlyphFlags
}

// GlyphFlags are synthetic styles.
type GlyphFlags uint8

// Glyph flags.
const (
	SyntheticBold GlyphFlags = 1 << iota
	SyntheticOblique
)

// FilterOp is one CSS filter function, as data (gfx.Filter is opaque).
// Amount is the function's argument (1 = 100%; radians for hue-rotate;
// for blur, sigma in user space, clamped to Quota.MaxBlurSigma in device
// px).
type FilterOp struct {
	Kind   FilterKind
	Amount float64
	Offset gfx.Point   // drop-shadow, user space
	Color  gfx.Color   // drop-shadow
	Matrix [20]float64 // FilterMatrix, the feColorMatrix layout
}

// FilterKind names a filter function.
type FilterKind uint8

// Filter functions.
const (
	FilterBlur FilterKind = iota
	FilterBrightness
	FilterContrast
	FilterGrayscale
	FilterHueRotate
	FilterInvert
	FilterOpacity
	FilterSaturate
	FilterSepia
	FilterDropShadow
	FilterMatrix
)

// Filter is a filter chain, applied in order. Nil is no filter.
type Filter []FilterOp

// Gfx converts the chain for the CPU oracle, with lengths scaled by
// scale (device px per user unit).
func (f Filter) Gfx(scale float64) gfx.Filter { panic(sketch) }

// LayerParams make a drawing group inside a Picture (gfx SaveLayer): the
// group is drawn offscreen, filtered, then composited with 1-Transparency
// and Blend. The zero value is an isolated group with no effect. Bounds,
// when not empty, promises that nothing in the group paints outside it
// (user space); renderers size the offscreen buffer from it, and the area
// counts against Quota.MaxOffscreenArea.
type LayerParams struct {
	Transparency float64 // 1 - opacity, so the zero value is opaque
	Blend        gfx.BlendMode
	Filter       Filter
	Bounds       gfx.Rect
}

// ChunkKey names a run of commands for invalidation: the producer's stable
// identity for what painted them (a DOM node and paint phase, a widget).
type ChunkKey uint64

// Recorder builds one Picture. Its methods mirror gfx.Canvas so that a
// recording Canvas adapter is a thin layer. State (transform, clip, alpha,
// blend mode) starts as identity, the layer's clip, opaque and SrcOver;
// Save/Restore and PushLayer/PopLayer must balance before Finish. Not safe
// for concurrent use. Methods record only; errors are reported by Finish.
type Recorder struct{ _ [0]func() }

// NewRecorder starts a Picture whose resource IDs refer to st.
func NewRecorder(st *Store) *Recorder { panic(sketch) }

// Save pushes transform, clip, alpha and blend mode.
func (r *Recorder) Save() { panic(sketch) }

// Restore pops what Save pushed. Finish reports an unmatched Restore.
func (r *Recorder) Restore() { panic(sketch) }

// Concat applies m before the current transform.
func (r *Recorder) Concat(m gfx.Affine) { panic(sketch) }

// SetTransform replaces the current transform, relative to the Picture's
// own space (not the device, unlike gfx.Surface).
func (r *Recorder) SetTransform(m gfx.Affine) { panic(sketch) }

// SetAlpha sets the global alpha (0 to 1) for later draws, as
// gfx.Canvas.SetAlpha.
func (r *Recorder) SetAlpha(a float64) { panic(sketch) }

// SetBlendMode sets the blend mode for later draws.
func (r *Recorder) SetBlendMode(m gfx.BlendMode) { panic(sketch) }

// ClipRect intersects the clip with a rectangle in user space.
func (r *Recorder) ClipRect(rect gfx.Rect) { panic(sketch) }

// ClipRRect intersects the clip with a rounded rectangle (anti-aliased).
func (r *Recorder) ClipRRect(rr RRect) { panic(sketch) }

// ClipPath intersects the clip with the inside of a path (anti-aliased,
// the path's fill rule).
func (r *Recorder) ClipPath(p PathID) { panic(sketch) }

// ResetClip resets the clip to the Picture's base clip: the clip of the
// Layer that shows it. (gfx.Surface resets to the whole surface; for a
// Picture that is the root layer of a window the two agree.)
func (r *Recorder) ResetClip() { panic(sketch) }

// PushLayer starts a drawing group composited at PopLayer.
func (r *Recorder) PushLayer(lp LayerParams) { panic(sketch) }

// PopLayer ends the group PushLayer started.
func (r *Recorder) PopLayer() { panic(sketch) }

// FillRect fills a rectangle.
func (r *Recorder) FillRect(rect gfx.Rect, p Paint) { panic(sketch) }

// FillRRect fills a rounded rectangle.
func (r *Recorder) FillRRect(rr RRect, p Paint) { panic(sketch) }

// FillPath fills an interned path with its fill rule.
func (r *Recorder) FillPath(path PathID, p Paint) { panic(sketch) }

// StrokePath strokes an interned path.
func (r *Recorder) StrokePath(path PathID, s Stroke, p Paint) { panic(sketch) }

// DrawBorder paints a CSS border.
func (r *Recorder) DrawBorder(b Border) { panic(sketch) }

// DrawBoxShadow paints a CSS box-shadow.
func (r *Recorder) DrawBoxShadow(s BoxShadow) { panic(sketch) }

// DrawShadow paints a path's blurred shadow, as gfx.Canvas.DrawShadow:
// offset and blur (sigma) in device px.
func (r *Recorder) DrawShadow(path PathID, offset gfx.Point, blur float64, c gfx.Color) {
	panic(sketch)
}

// DrawGlyphs paints a glyph run. Placement follows PlaceGlyphs.
func (r *Recorder) DrawGlyphs(g GlyphRun) { panic(sketch) }

// DrawMask paints p through an A8 image placed with its pixel (0, 0) at
// device pixel (x, y) from where the Picture's origin lands (rounded to
// a whole device pixel), ignoring every other transform, as
// gfx.Canvas.DrawMask does. This is how radui's cached glyphs record.
func (r *Recorder) DrawMask(mask ImageID, x, y int, p Paint) { panic(sketch) }

// DrawImage draws the src rectangle of an image (image pixels) into dst
// (user space).
func (r *Recorder) DrawImage(id ImageID, src, dst gfx.Rect, s Sampling) { panic(sketch) }

// BackdropFilter filters what is already drawn inside rr.
func (r *Recorder) BackdropFilter(rr RRect, f Filter) { panic(sketch) }

// HitRegion records that rr, under the current transform and clip, hits
// as tag. Rasterizers ignore it; paint order gives z order.
func (r *Recorder) HitRegion(tag HitTag, rr RRect) { panic(sketch) }

// BeginChunk starts a new invalidation chunk; commands up to the next
// BeginChunk or Finish belong to it. Commands before the first
// BeginChunk are in chunk 0.
func (r *Recorder) BeginChunk(k ChunkKey) { panic(sketch) }

// Finish returns the recorded Picture. It fails on unbalanced state, an
// ID unknown to the Store, or a non-finite coordinate. The Recorder must
// not be used afterwards.
func (r *Recorder) Finish() (*Picture, error) { panic(sketch) }

// Picture is an immutable recorded command stream, stored as float32 in
// the space of the Layer that shows it. Safe for concurrent reads.
type Picture struct{ _ [0]func() }

// Bounds is the union of what the Picture can paint, in its own space,
// including blur and shadow spread.
func (p *Picture) Bounds() gfx.Rect { panic(sketch) }

// Chunks lists the invalidation chunks in paint order.
func (p *Picture) Chunks() []Chunk { panic(sketch) }

// Visit calls v for each command in order. It returns v's first error
// only if v is a VisitorErr; plain Visitors cannot fail.
func (p *Picture) Visit(v Visitor) error { panic(sketch) }

// Chunk is a run of commands with its paint bounds and a hash of its
// encoded commands and of the generations of the resources it uses. The
// hash is computed locally (by Finish or DecodeTransaction), never taken
// from the sender.
type Chunk struct {
	Key    ChunkKey
	Bounds gfx.Rect
	Hash   uint64
}

// Visitor receives a Picture's commands, one method per Recorder method.
// The GPU renderer, the oracle and the hit tester implement it.
type Visitor interface {
	Save()
	Restore()
	Concat(gfx.Affine)
	SetTransform(gfx.Affine)
	SetAlpha(float64)
	SetBlendMode(gfx.BlendMode)
	ClipRect(gfx.Rect)
	ClipRRect(RRect)
	ClipPath(PathID)
	ResetClip()
	PushLayer(LayerParams)
	PopLayer()
	FillRect(gfx.Rect, Paint)
	FillRRect(RRect, Paint)
	FillPath(PathID, Paint)
	StrokePath(PathID, Stroke, Paint)
	DrawBorder(Border)
	DrawBoxShadow(BoxShadow)
	DrawShadow(path PathID, offset gfx.Point, blur float64, c gfx.Color)
	DrawGlyphs(GlyphRun)
	DrawMask(mask ImageID, x, y int, p Paint)
	DrawImage(id ImageID, src, dst gfx.Rect, s Sampling)
	BackdropFilter(RRect, Filter)
	HitRegion(HitTag, RRect)
}

// VisitorErr is a Visitor that can stop a Visit early.
type VisitorErr interface {
	Visitor
	Err() error
}

// Format is an image pixel format.
type Format uint8

// Image formats.
const (
	BGRA8Premul   Format = iota // gfx.Surface's layout, sRGB-encoded
	A8                          // coverage or alpha only (DrawMask)
	RGBA16FPremul               // later: wide gamut, extended sRGB-encoded
)

// Image is decoded pixels, colour-converted to sRGB before it is added.
// The Store owns Pix once added; the caller must not change it.
type Image struct {
	W, H   int
	Format Format
	Stride int // bytes per row
	Pix    []byte
	Opaque bool // every alpha is 255; renderers may skip blending
}

// MipChain returns the mipmap levels of img (level 0 is img), each half
// the size of the one before, box-filtered in premultiplied sRGB-encoded
// space. The oracle and the GPU both use these levels for Smooth.
func MipChain(img *Image) []*Image { panic(sketch) }

// MipLevel returns the level Smooth samples when an image is drawn with
// device scale s (device px per image px along the more minified axis):
// 0 for s >= 1, else floor(log2(1/s)), capped at the last level.
func MipLevel(s float64, levels int) int { panic(sketch) }

// Store holds one client's resources. Each resource has a generation that
// changes when its content changes, so caches can tell. A resource is
// freed when it has been removed and no Picture in the Scene or in a
// Transaction in flight names it. Not safe for concurrent use.
type Store struct{ _ [0]func() }

// AddImage adds an image and returns its ID. It fails when the client's
// Quota.MaxImageBytes would be exceeded.
func (s *Store) AddImage(img *Image) (ImageID, error) { panic(sketch) }

// UpdateImage replaces the pixels in r (an animation frame, progressive
// decode) and bumps the generation.
func (s *Store) UpdateImage(id ImageID, r image.Rectangle, pix []byte, stride int) error {
	panic(sketch)
}

// RemoveImage drops an image once nothing in flight uses it.
func (s *Store) RemoveImage(id ImageID) { panic(sketch) }

// AddFont registers font file data (TTF, OTF, or a collection with
// index). Glyph outlines come from font/sfnt and colour glyphs from
// font/color. data is owned by the Store.
func (s *Store) AddFont(data []byte, index int) (FontID, error) { panic(sketch) }

// RemoveFont drops a font.
func (s *Store) RemoveFont(id FontID) { panic(sketch) }

// AddPath interns a copy of p; renderers cache its coverage by ID.
func (s *Store) AddPath(p *gfx.Path) (PathID, error) { panic(sketch) }

// RemovePath drops a path.
func (s *Store) RemovePath(id PathID) { panic(sketch) }

// SpatialNode is a node of a client's spatial tree. A Transform node maps
// its space to the parent's by Matrix. A Scroll node is a scroll
// container: its children move by -Offset, and everything under it is
// clipped to Viewport (in the parent's space), because in CSS whatever
// scrolls with a container is also clipped by it. Content positioned
// outside a scroller (fixed, or absolute with a containing block above
// it) simply uses a spatial node that is not under the Scroll node.
type SpatialNode struct {
	ID     SpatialID
	Parent SpatialID // 0: the client's root (the embedding layer's space)
	Kind   SpatialKind
	Matrix Matrix // Transform: zero value is the identity

	Viewport    gfx.Rect  // Scroll: the scrollport, parent space
	ContentSize gfx.Point // Scroll: for clamping Offset and scroll routing
	Offset      gfx.Point // Scroll: scroll position, clamped to [0, ContentSize-Viewport.Size]
}

// SpatialKind is the kind of a SpatialNode.
type SpatialKind uint8

// Spatial node kinds.
const (
	Transform SpatialKind = iota
	Scroll
)

// ClipNode is a node of a client's clip tree: Shape, in the space of
// Spatial, intersected with the parent's clip.
type ClipNode struct {
	ID      ClipID
	Parent  ClipID
	Spatial SpatialID
	Shape   RRect
	Path    PathID // when set, clip to this path instead of Shape
}

// EffectNode is a node of a client's effect tree: a group composited with
// 1-Transparency, Blend and Filter, its filter lengths in the space of
// Spatial, its output clipped by Clip. Backdrop filters what is behind
// the group inside Clip. The zero value (apart from ID) has no effect.
type EffectNode struct {
	ID           EffectID
	Parent       EffectID
	Spatial      SpatialID
	Clip         ClipID
	Transparency float64 // 1 - opacity
	Blend        gfx.BlendMode
	Filter       Filter
	Backdrop     Filter
}

// Layer is one entry of a client's paint-ordered layer list: a Picture
// drawn in the space of Spatial, clipped by Clip (and by the Viewports of
// Scroll nodes above Spatial), inside the group of Effect. Layers that
// share an effect node must be contiguous in the list, and so must each
// effect's whole subtree, so groups open and close in order.
type Layer struct {
	ID      LayerID
	Content PictureID // 0 for a layer that only embeds
	Spatial SpatialID
	Clip    ClipID
	Effect  EffectID
	Flags   LayerFlags
	Embed   ClientID // when set, draws that client's layers here (iframes, tabs)
}

// LayerFlags are renderer hints.
type LayerFlags uint8

// Layer flags.
const (
	LayerOpaque    LayerFlags = 1 << iota // Content covers its bounds opaquely
	LayerComposite                        // keep a cached texture (will-change, video, scrolling)
)

// Transaction is one atomic update from a client. Node and picture
// entries replace those with the same ID; a nil Layers keeps the layer
// list, a non-nil one replaces it. The viewport size and scale are not
// part of it: the browser owns them (Scene.SetViewport).
type Transaction struct {
	Epoch     uint64 // must be one more than the client's last
	Resources ResourceUpdates
	Pictures  map[PictureID]*Picture
	Spatial   []SpatialNode
	Clips     []ClipNode
	Effects   []EffectNode
	Layers    []Layer
	Removed   Removals
}

// Removals lists objects a Transaction deletes.
type Removals struct {
	Pictures []PictureID
	Spatial  []SpatialID
	Clips    []ClipID
	Effects  []EffectID
}

// ResourceUpdates are Store changes carried by a Transaction for a client
// in another process: images, fonts and paths to add, update or remove,
// with pixel and font bytes inline or in a SharedRegion.
type ResourceUpdates struct{ _ [0]func() }

// SharedRegion names bytes in a memfd passed beside an encoded
// Transaction. DecodeTransaction accepts only memfds sealed against
// writes, growing and shrinking (F_SEAL_WRITE, F_SEAL_GROW, F_SEAL_SHRINK),
// so the sender cannot change them after validation.
type SharedRegion struct {
	FD           int // index into the fds passed to DecodeTransaction
	Offset, Size int64
}

// AppendBinary appends the encoding of t (Version 1, little-endian) to b.
// Chunk hashes are not encoded.
func (t *Transaction) AppendBinary(b []byte) ([]byte, error) { panic(sketch) }

// Limits bound one DecodeTransaction call; Quota bounds a client's total.
type Limits struct {
	MaxBytes, MaxCommands, MaxDepth, MaxPathPoints, MaxGlyphs int
}

// DecodeTransaction parses and validates an encoded Transaction from an
// untrusted client: counts, finite numbers, nesting depth, sealed memfds
// (fds are closed by the caller). Chunk hashes are recomputed. IDs are
// checked against the client's namespace by Client.Apply.
func DecodeTransaction(b []byte, fds []int, lim Limits) (*Transaction, error) {
	panic(sketch)
}

// Quota is what one client may hold at once and cause per frame.
type Quota struct {
	MaxImageBytes, MaxFontBytes, MaxPictureBytes int64
	MaxPathPoints                                int
	MaxNodes, MaxLayers, MaxTreeDepth            int
	MaxOffscreenArea                             int64   // device px² of groups and effects per frame
	MaxBlurSigma                                 float64 // device px; larger blurs are clamped
}

// DefaultQuota suits one browser tab.
var DefaultQuota = Quota{
	MaxImageBytes: 1 << 30, MaxFontBytes: 64 << 20, MaxPictureBytes: 256 << 20,
	MaxPathPoints: 4 << 20, MaxNodes: 1 << 16, MaxLayers: 1 << 16, MaxTreeDepth: 256,
	MaxOffscreenArea: 8 * 3840 * 2160, MaxBlurSigma: 128,
}

// Scene is what a renderer draws: the clients, their trees and layer
// lists, and the viewport.
type Scene struct{ _ [0]func() }

// NewScene returns an empty Scene with a zero viewport.
func NewScene() *Scene { panic(sketch) }

// SetViewport sets the output size in device px and the device scale
// (device px per CSS px). It damages everything.
func (s *Scene) SetViewport(size image.Point, scale float64) { panic(sketch) }

// NewClient adds a producer with its own ID namespace, Store and Quota.
// The first client is the root; others appear where a Layer embeds them.
func (s *Scene) NewClient(q Quota) *Client { panic(sketch) }

// Client is one producer's part of a Scene.
type Client struct{ _ [0]func() }

// ID returns the client's ID.
func (c *Client) ID() ClientID { panic(sketch) }

// Store returns the client's resources.
func (c *Client) Store() *Store { panic(sketch) }

// Apply validates and applies t, returning the device-pixel rectangles
// that changed (at most 8, merged). On error nothing is applied. Checks:
// IDs exist in this client's namespace; every node's parent exists and the
// trees have no cycles and stay within MaxTreeDepth; layers obey the
// effect contiguity rule; matrices are 2D; quotas hold.
func (c *Client) Apply(t *Transaction) ([]image.Rectangle, error) { panic(sketch) }

// Remove deletes the client and everything it holds.
func (c *Client) Remove() { panic(sketch) }

// HitTest reports the hit regions under p (device px), front to back,
// with p mapped into each region's local space (CSS px), until fn returns
// false.
func (s *Scene) HitTest(p gfx.Point, fn func(c ClientID, tag HitTag, local gfx.Point) bool) {
	panic(sketch)
}

// Replay draws the Scene onto c (sized to the viewport) with the CPU
// rasterizer. It is the test oracle and defines what each command means;
// DESIGN.md gives the algorithm. It is deterministic and returns an error
// rather than panicking on any state Apply accepted.
func Replay(c gfx.Canvas, s *Scene) error { panic(sketch) }

// PlacedGlyph is a glyph ready to draw from an atlas: its mask comes from
// RasterizeGlyph(font, ID, Size, SubX) and is drawn at device pixel
// (X, Y) plus the mask's own offset.
type PlacedGlyph struct {
	ID   uint16
	Size float64 // device px, a multiple of 1/64
	SubX int     // 0-3: quarter-pixel x offset
	X, Y int     // device px
}

// PlaceGlyphs is the one placement rule the oracle and the GPU renderer
// share. When toDevice is a uniform scale s plus a translation (s > 0, no
// rotation or skew), it returns atlas glyphs: size Size×s rounded to
// 1/64 px, pen x snapped to a quarter device pixel, y to a whole one, and
// atlas true. Otherwise, or when Size×s exceeds 256 px, atlas is false
// and the run is drawn as filled outlines under the full transform.
func PlaceGlyphs(run GlyphRun, toDevice gfx.Affine, dst []PlacedGlyph) (placed []PlacedGlyph, atlas bool) {
	panic(sketch)
}

// RasterizeGlyph returns the A8 coverage mask of a glyph at size px
// (device) with the pen subX quarter pixels right of a whole pixel, from
// font/sfnt outlines and gfx.RasterizeMask. Nil for an empty glyph. The
// oracle and the GPU atlas both use it.
func RasterizeGlyph(st *Store, f FontID, id uint16, size float64, subX int) *gfx.Mask {
	panic(sketch)
}

// RasterizeColorGlyph renders a colour glyph (COLR v0/v1, CBDT, sbix) to
// premultiplied BGRA through font/color, with fg as the foreground
// colour. ok is false for a glyph without colour data, which uses
// RasterizeGlyph instead.
func RasterizeColorGlyph(st *Store, f FontID, id uint16, size float64, subX int, fg gfx.Color) (img *gfx.Surface, dx, dy int, ok bool) {
	panic(sketch)
}

// Tolerance is how far a renderer may differ from Replay, per channel of
// premultiplied 8-bit values. A pixel of want is an edge pixel when some
// pixel of its 3×3 neighbourhood (clamped at the borders) differs from it
// by more than MaxDelta in any channel; that covers anti-aliased edges and
// steep gradients. Every pixel may differ by MaxDelta, edge pixels by
// EdgeDelta, and at most MaxFraction of all pixels by more.
type Tolerance struct {
	MaxDelta    uint8
	EdgeDelta   uint8
	MaxFraction float64
}

// DefaultTolerance is the goldens' default: 2/255 anywhere, 24/255 on
// edge pixels, 0.1% of pixels beyond.
var DefaultTolerance = Tolerance{MaxDelta: 2, EdgeDelta: 24, MaxFraction: 0.001}

// Diff is the result of Compare.
type Diff struct {
	MaxDelta   uint8       // largest channel difference
	Over       int         // pixels beyond their allowance
	Worst      image.Point // where MaxDelta occurs
	Mismatches *gfx.Surface
}

// Compare compares got with the oracle's want (same size) and reports
// whether got is within tol. Mismatches is an image with pixels beyond
// their allowance in red, for test artifacts.
func Compare(want, got *gfx.Surface, tol Tolerance) (Diff, bool) { panic(sketch) }
