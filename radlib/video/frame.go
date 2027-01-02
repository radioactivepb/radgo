package video

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/internal/yuv"
	"git.radon.win/radon/radgo/radlib/media"
)

// Format says how a frame's samples are laid out in its planes. Samples of
// more than 8 bits take two bytes, the low one first.
type Format uint8

// The formats. In those with P10 or P12 in the name the 10 or 12 bits are
// the low ones of the 16, in P010 the high ones.
const (
	// NV12 has a plane of luma and one with pairs of Cb and Cr, half as
	// many across and down: what system decoders give out.
	NV12 Format = iota + 1
	// P010 is NV12 with 10 bits.
	P010
	// I420 has three planes: luma, Cb and Cr, the last two half as large
	// across and down.
	I420
	// I422 has chroma planes half as wide.
	I422
	// I444 has three planes of one size.
	I444
	I420P10
	I422P10
	I444P10
	I420P12
	I422P12
	I444P12
	// Gray has luma only.
	Gray
	GrayP10
	GrayP12
	// I440 has chroma planes half as high: a video of I422 that was turned.
	I440
	I440P10
	I440P12
	// GBR has no luma: its planes are green, blue and red, of one size.
	// Color.Matrix isn't looked at.
	GBR
	GBRP10
	GBRP12

	lastFormat = GBRP12
)

var formatInfo = [lastFormat + 1]struct {
	name       string
	bits       uint8
	shift      uint8
	planes     uint8
	subX, subY uint8
}{
	NV12:    {"NV12", 8, 0, 2, 1, 1},
	P010:    {"P010", 10, 6, 2, 1, 1},
	I420:    {"I420", 8, 0, 3, 1, 1},
	I422:    {"I422", 8, 0, 3, 1, 0},
	I444:    {"I444", 8, 0, 3, 0, 0},
	I420P10: {"I420P10", 10, 0, 3, 1, 1},
	I422P10: {"I422P10", 10, 0, 3, 1, 0},
	I444P10: {"I444P10", 10, 0, 3, 0, 0},
	I420P12: {"I420P12", 12, 0, 3, 1, 1},
	I422P12: {"I422P12", 12, 0, 3, 1, 0},
	I444P12: {"I444P12", 12, 0, 3, 0, 0},
	Gray:    {"Gray", 8, 0, 1, 0, 0},
	GrayP10: {"GrayP10", 10, 0, 1, 0, 0},
	GrayP12: {"GrayP12", 12, 0, 1, 0, 0},
	I440:    {"I440", 8, 0, 3, 0, 1},
	I440P10: {"I440P10", 10, 0, 3, 0, 1},
	I440P12: {"I440P12", 12, 0, 3, 0, 1},
	GBR:     {"GBR", 8, 0, 3, 0, 0},
	GBRP10:  {"GBRP10", 10, 0, 3, 0, 0},
	GBRP12:  {"GBRP12", 12, 0, 3, 0, 0},
}

// Valid reports whether f is one of the formats.
func (f Format) Valid() bool { return f >= NV12 && f <= lastFormat }

// String returns the format's name.
func (f Format) String() string {
	if !f.Valid() {
		return fmt.Sprintf("Format(%d)", uint8(f))
	}
	return formatInfo[f].name
}

// Bits returns the bits of a sample: 8, 10 or 12.
func (f Format) Bits() int {
	if !f.Valid() {
		return 0
	}
	return int(formatInfo[f].bits)
}

// SampleBytes returns the bytes that a sample takes: 1 or 2.
func (f Format) SampleBytes() int { return (f.Bits() + 7) / 8 }

// Planes returns the number of planes.
func (f Format) Planes() int {
	if !f.Valid() {
		return 0
	}
	return int(formatInfo[f].planes)
}

// PlaneSize returns the bytes in a row of plane i, without padding, and its
// rows, for a frame of w x h.
func (f Format) PlaneSize(i, w, h int) (rowBytes, rows int) {
	if i < 0 || i >= f.Planes() || w <= 0 || h <= 0 {
		return 0, 0
	}
	n := f.SampleBytes()
	if i == 0 {
		return w * n, h
	}
	d := formatInfo[f]
	w = w>>d.subX + w&int(d.subX)
	h = h>>d.subY + h&int(d.subY)
	if d.planes == 2 {
		n *= 2
	}
	return w * n, h
}

// ChromaSite is where the first chroma sample is, for formats whose chroma
// planes are smaller. The names are those of H.273: Left is level with the
// middle of the first two rows, at the first column.
type ChromaSite uint8

const (
	// ChromaUnknown is taken as ChromaLeft, or for BT.2020 as
	// ChromaTopLeft.
	ChromaUnknown ChromaSite = iota
	ChromaLeft
	ChromaCenter
	ChromaTopLeft
)

// Frame is one picture of a video. Decoders make them, and Draw shows them.
//
// The pixels of a frame must stay as they are from when it is first drawn
// until its memory is given back with Release: a graphics card keeps a copy
// and doesn't look again. A Frame may not be copied.
type Frame struct {
	Width, Height int // in pixels
	// RenderWidth and RenderHeight are the size the picture is meant to be
	// shown at, for pixels that aren't square; 0 means Width and Height.
	RenderWidth, RenderHeight int

	Format Format
	// Planes has the samples, rows of Stride bytes. The first byte is that
	// of the picture's upper left corner. The last row may end after its
	// last sample. A slice of a decoder's frame is good only as long as the
	// Frame is kept and not released: the memory may be the system's.
	Planes [3][]byte
	Stride [3]int

	// Color says which colours the samples stand for. What is zero is
	// guessed from the size. Its BitDepth is not looked at.
	Color  media.ColorInfo
	Chroma ChromaSite

	Time     time.Duration // when to show it, from the start of the track
	Duration time.Duration // 0 if unknown
	Key      bool          // it can be decoded without earlier ones

	// Interlaced says that the even and the odd rows are two pictures, taken
	// one after the other, as in many recordings of television and on DVDs.
	// Drawing shows one of them, with the rows between made up (see Split);
	// woven together they would look like combs where something moves. Set it
	// to false to have all rows shown as they are. Planes always has both.
	Interlaced bool
	// TopFirst says that the even rows, with the topmost one, are the earlier
	// picture, and not the odd ones.
	TopFirst bool
	// Later has the later of the two pictures shown.
	Later bool

	// OnLoad, if it isn't nil, is called by the first Load: it sets Planes and
	// Stride.
	OnLoad func(*Frame) error

	// OnRelease, if it isn't nil, is called by the last Release: whoever
	// made the frame can use its memory again.
	OnRelease func(*Frame)

	refs   atomic.Int32 // Retains without a Release
	number atomic.Uint64

	whole *Frame // for one that Split made: the one it was made from

	loading sync.Mutex
	loaded  bool
	loadErr error
}

var (
	// ErrFrame is wrapped by the errors for frames whose planes don't have
	// what the size and the format ask for.
	ErrFrame = errors.New("video: bad frame")

	numbers atomic.Uint64
)

func init() {
	vidframe.Of = func(f any) uint64 { return f.(*Frame).id() }
	vidframe.Conversion = func(f any) yuv.Conversion { return f.(*Frame).conversion() }
	vidframe.Bright = func(f any, headroom float64) (yuv.Conversion, bool) {
		x := f.(*Frame)
		if !yuv.IsHDR(x.Color) || headroom <= 1 {
			return yuv.Conversion{}, yuv.IsHDR(x.Color)
		}
		return x.conversion().Bright(x.Color, headroom), true
	}
	vidframe.Chroma = func(f any) yuv.Chroma { return f.(*Frame).chroma() }
	vidframe.Rows = func(f any) int { return f.(*Frame).rows() }
	vidframe.Whole = func(f any) any {
		if w := f.(*Frame).whole; w != nil {
			return w
		}
		return f
	}
}

func (f *Frame) id() uint64 {
	if f.whole != nil {
		return f.whole.id()
	}
	if n := f.number.Load(); n != 0 {
		return n
	}
	f.number.CompareAndSwap(0, numbers.Add(1))
	return f.number.Load()
}

// NewFrame returns a frame with memory for its planes, without padding.
func NewFrame(format Format, w, h int) (*Frame, error) {
	const most = 1 << 16
	if !format.Valid() || w <= 0 || h <= 0 || w > most || h > most {
		return nil, fmt.Errorf("%w: %v of %d x %d", ErrFrame, format, w, h)
	}
	f := &Frame{Width: w, Height: h, Format: format}
	size := 0
	for i := range format.Planes() {
		n, rows := format.PlaneSize(i, w, h)
		if n > (int(^uint(0)>>1)-size)/rows {
			return nil, fmt.Errorf("%w: %v of %d x %d", ErrFrame, format, w, h)
		}
		size += n * rows
	}
	mem := make([]byte, size)
	for i := range format.Planes() {
		n, rows := format.PlaneSize(i, w, h)
		f.Planes[i], f.Stride[i] = mem[:n*rows:n*rows], n
		mem = mem[n*rows:]
	}
	return f, nil
}

// Load makes sure that Planes has the samples, and returns an error if they are
// lost. A decoder that was asked to (decode.Options.KeepOnCard) leaves them on
// the graphics card, with Planes empty, because drawing a frame there needs
// nothing else. Draw calls Load where it has to; who reads Planes calls it
// first. For all other frames it does nothing.
func (f *Frame) Load() error {
	if f.OnLoad == nil {
		return nil
	}
	f.loading.Lock()
	defer f.loading.Unlock()
	if !f.loaded {
		f.loaded, f.loadErr = true, f.OnLoad(f)
	}
	return f.loadErr
}

// Retain keeps the frame's memory until one more Release.
func (f *Frame) Retain() { f.refs.Add(1) }

// Release says that the frame isn't needed any more, so that its memory can
// be used for another one; after it the frame must not be used. Calling it
// is a matter of speed: the garbage collector takes frames that weren't
// released.
func (f *Frame) Release() {
	if f.refs.Add(-1) >= 0 {
		return
	}
	f.refs.Store(0)
	f.number.Store(0)
	if f.OnRelease != nil {
		f.OnRelease(f)
	}
}

// Check returns an error if the size, the format and the planes don't fit
// together. It is for a frame whose samples are there, see Load.
func (f *Frame) Check() error { return f.check(true) }

// there reports whether Planes has the samples.
func (f *Frame) there() bool {
	if f.OnLoad == nil {
		return true
	}
	f.loading.Lock()
	defer f.loading.Unlock()
	return f.loaded && f.loadErr == nil
}

func (f *Frame) check(planes bool) error {
	const most = 1 << 16
	if f.Width <= 0 || f.Height <= 0 || f.Width > most || f.Height > most || !f.Format.Valid() {
		return fmt.Errorf("%w: %v of %d x %d", ErrFrame, f.Format, f.Width, f.Height)
	}
	for i := range f.Format.Planes() {
		if !planes {
			break
		}
		row, rows := f.Format.PlaneSize(i, f.Width, f.Height)
		if n := len(f.Planes[i]); f.Stride[i] < row || n < row || (n-row)/f.Stride[i] < rows-1 {
			return fmt.Errorf("%w: plane %d of a %v of %d x %d has %d bytes with a stride of %d",
				ErrFrame, i, f.Format, f.Width, f.Height, n, f.Stride[i])
		}
	}
	return nil
}

// DisplaySize returns the size the picture is meant to be shown at.
func (f *Frame) DisplaySize() (w, h int) {
	if f.RenderWidth > 0 && f.RenderHeight > 0 {
		return f.RenderWidth, f.RenderHeight
	}
	return f.Width, f.Height
}

// conversion returns how to turn the frame's samples into colours.
func (f *Frame) conversion() yuv.Conversion {
	d := formatInfo[f.Format]
	return yuv.For(f.Color, yuv.Samples{Bits: int(d.bits), Shift: uint(d.shift), Gray: d.planes == 1, GBR: f.Format >= GBR}, f.Width, f.Height)
}

func (f *Frame) chroma() yuv.Chroma {
	d := formatInfo[f.Format]
	c := yuv.Chroma{SubX: int(d.subX), SubY: int(d.subY)}
	site := f.Chroma
	if site == ChromaUnknown || site > ChromaTopLeft {
		if site = ChromaLeft; f.Color.Primaries == 9 {
			site = ChromaTopLeft
		}
	}
	if c.SubX == 1 && site == ChromaCenter {
		c.AtX = 0.5
	}
	if c.SubY == 1 && site != ChromaTopLeft {
		c.AtY = 0.5
	}
	return c
}
