// Package apng decodes animated PNG (APNG) files on top of the standard
// library's image/png, which only returns the default image.
//
// Each frame is rebuilt as a standalone PNG stream (the file's IHDR with
// the frame's size, the shared PLTE and tRNS chunks, and the frame's image
// data) and decoded by image/png, so pixel decoding is the standard
// library's. Frames come back in the shared image/anim model; use
// anim.Compositor to render them.
//
// As browsers do, and as the APNG specification asks, a file whose
// animation chunks are malformed decodes as its still default image rather
// than failing. A well-formed animation that is too large is different: it
// is a limit hit, not a broken file, so DecodeAll returns ErrTooLarge (as
// image/webp and image/gifanim do) and a caller can tell it from a still
// PNG.
//
// # Quick start
//
//	a, _, err := apng.Decoder{}.DecodeAll(data)
//	if err != nil {
//		return err
//	}
//	c := anim.NewCompositor(a)
//	for canvas, d, ok := c.Next(); ok; canvas, d, ok = c.Next() {
//		show(canvas, d)
//	}
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package apng

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/draw"
	"image/png"
	"io"
	"math"
	"time"

	"git.radon.win/radon/radlib-go/v2/image/anim"
)

var (
	// ErrFormat reports data that is not a PNG file.
	ErrFormat = errors.New("apng: not a PNG file")
	errAnim   = errors.New("apng: malformed animation chunks")
	// ErrTooLarge reports a canvas over MaxPixels, or (from DecodeAll)
	// animation frames whose decoded bytes together exceed MaxTotalBytes.
	ErrTooLarge = errors.New("apng: image too large")
	errTooBig   = ErrTooLarge
)

// DefaultMaxPixels bounds the canvas, and so every frame. It applies
// when Decoder.MaxPixels is zero: 2^26 pixels (8192 x 8192 fits),
// 256 MiB as NRGBA.
const DefaultMaxPixels = 1 << 26

// DefaultMaxTotalBytes bounds the decoded bytes of all animation frames
// DecodeAll returns together (4 bytes per pixel, NRGBA) when a Decoder
// sets neither MaxTotalBytes nor MaxPixels: 512 MiB. A canvas-sized frame
// that repeats one row compresses to a few dozen bytes.
const DefaultMaxTotalBytes = 1 << 29

var signature = []byte("\x89PNG\r\n\x1a\n")

// Info describes a PNG file's animation and colour metadata.
type Info struct {
	Width, Height int
	// Animated is true when the file holds a valid APNG animation.
	Animated bool
	// NumPlays is the acTL play count; 0 means forever.
	NumPlays int
	// Frames is the number of animation frames (1 for a still image).
	Frames int
	// DefaultHidden is true when the default image is not the first
	// animation frame (it is shown only by decoders without APNG support).
	DefaultHidden bool
	// ICC is the decompressed iCCP profile, if any.
	ICC []byte
	// SRGB is the sRGB chunk's rendering intent, or -1 if absent.
	SRGB int
	// Gamma is the gAMA value times 100000, or 0 if absent.
	Gamma uint32
	// Chromaticities holds cHRM's eight values times 100000 (white x, y,
	// red x, y, green x, y, blue x, y), if HasChromaticities.
	Chromaticities    [8]uint32
	HasChromaticities bool
	// EXIF is the eXIf chunk's payload, if any.
	EXIF []byte
}

// Decoder holds decoding options. The zero value is ready to use.
type Decoder struct {
	// MaxPixels bounds the canvas, and so every frame. Zero means
	// DefaultMaxPixels. A negative value means no limit (beyond the
	// pixels whose NRGBA bytes an int can count), for trusted input only:
	// a file of a few hundred bytes can then declare a canvas large
	// enough to exhaust memory.
	MaxPixels int
	// MaxTotalBytes bounds the decoded bytes of all animation frames
	// together, at 4 bytes per pixel. Zero means 4*MaxPixels when
	// MaxPixels is positive (the frames' areas added together stay within
	// MaxPixels, as before v0.5.1; no total limit when 4*MaxPixels
	// overflows an int64), no total limit when MaxPixels is negative,
	// else DefaultMaxTotalBytes. A negative value means no total limit,
	// for trusted input only: frames that compress to a few bytes each
	// can then add up to more memory than the machine has.
	MaxTotalBytes int64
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

type chunk struct {
	typ  string
	data []byte
}

func readChunks(b []byte) ([]chunk, error) {
	if !bytes.HasPrefix(b, signature) {
		return nil, ErrFormat
	}
	b = b[len(signature):]
	var cs []chunk
	for len(b) >= 12 {
		n := binary.BigEndian.Uint32(b)
		if uint64(n)+12 > uint64(len(b)) {
			break // truncated: let image/png report it if it matters
		}
		cs = append(cs, chunk{string(b[4:8]), b[8 : 8+n]})
		typ := string(b[4:8])
		b = b[12+n:]
		if typ == "IEND" {
			break
		}
	}
	if len(cs) == 0 || cs[0].typ != "IHDR" || len(cs[0].data) != 13 {
		return nil, ErrFormat
	}
	return cs, nil
}

type fctl struct {
	seq                uint32
	w, h, x, y         int
	delayNum, delayDen uint16
	dispose, blend     uint8
}

func parseFctl(d []byte) (fctl, bool) {
	if len(d) != 26 {
		return fctl{}, false
	}
	f := fctl{
		seq:      binary.BigEndian.Uint32(d),
		w:        int(binary.BigEndian.Uint32(d[4:])),
		h:        int(binary.BigEndian.Uint32(d[8:])),
		x:        int(binary.BigEndian.Uint32(d[12:])),
		y:        int(binary.BigEndian.Uint32(d[16:])),
		delayNum: binary.BigEndian.Uint16(d[20:]),
		delayDen: binary.BigEndian.Uint16(d[22:]),
		dispose:  d[24],
		blend:    d[25],
	}
	return f, f.dispose <= 2 && f.blend <= 1
}

type frameSrc struct {
	ctl  fctl
	data [][]byte // IDAT or fdAT payloads (fdAT without sequence numbers)
}

// parse splits the file into metadata and frames. On malformed animation
// chunks it returns frames == nil and ok == false.
func parse(cs []chunk, info *Info) (shared []chunk, frames []frameSrc, ok bool) {
	ihdr := cs[0].data
	info.Width = int(binary.BigEndian.Uint32(ihdr))
	info.Height = int(binary.BigEndian.Uint32(ihdr[4:]))
	info.SRGB = -1
	var actl []byte
	var cur *frameSrc
	seq := uint32(0)
	seenIDAT := false
	seenICCP := false
	// image/png reads only PLTE and tRNS of the ancillary chunks that come
	// before IDAT, so only they are copied into each rebuilt frame. A
	// second copy of either makes image/png refuse the stream; keep up to
	// two so that still happens, but never more: every frame pays for
	// what is shared (#410).
	var nPLTE, ntRNS int
	ok = true
	for _, c := range cs[1:] {
		switch c.typ {
		case "acTL":
			if !seenIDAT && actl == nil && len(c.data) == 8 {
				actl = c.data
			}
		case "fcTL":
			f, valid := parseFctl(c.data)
			if !valid || f.seq != seq {
				ok = false
			}
			seq++
			frames = append(frames, frameSrc{ctl: f})
			cur = &frames[len(frames)-1]
			if !seenIDAT {
				info.DefaultHidden = false
			}
		case "IDAT":
			if !seenIDAT && len(frames) == 0 {
				info.DefaultHidden = true
			}
			seenIDAT = true
			if cur != nil && len(frames) == 1 && !info.DefaultHidden {
				cur.data = append(cur.data, c.data)
			}
		case "fdAT":
			if len(c.data) < 4 || binary.BigEndian.Uint32(c.data) != seq || cur == nil {
				ok = false
				continue
			}
			seq++
			cur.data = append(cur.data, c.data[4:])
		case "iCCP":
			// PNG allows one iCCP chunk: read the first only, even when
			// it does not decode, so a file of many large profiles is not
			// inflated again and again (#414).
			if !seenICCP {
				seenICCP = true
				info.ICC = iccp(c.data)
			}
		case "sRGB":
			if len(c.data) == 1 {
				info.SRGB = int(c.data[0])
			}
		case "gAMA":
			if len(c.data) == 4 {
				info.Gamma = binary.BigEndian.Uint32(c.data)
			}
		case "cHRM":
			if len(c.data) == 32 {
				for i := range info.Chromaticities {
					info.Chromaticities[i] = binary.BigEndian.Uint32(c.data[4*i:])
				}
				info.HasChromaticities = true
			}
		case "eXIf":
			info.EXIF = c.data
		case "PLTE":
			if nPLTE < 2 {
				nPLTE++
				shared = append(shared, c)
			}
		case "tRNS":
			if ntRNS < 2 {
				ntRNS++
				shared = append(shared, c)
			}
		}
	}
	if actl == nil {
		return shared, nil, false
	}
	n := int(binary.BigEndian.Uint32(actl))
	info.NumPlays = int(min(binary.BigEndian.Uint32(actl[4:]), math.MaxInt32)) // PNG integers stop at 2^31-1; int is 32 bits on 386
	if !ok || n == 0 || n != len(frames) {
		return shared, nil, false
	}
	for i, f := range frames {
		c := f.ctl
		if c.w <= 0 || c.h <= 0 || c.x < 0 || c.y < 0 || c.w > info.Width-c.x || c.h > info.Height-c.y ||
			len(f.data) == 0 {
			return shared, nil, false
		}
		// The default image, when it is the first frame, covers the canvas.
		if i == 0 && !info.DefaultHidden && (c.x != 0 || c.y != 0 || c.w != info.Width || c.h != info.Height) {
			return shared, nil, false
		}
	}
	return shared, frames, true
}

func iccp(d []byte) []byte {
	i := bytes.IndexByte(d, 0)
	if i < 0 || i+2 > len(d) || d[i+1] != 0 {
		return nil
	}
	zr, err := zlib.NewReader(bytes.NewReader(d[i+2:]))
	if err != nil {
		return nil
	}
	defer zr.Close()
	p, err := io.ReadAll(io.LimitReader(zr, 64<<20))
	if err != nil {
		return nil
	}
	return p
}

func writeChunk(w *bytes.Buffer, typ string, data []byte) {
	var hdr [8]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(data)))
	copy(hdr[4:], typ)
	w.Write(hdr[:])
	w.Write(data)
	crc := crc32.NewIEEE()
	crc.Write(hdr[4:])
	crc.Write(data)
	var c [4]byte
	binary.BigEndian.PutUint32(c[:], crc.Sum32())
	w.Write(c[:])
}

// frameImage decodes one frame by handing image/png a rebuilt stream.
func frameImage(ihdr []byte, shared []chunk, f *frameSrc) (image.Image, error) {
	var buf bytes.Buffer
	buf.Write(signature)
	h := append([]byte(nil), ihdr...)
	binary.BigEndian.PutUint32(h, uint32(f.ctl.w))
	binary.BigEndian.PutUint32(h[4:], uint32(f.ctl.h))
	writeChunk(&buf, "IHDR", h)
	for _, c := range shared {
		writeChunk(&buf, c.typ, c.data)
	}
	for _, d := range f.data {
		writeChunk(&buf, "IDAT", d)
	}
	writeChunk(&buf, "IEND", nil)
	return png.Decode(&buf)
}

func toNRGBA(img image.Image, at image.Point) *image.NRGBA {
	b := img.Bounds()
	out := image.NewNRGBA(b.Sub(b.Min).Add(at))
	if n, ok := img.(*image.NRGBA); ok && n.Stride == 4*b.Dx() {
		copy(out.Pix, n.Pix)
		return out
	}
	draw.Draw(out, out.Rect, img, b.Min, draw.Src)
	return out
}

// Parse reads the metadata of a PNG or APNG file without decoding pixels.
func (d *Decoder) Parse(data []byte) (*Info, error) {
	cs, err := readChunks(data)
	if err != nil {
		return nil, err
	}
	info := &Info{}
	_, frames, ok := parse(cs, info)
	info.Animated = ok
	info.Frames = 1
	if ok {
		info.Frames = len(frames)
	}
	if info.Width <= 0 || info.Height <= 0 || int64(info.Width)*int64(info.Height) > int64(d.max()) {
		return nil, errTooBig
	}
	return info, nil
}

// decodeFrame decodes frame i of frames into an anim.Frame.
func decodeFrame(ihdr []byte, shared []chunk, frames []frameSrc, i int) (anim.Frame, error) {
	f := &frames[i]
	img, err := frameImage(ihdr, shared, f)
	if err != nil {
		return anim.Frame{}, err
	}
	c := f.ctl
	den := int64(c.delayDen)
	if den == 0 {
		den = 100
	}
	disp := anim.Dispose(c.dispose)
	if i == 0 && disp == anim.DisposePrevious {
		disp = anim.DisposeBackground
	}
	blend := anim.BlendSource
	if c.blend == 1 {
		blend = anim.BlendOver
	}
	return anim.Frame{
		Image:    toNRGBA(img, image.Pt(c.x, c.y)),
		Duration: time.Duration(int64(c.delayNum) * int64(time.Second) / den),
		Dispose:  disp,
		Blend:    blend,
	}, nil
}

// stillFrame decodes the default image with image/png.
func stillFrame(data []byte) (anim.Frame, error) {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return anim.Frame{}, err
	}
	return anim.Frame{Image: toNRGBA(img, image.Point{}), Blend: anim.BlendSource}, nil
}

// DecodeAll decodes every frame.
//
// A still PNG, or an APNG whose animation chunks are malformed or whose
// frames fail to decode, gives one frame: the default image (Info.Animated
// is false), as the APNG specification asks. A canvas over MaxPixels, or a
// well-formed animation whose frames together exceed MaxTotalBytes, is
// ErrTooLarge; the budget is checked from the frame headers before any
// pixel is decoded.
func (d *Decoder) DecodeAll(data []byte) (*anim.Animation, *Info, error) {
	cs, err := readChunks(data)
	if err != nil {
		return nil, nil, err
	}
	info := &Info{}
	shared, frames, ok := parse(cs, info)
	if info.Width <= 0 || info.Height <= 0 || int64(info.Width)*int64(info.Height) > int64(d.max()) {
		return nil, nil, errTooBig
	}
	a := &anim.Animation{Width: info.Width, Height: info.Height}
	if ok {
		total, limit := int64(0), d.maxTotal()
		for _, f := range frames {
			total += 4 * int64(f.ctl.w) * int64(f.ctl.h)
			if total > limit {
				return nil, nil, errTooBig
			}
		}
		fr := make([]anim.Frame, 0, len(frames))
		for i := range frames {
			f, err := decodeFrame(cs[0].data, shared, frames, i)
			if err != nil {
				ok = false
				break
			}
			fr = append(fr, f)
		}
		if ok {
			a.Frames = fr
			a.LoopCount = info.NumPlays
			info.Animated = true
			info.Frames = len(fr)
			return a, info, nil
		}
	}
	// Still image, or animation we could not use: the default image.
	f, err := stillFrame(data)
	if err != nil {
		return nil, nil, err
	}
	info.Animated = false
	info.Frames = 1
	a.Frames = []anim.Frame{f}
	return a, info, nil
}

// Decode returns the first frame of an animation, composited on a
// transparent canvas, or the image of a still PNG. For an APNG whose
// default image is hidden that is the first animation frame, not the
// default image (image/png returns the latter).
//
// Decode decodes only that one frame, under DefaultMaxPixels; the other
// frames are not decoded, so MaxTotalBytes does not apply and a broken
// later frame does not matter. Malformed animation chunks, or a first
// frame that fails to decode, give the default image.
func Decode(r io.Reader) (image.Image, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	return (&Decoder{}).decodeFirst(data)
}

func (d *Decoder) decodeFirst(data []byte) (image.Image, error) {
	cs, err := readChunks(data)
	if err != nil {
		return nil, err
	}
	info := &Info{}
	shared, frames, ok := parse(cs, info)
	if info.Width <= 0 || info.Height <= 0 || int64(info.Width)*int64(info.Height) > int64(d.max()) {
		return nil, errTooBig
	}
	var f anim.Frame
	if ok {
		f, err = decodeFrame(cs[0].data, shared, frames, 0)
		ok = err == nil
	}
	if !ok {
		if f, err = stillFrame(data); err != nil {
			return nil, err
		}
	}
	c := anim.NewCompositor(&anim.Animation{Width: info.Width, Height: info.Height, Frames: []anim.Frame{f}})
	canvas, _, _ := c.Next()
	return canvas, nil
}
