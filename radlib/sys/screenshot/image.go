package screenshot

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg" // portals may write JPEG
	_ "image/png"
	"io"
	"math"
)

// maxFile is the largest image file decodeFile reads.
const maxFile = 256 << 20

// newRGBA allocates a w by h image, or returns ErrTooLarge if it has
// more than maxPx pixels or its buffer would not fit in an int.
func newRGBA(w, h, maxPx int) (*image.RGBA, error) {
	if err := checkSize(w, h, maxPx); err != nil {
		return nil, err
	}
	return image.NewRGBA(image.Rect(0, 0, w, h)), nil
}

func checkSize(w, h, maxPx int) error {
	if w <= 0 || h <= 0 {
		return fmt.Errorf("screenshot: image of %dx%d pixels", w, h)
	}
	n := uint64(w) * uint64(h)
	if n > uint64(maxPx) || n > math.MaxInt/4 {
		return fmt.Errorf("%w: %dx%d pixels", ErrTooLarge, w, h)
	}
	return nil
}

// decodeFile reads an image file another process wrote: it must be a
// regular file of at most maxFile bytes, in PNG or JPEG, with at most
// maxPx pixels (checked from the header, before decoding).
func decodeFile(path string, maxPx int) (*image.RGBA, error) {
	f, err := openNoBlock(path)
	if err != nil {
		return nil, fmt.Errorf("screenshot: %w", err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("screenshot: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("screenshot: %s is not a regular file", path)
	}
	if fi.Size() > maxFile {
		return nil, fmt.Errorf("%w: %s has %d bytes", ErrTooLarge, path, fi.Size())
	}
	// Read it once, so the header checked is the data decoded even if
	// the file changes meanwhile.
	data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		return nil, fmt.Errorf("screenshot: %w", err)
	}
	if len(data) > maxFile {
		return nil, fmt.Errorf("%w: %s grew past %d bytes", ErrTooLarge, path, maxFile)
	}
	return decodeBytes(data, maxPx)
}

func decodeBytes(data []byte, maxPx int) (*image.RGBA, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("screenshot: image file: %w", err)
	}
	if format != "png" && format != "jpeg" {
		return nil, fmt.Errorf("screenshot: image file in %s format", format)
	}
	if err := checkSize(cfg.Width, cfg.Height, maxPx); err != nil {
		return nil, err
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("screenshot: image file: %w", err)
	}
	b := src.Bounds()
	if b.Dx() != cfg.Width || b.Dy() != cfg.Height {
		return nil, errors.New("screenshot: image file size differs from its header")
	}
	return opaque(src), nil
}

// opaque returns src as an *image.RGBA at 0,0 with every alpha 255, as
// if drawn over black.
func opaque(src image.Image) *image.RGBA {
	b := src.Bounds()
	dst, ok := src.(*image.RGBA)
	if !ok || b.Min != (image.Point{}) {
		dst = image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(dst, dst.Rect, src, b.Min, draw.Src)
	}
	// RGBA is premultiplied: setting alpha to 255 composes over black.
	for y := 0; y < dst.Rect.Dy(); y++ {
		row := dst.Pix[y*dst.Stride : y*dst.Stride+4*dst.Rect.Dx()]
		for i := 3; i < len(row); i += 4 {
			row[i] = 0xff
		}
	}
	return dst
}
