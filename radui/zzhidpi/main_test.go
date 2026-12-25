package main

import (
	"image"
	"image/color"
	"testing"
)

func pic(fw, fh int) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, fw+60, fh+50))
	for y := range fh + 50 {
		for x := range fw + 60 {
			m.Set(x, y, color.RGBA{90, 120, 160, 255})
		}
	}
	for y := range fh {
		for x := range fw {
			c := color.RGBA{250, 250, 250, 255}
			if x == 0 || y == 0 || x == fw-1 || y == fh-1 {
				c = color.RGBA{234, 51, 247, 255} // magenta on a P3 screen
			} else if y < fh/2 && x%2 == 0 || y >= fh/2 && y%2 == 0 {
				c = color.RGBA{0, 0, 0, 255}
			}
			m.Set(x+30, y+20, c)
		}
	}
	return m
}

func TestCheck(t *testing.T) {
	if p, info := check(pic(301, 201), 301, 201); len(p) > 0 {
		t.Error(p, info)
	}
	// Resampled by half a percent, a pixel short, or shifted by half a pixel.
	src := pic(301, 201)
	bl := func(sx, sy, dx float64) image.Image {
		b := src.Bounds()
		o := image.NewRGBA(b)
		for y := range b.Dy() {
			for x := range b.Dx() {
				fx, fy := float64(x)*sx+dx, float64(y)*sy
				ix, iy := int(fx), int(fy)
				a, c, d := src.RGBAAt(ix, iy), src.RGBAAt(ix+1, iy), src.RGBAAt(ix, iy+1)
				u, v := fx-float64(ix), fy-float64(iy)
				m := func(a, c, d uint8) uint8 {
					return uint8(float64(a) + u*(float64(c)-float64(a)) + v*(float64(d)-float64(a))*(1-u))
				}
				o.Set(x, y, color.RGBA{m(a.R, c.R, d.R), m(a.G, c.G, d.G), m(a.B, c.B, d.B), 255})
			}
		}
		return o
	}
	for _, m := range []image.Image{bl(1.005, 1, 0), bl(1, 1.005, 0), bl(1, 1, .5), bl(0.8, 0.8, 0)} {
		if p, _ := check(m, 301, 201); len(p) == 0 {
			t.Error("a scaled picture passes")
		}
	}
	if p, _ := check(pic(300, 200), 301, 201); len(p) == 0 {
		t.Error("a picture a pixel short passes")
	}
}
