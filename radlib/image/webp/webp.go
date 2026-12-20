// Package webp decodes WebP images: lossy (VP8), lossless (VP8L), alpha
// (ALPH), animation (ANIM/ANMF) and the ICC, EXIF and XMP metadata chunks.
//
// Lossy output matches libwebp bit for bit, including its "fancy" chroma
// upsampling, so pixels are what Chrome shows. Decode registers with the
// standard image package, so image.Decode handles "webp" once this package
// is imported.
//
// # Quick start
//
//	var d webp.Decoder
//	img, info, err := d.DecodeImage(data)
//	if err != nil {
//		return err
//	}
//	fmt.Println(img.Bounds(), info.Lossless)
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package webp

import (
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"io"
	"math"
	"time"

	"git.radon.win/radon/radlib-go/v2/image/anim"
)

// DefaultMaxPixels bounds the canvas and every frame. It applies when
// Decoder.MaxPixels is zero: 2^26 pixels (8192 x 8192 fits), 256 MiB as
// NRGBA.
const DefaultMaxPixels = 1 << 26

// DefaultMaxTotalBytes bounds the decoded bytes of all frames DecodeAll
// returns together (4 bytes per pixel, NRGBA) when a Decoder sets neither
// MaxTotalBytes nor MaxPixels: 512 MiB. A canvas-sized frame of one colour
// takes a few dozen bytes of file, so frame count alone cannot bound it.
const DefaultMaxTotalBytes = 1 << 29

var (
	// ErrFormat reports data that is not a WebP file.
	ErrFormat = errors.New("webp: not a WebP file")
	// ErrTooLarge reports a canvas or frame over MaxPixels, or frames
	// over the total budget of DecodeAll.
	ErrTooLarge = errors.New("webp: image too large")
	errTooBig   = ErrTooLarge
	errRIFF     = errors.New("webp: invalid RIFF container")
	errAlpha    = errors.New("webp: invalid ALPH chunk")
)

// Info describes a WebP file without decoding its pixels.
type Info struct {
	Width, Height int // canvas size
	HasAlpha      bool
	Animated      bool
	// Lossless is true when the (first) image is VP8L.
	Lossless  bool
	LoopCount int // 0 = forever; animated files only
	// Background is the ANIM chunk's background colour (unused by
	// browsers; see anim.Compositor).
	Background     color.NRGBA
	Frames         int
	ICC, EXIF, XMP []byte
}

// Decoder holds decoding options. The zero value is ready to use.
type Decoder struct {
	// MaxPixels bounds width*height of the canvas and of every frame.
	// Zero means DefaultMaxPixels. A negative value means no limit
	// (beyond the pixels whose NRGBA bytes an int can count), for
	// trusted input only: a file of a few hundred bytes can then declare
	// a canvas or frames large enough to exhaust memory.
	MaxPixels int
	// MaxTotalBytes bounds the decoded bytes of all frames DecodeAll
	// returns together, at 4 bytes per pixel. Zero means 4*MaxPixels
	// when MaxPixels is positive (the frames' areas added together stay
	// within MaxPixels, as before v0.5.1; no total limit when
	// 4*MaxPixels overflows an int64), no total limit when MaxPixels is
	// negative, else DefaultMaxTotalBytes. A negative value means no
	// total limit, for trusted input only: frames that compress to a few
	// bytes each can then add up to more memory than the machine has.
	MaxTotalBytes int64
}

// noLimitPixels is the pixel limit for a negative MaxPixels: the most
// pixels whose NRGBA bytes an int can count.
const noLimitPixels = math.MaxInt / 4

func (d *Decoder) max() int {
	switch {
	case d == nil || d.MaxPixels == 0:
		return DefaultMaxPixels
	case d.MaxPixels < 0:
		return noLimitPixels
	}
	return d.MaxPixels
}

func (d *Decoder) maxTotal() int64 {
	switch {
	case d == nil:
		return DefaultMaxTotalBytes
	case d.MaxTotalBytes > 0:
		return d.MaxTotalBytes
	case d.MaxTotalBytes < 0 || d.MaxPixels < 0:
		return math.MaxInt64 // no total limit
	case d.MaxPixels > 0 && int64(d.MaxPixels) <= 1<<61:
		return 4 * int64(d.MaxPixels)
	case d.MaxPixels > 0:
		return math.MaxInt64 // 4*MaxPixels would overflow: no total limit
	}
	return DefaultMaxTotalBytes
}

type chunk struct {
	id   string
	data []byte
}

type frameSrc struct {
	x, y, w, h int
	dur        time.Duration
	blend      anim.Blend
	dispose    anim.Dispose
	alph       []byte
	img        chunk // "VP8 " or "VP8L"
}

type file struct {
	info   Info
	frames []frameSrc
}

func readChunks(b []byte) ([]chunk, error) {
	var cs []chunk
	for len(b) > 0 {
		if len(b) < 8 {
			return nil, errRIFF
		}
		id := string(b[:4])
		n := binary.LittleEndian.Uint32(b[4:])
		b = b[8:]
		if uint64(n) > uint64(len(b)) {
			return nil, errRIFF
		}
		cs = append(cs, chunk{id, b[:n]})
		b = b[n:]
		if n&1 == 1 && len(b) > 0 {
			b = b[1:]
		}
	}
	return cs, nil
}

func u24(b []byte) int { return int(b[0]) | int(b[1])<<8 | int(b[2])<<16 }

func parse(data []byte, max int) (*file, error) {
	if len(data) < 12 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return nil, ErrFormat
	}
	size := binary.LittleEndian.Uint32(data[4:])
	if size < 12 || uint64(size)+8 > uint64(len(data)) {
		return nil, errRIFF
	}
	cs, err := readChunks(data[12 : 8+size])
	if err != nil {
		return nil, err
	}
	if len(cs) == 0 {
		return nil, errRIFF
	}
	f := &file{}
	switch cs[0].id {
	case "VP8 ", "VP8L":
		w, h, alpha, err := imageSize(cs[0])
		if err != nil {
			return nil, err
		}
		f.info = Info{Width: w, Height: h, HasAlpha: alpha, Lossless: cs[0].id == "VP8L", Frames: 1}
		f.frames = []frameSrc{{w: w, h: h, img: cs[0], blend: anim.BlendSource}}
	case "VP8X":
		if err := f.parseExtended(cs); err != nil {
			return nil, err
		}
	default:
		return nil, errRIFF
	}
	// In 64 bits: a VP8X canvas can be 2^24 x 2^24, which wraps to 0 in a
	// 32-bit int.
	if int64(f.info.Width)*int64(f.info.Height) > int64(max) {
		return nil, errTooBig
	}
	return f, nil
}

func (f *file) parseExtended(cs []chunk) error {
	x := cs[0].data
	if len(x) < 10 {
		return errRIFF
	}
	flags := x[0]
	f.info.Width = u24(x[4:]) + 1
	f.info.Height = u24(x[7:]) + 1
	f.info.HasAlpha = flags&0x10 != 0
	animated := flags&0x02 != 0
	f.info.Animated = animated
	var alph []byte
	for _, c := range cs[1:] {
		switch c.id {
		case "ICCP":
			if f.info.ICC == nil {
				f.info.ICC = c.data
			}
		case "EXIF":
			if f.info.EXIF == nil {
				f.info.EXIF = c.data
			}
		case "XMP ":
			if f.info.XMP == nil {
				f.info.XMP = c.data
			}
		case "ANIM":
			if len(c.data) < 6 {
				return errRIFF
			}
			b := c.data
			f.info.Background = color.NRGBA{R: b[2], G: b[1], B: b[0], A: b[3]}
			f.info.LoopCount = int(binary.LittleEndian.Uint16(b[4:]))
		case "ANMF":
			if !animated {
				continue
			}
			fr, err := f.parseFrame(c.data)
			if err != nil {
				return err
			}
			f.frames = append(f.frames, fr)
		case "ALPH":
			if !animated && alph == nil {
				alph = c.data
			}
		case "VP8 ", "VP8L":
			if animated || len(f.frames) > 0 {
				continue
			}
			w, h, _, err := imageSize(c)
			if err != nil {
				return err
			}
			if w != f.info.Width || h != f.info.Height {
				return errRIFF
			}
			fr := frameSrc{w: w, h: h, img: c, blend: anim.BlendSource}
			if c.id == "VP8 " {
				fr.alph = alph
			}
			f.frames = append(f.frames, fr)
		}
	}
	if len(f.frames) == 0 {
		return errRIFF
	}
	f.info.Frames = len(f.frames)
	f.info.Lossless = f.frames[0].img.id == "VP8L"
	return nil
}

func (f *file) parseFrame(b []byte) (frameSrc, error) {
	if len(b) < 16 {
		return frameSrc{}, errRIFF
	}
	// The ANMF header's width and height (b[6:12]) are not used: like
	// libwebp's demuxer, which Chrome uses, the frame takes its size from
	// its bitstream.
	fr := frameSrc{
		x:   2 * u24(b[0:]),
		y:   2 * u24(b[3:]),
		dur: time.Duration(u24(b[12:])) * time.Millisecond,
	}
	if b[15]&2 != 0 {
		fr.blend = anim.BlendSource
	}
	if b[15]&1 != 0 {
		fr.dispose = anim.DisposeBackground
	}
	cs, err := readChunks(b[16:])
	if err != nil {
		return frameSrc{}, err
	}
	for _, c := range cs {
		switch c.id {
		case "ALPH":
			if fr.alph == nil && fr.img.id == "" {
				fr.alph = c.data
			}
		case "VP8 ", "VP8L":
			if fr.img.id != "" {
				continue
			}
			w, h, _, err := imageSize(c)
			if err != nil {
				return frameSrc{}, err
			}
			fr.w, fr.h = w, h
			fr.img = c
		}
	}
	if fr.img.id == "" {
		return frameSrc{}, errRIFF
	}
	if fr.x+fr.w > f.info.Width || fr.y+fr.h > f.info.Height {
		return frameSrc{}, errRIFF
	}
	if fr.img.id == "VP8L" {
		fr.alph = nil
	}
	return fr, nil
}

func imageSize(c chunk) (w, h int, alpha bool, err error) {
	if c.id == "VP8L" {
		b := c.data
		if len(b) < 5 || b[0] != 0x2f {
			return 0, 0, false, errVP8L
		}
		v := binary.LittleEndian.Uint32(b[1:])
		if v>>29 != 0 {
			return 0, 0, false, errVP8L
		}
		return int(v&0x3fff) + 1, int(v>>14&0x3fff) + 1, v>>28&1 == 1, nil
	}
	w, h, err = vp8Size(c.data)
	return w, h, false, err
}

// decodeFrame decodes one frame's pixels as NRGBA at the origin.
func decodeFrame(fr *frameSrc, max int) (*image.NRGBA, error) {
	if int64(fr.w)*int64(fr.h) > int64(max) {
		return nil, errTooBig
	}
	if fr.img.id == "VP8L" {
		argb, w, h, err := decodeVP8L(fr.img.data, max)
		if err != nil {
			return nil, err
		}
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		p := img.Pix
		for i, c := range argb {
			p[4*i+0] = uint8(c >> 16)
			p[4*i+1] = uint8(c >> 8)
			p[4*i+2] = uint8(c)
			p[4*i+3] = uint8(c >> 24)
		}
		return img, nil
	}
	vf, err := decodeVP8(fr.img.data, max)
	if err != nil {
		return nil, err
	}
	img := image.NewNRGBA(image.Rect(0, 0, vf.w, vf.h))
	vf.toRGBA(img.Pix, img.Stride)
	if fr.alph != nil {
		a, err := decodeAlpha(fr.alph, vf.w, vf.h, max)
		if err != nil {
			return nil, err
		}
		for i, v := range a {
			img.Pix[4*i+3] = v
		}
	}
	return img, nil
}

// decodeAlpha decodes an ALPH chunk to a w*h alpha plane.
func decodeAlpha(b []byte, w, h, max int) ([]uint8, error) {
	if len(b) < 1 {
		return nil, errAlpha
	}
	method := b[0] & 3
	filter := (b[0] >> 2) & 3
	// Bits 4-5 are the pre-processing (level reduction) hint; libwebp
	// refuses values over 1, and reserved bits 6-7, as invalid.
	if b[0]>>6 != 0 || (b[0]>>4)&3 > 1 || method > 1 {
		return nil, errAlpha
	}
	var a []uint8
	if method == 0 {
		if len(b)-1 < w*h {
			return nil, errAlpha
		}
		a = append([]uint8(nil), b[1:1+w*h]...)
	} else {
		argb, err := decodeVP8LHeaderless(b[1:], w, h, max)
		if err != nil {
			return nil, err
		}
		a = make([]uint8, w*h)
		for i, c := range argb {
			a[i] = uint8(c >> 8)
		}
	}
	unfilterAlpha(a, w, h, filter)
	return a, nil
}

func unfilterAlpha(a []uint8, w, h int, filter uint8) {
	if filter == 0 {
		return
	}
	horiz := func(prev, row []uint8) {
		var pred uint8
		if prev != nil {
			pred = prev[0]
		}
		for i := range row {
			row[i] += pred
			pred = row[i]
		}
	}
	var prev []uint8
	for y := 0; y < h; y++ {
		row := a[y*w : y*w+w]
		switch {
		case filter == 1 || prev == nil:
			horiz(prev, row)
		case filter == 2:
			for i := range row {
				row[i] += prev[i]
			}
		default: // gradient
			top, tl, left := prev[0], prev[0], prev[0]
			for i := range row {
				top = prev[i]
				g := int(left) + int(top) - int(tl)
				if g < 0 {
					g = 0
				} else if g > 255 {
					g = 255
				}
				left = row[i] + uint8(g)
				tl = top
				row[i] = left
			}
		}
		prev = row
	}
}

// Parse reads a WebP file's structure and metadata without decoding pixels.
func (d *Decoder) Parse(data []byte) (*Info, error) {
	f, err := parse(data, d.max())
	if err != nil {
		return nil, err
	}
	return &f.info, nil
}

// DecodeAll decodes every frame. A still image gives one frame covering
// the canvas. It returns an error, before decoding any pixels, when the
// canvas or a frame exceeds MaxPixels or the frames together exceed
// MaxTotalBytes (ErrTooLarge), and fails
// as a whole if any frame fails. The returned frames and Info are owned by
// the caller; Info's ICC, EXIF and XMP alias data. Safe for concurrent
// use: a Decoder is only read.
func (d *Decoder) DecodeAll(data []byte) (*anim.Animation, *Info, error) {
	f, err := parse(data, d.max())
	if err != nil {
		return nil, nil, err
	}
	// A canvas-sized frame of one colour takes a few bytes, so bound what
	// the frames hold together before decoding any of them.
	total, limit := int64(0), d.maxTotal()
	for i := range f.frames {
		total += 4 * int64(f.frames[i].w) * int64(f.frames[i].h)
		if total > limit {
			return nil, nil, errTooBig
		}
	}
	a := &anim.Animation{Width: f.info.Width, Height: f.info.Height, LoopCount: f.info.LoopCount, Background: f.info.Background}
	for i := range f.frames {
		fr := &f.frames[i]
		img, err := decodeFrame(fr, d.max())
		if err != nil {
			return nil, nil, err
		}
		img.Rect = img.Rect.Add(image.Pt(fr.x, fr.y))
		a.Frames = append(a.Frames, anim.Frame{Image: img, Duration: fr.dur, Dispose: fr.dispose, Blend: fr.blend})
	}
	return a, &f.info, nil
}

// DecodeImage decodes a still image, or the first frame of an animation
// composited onto the canvas.
func (d *Decoder) DecodeImage(data []byte) (*image.NRGBA, *Info, error) {
	f, err := parse(data, d.max())
	if err != nil {
		return nil, nil, err
	}
	fr := &f.frames[0]
	img, err := decodeFrame(fr, d.max())
	if err != nil {
		return nil, nil, err
	}
	if !f.info.Animated && img.Rect.Dx() == f.info.Width && img.Rect.Dy() == f.info.Height {
		return img, &f.info, nil
	}
	img.Rect = img.Rect.Add(image.Pt(fr.x, fr.y))
	canvas := image.NewNRGBA(image.Rect(0, 0, f.info.Width, f.info.Height))
	anim.Over(canvas, img, img.Rect)
	return canvas, &f.info, nil
}

// Decode decodes a WebP image from r (see Decoder.DecodeImage).
func Decode(r io.Reader) (image.Image, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	img, _, err := (&Decoder{}).DecodeImage(data)
	if err != nil {
		return nil, err
	}
	return img, nil
}

// DecodeConfig returns the canvas size and colour model.
func DecodeConfig(r io.Reader) (image.Config, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return image.Config{}, err
	}
	info, err := (&Decoder{}).Parse(data)
	if err != nil {
		return image.Config{}, err
	}
	return image.Config{ColorModel: color.NRGBAModel, Width: info.Width, Height: info.Height}, nil
}

func init() {
	image.RegisterFormat("webp", "RIFF????WEBP", Decode, DecodeConfig)
}
