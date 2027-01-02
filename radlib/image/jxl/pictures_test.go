package jxl

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// drawn is the picture that the files in testdata were made of: soft colors,
// hard edges, thin lines, repeated marks and some noise.
func drawn(w, h, shift int) *image.NRGBA64 {
	m := image.NewNRGBA64(image.Rect(0, 0, w, h))
	seed := uint32(1)
	for y := range h {
		for x := range w {
			fx, fy := float64(x+shift), float64(y)
			r := 0.5 + 0.4*math.Sin(fx/17)*math.Cos(fy/23)
			g := 0.2 + 0.6*fy/float64(h)
			b := 0.3 + 0.3*math.Sin((fx+fy)/11)
			a := 1.
			if d := math.Hypot(fx-30, fy-26); d < 16 {
				r, g, b = 0.9, 0.15+d/40, 0.1
			} else if d < 18 {
				r, g, b, a = 0, 0, 0, 0.5
			}
			if x%40 > 32 && y%24 > 16 && (x+y)%3 == 0 {
				r, g, b = 1, 1, 1
			}
			if y > h*3/4 {
				seed = seed*1664525 + 1013904223
				n := float64(seed>>24)/2550 - 0.05
				r, g, b, a = r+n, g+n, b-n, math.Round(fx/float64(w)*8)/8
			}
			level := func(v float64) uint16 { return uint16(max(0, min(v, 1))*65535 + 0.5) }
			m.SetNRGBA64(x, y, color.NRGBA64{R: level(r), G: level(g), B: level(b), A: level(a)})
		}
	}
	return m
}

// kinds of the drawn picture, by the first part of a file's name.
var pictures = map[string]func(w, h int) image.Image{
	"rgb":    func(w, h int) image.Image { return narrow(drawn(w, h, 0), false, 1) },
	"rgba":   func(w, h int) image.Image { return narrow(drawn(w, h, 0), true, 1) },
	"few":    func(w, h int) image.Image { return narrow(drawn(w, h, 0), false, 85) },
	"rgb16":  func(w, h int) image.Image { m := drawn(w, h, 0); opaque(m); return m },
	"gray":   func(w, h int) image.Image { return gray(image.NewGray(image.Rect(0, 0, w, h)), drawn(w, h, 0)) },
	"gray16": func(w, h int) image.Image { return gray(image.NewGray16(image.Rect(0, 0, w, h)), drawn(w, h, 0)) },
}

func opaque(m *image.NRGBA64) {
	for i := 6; i < len(m.Pix); i += 8 {
		m.Pix[i], m.Pix[i+1] = 255, 255
	}
}

func narrow(from *image.NRGBA64, alpha bool, step uint8) *image.NRGBA {
	m := image.NewNRGBA(from.Rect)
	for i := range m.Pix {
		if m.Pix[i] = from.Pix[2*i] / step * step; i&3 == 3 && !alpha {
			m.Pix[i] = 255
		}
	}
	return m
}

func gray[T interface {
	image.Image
	Set(x, y int, c color.Color)
}](m T, from *image.NRGBA64) image.Image {
	opaque(from)
	for y := range from.Rect.Dy() {
		for x := range from.Rect.Dx() {
			m.Set(x, y, from.At(x, y))
		}
	}
	return m
}

// TestWritePictures writes the drawn pictures to a directory, for the encoder.
func TestWritePictures(t *testing.T) {
	dir := os.Getenv("RADLIB_JXL_PICTURES")
	if dir == "" {
		t.Skip("RADLIB_JXL_PICTURES is not set")
	}
	save := func(name string, m image.Image) {
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err == nil {
			err = png.Encode(f, m)
			f.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	for name, draw := range pictures {
		save(name, draw(83, 61))
	}
	save("wide", pictures["rgba"](290, 20))
	for i := range 3 {
		save("frame"+string(rune('0'+i)), narrow(drawn(40, 30, 5*i), true, 1))
	}
}
