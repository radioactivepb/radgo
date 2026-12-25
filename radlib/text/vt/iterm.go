package vt

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"strconv"

	"git.radon.win/radon/radgo/radlib/image/jpegmeta"
	"git.radon.win/radon/radgo/radlib/image/tiff"
)

// iTerm2's inline images: OSC 1337 ; File = arguments : base64, or in parts
// MultipartFile = arguments, any number of FilePart = base64, and FileEnd.
// Only files sent to be shown (inline=1) are taken. Others are meant to be
// saved, which is not for a terminal to do because of output.

// itermFile is a file that is arriving.
type itermFile struct {
	args []byte
	data []byte // decoded
	rest []byte // of the base64, what does not make whole bytes yet
	bad  bool   // it can't be shown, or grew too large; its parts are dropped
}

// maxItermArgs bounds the arguments of a file sent in parts. The longest is
// the name, which is not used.
const maxItermArgs = 16 << 10

// osc1337File handles the OSC 1337 commands that carry a file. It reports
// false for any other.
func (s *Screen) osc1337File(p []byte) bool {
	key, val, _ := bytes.Cut(p, []byte{'='})
	if s.noPictures {
		return false
	}
	switch string(key) {
	case "File":
		s.gfx.file = nil
		args, data, ok := bytes.Cut(val, []byte{':'})
		if !ok || !itermInline(args) || !s.workLeft() {
			s.unknown()
			return true
		}
		f := &itermFile{args: args}
		f.add(data)
		s.showItermFile(f)
	case "MultipartFile":
		args, _, _ := bytes.Cut(val, []byte{':'})
		s.gfx.file = &itermFile{bad: true}
		if len(args) <= maxItermArgs && itermInline(args) {
			s.gfx.file = &itermFile{args: bytes.Clone(args)}
		}
	case "FilePart":
		if s.gfx.file != nil {
			s.gfx.file.add(val)
		}
	case "FileEnd":
		if f := s.gfx.file; f != nil {
			s.gfx.file = nil
			s.showItermFile(f)
		}
	default:
		return false
	}
	return true
}

// add decodes the next piece of the file. A piece may end anywhere, or be
// padded as base64 of its own.
func (f *itermFile) add(b64 []byte) {
	if f.bad {
		return
	}
	whole := bytes.TrimRight(b64, "=")
	padded := len(whole) < len(b64)
	enc := base64.RawStdEncoding
	if len(f.rest) > 0 {
		n := min(4-len(f.rest), len(whole))
		f.rest = append(f.rest, whole[:n]...)
		whole = whole[n:]
		if len(f.rest) == 4 {
			f.decode(f.rest)
			f.rest = f.rest[:0]
		}
	}
	if !padded {
		n := len(whole) / 4 * 4
		f.rest = append(f.rest, whole[n:]...)
		whole = whole[:n]
	} else if len(f.rest) > 0 { // then whole is empty
		f.decode(f.rest)
		f.rest = f.rest[:0]
	}
	if len(f.data)+enc.DecodedLen(len(whole)) > maxPayload {
		f.bad = true
	}
	f.decode(whole)
}

// decode appends what b64 stands for, and drops the file if that is nothing.
func (f *itermFile) decode(b64 []byte) {
	if !f.bad {
		var err error
		f.data, err = base64.RawStdEncoding.AppendDecode(f.data, b64)
		f.bad = err != nil
	}
	if f.bad {
		f.data, f.rest = nil, nil
	}
}

// eachItermArg calls fn with the arguments, name=value with ; between them.
func eachItermArg(args []byte, fn func(name, value string)) {
	for a := range bytes.SplitSeq(args, []byte{';'}) {
		if k, v, ok := bytes.Cut(a, []byte{'='}); ok && string(k) != "name" {
			fn(string(k), string(v))
		}
	}
}

func itermInline(args []byte) (inline bool) {
	eachItermArg(args, func(k, v string) {
		if k == "inline" {
			inline = v == "1"
		}
	})
	return inline
}

// showItermFile shows a file at the cursor, if it is a picture.
func (s *Screen) showItermFile(f *itermFile) {
	if len(f.rest) > 0 {
		f.decode(f.rest)
	}
	if f.bad || !s.workLeft() {
		s.unknown()
		return
	}
	var pix *image.RGBA
	work, limit, data := s.workCount(), s.imageLimit(), f.data
	args := bytes.Clone(f.args) // they may be part of a string of the parser
	s.besides(func() { pix, _ = decodePicture(data, limit, &work) }, func(ok bool) {
		if !ok {
			return
		}
		s.addWork(work.done)
		if pix == nil {
			s.unknown()
			return
		}
		s.placeItermFile(args, pix)
	})
}

// placeItermFile shows the picture of a file at the cursor.
func (s *Screen) placeItermFile(args []byte, pix *image.RGBA) {
	var width, height string
	keep, stay := true, false
	eachItermArg(args, func(k, v string) {
		switch k {
		case "width":
			width = v
		case "height":
			height = v
		case "preserveAspectRatio":
			keep = v != "0"
		case "doNotMoveCursor":
			stay = v == "1"
		}
	})
	p := &Placement{Src: pix.Rect}
	p.W, p.H = s.itermSize(pix.Rect.Dx(), pix.Rect.Dy(), width, height, keep)
	cols, rows := (p.W+s.cellW-1)/s.cellW, (p.H+s.cellH-1)/s.cellH
	if !stay && s.gfx.work.debt+s.scrollWork(rows-1) > s.workLimit() {
		return // place would refuse it, with the old picture gone already
	}
	p.Image = &Image{ID: s.gfx.newID(), Pix: pix, own: true}
	s.replaceOwn(cols, rows)
	if s.addImage(p.Image) && !s.place(p, stay) {
		s.freeUnused(p.Image)
	}
}

// itermSize is the size in pixels at which to show a picture of w by h: in
// the box that width and height ask for, or without stretching (keep) as
// large as fits in it. It is never wider than what is right of the cursor,
// and never larger than a placement can be.
func (s *Screen) itermSize(w, h int, width, height string, keep bool) (int, int) {
	screenW := s.cols * s.cellW
	bw := itermLength(width, s.cellW, screenW)
	bh := itermLength(height, s.cellH, s.rows*s.cellH)
	switch {
	case bw == 0 && bh == 0:
		bw, bh = w, h
	case bw == 0:
		bw = mulDiv(w, bh, h)
	case bh == 0:
		bh = mulDiv(h, bw, w)
	case keep:
		if fit := mulDiv(h, bw, w); fit <= bh {
			bh = fit
		} else {
			bw = mulDiv(w, bh, h)
		}
	}
	if most := min(s.cols-s.cur.x, maxPlaceCells) * s.cellW; bw > most {
		if keep {
			bh = mulDiv(bh, most, bw)
		}
		bw = most
	}
	if most := maxPlaceCells * s.cellH; bh > most {
		if keep {
			bw = mulDiv(bw, most, bh)
		}
		bh = most
	}
	return max(bw, 1), max(bh, 1)
}

// itermLength is a width or height in pixels: N cells, Npx or N% of the
// screen. It is 0 for auto, and for what is none of these.
func itermLength(v string, cell, screen int) int {
	digits := 0
	for digits < len(v) && v[digits] >= '0' && v[digits] <= '9' {
		digits++
	}
	n, err := strconv.Atoi(v[:digits])
	if err != nil {
		return 0
	}
	n = min(n, maxKittyInt)
	switch v[digits:] {
	case "":
		return mulDiv(n, cell, 1)
	case "px":
		return n
	case "%":
		return mulDiv(n, screen, 100)
	}
	return 0
}

var errNoPicture = errors.New("not a PNG, JPEG, GIF or uncompressed TIFF")

// decodePicture decodes a PNG, a JPEG, upright as its EXIF data says, the
// first picture of a GIF, or the first page of a TIFF without compression,
// which is what chafa sends. One whose pixels, as RGBA, take more than the
// limit, in bytes, is refused before it is decoded. The work counts, done in
// vain or not.
func decodePicture(raw []byte, limit int64, work *workCount) (*image.RGBA, error) {
	fits := func(w, h int) bool {
		return w > 0 && h > 0 && w <= maxImageSide && h <= maxImageSide && fitsLimit(w, h, 4, limit)
	}
	var img image.Image
	var canvas image.Rectangle
	turn := 1
	switch {
	case bytes.HasPrefix(raw, []byte("\x89PNG")):
		c := &kittyCmd{format: 100}
		png, err := decodeImage(c, raw, limit)
		work.add(c.work)
		if err != nil {
			return nil, err
		}
		return png.Pix, nil
	case bytes.HasPrefix(raw, []byte("\xff\xd8")):
		info, err := jpegmeta.Parse(bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		turn = info.Orientation
		cost := measureJPEG(raw)
		if !fits(info.Width, info.Height) || cost.scans > cost.maxScans() || cost.memory(turn > 1) > 4*limit {
			return nil, errImageTooLarge
		}
		if !work.charge(cost.work()) {
			return nil, errImageBusy
		}
		if img, err = jpeg.Decode(bytes.NewReader(raw)); err != nil {
			return nil, err
		}
		canvas = img.Bounds()
	case bytes.HasPrefix(raw, []byte("GIF8")):
		cfg, err := gif.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		if !fits(cfg.Width, cfg.Height) {
			return nil, errImageTooLarge
		}
		work.add(int64(cfg.Width) * int64(cfg.Height) * 8)
		if img, err = gif.Decode(bytes.NewReader(raw)); err != nil {
			return nil, err
		}
		// The first picture can be smaller than the whole.
		canvas = image.Rect(0, 0, cfg.Width, cfg.Height)
	case bytes.HasPrefix(raw, []byte("II*\x00")), bytes.HasPrefix(raw, []byte("MM\x00*")):
		var err error
		if img, err = decodeTIFF(raw, limit, work); err != nil {
			return nil, err
		}
		canvas = img.Bounds()
	default:
		return nil, errNoPicture
	}
	if pix, ok := img.(*image.RGBA); ok && pix.Rect == canvas {
		return turnRGBA(pix, turn), nil
	}
	pix := image.NewRGBA(image.Rect(0, 0, canvas.Dx(), canvas.Dy()))
	draw.Draw(pix, pix.Rect, img, canvas.Min, draw.Src)
	return turnRGBA(pix, turn), nil
}

// maxTIFFPages is how many pages a TIFF can have here. Only the first is
// shown, but all are looked at, and they can lie over each other in the file.
const maxTIFFPages = 16

// decodeTIFF decodes the first page of a TIFF without compression.
func decodeTIFF(raw []byte, limit int64, work *workCount) (image.Image, error) {
	size := int64(len(raw))
	if !work.charge(2 * maxTIFFPages * min(size, 64<<10)) {
		return nil, errImageBusy
	}
	d := tiff.Decoder{MaxPixels: int(limit / 4), MaxPages: maxTIFFPages}
	f, err := d.Open(bytes.NewReader(raw), size)
	if err != nil {
		return nil, err
	}
	p := &f.Pages[0]
	if p.Compression != tiff.CompressionNone || p.BitsPerSample > 8 || p.SamplesPerPixel > 4 {
		return nil, errNoPicture
	}
	// Whole tiles are decoded, however little of them is in the picture.
	// Their sides are multiples of 16, so only the last ones need go past it.
	if p.Width > maxImageSide || p.Height > maxImageSide ||
		p.TileWidth > (p.Width+15)/16*16 || p.TileHeight > (p.Height+15)/16*16 {
		return nil, errImageTooLarge
	}
	across, down := (p.Width+p.TileWidth-1)/p.TileWidth, (p.Height+p.TileHeight-1)/p.TileHeight
	tile := (int64(p.TileWidth)*int64(p.SamplesPerPixel*p.BitsPerSample) + 7) / 8 * int64(p.TileHeight)
	pixels := int64(p.Width) * int64(p.Height)
	// A tile, the bytes it is read from, the picture, and that as RGBA.
	if pixels*4 > limit || tile+min(2*tile, size)+pixels*8 > 4*limit+64<<10 {
		return nil, errImageTooLarge
	}
	if !work.charge(int64(across)*int64(down)*(tile+1<<10) + pixels*8) {
		return nil, errImageBusy
	}
	return f.Decode(0)
}

// turnRGBA returns pix as the EXIF orientation o says to show it.
func turnRGBA(pix *image.RGBA, o int) *image.RGBA {
	if o <= 1 || o > 8 {
		return pix
	}
	w, h := pix.Rect.Dx(), pix.Rect.Dy()
	size := image.Rect(0, 0, w, h)
	if o >= 5 {
		size = image.Rect(0, 0, h, w)
	}
	dst := image.NewRGBA(size)
	// Where the first pixel goes, and from there the next one in its row
	// (dx) and in its column (dy).
	right, down := 4*(dst.Rect.Dx()-1), dst.Stride*(dst.Rect.Dy()-1)
	var at, dx, dy int
	switch o {
	case 2: // mirrored
		at, dx, dy = right, -4, dst.Stride
	case 3: // upside down
		at, dx, dy = right+down, -4, -dst.Stride
	case 4:
		at, dx, dy = down, 4, -dst.Stride
	case 5:
		at, dx, dy = 0, dst.Stride, 4
	case 6: // turned to the right
		at, dx, dy = right, dst.Stride, -4
	case 7:
		at, dx, dy = right+down, -dst.Stride, -4
	case 8: // to the left
		at, dx, dy = down, -dst.Stride, 4
	}
	for y := range h {
		row := pix.Pix[y*pix.Stride:][:4*w]
		for x, to := 0, at+y*dy; x < len(row); x, to = x+4, to+dx {
			copy(dst.Pix[to:to+4], row[x:x+4])
		}
	}
	return dst
}
