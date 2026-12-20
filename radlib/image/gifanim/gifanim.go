// Package gifanim decodes animated GIFs into the shared animation model
// (image/anim) with the leniency browsers show. Frame pixels are decoded by
// the standard library's image/gif; this package walks the block structure
// itself so that one bad or truncated frame does not lose the whole file.
//
// Differences from calling gif.DecodeAll directly, all matching Chrome and
// Firefox:
//   - a truncated file keeps every complete frame, and a frame cut short
//     keeps the pixels it has (the rest is transparent);
//   - frames that reach past the logical screen are clipped; a first frame
//     larger than the screen (or any first frame of a GIF87a) sets the
//     screen size; zero-size frames cover the screen;
//   - LZW streams with extra data, pixel indexes past the palette and
//     frames with no color table are drawn the way Firefox draws them;
//   - disposal 4 means "restore previous", and disposal to background
//     clears to transparent rather than to the background color;
//   - the NETSCAPE2.0 loop count n means n+1 plays, and no loop extension
//     means one play.
//
// # Quick start
//
//	a, info, err := gifanim.DecodeAll(data)
//	if err != nil {
//		return err
//	}
//	fmt.Println(info.Width, info.Height, len(a.Frames))
//	c := anim.NewCompositor(a) // render each frame as a viewer shows it
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package gifanim

import (
	"bytes"
	"compress/lzw"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"io"
	"math"
	"time"

	"git.radon.win/radon/radgo/radlib/image/anim"
)

// ErrFormat reports data that is not a GIF or has no decodable frame.
var ErrFormat = errors.New("gifanim: invalid GIF")

// ErrTooLarge reports a canvas or frame over Decoder.MaxPixels, or frames
// over the total budget of DecodeAll.
var ErrTooLarge = errors.New("gifanim: image too large")

// ErrTooBig is the old name of ErrTooLarge; both hold the same value, so
// errors.Is matches either.
//
// Deprecated: use ErrTooLarge, the name the other image packages use.
var ErrTooBig = ErrTooLarge

// DefaultMaxPixels bounds the canvas and every frame. It applies when
// Decoder.MaxPixels is zero: 2^26 pixels (8192 x 8192 fits), 256 MiB as
// NRGBA.
const DefaultMaxPixels = 1 << 26

// DefaultMaxTotalBytes bounds the decoded bytes of the canvas plus all
// frames DecodeAll returns (4 bytes per pixel, NRGBA) when a Decoder sets
// neither MaxTotalBytes nor MaxPixels: 512 MiB. LZW codes a canvas-sized
// frame of one colour in a few hundred bytes.
const DefaultMaxTotalBytes = 1 << 29

// Info describes a GIF without decoding its pixels.
type Info struct {
	Width, Height int // logical screen, after the first-frame adjustment
	LoopCount     int // plays, 0 = forever (anim.Animation convention)
	Frames        int // complete or partial image blocks found
	Background    color.NRGBA
	Comments      []string
	Truncated     bool // the stream ended before the trailer
}

// Decoder holds limits. The zero value uses DefaultMaxPixels and
// DefaultMaxTotalBytes.
type Decoder struct {
	// MaxPixels bounds the area of the canvas and of every frame (a GIF
	// frame may be larger than the canvas). Zero means DefaultMaxPixels.
	// A negative value means no limit (beyond the pixels whose NRGBA
	// bytes an int can count), for trusted input only: a file of a few
	// hundred bytes can then declare a screen or frames large enough to
	// exhaust memory.
	MaxPixels int64
	// MaxTotalBytes bounds the decoded bytes of the canvas plus all
	// frames, at 4 bytes per pixel. Zero means 4*MaxPixels when MaxPixels
	// is positive (canvas plus frame areas stay within MaxPixels, as
	// before v0.5.1; no total limit when 4*MaxPixels overflows an int64),
	// no total limit when MaxPixels is negative, else
	// DefaultMaxTotalBytes. A negative value means no total limit, for
	// trusted input only: frames that compress to a few bytes each can
	// then add up to more memory than the machine has.
	MaxTotalBytes int64
}

func (d *Decoder) maxTotal() int64 {
	switch {
	case d.MaxTotalBytes > 0:
		return d.MaxTotalBytes
	case d.MaxTotalBytes < 0 || d.MaxPixels < 0:
		return math.MaxInt64 // no total limit
	case d.MaxPixels > 0 && d.MaxPixels <= 1<<61:
		return 4 * d.MaxPixels
	case d.MaxPixels > 0:
		return math.MaxInt64 // 4*MaxPixels would overflow: no total limit
	}
	return DefaultMaxTotalBytes
}

// maxPixels returns MaxPixels, DefaultMaxPixels when it is zero, or the
// most pixels whose NRGBA bytes an int can count when it is negative.
func (d *Decoder) maxPixels() int64 {
	switch {
	case d.MaxPixels == 0:
		return DefaultMaxPixels
	case d.MaxPixels < 0:
		return math.MaxInt / 4
	}
	return d.MaxPixels
}

type frameBlock struct {
	gce     []byte // whole graphic control extension, or nil
	desc    []byte // 10 bytes: 0x2C + descriptor
	x, y    int    // placement on the canvas
	w, h    int    // size, after the zero-size workaround
	lct     []byte
	lit     byte
	data    []byte // concatenated LZW sub-block payloads
	blocks  []byte // the raw sub-blocks, terminator included when complete
	partial bool
}

type parsed struct {
	info   Info
	gct    []byte
	bgIdx  byte
	frames []frameBlock
	hdr    []byte // "GIF89a" + logical screen descriptor (before the GCT)
}

func parse(b []byte, wantData bool) (*parsed, error) {
	if len(b) < 13 || (string(b[:6]) != "GIF87a" && string(b[:6]) != "GIF89a") {
		return nil, ErrFormat
	}
	p := &parsed{hdr: b[:13]}
	p.info.Width = int(binary.LittleEndian.Uint16(b[6:]))
	p.info.Height = int(binary.LittleEndian.Uint16(b[8:]))
	flags := b[10]
	p.bgIdx = b[11]
	p.info.LoopCount = 1
	pos := 13
	if flags&0x80 != 0 {
		n := 3 << (flags&7 + 1)
		if pos+n > len(b) {
			return nil, ErrFormat
		}
		p.gct = b[pos : pos+n]
		pos += n
		if int(p.bgIdx)*3+3 <= len(p.gct) {
			c := p.gct[int(p.bgIdx)*3:]
			p.info.Background = color.NRGBA{c[0], c[1], c[2], 255}
		}
	}
	// subBlocks returns the end of a sub-block chain starting at i, and
	// whether it was terminated.
	subBlocks := func(i int, out *[]byte) (int, bool) {
		for i < len(b) {
			n := int(b[i])
			i++
			if n == 0 {
				return i, true
			}
			if i+n > len(b) {
				if out != nil {
					*out = append(*out, b[i:]...)
				}
				return len(b), false
			}
			if out != nil {
				*out = append(*out, b[i:i+n]...)
			}
			i += n
		}
		return i, false
	}
	var gce []byte
	for {
		if pos >= len(b) {
			p.info.Truncated = true
			break
		}
		switch b[pos] {
		case 0x3B:
			return p, nil
		case 0x21:
			if pos+2 > len(b) {
				p.info.Truncated = true
				return p, nil
			}
			label := b[pos+1]
			start := pos
			var body []byte
			end, ok := subBlocks(pos+2, &body)
			if !ok {
				p.info.Truncated = true
				return p, nil
			}
			switch label {
			case 0xF9:
				if b[start+2] >= 4 && len(body) >= 4 {
					gce = b[start:end]
				}
			case 0xFF:
				// first sub-block is the 11-byte identifier
				if pos+3+11 <= len(b) && b[pos+2] == 11 {
					id := string(b[pos+3 : pos+3+11])
					if (id == "NETSCAPE2.0" || id == "ANIMEXTS1.0") && len(body) >= 14 && body[11] == 1 {
						n := int(binary.LittleEndian.Uint16(body[12:]))
						if n == 0 {
							p.info.LoopCount = 0
						} else {
							p.info.LoopCount = n + 1
						}
					}
				}
			case 0xFE:
				if len(p.info.Comments) < 64 {
					p.info.Comments = append(p.info.Comments, string(body))
				}
			}
			pos = end
		case 0x2C:
			if pos+10 > len(b) {
				p.info.Truncated = true
				return p, nil
			}
			f := frameBlock{gce: gce, desc: b[pos : pos+10]}
			gce = nil
			fl := b[pos+9]
			pos += 10
			if fl&0x80 != 0 {
				n := 3 << (fl&7 + 1)
				if pos+n > len(b) {
					p.info.Truncated = true
					return p, nil
				}
				f.lct = b[pos : pos+n]
				pos += n
			}
			if pos >= len(b) {
				p.info.Truncated = true
				return p, nil
			}
			f.lit = b[pos]
			pos++
			start := pos
			var data *[]byte
			if wantData {
				data = &f.data
			}
			end, ok := subBlocks(pos, data)
			f.blocks = b[start:end]
			f.partial = !ok
			f.x = int(binary.LittleEndian.Uint16(f.desc[1:]))
			f.y = int(binary.LittleEndian.Uint16(f.desc[3:]))
			f.w = int(binary.LittleEndian.Uint16(f.desc[5:]))
			f.h = int(binary.LittleEndian.Uint16(f.desc[7:]))
			if len(p.frames) == 0 && (p.info.Width < f.w || p.info.Height < f.h || string(b[:6]) == "GIF87a") {
				// As Firefox: a first frame larger than the screen, or
				// any first frame of a GIF87a, sets the screen size.
				p.info.Width, p.info.Height = f.w, f.h
				f.x, f.y = 0, 0
			}
			if f.w == 0 || f.h == 0 {
				// zero-size frames cover the screen
				f.w, f.h = p.info.Width, p.info.Height
			}
			p.frames = append(p.frames, f)
			p.info.Frames++
			if !ok {
				p.info.Truncated = true
				return p, nil
			}
			pos = end
		default:
			// Garbage where a block should start: browsers stop here.
			return p, nil
		}
	}
	return p, nil
}

// Parse reads the block structure: size, loop count, frame count, comments.
func Parse(b []byte) (*Info, error) {
	p, err := parse(b, false)
	if err != nil {
		return nil, err
	}
	return &p.info, nil
}

// DecodeAll decodes every frame. It returns ErrTooLarge, before decoding
// any pixels, when the canvas or a frame exceeds MaxPixels or the canvas
// and frames together exceed MaxTotalBytes.
func (d *Decoder) DecodeAll(b []byte) (*anim.Animation, *Info, error) {
	p, err := parse(b, true)
	if err != nil {
		return nil, nil, err
	}
	maxPix := d.maxPixels()
	area := int64(p.info.Width) * int64(p.info.Height)
	if area > maxPix {
		return nil, &p.info, ErrTooLarge
	}
	// A canvas-sized frame of one colour takes a few hundred bytes, so
	// bound what the frames hold together before decoding any of them.
	total, limit := 4*area, d.maxTotal()
	for i := range p.frames {
		fa := int64(p.frames[i].w) * int64(p.frames[i].h)
		if fa > maxPix {
			return nil, &p.info, ErrTooLarge
		}
		total += 4 * fa
		if total > limit {
			return nil, &p.info, ErrTooLarge
		}
	}
	a := &anim.Animation{Width: p.info.Width, Height: p.info.Height, LoopCount: p.info.LoopCount, Background: p.info.Background}
	for i := range p.frames {
		f := &p.frames[i]
		x, y, w, h := f.x, f.y, f.w, f.h
		if w == 0 || h == 0 {
			continue
		}
		img := p.frame(f, w, h)
		if img == nil {
			continue
		}
		img.Rect = img.Rect.Add(image.Pt(x, y))
		fr := anim.Frame{Image: img, Blend: anim.BlendOver}
		if g := f.gce; g != nil {
			fr.Duration = time.Duration(binary.LittleEndian.Uint16(g[4:])) * 10 * time.Millisecond
			switch g[3] >> 2 & 7 {
			case 2:
				fr.Dispose = anim.DisposeBackground
			case 3, 4: // 4 is a common misspelling of 3
				fr.Dispose = anim.DisposePrevious
			}
		}
		a.Frames = append(a.Frames, fr)
	}
	if len(a.Frames) == 0 {
		return nil, &p.info, ErrFormat
	}
	if a.Frames[0].Dispose == anim.DisposePrevious {
		a.Frames[0].Dispose = anim.DisposeBackground
	}
	return a, &p.info, nil
}

// frame decodes one frame at the origin, w by h.
func (p *parsed) frame(f *frameBlock, w, h int) *image.NRGBA {
	if !f.partial {
		// Rebuild a one-frame GIF whose screen is the frame and let
		// image/gif decode it.
		var s bytes.Buffer
		s.WriteString("GIF89a")
		var lsd [7]byte
		binary.LittleEndian.PutUint16(lsd[0:], uint16(w))
		binary.LittleEndian.PutUint16(lsd[2:], uint16(h))
		if p.gct != nil {
			lsd[4] = p.hdr[10]&0x87 | 0x70
		}
		s.Write(lsd[:])
		s.Write(p.gct)
		s.Write(f.gce)
		var desc [10]byte
		copy(desc[:], f.desc)
		desc[1], desc[2], desc[3], desc[4] = 0, 0, 0, 0
		binary.LittleEndian.PutUint16(desc[5:], uint16(w))
		binary.LittleEndian.PutUint16(desc[7:], uint16(h))
		s.Write(desc[:])
		s.Write(f.lct)
		s.WriteByte(f.lit)
		s.Write(f.blocks)
		s.WriteByte(0x3B)
		if m, err := gif.Decode(&s); err == nil {
			out := image.NewNRGBA(image.Rect(0, 0, w, h))
			draw.Draw(out, out.Rect, m, image.Point{}, draw.Src)
			return out
		}
	}
	return p.salvage(f, w, h)
}

// salvage decodes what it can of a frame that image/gif rejects, following
// Firefox: a stream cut short keeps the pixels it has (the rest stay
// transparent), extra LZW data is ignored, a frame with no color table at
// all uses opaque white, and an index past the table is masked to the
// table's depth (widened to reach the transparent index), then drawn
// opaque white if still past the end.
func (p *parsed) salvage(f *frameBlock, w, h int) *image.NRGBA {
	pal := f.lct
	depth := int(f.desc[9]&7) + 1
	if pal == nil {
		pal = p.gct
		depth = int(p.hdr[10]&7) + 1
	}
	if f.lit < 2 || f.lit > 8 {
		return nil
	}
	trans := -1
	if f.gce != nil && f.gce[3]&1 != 0 {
		trans = int(f.gce[6])
	}
	for trans >= 1<<depth && depth < 8 {
		depth++
	}
	mask := 0xFF >> (8 - depth)
	pix := make([]byte, w*h)
	r := lzw.NewReader(bytes.NewReader(f.data), lzw.LSB, int(f.lit))
	n, _ := io.ReadFull(r, pix)
	r.Close()
	if n == 0 {
		return nil
	}
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	rows := rowOrder(h, f.desc[9]&0x40 != 0)
	for i := 0; i < n; i++ {
		row, col := rows[i/w], i%w
		c := int(pix[i]) & mask
		if c == trans {
			continue
		}
		o := out.PixOffset(col, row)
		if 3*c+3 > len(pal) {
			out.Pix[o], out.Pix[o+1], out.Pix[o+2], out.Pix[o+3] = 255, 255, 255, 255
			continue
		}
		out.Pix[o], out.Pix[o+1], out.Pix[o+2], out.Pix[o+3] = pal[3*c], pal[3*c+1], pal[3*c+2], 255
	}
	return out
}

// rowOrder maps the i-th stored row to its place in the image.
func rowOrder(h int, interlaced bool) []int {
	rows := make([]int, 0, h)
	if !interlaced {
		for y := 0; y < h; y++ {
			rows = append(rows, y)
		}
		return rows
	}
	for _, pass := range [4][2]int{{0, 8}, {4, 8}, {2, 4}, {1, 2}} {
		for y := pass[0]; y < h; y += pass[1] {
			rows = append(rows, y)
		}
	}
	return rows
}

// DecodeAll decodes every frame with the default limits.
func DecodeAll(b []byte) (*anim.Animation, *Info, error) {
	var d Decoder
	return d.DecodeAll(b)
}

// Decode returns the first frame composited onto the canvas, as a still
// image viewer shows it, with the default limits.
func Decode(b []byte) (*image.NRGBA, *Info, error) {
	var d Decoder
	return d.Decode(b)
}

// Decode is the package-level Decode with d's limits. It decodes every
// frame (so MaxTotalBytes applies) and returns the first composited.
func (d *Decoder) Decode(b []byte) (*image.NRGBA, *Info, error) {
	a, info, err := d.DecodeAll(b)
	if err != nil {
		return nil, info, err
	}
	a.Frames = a.Frames[:1]
	img, _, _ := anim.NewCompositor(a).Next()
	return img, info, nil
}
