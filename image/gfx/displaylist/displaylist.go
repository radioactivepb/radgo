// Package displaylist is an API SKETCH under review, not an
// implementation: every function panics. See DESIGN.md in this
// directory. Nothing outside this directory may import it until the
// sketch is approved.
//
// A display list is what a page or a widget tree paints, recorded as
// data: drawing commands grouped into immutable Pictures, a tree of
// compositing Layers that place them (transform, clip, opacity, blend,
// filter, scrolling), and the resources they use (images, fonts, paths)
// in a Store. A renderer consumes it: the GPU renderer in radui-go
// gfx/gpu is the product; Replay onto a gfx.Canvas is the CPU test
// oracle that defines what every command means.
//
// Producers change a Scene through Transactions, which can be encoded to
// bytes so that a sandboxed renderer process can send them to the
// process that owns the GPU.
package displaylist

import (
	"image"

	"git.radon.win/radon/radlib-go/image/gfx"
)

const sketch = "displaylist: API sketch, not implemented"

// Version is the binary encoding version. Decoders reject other values.
const Version = 1

// Identifiers. Each is unique within one Store or Scene and never reused
// while a Transaction that names it can still be in flight. Zero means
// none.
type (
	ImageID    uint32
	FontID     uint32
	PathID     uint32
	PictureID  uint32
	LayerID    uint32
	PropertyID uint32 // an animatable value: a layer's transform, opacity or scroll offset
)

// HitTag is the producer's name for a hit region, such as a DOM node id
// in the low 48 bits and a part (border box, scrollbar thumb) above.
type HitTag uint64

// RRect is a rectangle with per-corner elliptical radii in CSS order
// (top-left, top-right, bottom-right, bottom-left). Radii are already
// scaled down so adjacent corners do not overlap (CSS Backgrounds 3,
// 5.5); a zero Radii is a plain rectangle.
type RRect struct {
	Rect  gfx.Rect
	Radii [4]gfx.Point
}

// Paint is what a primitive is filled with. Exactly one of the forms is
// used, chosen by Kind. Unlike gfx.Paint it holds no pointers to pixels,
// so it can be encoded.
type Paint struct {
	Kind     PaintKind
	Color    gfx.Color // PaintColor
	Gradient *Gradient // PaintLinear, PaintRadial, PaintConic
	Image    ImagePaint
}

// PaintKind selects the form of a Paint.
type PaintKind uint8

const (
	PaintColor PaintKind = iota
	PaintLinear
	PaintRadial
	PaintConic
	PaintImage
)

// Gradient is a linear (Start to End), radial (two-circle, gfx model) or
// conic (Center, Angle) gradient in user space. Interpolation is in
// premultiplied sRGB, as CSS and gfx do by default.
type Gradient struct {
	Start, End gfx.Point // linear
	C0, C1     gfx.Point // radial
	R0, R1     float64
	Center     gfx.Point // conic
	Angle      float64
	Stops      []gfx.Stop
	Spread     gfx.Spread
}

// ImagePaint paints an image: Transform maps image pixels to user space;
// Repeat tiles it (CSS background-repeat), Spacing adds gaps between
// tiles (background-repeat: space).
type ImagePaint struct {
	Image            ImageID
	Transform        gfx.Affine
	RepeatX, RepeatY bool
	Spacing          gfx.Point
	Sampling         Sampling
}

// Sampling is image filtering (CSS image-rendering).
type Sampling uint8

const (
	Linear  Sampling = iota // bilinear, clamped to the image edge
	Nearest                 // pixelated
	Smooth                  // trilinear with mipmaps when minified (GPU); bilinear in the oracle
)

// Stroke describes a stroked path.
type Stroke struct {
	Width      float64
	Join       gfx.Join
	Cap        gfx.Cap
	MiterLimit float64
	Dash       []float64
	DashOffset float64
}

// BorderStyle is a CSS border-style.
type BorderStyle uint8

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

// Border is a CSS border: the region between Outer and Outer shrunk by
// Widths (top, right, bottom, left), each side with its own colour and
// style, joined diagonally at the corners as browsers do.
type Border struct {
	Outer  RRect
	Widths [4]float64
	Colors [4]gfx.Color
	Styles [4]BorderStyle
}

// BoxShadow is a CSS box-shadow. Outer shadows paint only outside Box,
// inset ones only inside it.
type BoxShadow struct {
	Box    RRect
	Offset gfx.Point
	Blur   float64 // CSS blur radius; sigma = Blur/2
	Spread float64
	Color  gfx.Color
	Inset  bool
}

// Glyph is one positioned glyph: the pen position on the baseline, in
// user space.
type Glyph struct {
	ID   uint16 // sfnt.GlyphID
	X, Y float64
}

// GlyphRun is shaped text in one font, size and colour.
type GlyphRun struct {
	Font   FontID
	Size   float64 // em size in user-space pixels
	Glyphs []Glyph
	Color  gfx.Color // also the foreground for COLR glyphs
	Flags  GlyphFlags
}

// GlyphFlags are synthetic styles.
type GlyphFlags uint8

const (
	SyntheticBold GlyphFlags = 1 << iota
	SyntheticOblique
)

// FilterOp is one CSS filter function, as data (gfx.Filter is opaque).
type FilterOp struct {
	Kind   FilterKind
	Amount float64     // blur sigma or the function's amount
	Offset gfx.Point   // drop-shadow
	Color  gfx.Color   // drop-shadow
	Matrix [20]float64 // FilterMatrix
}

// FilterKind names a filter function.
type FilterKind uint8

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

// Filter is a filter chain, applied in order.
type Filter []FilterOp

// Gfx converts the chain for the CPU oracle.
func (f Filter) Gfx() gfx.Filter { panic(sketch) }

// LayerParams make a drawing group inside a Picture (gfx SaveLayer):
// its content is drawn offscreen, filtered, then composited with
// Opacity and Blend. Bounds, when not empty, is a hint that nothing in
// the group paints outside it (user space).
type LayerParams struct {
	Opacity float64
	Blend   gfx.BlendMode
	Filter  Filter
	Bounds  gfx.Rect
}

// ChunkKey names a run of commands for invalidation: the producer's
// stable identity for what painted them (a DOM node and paint phase, a
// widget). Two Pictures' chunks with the same key are the same thing,
// possibly changed.
type ChunkKey uint64

// Recorder builds a Picture. Its drawing methods mirror gfx.Canvas;
// state methods must balance (Save/Restore, PushLayer/PopLayer) before
// Finish.
type Recorder struct{ _ [0]func() }

// NewRecorder starts a Picture whose resources live in st.
func NewRecorder(st *Store) *Recorder { panic(sketch) }

// Save pushes the transform and clip state.
func (r *Recorder) Save() { panic(sketch) }

// Restore pops the state Save pushed.
func (r *Recorder) Restore() { panic(sketch) }

// Concat applies m before the current transform.
func (r *Recorder) Concat(m gfx.Affine) { panic(sketch) }

// ClipRect intersects the clip with a rectangle.
func (r *Recorder) ClipRect(rect gfx.Rect) { panic(sketch) }

// ClipRRect intersects the clip with a rounded rectangle (anti-aliased).
func (r *Recorder) ClipRRect(rr RRect) { panic(sketch) }

// ClipPath intersects the clip with the inside of a path (anti-aliased).
func (r *Recorder) ClipPath(p PathID) { panic(sketch) }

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

// DrawGlyphs paints a glyph run.
func (r *Recorder) DrawGlyphs(g GlyphRun) { panic(sketch) }

// DrawImage draws the src pixels of an image into dst.
func (r *Recorder) DrawImage(id ImageID, src, dst gfx.Rect, s Sampling) { panic(sketch) }

// BackdropFilter filters what is already drawn inside rr.
func (r *Recorder) BackdropFilter(rr RRect, f Filter) { panic(sketch) }

// HitRegion records that rr (under the current transform and clip) hits
// as tag. Rasterizers ignore it.
func (r *Recorder) HitRegion(tag HitTag, rr RRect) { panic(sketch) }

// BeginChunk starts a new invalidation chunk; commands up to the next
// BeginChunk or Finish belong to it.
func (r *Recorder) BeginChunk(k ChunkKey) { panic(sketch) }

// Finish returns the recorded Picture, or an error for unbalanced state
// or unknown resource IDs.
func (r *Recorder) Finish() (*Picture, error) { panic(sketch) }

// Picture is an immutable recorded command stream. Coordinates are
// stored as float32 relative to the layer that shows the Picture.
type Picture struct{ _ [0]func() }

// Bounds is the union of what the Picture can paint, in its own space.
func (p *Picture) Bounds() gfx.Rect { panic(sketch) }

// Chunks lists the invalidation chunks in paint order.
func (p *Picture) Chunks() []Chunk { panic(sketch) }

// Visit calls v for each command in order.
func (p *Picture) Visit(v Visitor) error { panic(sketch) }

// Chunk is a run of commands with its paint bounds and a hash of its
// encoded commands and the generations of the resources it uses.
type Chunk struct {
	Key    ChunkKey
	Bounds gfx.Rect
	Hash   uint64
}

// Visitor receives a Picture's commands. The GPU renderer, the CPU
// oracle and the hit tester implement it.
type Visitor interface {
	Save()
	Restore()
	Concat(gfx.Affine)
	ClipRect(gfx.Rect)
	ClipRRect(RRect)
	ClipPath(PathID)
	PushLayer(LayerParams)
	PopLayer()
	FillRect(gfx.Rect, Paint)
	FillRRect(RRect, Paint)
	FillPath(PathID, Paint)
	StrokePath(PathID, Stroke, Paint)
	DrawBorder(Border)
	DrawBoxShadow(BoxShadow)
	DrawGlyphs(GlyphRun)
	DrawImage(id ImageID, src, dst gfx.Rect, s Sampling)
	BackdropFilter(RRect, Filter)
	HitRegion(HitTag, RRect)
}

// Format is an image pixel format.
type Format uint8

const (
	BGRA8Premul   Format = iota // gfx.Surface's layout, sRGB-encoded
	A8                          // coverage or alpha only
	RGBA16FPremul               // later: wide gamut and HDR, extended sRGB
)

// Image is decoded pixels. Pix is owned by the Store once added.
type Image struct {
	W, H   int
	Format Format
	Stride int
	Pix    []byte
	Opaque bool // every alpha is 255; renderers may skip blending
}

// Store holds the resources Pictures refer to. Each resource has a
// generation that changes when its content changes, so caches (GPU
// textures, glyph atlases, chunk hashes) can tell.
type Store struct{ _ [0]func() }

// NewStore returns an empty Store.
func NewStore() *Store { panic(sketch) }

// AddImage adds an image and returns its ID.
func (s *Store) AddImage(img *Image) ImageID { panic(sketch) }

// UpdateImage replaces the pixels in r (an animation frame, progressive
// decode) and bumps the generation.
func (s *Store) UpdateImage(id ImageID, r image.Rectangle, pix []byte, stride int) {
	panic(sketch)
}

// RemoveImage drops an image once no Picture in flight uses it.
func (s *Store) RemoveImage(id ImageID) { panic(sketch) }

// AddFont registers font file data (TTF, OTF, or a collection with
// index). Glyph outlines come from font/sfnt.
func (s *Store) AddFont(data []byte, index int) (FontID, error) { panic(sketch) }

// RemoveFont drops a font.
func (s *Store) RemoveFont(id FontID) { panic(sketch) }

// AddPath interns a path; renderers cache its tessellation or coverage
// by ID.
func (s *Store) AddPath(p *gfx.Path) PathID { panic(sketch) }

// RemovePath drops a path.
func (s *Store) RemovePath(id PathID) { panic(sketch) }

// Layer is a compositing node. Its Content is drawn in its own space,
// which maps to the parent's space by Transform, then the scroll offset;
// Clip (parent space) and the effects apply to the layer and its
// children as a group.
type Layer struct {
	ID        LayerID
	Content   PictureID // may be 0 for a pure container
	Children  []LayerID // paint order, back to front
	Transform gfx.Affine
	Clip      *RRect
	Opacity   float64
	Blend     gfx.BlendMode
	Filter    Filter
	Backdrop  Filter // backdrop-filter over what is behind, inside Clip or Content bounds
	Scroll    *Scroll
	Flags     LayerFlags

	// Animated values, bound by ID so they change without re-sending
	// the layer (0: not animated).
	TransformProp, OpacityProp PropertyID
}

// Scroll makes a layer a scroll container: children move by -Offset
// inside Viewport.
type Scroll struct {
	Viewport    gfx.Rect
	ContentSize gfx.Point
	Offset      gfx.Point
	OffsetProp  PropertyID
}

// LayerFlags are hints.
type LayerFlags uint8

const (
	LayerOpaque    LayerFlags = 1 << iota // Content covers its bounds opaquely
	LayerComposite                        // keep a cached texture (will-change, video, scrolling)
)

// Property is a new value for an animated property.
type Property struct {
	ID        PropertyID
	Transform gfx.Affine
	Opacity   float64
	Offset    gfx.Point
}

// Transaction is one atomic update to a Scene and its Store. Applying it
// yields the damage.
type Transaction struct {
	Epoch      uint64 // increases by one per transaction
	Size       image.Point
	Scale      float64
	Background gfx.Color
	Root       LayerID

	Resources ResourceUpdates
	Pictures  map[PictureID]*Picture // added or replaced
	Dropped   []PictureID
	Layers    []Layer // added or replaced
	Removed   []LayerID
	Props     []Property
}

// ResourceUpdates are the Store changes a Transaction carries.
type ResourceUpdates struct{ _ [0]func() }

// AppendBinary encodes t (Version 1, little-endian). Large pixel data can
// instead travel in shared memory; see DESIGN.md.
func (t *Transaction) AppendBinary(b []byte) ([]byte, error) { panic(sketch) }

// Limits bound what DecodeTransaction accepts from an untrusted sender.
type Limits struct {
	MaxBytes, MaxCommands, MaxDepth, MaxPathPoints, MaxGlyphs int
	MaxImagePixels                                            int64
}

// DecodeTransaction parses and validates an encoded Transaction.
func DecodeTransaction(b []byte, lim Limits) (*Transaction, error) { panic(sketch) }

// Scene is the current state a renderer draws: layers, pictures,
// property values and the Store.
type Scene struct{ _ [0]func() }

// NewScene returns an empty scene over st.
func NewScene(st *Store) *Scene { panic(sketch) }

// Apply applies t and returns the device-pixel rectangles that changed.
func (s *Scene) Apply(t *Transaction) ([]image.Rectangle, error) { panic(sketch) }

// HitTest reports the hit regions under p (device pixels), front to
// back, with p in each region's local space, until fn returns false.
func (s *Scene) HitTest(p gfx.Point, fn func(tag HitTag, local gfx.Point) bool) {
	panic(sketch)
}

// Replay draws the scene onto c with the CPU rasterizer: the test
// oracle. It is deterministic and defines what each command means.
func Replay(c gfx.Canvas, s *Scene) error { panic(sketch) }

// RasterizeGlyph returns the coverage mask both the oracle and the GPU
// glyph atlas use for a glyph at size px with the pen at subX quarter
// pixels (0-3) right of a whole pixel.
func RasterizeGlyph(st *Store, f FontID, id uint16, size float64, subX int) *gfx.Mask {
	panic(sketch)
}

// Tolerance is how far a renderer may differ from Replay.
type Tolerance struct {
	MaxDelta    uint8   // per channel, premultiplied, for any pixel
	EdgeDelta   uint8   // allowed instead on anti-aliased edge pixels
	MaxFraction float64 // fraction of pixels allowed over EdgeDelta
}

// Diff is the result of Compare.
type Diff struct {
	MaxDelta   uint8
	Over       int // pixels over tolerance
	Worst      image.Point
	Mismatches *gfx.Surface // red where over tolerance, for test artifacts
}

// Compare compares got against the oracle's want.
func Compare(want, got *gfx.Surface, tol Tolerance) (Diff, bool) { panic(sketch) }
