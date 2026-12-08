package qr

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"testing"
)

func TestDecodeRendered(t *testing.T) {
	for _, text := range []string{"hello", "https://example.com/some/longer/path?with=query&and=more", string(make([]byte, 0)) + "VERSION TEN OR SO " + "0123456789012345678901234567890123456789012345678901234567890123456789"} {
		c, err := Encode(text, M)
		if err != nil {
			t.Fatal(err)
		}
		for _, scale := range []int{2, 3, 7} {
			r, err := Decode(c.Image(scale))
			if err != nil {
				t.Errorf("%.20q v%d scale %d: %v", text, c.Version, scale, err)
				continue
			}
			if r.Text != text {
				t.Errorf("got %q", r.Text)
			}
		}
	}
}

// rotate draws img rotated by deg degrees about its centre on a white
// background, sampling bilinearly.
func rotate(img image.Image, deg float64) *image.Gray {
	b := img.Bounds()
	n := int(float64(max(b.Dx(), b.Dy())) * 1.5)
	out := image.NewGray(image.Rect(0, 0, n, n))
	draw.Draw(out, out.Bounds(), image.White, image.Point{}, draw.Src)
	s, c := math.Sincos(deg * math.Pi / 180)
	cx, cy := float64(b.Dx())/2, float64(b.Dy())/2
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			dx, dy := float64(x)-float64(n)/2, float64(y)-float64(n)/2
			sx, sy := c*dx+s*dy+cx, -s*dx+c*dy+cy
			if sx < 0 || sy < 0 || sx >= float64(b.Dx()-1) || sy >= float64(b.Dy()-1) {
				continue
			}
			x0, y0 := int(sx), int(sy)
			fx, fy := sx-float64(x0), sy-float64(y0)
			g := func(x, y int) float64 {
				return float64(color.GrayModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.Gray).Y)
			}
			v := g(x0, y0)*(1-fx)*(1-fy) + g(x0+1, y0)*fx*(1-fy) + g(x0, y0+1)*(1-fx)*fy + g(x0+1, y0+1)*fx*fy
			out.SetGray(x, y, color.Gray{uint8(v)})
		}
	}
	return out
}

func TestDecodeRotated(t *testing.T) {
	text := "rotated QR code test 1234567890"
	c, _ := Encode(text, Q)
	img := c.Image(5)
	for _, deg := range []float64{0, 13, 45, 90, 137, 180, 222, 270, 333} {
		r, err := Decode(rotate(img, deg))
		if err != nil {
			t.Errorf("%v°: %v", deg, err)
			continue
		}
		if r.Text != text {
			t.Errorf("%v°: %q", deg, r.Text)
		}
	}
}

func TestDecodeInverted(t *testing.T) {
	c, _ := Encode("light on dark", L)
	img := c.Image(4)
	img.Palette[0], img.Palette[1] = color.Black, color.White
	r, err := Decode(img)
	if err != nil || r.Text != "light on dark" {
		t.Fatalf("%v %+v", err, r)
	}
}
