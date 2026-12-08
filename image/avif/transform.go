package avif

import "image"

// transform applies the clean aperture crop, rotation and mirroring
// properties, in that order (MIAF 7.3.6.7).
func transform(img image.Image, props []*property) image.Image {
	b := img.Bounds()
	crop := b
	angle, axis := 0, -1
	for _, p := range props {
		switch p.typ {
		case "clap":
			if r, ok := clapRect(p.clap, b.Dx(), b.Dy()); ok {
				crop = r
			}
		case "irot":
			angle = int(p.angle)
		case "imir":
			axis = int(p.axis)
		}
	}
	if crop == b && angle == 0 && axis < 0 {
		return img
	}
	var pix []uint8
	var stride, bpp int
	switch m := img.(type) {
	case *image.NRGBA:
		pix, stride, bpp = m.Pix, m.Stride, 4
	case *image.NRGBA64:
		pix, stride, bpp = m.Pix, m.Stride, 8
	default:
		return img
	}
	w, h := crop.Dx(), crop.Dy()
	dw, dh := w, h
	if angle%2 == 1 {
		dw, dh = h, w
	}
	out := make([]uint8, dw*dh*bpp)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			// Rotate (x, y) anticlockwise by angle quarter turns.
			var rx, ry int
			switch angle {
			case 0:
				rx, ry = x, y
			case 1:
				rx, ry = y, w-1-x
			case 2:
				rx, ry = w-1-x, h-1-y
			case 3:
				rx, ry = h-1-y, x
			}
			switch axis {
			case 0:
				ry = dh - 1 - ry
			case 1:
				rx = dw - 1 - rx
			}
			si := (crop.Min.Y+y)*stride + (crop.Min.X+x)*bpp
			di := (ry*dw + rx) * bpp
			copy(out[di:di+bpp], pix[si:si+bpp])
		}
	}
	r := image.Rect(0, 0, dw, dh)
	if bpp == 4 {
		return &image.NRGBA{Pix: out, Stride: dw * 4, Rect: r}
	}
	return &image.NRGBA64{Pix: out, Stride: dw * 8, Rect: r}
}
