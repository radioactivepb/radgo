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

	"git.radon.win/radon/radgo/radlib/image/exif"
	"git.radon.win/radon/radgo/radlib/image/jpegmeta"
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
	switch string(key) {
	case "File":
		s.gfx.file = nil
		args, data, ok := bytes.Cut(val, []byte{':'})
		if !ok || !itermInline(args) || !s.workLeft() {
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
		return
	}
	pix, work, err := decodePicture(f.data, s.imageLimit())
	s.addWork(work)
	if err != nil {
		return
	}
	var width, height string
	keep, stay := true, false
	eachItermArg(f.args, func(k, v string) {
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
	if cols > maxPlaceCells || rows > maxPlaceCells {
		return
	}
	p.Image = &Image{ID: s.gfx.newID(), Pix: pix, own: true}
	s.replaceOwn(cols, rows)
	if s.addImage(p.Image) && !s.place(p, stay) {
		s.freeUnused(p.Image)
	}
}

// itermSize is the size in pixels at which to show a picture of w by h: in
// the box that width and height ask for, or without stretching (keep) as
// large as fits in it, and never wider than the screen.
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
	if bw > screenW {
		if keep {
			bh = mulDiv(bh, screenW, bw)
		}
		bw = screenW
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

// maxJPEGScans bounds the scans of a progressive JPEG. Real ones have
// around ten, and a scan of a few bytes can go over all of the image.
const maxJPEGScans = 100

var errNoPicture = errors.New("not a PNG, JPEG or GIF")

// decodePicture decodes a PNG, a JPEG, upright as its EXIF data says, or the
// first picture of a GIF. One whose pixels, as RGBA, take more than limit
// bytes is refused before it is decoded. work is what it took, done in vain
// or not.
func decodePicture(raw []byte, limit int64) (pix *image.RGBA, work int64, err error) {
	fits := func(w, h int) bool {
		return w <= maxImageSide && h <= maxImageSide && fitsLimit(w, h, 4, limit)
	}
	var img image.Image
	var canvas image.Rectangle
	switch {
	case bytes.HasPrefix(raw, []byte("\x89PNG")):
		c := &kittyCmd{format: 100}
		png, err := decodeImage(c, raw, limit)
		if err != nil {
			return nil, c.work, err
		}
		return png.Pix, c.work, nil
	case bytes.HasPrefix(raw, []byte("\xff\xd8")):
		info, err := jpegmeta.Parse(bytes.NewReader(raw))
		if err != nil {
			return nil, 0, err
		}
		scans := bytes.Count(raw, []byte{0xff, 0xda})
		if !fits(info.Width, info.Height) || scans > maxJPEGScans {
			return nil, 0, errImageTooLarge
		}
		// As for a PNG, and going over the image for each scan.
		work = int64(info.Width) * int64(info.Height) * int64(8+scans)
		if img, err = jpeg.Decode(bytes.NewReader(raw)); err != nil {
			return nil, work, err
		}
		img = exif.Orient(img, info.Orientation)
		canvas = img.Bounds()
	case bytes.HasPrefix(raw, []byte("GIF8")):
		cfg, err := gif.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			return nil, 0, err
		}
		if !fits(cfg.Width, cfg.Height) {
			return nil, 0, errImageTooLarge
		}
		work = int64(cfg.Width) * int64(cfg.Height) * 8
		if img, err = gif.Decode(bytes.NewReader(raw)); err != nil {
			return nil, work, err
		}
		// The first picture can be smaller than the whole.
		canvas = image.Rect(0, 0, cfg.Width, cfg.Height)
	default:
		return nil, 0, errNoPicture
	}
	pix = image.NewRGBA(image.Rect(0, 0, canvas.Dx(), canvas.Dy()))
	draw.Draw(pix, pix.Rect, img, canvas.Min, draw.Src)
	return pix, work, nil
}
