package pdf

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"math/bits"

	"git.radon.win/radon/radgo/radlib/image/jpegmeta"
)

// Image is an image stored in a PDF being written, ready to be drawn on
// any of its pages with Canvas.DrawImage. Draw it as often as you like:
// it is stored once. An Image belongs to its Writer and is used from the
// Writer's goroutine.
type Image struct {
	w             *Writer
	index         int
	ref           Ref
	width, height int
}

// Width returns the image's width in pixels.
func (m *Image) Width() int { return m.width }

// Height returns the image's height in pixels.
func (m *Image) Height() int { return m.height }

// ErrUnsupportedJPEG reports a JPEG that PDF viewers cannot be counted on
// to show: 12-bit, arithmetic-coded or lossless. Decode it and pass the
// pixels to Writer.Image instead, if your decoder can.
var ErrUnsupportedJPEG = errors.New("pdf: unsupported JPEG variant")

// JPEG stores a JPEG file as is (the PDF DCTDecode filter), which keeps
// it small and lossless with respect to the file. Its embedded ICC
// profile, if any, becomes the image's color space. The EXIF orientation
// is not applied, as PDF viewers ignore it; rotate with the canvas if you
// need to.
func (w *Writer) JPEG(data []byte) (*Image, error) {
	if w.closed {
		return nil, ErrClosed
	}
	info, err := jpegmeta.Parse(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if info.Precision != 8 || info.Arithmetic || info.Lossless {
		return nil, ErrUnsupportedJPEG
	}
	d := Dict{
		"Type":             Name("XObject"),
		"Subtype":          Name("Image"),
		"Width":            info.Width,
		"Height":           info.Height,
		"BitsPerComponent": 8,
		"Filter":           Name("DCTDecode"),
	}
	var cs Object
	switch info.Components {
	case 1:
		cs = Name("DeviceGray")
	case 3:
		cs = Name("DeviceRGB")
	case 4:
		cs = Name("DeviceCMYK")
		if info.Adobe {
			// Adobe applications write CMYK JPEGs inverted.
			d["Decode"] = Array{1, 0, 1, 0, 1, 0, 1, 0}
		}
	default:
		return nil, ErrUnsupportedJPEG
	}
	if len(info.ICC) > 0 {
		cs = w.iccSpace(info.ICC, info.Components, cs)
	}
	d["ColorSpace"] = cs
	m := w.newImage(info.Width, info.Height)
	w.writeStream(m.ref, d, data, false)
	return m, w.err
}

// iccSpace writes an ICC profile and returns an ICCBased color space with
// the given device space as its fallback.
func (w *Writer) iccSpace(icc []byte, n int, alt Object) Array {
	r := w.alloc()
	w.writeStream(r, Dict{"N": n, "Alternate": alt}, icc, true)
	return Array{Name("ICCBased"), r}
}

func (w *Writer) newImage(width, height int) *Image {
	m := &Image{w: w, index: len(w.images) + 1, ref: w.alloc(), width: width, height: height}
	w.images = append(w.images, m)
	return m
}

// maxImageSamples is the most samples (pixels times components) Image
// takes: what one slice can hold, with room for the row filter bytes, and
// never more than 64 GiB.
const maxImageSamples = min(math.MaxInt/2, 1<<36)

// imageSizeOK reports whether width*height*ncomp, all positive, is at
// most maxImageSamples, without overflowing.
func imageSizeOK(width, height, ncomp int) bool {
	hi, px := bits.Mul64(uint64(width), uint64(height))
	if hi != 0 {
		return false
	}
	hi, n := bits.Mul64(px, uint64(ncomp))
	return hi == 0 && n <= maxImageSamples
}

// Image stores an image's pixels, compressed losslessly with Flate.
// Grayscale images stay grayscale; everything else is stored as 8-bit
// RGB, with a soft mask when any pixel is not opaque. For photos, JPEG
// is usually far smaller. The pixels are held in memory as 8-bit samples
// before they are written; an image of more samples than a slice can
// hold (2^30 on 32-bit platforms, 2^36 elsewhere) is an error.
func (w *Writer) Image(img image.Image) (*Image, error) {
	if w.closed {
		return nil, ErrClosed
	}
	b := img.Bounds()
	width, height := b.Dx(), b.Dy()
	if width <= 0 || height <= 0 {
		return nil, errors.New("pdf: empty image")
	}
	gray := false
	switch img.(type) {
	case *image.Gray, *image.Gray16:
		gray = true
	}
	ncomp := 3
	if gray {
		ncomp = 1
	}
	// width*height*ncomp in int wrapped for a large image (27000 x 27000
	// RGB on 32-bit platforms, image.Uniform's bounds anywhere), and make
	// panicked (#435).
	if !imageSizeOK(width, height, ncomp) {
		return nil, fmt.Errorf("pdf: image too large (%d x %d)", width, height)
	}
	pix := make([]byte, 0, width*height*ncomp)
	var alpha []byte
	hasAlpha := false
	if !gray {
		alpha = make([]byte, 0, width*height)
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		switch src := img.(type) {
		case *image.Gray:
			pix = append(pix, src.Pix[src.PixOffset(b.Min.X, y):][:width]...)
			continue
		case *image.NRGBA:
			row := src.Pix[src.PixOffset(b.Min.X, y):][:width*4]
			for i := 0; i < len(row); i += 4 {
				pix = append(pix, row[i], row[i+1], row[i+2])
				alpha = append(alpha, row[i+3])
				hasAlpha = hasAlpha || row[i+3] != 0xFF
			}
			continue
		}
		for x := b.Min.X; x < b.Max.X; x++ {
			if gray {
				g := color.GrayModel.Convert(img.At(x, y)).(color.Gray)
				pix = append(pix, g.Y)
				continue
			}
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			pix = append(pix, c.R, c.G, c.B)
			alpha = append(alpha, c.A)
			hasAlpha = hasAlpha || c.A != 0xFF
		}
	}
	d := Dict{
		"Type":             Name("XObject"),
		"Subtype":          Name("Image"),
		"Width":            width,
		"Height":           height,
		"BitsPerComponent": 8,
		"ColorSpace":       Name("DeviceRGB"),
	}
	if gray {
		d["ColorSpace"] = Name("DeviceGray")
	}
	m := w.newImage(width, height)
	if hasAlpha {
		sm := w.alloc()
		w.writeImageData(sm, Dict{
			"Type":             Name("XObject"),
			"Subtype":          Name("Image"),
			"Width":            width,
			"Height":           height,
			"BitsPerComponent": 8,
			"ColorSpace":       Name("DeviceGray"),
		}, alpha, width, 1)
		d["SMask"] = sm
	}
	w.writeImageData(m.ref, d, pix, width, ncomp)
	return m, w.err
}

// writeImageData writes 8-bit samples, PNG-predicted then compressed,
// unless the writer's NoCompress option is set.
func (w *Writer) writeImageData(r Ref, d Dict, pix []byte, width, ncomp int) {
	if w.opt.NoCompress {
		w.writeStream(r, d, pix, false)
		return
	}
	d["DecodeParms"] = Dict{"Predictor": 15, "Colors": ncomp, "BitsPerComponent": 8, "Columns": width}
	d["Filter"] = Name("FlateDecode")
	w.writeStream(r, d, deflate(pngPredict(pix, width*ncomp, ncomp)), false)
}

// pngPredict applies PNG filters row by row, choosing for each row the
// filter with the smallest sum of absolute values, as libpng does.
func pngPredict(pix []byte, stride, bpp int) []byte {
	rows := len(pix) / stride
	out := make([]byte, 0, rows*(stride+1))
	prev := make([]byte, stride)
	cand := [5][]byte{}
	for i := range cand {
		cand[i] = make([]byte, stride)
	}
	for y := 0; y < rows; y++ {
		row := pix[y*stride : (y+1)*stride]
		best, bestSum := 0, -1
		for f := 0; f < 5; f++ {
			c := cand[f]
			sum := 0
			for i := 0; i < stride; i++ {
				var a, b, cc byte
				if i >= bpp {
					a = row[i-bpp]
					cc = prev[i-bpp]
				}
				b = prev[i]
				var p byte
				switch f {
				case 1:
					p = a
				case 2:
					p = b
				case 3:
					p = byte((int(a) + int(b)) / 2)
				case 4:
					p = paeth(a, b, cc)
				}
				v := row[i] - p
				c[i] = v
				sum += abs(int(int8(v)))
			}
			if bestSum < 0 || sum < bestSum {
				best, bestSum = f, sum
			}
		}
		out = append(out, byte(best))
		out = append(out, cand[best]...)
		prev = row
	}
	return out
}
