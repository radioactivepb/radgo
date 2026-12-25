package zzwincheck

import (
	"context"
	"errors"
	"image"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/text/ocr"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

// TestOCRWindows draws large black text on white and reads it with
// Windows.Media.Ocr.
func TestOCRWindows(t *testing.T) {
	isolated(t, 3*time.Minute, func(t *testing.T) {
		fonts, err := text.SystemFonts(400)
		if err != nil {
			t.Fatal("text.SystemFonts:", errText(err))
		}
		const w, h = 1200, 300
		s := gfx.NewSurface(w, h)
		for i := range s.Pix {
			s.Pix[i] = 0xff
		}
		face := text.NewFace(72, fonts...)
		r := text.NewRenderer()
		r.DrawString(s, face, "HELLO WORLD 12345", 40, 110, gfx.RGB(0, 0, 0))
		r.DrawString(s, face, "Windows reads this text", 40, 230, gfx.RGB(0, 0, 0))
		img := image.NewGray(image.Rect(0, 0, w, h))
		dark := 0
		for y := range h {
			for x := range w {
				v := s.Pix[y*s.Stride+x*4+1] // B, G, R, A
				img.Pix[y*img.Stride+x] = v
				if v < 128 {
					dark++
				}
			}
		}
		t.Logf("drew %dx%d image, %d dark pixels", w, h, dark)
		if dark < 1000 {
			t.Fatal("the text was not drawn")
		}

		start := time.Now()
		eng, err := ocr.NewWindows(nil)
		if errors.Is(err, ocr.ErrUnsupported) {
			t.Skip("NewWindows:", errText(err))
		}
		if err != nil {
			t.Fatal("NewWindows:", errText(err))
		}
		t.Logf("NewWindows: ok after %v", time.Since(start).Round(time.Millisecond))
		for run := range 2 { // the second call on the same engine
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			start = time.Now()
			lines, err := eng.Recognize(ctx, img)
			cancel()
			if err != nil {
				t.Fatal("Recognize:", errText(err))
			}
			t.Logf("run %d: %d line(s) after %v", run+1, len(lines), time.Since(start).Round(time.Millisecond))
			var all strings.Builder
			for _, l := range lines {
				t.Logf("  %q bounds %v, %d words", l.Text(), l.Bounds, len(l.Words))
				all.WriteString(l.Text())
				if l.Bounds.Empty() || !l.Bounds.In(img.Rect.Inset(-4)) {
					t.Errorf("line bounds %v are not inside the image %v", l.Bounds, img.Rect)
				}
			}
			got := strings.ToUpper(strings.ReplaceAll(all.String(), " ", ""))
			for _, want := range []string{"HELLO", "WORLD", "12345", "WINDOWS", "TEXT"} {
				if !strings.Contains(got, want) {
					t.Errorf("%q not recognized", want)
				}
			}
			if len(lines) >= 2 {
				if a, b := lines[0].Bounds, lines[1].Bounds; a.Min.Y > 110 || a.Max.Y < 80 || b.Min.Y < 140 {
					t.Errorf("line boxes %v and %v are not where the text was drawn (baselines 110 and 230)", a, b)
				}
			}
		}
	})
}
