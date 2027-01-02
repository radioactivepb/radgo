package jpx

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"slices"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

var (
	// ErrFormat reports data that is damaged, cut short or no JPEG 2000
	// picture. The format has no checksums, so damage can also go
	// unnoticed.
	ErrFormat = errors.New("jpx: invalid data")
	// ErrTooLarge reports a picture over Options.MaxPixels, or data that
	// needs more memory or time than Options.MaxMemory and Options.MaxWork
	// allow.
	ErrTooLarge = errors.New("jpx: too large")
	// ErrUnsupported reports valid data that this package does not decode;
	// it matches errors.ErrUnsupported. See the package doc for the list.
	ErrUnsupported = errs.Unsupported("jpx: unsupported feature")
)

// Default limits.
const (
	// DefaultMaxPixels is the largest width times height that Decode
	// decodes when Options.MaxPixels is zero: 2^26 pixels, a 24 x 36 inch
	// sheet at 270 dots an inch.
	DefaultMaxPixels = 1 << 26
	// DefaultMaxMemory is about how many bytes Decode takes at most when
	// Options.MaxMemory is zero: 2 GiB. On 32-bit systems it takes half of
	// it.
	DefaultMaxMemory int64 = 2 << 30
	// DefaultMaxWorkPerSample is how many steps Decode takes at most for
	// each sample when Options.MaxWork is zero, besides those for the data.
	DefaultMaxWorkPerSample = 128
)

// Options configure Decode. A nil *Options means all defaults.
type Options struct {
	// MaxPixels bounds width times height of the picture as it is stored;
	// more is ErrTooLarge. Zero means DefaultMaxPixels. A negative value
	// means no limit, for trusted data only.
	MaxPixels int

	// MaxMemory is about how many bytes the picture and the work on it may
	// take, besides the data; more is ErrTooLarge (see MaxShrink). Zero
	// means DefaultMaxMemory. A negative value means no limit, for trusted
	// data only.
	MaxMemory int64

	// MaxWork bounds the time, in steps (see the package doc); more is
	// ErrTooLarge. Zero means DefaultMaxWorkPerSample for each sample of
	// the picture (width times height times channels), plus 1024 for each
	// byte of data and 2^20. A negative value means no limit, for trusted
	// data only.
	MaxWork int64

	// MaxShrink allows Decode to give a picture that needs more than
	// MaxMemory smaller: at half its width and height, or a quarter and so
	// on, at most MaxShrink halvings and as many as it was stored for. Zero
	// means never: it is ErrTooLarge then.
	MaxShrink int

	// Components gives the components of the codestream as they are, in
	// their order: the palette, the channel definitions and the colour
	// space of the JP2 file around it are left out. A PDF image with an
	// Indexed colour space of its own is read so.
	Components bool

	// AlphaLast takes the last channel as the opacity if the data does not
	// say what its channels are and has more of them than colours: two for
	// grey, four for RGB (also in a bare codestream, where four are CMYK
	// otherwise) or five for CMYK. Without it such a channel is left out if
	// the colour space is known, because it can as well be, for example, the
	// infrared of an aerial picture. A PDF image with SMaskInData is read so.
	AlphaLast bool
}

// Space is what the colour channels of a picture mean.
type Space uint8

const (
	// SpaceUnknown: the data does not say, as a bare codestream never
	// does. Picture.Image takes one channel as grey, three as RGB and four
	// as CMYK.
	SpaceUnknown Space = iota
	// SpaceGray is one channel, 0 for black.
	SpaceGray
	// SpaceRGB is red, green and blue: sRGB, or the RGB of Config.ICC. The
	// YCbCr of the sYCC space is given as RGB.
	SpaceRGB
	// SpaceCMYK is cyan, magenta, yellow and black, 0 for no ink.
	SpaceCMYK
	// SpaceOther is a colour space that this package does not convert,
	// such as CIELab or a vendor's own. The channels are as stored.
	SpaceOther
)

// String returns the name of s: "unknown", "gray", "RGB", "CMYK" or
// "other".
func (s Space) String() string {
	switch s {
	case SpaceUnknown:
		return "unknown"
	case SpaceGray:
		return "gray"
	case SpaceRGB:
		return "RGB"
	case SpaceCMYK:
		return "CMYK"
	case SpaceOther:
		return "other"
	}
	return fmt.Sprintf("Space(%d)", uint8(s))
}

// channels is how many colour channels s has, or 0 if that is not known.
func (s Space) channels() int {
	switch s {
	case SpaceGray:
		return 1
	case SpaceRGB:
		return 3
	case SpaceCMYK:
		return 4
	}
	return 0
}

// Config describes a picture.
type Config struct {
	// Width and Height are its size in pixels.
	Width, Height int
	// Depth is how many bits its samples have, 1 to 16: those of the
	// deepest channel, which the others are scaled to.
	Depth int
	// Space is what the colour channels mean, and Colors how many there
	// are.
	Space  Space
	Colors int
	// Alpha tells that a channel of opacity follows the colours.
	Alpha bool
	// Premultiplied tells that the colours were multiplied by the opacity.
	Premultiplied bool
	// ICC is the ICC profile of the colours, or nil if there is none.
	ICC []byte
}

// Channels is how many samples a pixel has: Colors, and one more with
// Alpha.
func (c *Config) Channels() int {
	if c.Alpha {
		return c.Colors + 1
	}
	return c.Colors
}

// SampleBytes is how many bytes a sample takes in Picture.Pix: 1, or 2 if
// Depth is more than 8.
func (c *Config) SampleBytes() int {
	if c.Depth > 8 {
		return 2
	}
	return 1
}

// Picture is a decoded picture.
type Picture struct {
	Config

	// Pix holds the samples, row by row from the top, those of a pixel
	// beside each other: the colours, then the opacity. They go from 0 to
	// 1<<Depth-1; signed ones are moved up to that. One takes SampleBytes
	// bytes, the higher first. Rows are not padded.
	Pix []byte

	// Shrunk is how often the size was halved to stay within
	// Options.MaxMemory. Width and Height are those of the smaller
	// picture.
	Shrunk int

	// Work is how many steps the decoding took, as Options.MaxWork counts
	// them.
	Work int64
}

// failure is what fail panics with. try turns it into an error.
type failure struct {
	kind error
	what string
}

func (f failure) err() error {
	if f.what == "" {
		return fmt.Errorf("jpx: %w", f.kind)
	}
	return fmt.Errorf("%w: %s", f.kind, f.what)
}

func fail(what string)     { panic(failure{ErrFormat, what}) }
func tooLarge(what string) { panic(failure{ErrTooLarge, what}) }
func refuse(what string)   { panic(failure{ErrUnsupported, what}) }

// caught runs f and returns what it failed with, or nil.
func caught(f func()) (bad *failure) {
	defer func() {
		if e := recover(); e != nil {
			f, ok := e.(failure)
			if !ok {
				panic(e)
			}
			bad = &f
		}
	}()
	f()
	return nil
}

// damage is caught where only damage is caught; other failures go on.
func damage(f func()) (bad *failure) {
	if bad = caught(f); bad != nil && bad.kind != ErrFormat {
		panic(*bad)
	}
	return bad
}

type decoder struct {
	ctx  context.Context
	opt  Options
	file jp2
	Config

	x0, y0, x1, y1   int // the picture on the reference grid
	tw, th, tx0, ty0 int // the tiles
	comps            []component
	cols, rows       int  // of tiles
	base             tile // parameters of the main header
	tiles            map[int]*tile
	heads            []byte // packet headers of the main header, PPM
	hasHeads         bool

	channels []channel // of the result
	needed   []bool    // the components that they come from

	reduce        int // the picture is made 1<<reduce times smaller
	left, top     int // of the result on the grid, made smaller
	pix           []byte
	work, workMax int64
	room          int64    // bytes that may still be taken
	tail          *failure // what ended the reading of the tiles early
	after         []byte   // the data from there on
	fault         error    // the first one that did not end the decoding
	order         []packet
	parts         []part
	tileComps     scratch[tileComp]
	resolutions   scratch[resolution]
	precincts     scratch[precinct]
}

// component is what the header says about one, A.5.1.
type component struct {
	depth  int
	signed bool
	dx, dy int
}

// spend counts n steps of work before they are done.
func (d *decoder) spend(n int64) {
	before := d.work
	if d.work += n; d.work > d.workMax {
		tooLarge("it takes too long to decode")
	}
	if before>>20 != d.work>>20 {
		d.check()
	}
}

// check stops the decoding once the context has ended.
func (d *decoder) check() {
	if err := d.ctx.Err(); err != nil {
		panic(failure{err, ""})
	}
}

// hold counts n bytes of memory before they are taken.
func (d *decoder) hold(n int64) {
	if d.room -= n; d.room < 0 {
		tooLarge("it takes too much memory")
	}
}

// note remembers damage after which the decoding goes on.
func (d *decoder) note(bad *failure) {
	if bad != nil && d.fault == nil {
		d.fault = bad.err()
	}
}

// DecodeConfig reads the size and the channels of a JP2 file or a bare
// codestream without decoding it. Of opt, which may be nil, only Components
// and AlphaLast are used, so the size may be more than Decode allows. The
// errors wrap ErrFormat, ErrUnsupported or, for sides over 2^29, ErrTooLarge.
func DecodeConfig(data []byte, opt *Options) (Config, error) {
	d := &decoder{ctx: context.Background()}
	if opt != nil {
		d.opt = *opt
	}
	if bad := caught(func() { d.start(data) }); bad != nil {
		return Config{}, bad.err()
	}
	return d.Config, nil
}

// Decode decodes a JP2 file or a bare codestream. A nil opt means the
// defaults.
//
// If the data is damaged or cut short after its header, Decode returns what
// it decoded, with an error that wraps ErrFormat: the picture is not nil then,
// and what is missing in it is blurred, or medium grey where there is nothing
// of a tile. All other errors come without a picture. They wrap ErrFormat,
// ErrTooLarge, ErrUnsupported or, once ctx has ended, its error.
func Decode(ctx context.Context, data []byte, opt *Options) (*Picture, error) {
	d := &decoder{ctx: ctx, tiles: map[int]*tile{}}
	if opt != nil {
		d.opt = *opt
	}
	if bad := caught(func() { d.decode(data) }); bad != nil {
		return nil, bad.err()
	}
	return &Picture{Config: d.Config, Pix: d.pix, Shrunk: d.reduce, Work: d.work}, d.fault
}

// start reads up to the size of the picture, and works out its channels. It
// returns the codestream after the size.
func (d *decoder) start(data []byte) *reader {
	r := &reader{b: d.file.codestream(data), p: 2}
	if m := r.u16(); m != mSIZ { // it is the first, A.5.1
		fail("the size is missing")
	}
	d.size(r.segment())
	d.chooseChannels()
	return r
}

func (d *decoder) decode(data []byte) {
	d.check()
	r := d.start(data)
	pixels := int64(d.Width) * int64(d.Height)
	switch most := int64(d.opt.MaxPixels); {
	case most == 0 && pixels > DefaultMaxPixels, most > 0 && pixels > most:
		tooLarge(fmt.Sprintf("a picture of %d x %d pixels", d.Width, d.Height))
	}
	samples := int64(max(len(d.channels), 1))
	if hi, lo := bits.Mul64(uint64(pixels), uint64(samples)*2*DefaultMaxWorkPerSample); hi != 0 || lo > math.MaxInt64/2 {
		tooLarge(fmt.Sprintf("a picture of %d x %d pixels", d.Width, d.Height))
	}
	samples *= pixels
	switch d.workMax = d.opt.MaxWork; {
	case d.workMax == 0:
		d.workMax = DefaultMaxWorkPerSample*samples + 1024*int64(len(data)) + 1<<20
	case d.workMax < 0:
		d.workMax = math.MaxInt64 / 2
	}
	switch d.room = d.opt.MaxMemory; {
	case d.room == 0:
		d.room = min(DefaultMaxMemory, math.MaxInt/2+1)
	case d.room < 0:
		d.room = math.MaxInt64 / 2
	}

	rest := d.header(r)
	d.tail = damage(func() { d.readTiles(rest) })
	if len(d.tiles) == 0 {
		fail("there are no tiles")
	}
	if !blank(d.after) {
		d.note(d.tail)
	}
	if n := d.cols*d.rows - len(d.tiles); n > 0 {
		d.note(d.tail)
		d.note(&failure{ErrFormat, fmt.Sprintf("%d of %d tiles are missing", n, d.cols*d.rows)})
	}
	d.foresee()
	d.allocate()
	order := make([]int, 0, len(d.tiles))
	for i := range d.tiles {
		order = append(order, i)
	}
	slices.Sort(order)
	for _, i := range order {
		d.check()
		t := d.tiles[i]
		delete(d.tiles, i)
		room := d.room
		d.note(damage(func() { d.decodeTile(t) }))
		d.room = room
	}
	d.finish()
	d.check()
}
