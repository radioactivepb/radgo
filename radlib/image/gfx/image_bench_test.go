package gfx

import (
	"testing"
)

// picture returns a surface with a different colour in every pixel, opaque
// or with alpha changing across it.
func picture(w, h int, opaque bool) *Surface {
	s := NewSurface(w, h)
	for y := range h {
		row := s.Pix[y*s.Stride:][:w*4]
		for x := range w {
			a := uint8(255)
			if !opaque {
				a = uint8(x + y)
			}
			p := row[x*4:][:4]
			p[0], p[1], p[2], p[3] = mul255(uint8(x), a), mul255(uint8(y), a), mul255(uint8(x*y>>3), a), a
		}
	}
	return s
}

// BenchmarkDrawImage draws pictures of the sizes of video frames.
func BenchmarkDrawImage(b *testing.B) {
	for _, c := range []struct {
		name           string
		sw, sh, dw, dh int
		at             float64 // offset of the destination
		opaque         bool
	}{
		{"copy/1080p", 1920, 1080, 1920, 1080, 0, true},
		{"copy/2160p", 3840, 2160, 3840, 2160, 0, true},
		{"blend/1080p", 1920, 1080, 1920, 1080, 0, false},
		{"scale/720p-1080p", 1280, 720, 1920, 1080, 0, true},
		{"scale/1080p-1440p", 1920, 1080, 2560, 1440, 0, true},
		{"scale/1080p-2160p", 1920, 1080, 3840, 2160, 0, true},
		{"scale/1080p-720p", 1920, 1080, 1280, 720, 0, true},
		{"between/720p-1080p", 1280, 720, 1900, 1060, 0.5, true},
		{"seethrough/720p-1080p", 1280, 720, 1920, 1080, 0, false},
		{"sprite/32-48", 32, 32, 48, 48, 0, false},
		{"sprite/32-32", 32, 32, 32, 32, 0, false},
	} {
		b.Run(c.name, func(b *testing.B) {
			src := picture(c.sw, c.sh, c.opaque)
			s := NewSurface(c.dw+1, c.dh+1)
			r := Rect{X: c.at, Y: c.at, W: float64(c.dw), H: float64(c.dh)}
			b.SetBytes(int64(c.dw * c.dh * 4))
			b.ReportAllocs()
			for b.Loop() {
				s.DrawImage(src, r)
			}
		})
	}
}
