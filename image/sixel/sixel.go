// Package sixel decodes DEC sixel graphics, the bitmap format terminals
// such as xterm, foot, WezTerm and the VT340 accept inside a DCS string.
//
// # Quick start
//
//	img := sixel.Decode(data, 0) // 0 means sixel.DefaultMaxSide
//	fmt.Println(img.Bounds(), img.RGBAAt(0, 0))
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package sixel

import (
	"image"
	"math"
	"math/bits"
)

// DefaultMaxSide is the largest width or height Decode grows an image to
// when no limit is given.
const DefaultMaxSide = 10000

// DefaultMaxPixels is the most pixels (width times height) DecodeOptions
// lets an image have when Options.MaxPixels is zero: 16 Mi pixels, 64 MiB
// as RGBA.
const DefaultMaxPixels = 16 << 20

// Options bounds what DecodeOptions allocates. The zero value means the
// defaults.
type Options struct {
	// MaxSide is the largest width or height, in pixels, the image grows
	// to. Zero or less means DefaultMaxSide; more than 1<<20 means 1<<20.
	MaxSide int
	// MaxPixels is the most pixels (width times height) the image may
	// have; it is also a bound on the working canvas, so at most about
	// twice MaxPixels*4 bytes are allocated at once. Zero means
	// DefaultMaxPixels, negative means no limit beyond MaxSide.
	MaxPixels int
}

// maxSideLimit caps MaxSide, so MaxSide squared and the column arithmetic
// cannot overflow.
const maxSideLimit = 1 << 20

// Drawing work budget: a decode paints at most paintPerPixel times the
// image's area plus paintPerByte pixels a byte of data; past it drawing
// is dropped (parsing goes on). Real images paint each pixel about once;
// without the budget a repeat plus a graphics carriage return ("!9999~$")
// paints 60,000 pixels for 7 bytes, over and over.
const (
	paintPerPixel = 4
	paintPerByte  = 64
)

// vt340Palette is the VT340 default palette for the first 16 registers.
var vt340Palette = [16][3]uint8{
	{0, 0, 0}, {51, 51, 204}, {204, 33, 33}, {51, 204, 51},
	{204, 51, 204}, {51, 204, 204}, {204, 204, 51}, {135, 135, 135},
	{66, 66, 66}, {84, 84, 153}, {153, 66, 66}, {84, 153, 84},
	{153, 84, 153}, {84, 153, 153}, {153, 153, 84}, {204, 204, 204},
}

// Decode decodes sixel data: the body of a sixel DCS string, everything
// after the final 'q' and before the string terminator. Pixels that are
// never drawn stay transparent. The image grows to fit what is drawn and
// to the size the raster attributes ("Pan;Pad;Ph;Pv) ask for, but neither
// side grows past maxSide pixels (DefaultMaxSide if maxSide <= 0); drawing
// beyond that is dropped. Decode returns nil if nothing was drawn.
//
// Colour registers start with the VT340's 16-colour palette, repeated over
// all 256 registers, and accept both RGB (2) and HLS (1) definitions.
//
// Decode bounds only the sides, so an image can take maxSide*maxSide*4
// bytes (381 MiB at DefaultMaxSide). For data from an untrusted source use
// DecodeOptions, which also bounds the pixel count.
func Decode(data []byte, maxSide int) *image.RGBA {
	return DecodeOptions(data, &Options{MaxSide: maxSide, MaxPixels: -1})
}

// DecodeOptions is Decode with limits on the image size: neither side
// grows past o.MaxSide, and the image does not grow past o.MaxPixels
// pixels; drawing that would need more is dropped, as is a raster
// attribute asking for more. o may be nil for the defaults.
//
// Drawing is also bounded in work: pixels painted over and over (a repeat
// count followed by a graphics carriage return, again and again) stop
// being drawn once the decode has painted a few times the image's area.
func DecodeOptions(data []byte, o *Options) *image.RGBA {
	img, _ := decode(data, o)
	return img
}

// decode is DecodeOptions, also reporting how many pixels it painted.
func decode(data []byte, o *Options) (*image.RGBA, int64) {
	var opt Options
	if o != nil {
		opt = *o
	}
	maxSide := opt.MaxSide
	if maxSide <= 0 {
		maxSide = DefaultMaxSide
	}
	maxSide = min(maxSide, maxSideLimit)
	maxPixels := int64(opt.MaxPixels)
	switch {
	case maxPixels == 0:
		maxPixels = DefaultMaxPixels
	case maxPixels < 0:
		maxPixels = int64(maxSide) * int64(maxSide)
	}
	// A canvas of maxPixels must be addressable as RGBA bytes in an int.
	maxPixels = min(maxPixels, int64(math.MaxInt/4))
	var pal [256][4]uint8
	for i := range pal {
		c := vt340Palette[i%16]
		pal[i] = [4]uint8{c[0], c[1], c[2], 255}
	}
	var (
		w, h   int // canvas size grown so far
		x, y   int // y is the top of the current band
		color  int
		pixels []uint8 // RGBA rows of width cap
		stride int     // canvas width allocated
		rows   int     // canvas height allocated
		paint  int64   // pixels painted so far (the work budget)
	)
	paintBase := int64(paintPerByte) * int64(len(data))
	grow := func(nw, nh int) bool {
		if nw > maxSide || nh > maxSide {
			return false
		}
		if nw <= stride && nh <= rows {
			return true
		}
		// The image will be at least max(w, nw) by max(h, nh).
		if int64(max(w, nw))*int64(max(h, nh)) > maxPixels {
			return false
		}
		ns, nr := max(stride, nw, 64), max(rows, nh, 6)
		if nw > stride {
			ns = max(nw, stride*2)
		}
		if nh > rows {
			nr = max(nh, rows*2)
		}
		ns, nr = min(ns, maxSide), min(nr, maxSide)
		if int64(ns)*int64(nr) > maxPixels {
			// Doubling would pass the budget: grow only as far as needed.
			ns, nr = max(stride, nw), max(rows, nh)
			if int64(ns)*int64(nr) > maxPixels {
				ns, nr = max(w, nw), max(h, nh)
			}
		}
		np := make([]uint8, ns*nr*4)
		// Only the w by h corner holds anything, and the new canvas
		// holds at least that.
		for r := 0; r < h; r++ {
			copy(np[r*ns*4:r*ns*4+w*4], pixels[r*stride*4:r*stride*4+w*4])
		}
		pixels, stride, rows = np, ns, nr
		return true
	}
	// advance moves the column right, clamped just past maxSide so repeated
	// huge repeat counts cannot overflow int (32-bit platforms).
	advance := func(n int) { x = min(x+n, maxSide+1) }
	put := func(six byte, n int) {
		if six == 0 {
			advance(n)
			return
		}
		cost := int64(n) * int64(bits.OnesCount8(six))
		if paint+cost > paintBase+paintPerPixel*int64(max(w, x+n))*int64(max(h, y+6)) || !grow(x+n, y+6) {
			advance(n)
			return
		}
		paint += cost
		c := pal[color]
		for b := 0; b < 6; b++ {
			if six&(1<<b) == 0 {
				continue
			}
			off := ((y+b)*stride + x) * 4
			for i := 0; i < n; i++ {
				copy(pixels[off+i*4:off+i*4+4], c[:])
			}
		}
		advance(n)
		w = max(w, x)
		h = max(h, y+6)
	}

	num := func(i int) (int, int) {
		n := 0
		for i < len(data) && data[i] >= '0' && data[i] <= '9' {
			if n < 1<<20 {
				n = n*10 + int(data[i]-'0')
			}
			i++
		}
		return n, i
	}
	params := func(i int) ([]int, int) {
		var ps []int
		for {
			n, j := num(i)
			ps = append(ps, n)
			i = j
			if i < len(data) && data[i] == ';' {
				i++
				continue
			}
			return ps, i
		}
	}

	for i := 0; i < len(data); {
		b := data[i]
		switch {
		case b >= '?' && b <= '~':
			put(b-'?', 1)
			i++
		case b == '!': // repeat
			n, j := num(i + 1)
			i = j
			if i < len(data) && data[i] >= '?' && data[i] <= '~' {
				put(data[i]-'?', max(n, 1))
				i++
			}
		case b == '#': // colour
			ps, j := params(i + 1)
			i = j
			color = ps[0] % 256
			if len(ps) >= 5 {
				var r, g, bb uint8
				if ps[1] == 1 {
					r, g, bb = hls(ps[2], ps[3], ps[4])
				} else {
					pc := func(v int) uint8 { return uint8(min(v, 100) * 255 / 100) }
					r, g, bb = pc(ps[2]), pc(ps[3]), pc(ps[4])
				}
				pal[color] = [4]uint8{r, g, bb, 255}
			}
		case b == '"': // raster attributes: Pan;Pad;Ph;Pv
			ps, j := params(i + 1)
			i = j
			if len(ps) >= 4 && ps[2] > 0 && ps[3] > 0 {
				if grow(ps[2], ps[3]) {
					w, h = max(w, ps[2]), max(h, ps[3])
				}
			}
		case b == '$':
			x = 0
			i++
		case b == '-':
			x = 0
			y = min(y+6, maxSide+1)
			i++
		default:
			i++
		}
	}
	if w == 0 || h == 0 {
		return nil, paint
	}
	if stride == w && rows == h {
		return &image.RGBA{Pix: pixels[:w*h*4], Stride: w * 4, Rect: image.Rect(0, 0, w, h)}, paint
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for r := 0; r < h; r++ {
		copy(img.Pix[r*img.Stride:], pixels[r*stride*4:r*stride*4+w*4])
	}
	return img, paint
}

// hls converts DEC HLS (hue 0-360 with blue at 0, lightness and saturation
// 0-100) to RGB.
func hls(hue, lum, sat int) (uint8, uint8, uint8) {
	h := math.Mod(float64(hue)+240, 360) / 360 // DEC puts blue at 0°
	l, s := float64(min(max(lum, 0), 100))/100, float64(min(max(sat, 0), 100))/100
	if s == 0 {
		v := uint8(l * 255)
		return v, v, v
	}
	var q float64
	if l < 0.5 {
		q = l * (1 + s)
	} else {
		q = l + s - l*s
	}
	p := 2*l - q
	f := func(t float64) uint8 {
		t = math.Mod(t+1, 1)
		var v float64
		switch {
		case t < 1.0/6:
			v = p + (q-p)*6*t
		case t < 0.5:
			v = q
		case t < 2.0/3:
			v = p + (q-p)*(2.0/3-t)*6
		default:
			v = p
		}
		return uint8(math.Round(v * 255))
	}
	return f(h + 1.0/3), f(h), f(h - 1.0/3)
}
