package incremental

import (
	"errors"
	"image"
	"time"

	"git.radon.win/radon/radgo/radlib/image/anim"
)

const sketch = "incremental: API sketch, not implemented"

// Defaults for a zero Limits field.
const (
	// DefaultMaxBytes bounds the encoded bytes a Decoder keeps (it keeps
	// all of them, since each decode pass starts from the beginning).
	DefaultMaxBytes = 1 << 27
	// DefaultMaxPixels bounds the canvas: 2^26 pixels, 256 MiB as
	// premultiplied BGRA. It matches jpegmeta.DefaultMaxPixels.
	DefaultMaxPixels = 1 << 26
	// DefaultMaxTotalPixels bounds the sum of the areas of all decoded
	// frames kept by an animation: 2^27, 512 MiB as NRGBA (the image/avif
	// default).
	DefaultMaxTotalPixels = 1 << 27
	// DefaultMaxFrames bounds the frames of an animation.
	DefaultMaxFrames = 1 << 14
	// DefaultWorkFactor bounds total decode work to three full decodes.
	DefaultWorkFactor = 3.0
)

var (
	// ErrFormat reports data no supported decoder accepts, or a Format
	// that is not one of the constants.
	ErrFormat = errors.New("incremental: unknown or invalid image format")
	// ErrTooLarge reports input over Limits.MaxBytes, a canvas over
	// MaxPixels, or an animation over MaxTotalPixels or MaxFrames.
	ErrTooLarge = errors.New("incremental: image too large")
	// ErrClosed reports a Write after Close.
	ErrClosed = errors.New("incremental: write after close")
)

// Format is an image format. The zero value asks the Decoder to sniff.
type Format uint8

const (
	// FormatUnknown is the zero value: the format is not known, and the
	// Decoder sniffs it from the first bytes.
	FormatUnknown Format = iota
	FormatPNG            // PNG and APNG (image/apng; own raster code, see DESIGN.md)
	FormatJPEG           // image/jpeg with the scan walker (DESIGN.md "JPEG")
	FormatGIF            // image/gifanim
	FormatWebP           // image/webp
	FormatAVIF           // image/avif
	FormatBMP            // image/bmp
	FormatICO            // image/ico (ICO and CUR)
)

// String returns the format's lower-case name, such as "png", or
// "unknown".
func (f Format) String() string { panic(sketch) }

// Sniff returns the format of an image from its first bytes: the WHATWG
// image type patterns (net/mimesniff.SniffImage) plus the AVIF "ftyp"
// brands avif and avis, which the standard does not list. It returns
// FormatUnknown when b matches nothing or is too short to tell.
func Sniff(b []byte) Format { panic(sketch) }

// FormatForMIME returns the format for a MIME type essence such as
// "image/png" (lower case, no parameters), or FormatUnknown. It maps
// image/x-icon and image/vnd.microsoft.icon to FormatICO and image/bmp
// and image/x-ms-bmp to FormatBMP.
func FormatForMIME(essence string) Format { panic(sketch) }

// Limits bound what a Decoder accepts from untrusted input. A zero field
// means its default.
type Limits struct {
	MaxBytes       int64 // encoded bytes kept; DefaultMaxBytes
	MaxPixels      int64 // canvas width times height; DefaultMaxPixels
	MaxTotalPixels int64 // sum of frame areas kept; DefaultMaxTotalPixels
	MaxFrames      int   // frames kept; DefaultMaxFrames
	// WorkFactor bounds the decode work of all partial passes plus the
	// final one to WorkFactor times one full decode, measured in bytes
	// re-read and pixels re-produced. 1 means decode only once, when the
	// data is complete (no progressive display). Values below 1 mean
	// DefaultWorkFactor.
	WorkFactor float64
}

// Interlace says how an interlaced PNG or GIF shows before its last pass.
type Interlace uint8

const (
	// InterlaceReplicate fills rows (and, for Adam7, columns) not yet
	// decoded with the nearest decoded pixel above and to the left, so
	// early passes show a blocky whole image. Firefox does this for both
	// formats. The zero value.
	InterlaceReplicate Interlace = iota
	// InterlaceSparse leaves pixels of later passes transparent.
	InterlaceSparse
)

// Options configure a Decoder. The zero value sniffs the format, uses the
// default Limits, replicates interlaced rows and converts to sRGB.
type Options struct {
	Format    Format
	Limits    Limits
	Interlace Interlace
	// KeepColorSpace leaves pixels in the image's own colour space. The
	// zero value converts to sRGB with image/icc (perceptual intent, or
	// the BMP V5 intent), as browsers do for an sRGB display.
	KeepColorSpace bool
	// ICOSize is the device pixel size used to pick an ICO or CUR entry
	// with ico.Select (favicons). Zero picks ico.Largest, as an image
	// element does.
	ICOSize int
	// ExpectedSize is the encoded size if known (Content-Length of an
	// identity-encoded response), used only to plan partial passes.
	// Zero or less means unknown. A wrong value costs efficiency, never
	// correctness: the data may be shorter or longer.
	ExpectedSize int64
}

// Header is what a Decoder knows once the image's headers have arrived.
type Header struct {
	Format        Format
	Width, Height int // coded size, the size of Canvas
	// Orientation is the EXIF orientation 1 to 8 from JPEG APP1, PNG eXIf
	// or WebP EXIF; 1 when absent. Pixels are not rotated: the painter
	// applies it (image-orientation: from-image). AVIF transforms are
	// already applied by image/avif and give 1.
	Orientation int
	// Animated is true for APNG, animated WebP and AVIF sequences from
	// their headers, and for GIF once a second frame starts.
	Animated  bool
	LoopCount int // 0 forever, as anim.Animation
	// Frames is the frame count when the header states it (APNG acTL,
	// AVIF sample table), else -1 until Done.
	Frames int
}

// DisplaySize returns the size after Orientation: Width and Height
// exchanged for orientations 5 to 8. This is the natural size layout
// uses.
func (h Header) DisplaySize() (w, ht int) {
	if h.Orientation >= 5 && h.Orientation <= 8 {
		return h.Height, h.Width
	}
	return h.Width, h.Height
}

// Pixels are premultiplied B, G, R, A bytes, sRGB-encoded unless
// Options.KeepColorSpace: the layout of image/gfx.Surface and of the
// display list's BGRA8Premul format. The pixel at (x, y) starts at
// Pix[(y-Rect.Min.Y)*Stride+(x-Rect.Min.X)*4].
type Pixels struct {
	Pix    []byte
	Stride int
	Rect   image.Rectangle
}

// Clone returns a copy of the part of p inside r, with its own Pix and a
// Stride of 4 times its width. It returns an empty Pixels when r does not
// overlap p.Rect.
func (p *Pixels) Clone(r image.Rectangle) *Pixels { panic(sketch) }

// Premultiply writes src's pixels inside r into dst, premultiplied and
// swizzled to B, G, R, A, with the rounding of image/gfx.FromImage.
// It clips r to both rectangles.
func Premultiply(dst *Pixels, src *image.NRGBA, r image.Rectangle) { panic(sketch) }

// Progress reports what one Update did.
type Progress struct {
	// Decoded is false when the schedule skipped this Update: not enough
	// new data since the last pass to be worth the work.
	Decoded bool
	// HeaderReady is true on the Update that first made Header available.
	HeaderReady bool
	// Dirty is the part of Canvas that changed.
	Dirty image.Rectangle
	// Valid is the part of Canvas that holds decoded pixels (for an
	// interlaced image, the whole canvas once pass 1 is complete, with
	// Pass telling how coarse it is). Outside it the canvas is transparent.
	Valid image.Rectangle
	// Pass counts complete interlace passes (Adam7: 1 to 7; GIF: 1 to 4)
	// or complete progressive JPEG scans. Zero for sequential images.
	Pass int
	// NewFrames is the number of animation frames completed by this
	// Update (appended to Animation().Frames).
	NewFrames int
	// Done is true when the data is closed and fully decoded; later
	// Updates change nothing.
	Done bool
}

// Decoder decodes one image incrementally. Create it with NewDecoder.
// It is not safe for concurrent use (see the package documentation).
type Decoder struct{ _ [0]func() }

// NewDecoder returns a Decoder for o. It returns ErrFormat for a Format
// outside the constants.
func NewDecoder(o Options) (*Decoder, error) { panic(sketch) }

// Write appends p to the data. It never decodes and never blocks; it
// copies p. It returns ErrTooLarge (keeping nothing of p) once the data
// would pass Limits.MaxBytes, and ErrClosed after Close.
func (d *Decoder) Write(p []byte) (int, error) { panic(sketch) }

// Close marks the end of the data. The next Update decodes the complete
// file whatever the schedule says.
func (d *Decoder) Close() error { panic(sketch) }

// NextAt returns how many bytes of data the schedule wants before the
// next partial pass, so a caller can skip Update calls until then. It
// returns 0 when the next Update will decode regardless (after Close, or
// before the header is known).
func (d *Decoder) NextAt() int64 { panic(sketch) }

// Update decodes the data received so far if the schedule allows, and
// reports what changed. A data error after some pixels were decoded ends
// decoding: the canvas keeps those pixels (browsers show them), Progress
// has Done set, and the error is returned. Errors are ErrFormat,
// ErrTooLarge and the format packages' errors (bmp.ErrUnsupported, ...);
// io.ErrUnexpectedEOF is never returned before Close, and after Close it
// means the file was truncated (the partial image stays).
func (d *Decoder) Update() (Progress, error) { panic(sketch) }

// Header returns the image header, and false until it has arrived.
func (d *Decoder) Header() (Header, bool) { panic(sketch) }

// Canvas returns the still image so far, or, for an animation, frame 0
// while it arrives (later frames are in Animation). It is nil until the
// header has arrived. The Pixels stay owned by the Decoder (see the
// package documentation).
func (d *Decoder) Canvas() *Pixels { panic(sketch) }

// Animation returns the completed frames of an animated image, converted
// like Canvas but as stored (not composited, non-premultiplied NRGBA); use
// a Player or anim.Compositor to show them. Frames only grow. It is nil
// for still images.
func (d *Decoder) Animation() *anim.Animation { panic(sketch) }

// Opaque reports whether every pixel of every frame decoded so far has
// alpha 255. It is final once Done.
func (d *Decoder) Opaque() bool { panic(sketch) }

// Player shows an animation that may still be arriving, with browser
// timing: anim.EffectiveDuration, the loop count, and a wait (not a skip)
// when the next frame has not arrived when it is due. It belongs to the
// goroutine that owns its Decoder.
type Player struct{ _ [0]func() }

// NewPlayer returns a Player positioned before the first frame of d's
// animation.
func NewPlayer(d *Decoder) *Player { panic(sketch) }

// Advance moves to the frame that should be showing at now. It returns
// the canvas area that changed (empty if none), when to call Advance
// again (zero when the animation has ended or is waiting for data; call
// again after an Update with NewFrames), and ok == false once the last
// play of the last frame has been shown.
func (p *Player) Advance(now time.Time) (changed image.Rectangle, next time.Time, ok bool) {
	panic(sketch)
}

// Canvas returns the composited frame showing now, premultiplied sRGB
// BGRA, owned by the Player until the next Advance or Reset.
func (p *Player) Canvas() *Pixels { panic(sketch) }

// Reset rewinds to before the first frame.
func (p *Player) Reset() { panic(sketch) }
