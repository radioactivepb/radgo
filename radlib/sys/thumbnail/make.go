package thumbnail

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif"  // registered for Make
	_ "image/jpeg" // registered for Make
	_ "image/png"  // registered for Make
	"io"
	"math"

	"git.radon.win/radon/radgo/radlib/image/exif"
	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/image/meta"
)

// Limits on what Make reads.
const (
	// DefaultMaxFileBytes bounds the size of an image file Make reads:
	// 256 MiB.
	DefaultMaxFileBytes = 256 << 20

	// DefaultMaxPixels bounds width×height of an image Make decodes:
	// 1<<26 (about 67 megapixels, 256 MiB as RGBA).
	DefaultMaxPixels = 1 << 26
)

// MakeOptions bound Make. A nil *MakeOptions means all defaults. A Cache
// records a file over a limit as failed under Options.App: change App when you
// raise a limit or add a decoder, or such files stay failed.
type MakeOptions struct {
	// MaxFileBytes bounds the bytes read from the file. Zero or negative
	// means DefaultMaxFileBytes.
	MaxFileBytes int64

	// MaxPixels bounds width×height of the image, checked from its
	// header before it is decoded. Zero or negative means DefaultMaxPixels.
	MaxPixels int
}

// Make decodes the image in r and returns a thumbnail of it: turned
// upright by its EXIF Orientation and shrunk, keeping its proportions,
// to at most size pixels on each side (never enlarged). The result is an
// *image.RGBA. Any size of at least 1 is accepted, not only the four of
// the standard.
//
// Errors: ErrTooLarge (wrapped) for a file or image over the limits,
// image.ErrFormat for a format no registered decoder reads, the
// decoder's error for a damaged image, errors from reading r, and
// ctx.Err() when ctx ends (checked between steps; a decode in progress is
// not interrupted).
func Make(ctx context.Context, r io.Reader, size Size, o *MakeOptions) (image.Image, error) {
	if size < 1 {
		return nil, fmt.Errorf("%w: %d", ErrSize, size)
	}
	var opt MakeOptions
	if o != nil {
		opt = *o
	}
	if opt.MaxFileBytes <= 0 {
		opt.MaxFileBytes = DefaultMaxFileBytes
	}
	if opt.MaxPixels <= 0 {
		opt.MaxPixels = DefaultMaxPixels
	}
	// One byte over the limit tells a file that is over it.
	data, err := io.ReadAll(io.LimitReader(r, min(opt.MaxFileBytes, math.MaxInt64-1)+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > opt.MaxFileBytes {
		return nil, fmt.Errorf("%w: file over %d bytes", ErrTooLarge, opt.MaxFileBytes)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > opt.MaxPixels/cfg.Height {
		return nil, fmt.Errorf("%w: %d×%d image", ErrTooLarge, cfg.Width, cfg.Height)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if b := img.Bounds(); b.Dx() != cfg.Width || b.Dy() != cfg.Height {
		return nil, fmt.Errorf("thumbnail: decoded %v image, header said %d×%d", b.Size(), cfg.Width, cfg.Height)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	orient := 1
	if m, err := meta.ReadBytes(data); err == nil {
		if d, err := m.ParseEXIF(); err == nil && d != nil {
			orient = d.Orientation()
		}
	}
	// Orientations 5 to 8 swap the sides, which Scale need not know:
	// fitting in a square is the same either way.
	t := Scale(img, size)
	if orient != 1 {
		o := exif.Orient(t, orient)
		rgba := image.NewRGBA(image.Rect(0, 0, o.Bounds().Dx(), o.Bounds().Dy()))
		draw.Draw(rgba, rgba.Rect, o, o.Bounds().Min, draw.Src)
		t = rgba
	}
	return t, nil
}

// Scale returns img shrunk, keeping its proportions, to fit in a square
// of size pixels, with an area filter. An image that already fits is
// copied unchanged. Each side is at least 1 pixel. The result is an
// *image.RGBA whose bounds start at (0, 0). A size below 1 counts as 1.
func Scale(img image.Image, size Size) *image.RGBA {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	src := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(src, src.Rect, img, b.Min, draw.Src)
	n := max(int(size), 1)
	if w <= n && h <= n {
		return src
	}
	tw, th := n, n
	if w >= h {
		th = max(1, int((int64(h)*int64(n)+int64(w)/2)/int64(w)))
	} else {
		tw = max(1, int((int64(w)*int64(n)+int64(h)/2)/int64(h)))
	}
	// gfx surfaces are premultiplied BGRA; image.RGBA is premultiplied
	// RGBA. Swap in place rather than copy pixel by pixel.
	swapRB(src.Pix)
	out := gfx.Resize(gfx.NewSurfaceFrom(src.Pix, w, h, src.Stride), tw, th, gfx.ResampleArea)
	dst := &image.RGBA{Pix: out.Pix, Stride: out.Stride, Rect: image.Rect(0, 0, tw, th)}
	swapRB(dst.Pix)
	return dst
}

func swapRB(p []byte) {
	for i := 0; i+3 < len(p); i += 4 {
		p[i], p[i+2] = p[i+2], p[i]
	}
}
