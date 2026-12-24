package termscene

import (
	"bytes"
	"flag"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

var out = flag.String("out", "", "write the scenes to this folder as PNG files")

func scenes(t testing.TB) []Scene {
	t.Helper()
	all, err := All()
	if err != nil {
		t.Fatal(err)
	}
	return all
}

// dirty is a canvas with something on it, which a scene must cover.
func dirty(sc Scene) *gfx.Surface {
	s := gfx.NewSurface(sc.W, sc.H)
	for i := range s.Pix {
		s.Pix[i] = 0x55
	}
	return s
}

func differ(t *testing.T, what string, want, got *gfx.Surface) {
	t.Helper()
	if bytes.Equal(want.Pix, got.Pix) {
		return
	}
	n, first := 0, -1
	for i := 0; i < len(want.Pix); i += 4 {
		if !bytes.Equal(want.Pix[i:i+4], got.Pix[i:i+4]) {
			n++
			if first < 0 {
				first = i
			}
		}
	}
	x, y := first%want.Stride/4, first/want.Stride
	t.Errorf("%s: %d pixels differ, the first at (%d, %d): %v, want %v", what, n, x, y, got.Pix[first:first+4], want.Pix[first:first+4])
}

// A scene covers its canvas and gives the same picture each time: from the
// same All again, from a new one, and whatever was on the canvas.
func TestRepeats(t *testing.T) {
	again := scenes(t)
	for i, sc := range scenes(t) {
		t.Run(sc.Name, func(t *testing.T) {
			want := gfx.NewSurface(sc.W, sc.H)
			sc.Draw(want)
			if *out != "" {
				var b bytes.Buffer
				if err := png.Encode(&b, want); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(*out, sc.Name+".png"), b.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got := dirty(sc)
			sc.Draw(got)
			differ(t, "drawn again", want, got)
			got = dirty(sc)
			again[i].Draw(got)
			differ(t, "from another All", want, got)
		})
	}
}

// Drawing a scene in clipped parts gives the picture that drawing it whole
// gives: an app that redraws only what changed relies on that.
func TestDamage(t *testing.T) {
	for _, sc := range scenes(t) {
		t.Run(sc.Name, func(t *testing.T) {
			want := gfx.NewSurface(sc.W, sc.H)
			sc.Draw(want)
			got := dirty(sc)
			const w, h = 211, 97 // cuts through glyphs, images and shadows
			for y := 0; y < sc.H; y += h {
				for x := 0; x < sc.W; x += w {
					got.Save()
					got.ClipRect(gfx.Rect{X: float64(x), Y: float64(y), W: w, H: h})
					sc.Draw(got)
					got.Restore()
				}
			}
			differ(t, "drawn in parts", want, got)
		})
	}
}

// The translucent scene has empty, see-through and opaque pixels; the
// others are windows without a hole.
func TestAlpha(t *testing.T) {
	for _, sc := range scenes(t) {
		s := gfx.NewSurface(sc.W, sc.H)
		sc.Draw(s)
		var empty, through, opaque int
		for i := 3; i < len(s.Pix); i += 4 {
			switch s.Pix[i] {
			case 0:
				empty++
			case 255:
				opaque++
			default:
				through++
			}
		}
		if strings.HasPrefix(sc.Name, "translucent") {
			if empty == 0 || through < len(s.Pix)/8 || opaque == 0 {
				t.Errorf("%s: %d empty, %d see-through and %d opaque pixels", sc.Name, empty, through, opaque)
			}
		} else if empty+through != 0 {
			t.Errorf("%s: %d pixels are not opaque", sc.Name, empty+through)
		}
	}
}

// Each drawing of a Surface shows the pixels it had then.
func TestImageChanges(t *testing.T) {
	for _, sc := range scenes(t) {
		if sc.Name != "image-changes" {
			continue
		}
		s := gfx.NewSurface(sc.W, sc.H)
		sc.Draw(s)
		for i := range 16 {
			// The bottom left corner of each frame has its first colour.
			x, y := 4+i%8*39+1, 8+i/8*60+30
			p := s.Pix[y*s.Stride+x*4:]
			if got := gfx.RGB(p[2], p[1], p[0]); got != ansi[i] {
				t.Errorf("frame %d is %v, want %v", i, got, ansi[i])
			}
		}
	}
}

func BenchmarkScenes(b *testing.B) {
	for _, sc := range scenes(b) {
		s := gfx.NewSurface(sc.W, sc.H)
		b.Run(sc.Name, func(b *testing.B) {
			for b.Loop() {
				sc.Draw(s)
			}
		})
	}
}
