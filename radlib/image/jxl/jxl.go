// Package jxl decodes JPEG XL images (ISO/IEC 18181).
package jxl

import (
	"image"
	"image/color"
	"image/draw"
	"io"
	"math"
	"time"

	"git.radon.win/radon/radgo/radlib/image/anim"
)

// DefaultMaxPixels bounds the area of a picture and of each of its frames when
// Decoder.MaxPixels is zero: 2^25 pixels (8K UHD fits). One of this size with
// alpha needs about 1 GB while decoding.
const DefaultMaxPixels = 1 << 25

// DefaultMaxTotalPixels bounds the pixels of all frames together when
// Decoder.MaxTotalPixels is zero: 2^27. A frame can take a few bytes, so a tiny
// file can have any number of them.
const DefaultMaxTotalPixels = 1 << 27

// Info describes a JPEG XL file.
type Info struct {
	// Width and Height are the displayed size, in the right orientation.
	Width, Height int
	BitDepth      int  // of the original
	Float         bool // the original has floating point numbers
	HasAlpha      bool
	// Premultiplied reports colors multiplied by alpha. Decoded images are
	// *image.RGBA or *image.RGBA64 then.
	Premultiplied bool
	Monochrome    bool
	Animated      bool
	// LoopCount is how many times an animation plays; 0 means forever.
	LoopCount int
	// Orientation is that of Exif, 1 to 8. Decoded images are turned already.
	Orientation int

	// ColorPrimaries and TransferCharacteristics are code points of ITU-T
	// H.273 for the decoded image, or 2 where there is none. Then ICC is its
	// profile, unless a file has neither.
	ColorPrimaries          int
	TransferCharacteristics int
	// PeakNits is how bright the brightest white is meant to be, in cd/m2.
	PeakNits float32

	// HasJPEG reports that the file has what JPEG needs to give the original
	// JPEG back.
	HasJPEG bool

	ICC, EXIF, XMP []byte
}

// Decoder holds decoding options. The zero value is ready to use.
type Decoder struct {
	// MaxPixels bounds the area of the picture and of every frame. Zero means
	// DefaultMaxPixels. A negative value means no limit, for trusted input
	// only: a file of a few dozen bytes can then declare an image large enough
	// to exhaust memory.
	MaxPixels int
	// MaxTotalPixels bounds the sum of the areas of all frames that are
	// decoded, also of those that others are made of. Zero means
	// DefaultMaxTotalPixels, or no limit when MaxPixels is negative. A
	// negative value means no limit, for trusted input only.
	MaxTotalPixels int
}

const noLimitPixels = math.MaxInt / 16

func (d *Decoder) limits() (pixels, total int) {
	pixels, total = DefaultMaxPixels, DefaultMaxTotalPixels
	if d == nil {
		return pixels, total
	}
	switch {
	case d.MaxPixels < 0:
		pixels, total = noLimitPixels, noLimitPixels
	case d.MaxPixels > 0:
		pixels = min(d.MaxPixels, noLimitPixels)
	}
	switch {
	case d.MaxTotalPixels < 0:
		total = noLimitPixels
	case d.MaxTotalPixels > 0:
		total = min(d.MaxTotalPixels, noLimitPixels)
	}
	return pixels, max(pixels, total)
}

// open reads what comes before the frames.
func open(data []byte) (c *container, h *imageHeader, r *bitReader) {
	c = readContainer(data)
	r = newBitReader(c.stream)
	return c, readImageHeader(r), r
}

func info(c *container, h *imageHeader) *Info {
	i := &Info{
		Width: h.width, Height: h.height,
		BitDepth: h.depth.bits, Float: h.depth.exponent > 0,
		Monochrome: h.color.space == spaceGray,
		Animated:   h.animated, LoopCount: int(min(h.loops, math.MaxInt32)),
		Orientation:    h.orientation,
		PeakNits:       h.intensity,
		ColorPrimaries: 2, TransferCharacteristics: 2,
		HasJPEG: c.jpeg != nil,
		EXIF:    c.exif, XMP: c.xmp,
	}
	if h.orientation > 4 {
		i.Width, i.Height = i.Height, i.Width
	}
	if a := h.alpha(); a >= 0 {
		i.HasAlpha, i.Premultiplied = true, h.extra[a].associated
	}
	out := h.color
	if h.xyb {
		out = h.target()
	}
	switch {
	case out.icc:
		i.ICC = h.profile
	case out.space == spaceRGB || out.space == spaceGray:
		i.ColorPrimaries = int(out.primaries)
		switch out.primaries {
		case primariesP3:
			if i.ColorPrimaries = 12; out.white == whiteDCI {
				i.ColorPrimaries = 11
			} else if out.white != whiteD65 {
				i.ColorPrimaries = 2
			}
		default:
			if out.white != whiteD65 {
				i.ColorPrimaries = 2
			}
		}
		switch i.TransferCharacteristics = int(out.transfer); {
		case out.transfer != transferGamma:
		case math.Abs(out.gamma-1/2.2) < 1e-4:
			i.TransferCharacteristics = 4
		case math.Abs(out.gamma-1/2.8) < 1e-4:
			i.TransferCharacteristics = 5
		default:
			i.TransferCharacteristics = 2
		}
	}
	return i
}

// Parse reads the headers and metadata of a file without decoding pixels.
func (d *Decoder) Parse(data []byte) (i *Info, err error) {
	defer catch(&err)
	c, h, _ := open(data)
	return info(c, h), nil
}

func (d *Decoder) start(data []byte) (*Info, *decoder) {
	c, h, r := open(data)
	pixels, total := d.limits()
	if int64(h.width)*int64(h.height) > int64(pixels) {
		tooLarge("%d x %d", h.width, h.height)
	}
	return info(c, h), newDecoder(h, r, pixels, total)
}

// DecodeImage decodes a picture, or the first frame of an animation. The image
// is *image.NRGBA, *image.RGBA if the file has colors multiplied by alpha, or
// *image.Gray; for more than 8 bits *image.NRGBA64, *image.RGBA64 or
// *image.Gray16.
func (d *Decoder) DecodeImage(data []byte) (m image.Image, i *Info, err error) {
	defer catch(&err)
	i, dec := d.start(data)
	p, _ := dec.next()
	return dec.h.image(p, false), i, nil
}

// DecodeAll decodes all frames with 8 bits for each color. A still picture gives
// one. Each frame is a whole picture.
func (d *Decoder) DecodeAll(data []byte) (a *anim.Animation, i *Info, err error) {
	defer catch(&err)
	i, dec := d.start(data)
	a = &anim.Animation{Width: i.Width, Height: i.Height, LoopCount: i.LoopCount}
	for {
		p, f := dec.next()
		frame := anim.Frame{Image: toNRGBA(dec.h.image(p, true)), Blend: anim.BlendSource}
		if t := dec.h.ticks; t[0] > 0 {
			seconds := float64(f.duration) * float64(t[1]) / float64(t[0])
			frame.Duration = time.Duration(min(seconds*1e9, math.MaxInt64/2))
		}
		a.Frames = append(a.Frames, frame)
		if f.last {
			return a, i, nil
		}
	}
}

func toNRGBA(m image.Image) *image.NRGBA {
	if n, ok := m.(*image.NRGBA); ok {
		return n
	}
	n := image.NewNRGBA(m.Bounds())
	draw.Draw(n, n.Rect, m, image.Point{}, draw.Src)
	return n
}

// Decode reads a JPEG XL picture with the default Decoder.
func Decode(r io.Reader) (image.Image, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	m, _, err := (*Decoder)(nil).DecodeImage(data)
	return m, err
}

// DecodeConfig returns the color model and size of a JPEG XL picture without
// decoding it.
func DecodeConfig(r io.Reader) (c image.Config, err error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return c, err
	}
	i, err := (*Decoder)(nil).Parse(data)
	if err != nil {
		return c, err
	}
	c.Width, c.Height = i.Width, i.Height
	wide := i.BitDepth > 8 || i.Float
	switch {
	case i.Monochrome && !i.HasAlpha && wide:
		c.ColorModel = color.Gray16Model
	case i.Monochrome && !i.HasAlpha:
		c.ColorModel = color.GrayModel
	case i.Premultiplied && wide:
		c.ColorModel = color.RGBA64Model
	case i.Premultiplied:
		c.ColorModel = color.RGBAModel
	case wide:
		c.ColorModel = color.NRGBA64Model
	default:
		c.ColorModel = color.NRGBAModel
	}
	return c, nil
}

func init() {
	image.RegisterFormat("jxl", bareMagic, Decode, DecodeConfig)
	image.RegisterFormat("jxl", signatureBox, Decode, DecodeConfig)
}
