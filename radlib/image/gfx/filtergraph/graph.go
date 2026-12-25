package filtergraph

import (
	"errors"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// A Graph is an SVG filter: nodes evaluated in order over a region.
// All lengths are in user units; Apply maps them to pixels with
// Options.Transform.
type Graph struct {
	// Region is the filter region. Nothing outside it is read or drawn.
	Region gfx.Rect
	Nodes  []Node
}

// A Node is one primitive with its inputs, its output name and its
// subregion.
type Node struct {
	Op Op
	// In and In2 are the inputs of primitives that take one or two
	// (In2 is the second input of Composite, Blend and
	// DisplacementMap). Merge lists its own inputs.
	In, In2 Input
	// Result names the output so later nodes can use it; "" for none.
	Result string
	// Subregion bounds the output. A NaN field takes its value from
	// the default subregion: the union of the input subregions, or the
	// filter region when an input is a standard input (SourceGraphic,
	// SourceAlpha, Transparent) or the primitive has no input. The zero
	// Rect means every field takes the default.
	Subregion gfx.Rect
	// LinearRGB selects color-interpolation-filters: linearRGB (true)
	// or sRGB (false). Inputs are converted to it, and colours given to
	// the primitive (Flood, DropShadow, lighting) are taken as sRGB and
	// converted.
	LinearRGB bool
}

// An Input names a node input.
type Input struct {
	Kind InputKind
	Name string // for Named
}

// An InputKind is the kind of a node input.
type InputKind uint8

// The input kinds. Previous is the result of the node before, or
// SourceGraphic for the first node. A Named input whose name no earlier
// node gave as its Result means Previous, as the spec says.
// Transparent stands for BackgroundImage, BackgroundAlpha, FillPaint
// and StrokePaint, which browsers treat as transparent black.
const (
	Previous InputKind = iota
	SourceGraphic
	SourceAlpha
	Transparent
	Named
)

// An Op is a primitive: one of the primitive types in this package.
type Op interface {
	// arity is the number of inputs taken from In and In2 (0, 1 or 2);
	// Merge reports -1.
	arity() int
	eval(c *evalCtx, n *nodeCtx) (*buffer, error)
}

// An EdgeMode says how a primitive reads pixels past the edge of its
// input.
type EdgeMode uint8

// The edge modes: transparent black (EdgeNone), the nearest edge pixel
// (EdgeDuplicate) or the opposite edge (EdgeWrap).
const (
	EdgeNone EdgeMode = iota
	EdgeDuplicate
	EdgeWrap
)

// GaussianBlur blurs its input. StdDevX and StdDevY are in user
// units; zero in one direction blurs only in the other, and zero in
// both or a negative value passes the input through.
type GaussianBlur struct {
	StdDevX, StdDevY float64
	Edge             EdgeMode
}

// Offset shifts its input by DX, DY user units.
type Offset struct{ DX, DY float64 }

// Flood fills the subregion with Color (not premultiplied, opacity
// folded into its alpha).
type Flood struct{ Color gfx.Color }

// A CompositeOp is a Composite operator.
type CompositeOp uint8

// The Composite operators. Lighter is Filter Effects 2's addition.
const (
	CompositeOver CompositeOp = iota
	CompositeIn
	CompositeOut
	CompositeAtop
	CompositeXor
	CompositeArithmetic
	CompositeLighter
)

// Composite combines In over In2 with a Porter-Duff operator, or with
// k1*i1*i2 + k2*i1 + k3*i2 + k4 for CompositeArithmetic.
type Composite struct {
	Operator       CompositeOp
	K1, K2, K3, K4 float64
}

// Merge draws its inputs over each other in order.
type Merge struct{ Inputs []Input }

// Blend draws In over In2 with a blend mode (separable and
// non-separable modes of Compositing and Blending; Porter-Duff modes
// other than SrcOver are not part of feBlend).
type Blend struct{ Mode gfx.BlendMode }

// ColorMatrix multiplies each pixel's non-premultiplied R, G, B, A
// (0 to 1, plus a constant 1) by a 4x5 matrix, row by row. Saturate,
// HueRotate and LuminanceToAlpha build the matrices of the shorthand
// types.
type ColorMatrix struct{ Matrix [20]float64 }

// ComponentTransfer maps each channel of the non-premultiplied pixels
// through a transfer function.
type ComponentTransfer struct{ R, G, B, A Transfer }

// A TransferType is the kind of a transfer function.
type TransferType uint8

// The transfer function types.
const (
	Identity TransferType = iota
	Table
	Discrete
	Linear
	Gamma
)

// A Transfer is a transfer function. Table and Discrete use Table
// (empty means identity); Linear uses Slope and Intercept; Gamma uses
// Amplitude, Exponent and Offset. The zero value is identity.
type Transfer struct {
	Type                                          TransferType
	Table                                         []float64
	Slope, Intercept, Amplitude, Exponent, Offset float64
}

// DropShadow draws a blurred, offset, coloured copy of its input's
// alpha under the input.
type DropShadow struct {
	DX, DY, StdDevX, StdDevY float64
	Color                    gfx.Color
}

// Image draws content: Draw is called with a canvas in user units
// (Options.Transform applied), clipped to nothing; the result is in
// sRGB.
type Image struct {
	Draw func(cv gfx.Canvas)
	// Content is for the caller's own use, such as to know the node again.
	Content any
}

// Tile repeats its input's subregion across the node's subregion.
type Tile struct{}

// Options bound one Apply. Zero fields mean the defaults.
type Options struct {
	// Transform maps user units to src's pixels. Only scale and
	// translation are honoured; a transform with rotation or skew is
	// ErrInvalid, so callers filter in an axis-aligned space and draw
	// the result with the rest of their transform.
	Transform gfx.Affine
	// MaxPixels bounds the filter region in pixels; default
	// DefaultMaxPixels.
	MaxPixels int
	// MaxNodes bounds len(Nodes); default DefaultMaxNodes.
	MaxNodes int
	// MaxWork bounds the work of the whole graph, in units of about a
	// nanosecond: each node charges its pixels times its cost per pixel
	// before it runs, with the buffers it makes and the conversions of
	// its inputs. Default DefaultMaxWork.
	MaxWork int64
	// MaxLive bounds the pixels of the buffers alive at once (results
	// waiting for a later node); default DefaultMaxLive.
	MaxLive int64
	// Work, when not nil, is a work counter shared between Apply calls,
	// such as calls nested through Image ops: Apply adds to it as it
	// goes and stops at MaxWork, which then bounds them all together.
	Work *int64
	// Live, when not nil, is likewise a shared count of live pixels,
	// checked against MaxLive; Apply takes its own back out when it
	// returns.
	Live *int64
}

// The default limits.
const (
	DefaultMaxPixels = 1 << 24 // 16 M pixels, 64 MB per buffer
	DefaultMaxNodes  = 256
	DefaultMaxWork   = 1 << 32 // about 4 seconds
	DefaultMaxLive   = 1 << 26 // 256 MB of buffers
)

// Errors returned by Apply.
var (
	// ErrTooLarge reports that a limit in Options was passed.
	ErrTooLarge = errors.New("filtergraph: filter too large")
	// ErrInvalid reports a malformed graph or transform.
	ErrInvalid = errors.New("filtergraph: invalid filter")
)
