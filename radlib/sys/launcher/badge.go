package launcher

import (
	"image"
	"image/color"
	"math"
	"strconv"
)

// glyphs are 3×5 pixel digits and a plus sign, one row per byte, the
// left pixel in bit 2.
var glyphs = map[byte][5]byte{
	'0': {7, 5, 5, 5, 7}, '1': {2, 6, 2, 2, 7}, '2': {7, 1, 7, 4, 7},
	'3': {7, 1, 7, 1, 7}, '4': {5, 5, 7, 1, 1}, '5': {7, 4, 7, 1, 7},
	'6': {7, 4, 7, 5, 7}, '7': {7, 1, 1, 1, 1}, '8': {7, 5, 7, 5, 7},
	'9': {7, 5, 7, 1, 7}, '+': {0, 2, 7, 2, 0},
}

// badgeText is the text a count badge shows: the count, or "99+" above
// 99.
func badgeText(n int) string {
	if n > 99 {
		return "99+"
	}
	return strconv.Itoa(n)
}

// Badge colours: white digits on red, as on phones and macOS.
var (
	badgeFill = color.NRGBA{R: 0xd9, G: 0x23, B: 0x23, A: 0xff}
	badgeInk  = color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
)

// badgeImage draws n (n >= 1) as white digits on a red disc, size×size
// pixels, for the Windows task bar overlay icon. The digits are as large
// as fit in the disc, in whole pixels.
func badgeImage(n, size int) *image.NRGBA {
	size = max(size, 8)
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	// The disc, with a one-pixel soft edge.
	c := float64(size) / 2
	for y := range size {
		for x := range size {
			dx, dy := float64(x)+0.5-c, float64(y)+0.5-c
			d := c - math.Sqrt(dx*dx+dy*dy) // > 0 inside
			if d <= 0 {
				continue
			}
			f := badgeFill
			if d < 1 {
				f.A = uint8(d * 255)
			}
			img.SetNRGBA(x, y, f)
		}
	}
	text := badgeText(n)
	units := 4*len(text) - 1 // 3 per glyph, 1 between
	// The text's box fits in the disc's inscribed square (side ≈ 0.7 size).
	box := float64(size) * 0.7
	scale := max(1, min(int(box)/units, int(box)/5))
	w, h := units*scale, 5*scale
	x0, y0 := (size-w)/2, (size-h)/2
	for i := range len(text) {
		g := glyphs[text[i]]
		for row := range 5 {
			for col := range 3 {
				if g[row]&(4>>col) == 0 {
					continue
				}
				px, py := x0+(4*i+col)*scale, y0+row*scale
				for yy := py; yy < py+scale; yy++ {
					for xx := px; xx < px+scale; xx++ {
						img.SetNRGBA(xx, yy, badgeInk)
					}
				}
			}
		}
	}
	return img
}
