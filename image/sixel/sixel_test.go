package sixel

import (
	"image"
	"image/color"
	"strconv"
	"strings"
	"testing"
)

func TestDecodeBands(t *testing.T) {
	// A 12x12 image: red top band, green bottom band, RGB colour registers.
	img := Decode([]byte("\"1;1;12;12#1;2;100;0;0#2;2;0;100;0#1!12~-#2!12~"), 0)
	if img == nil || img.Bounds().Dx() != 12 || img.Bounds().Dy() != 12 {
		t.Fatalf("image %v", img)
	}
	if c := img.RGBAAt(3, 2); c != (color.RGBA{255, 0, 0, 255}) {
		t.Fatalf("top %v", c)
	}
	if c := img.RGBAAt(3, 9); c != (color.RGBA{0, 255, 0, 255}) {
		t.Fatalf("bottom %v", c)
	}
}

func TestDecodeTransparentAndCarriageReturn(t *testing.T) {
	// '@' sets only the top pixel of the band; '$' returns to column 0 and
	// draws the second pixel over it in another colour.
	img := Decode([]byte("#1;2;100;0;0@@$#2;2;0;0;100?A"), 0)
	if img == nil || img.Bounds().Dx() != 2 || img.Bounds().Dy() != 6 {
		t.Fatalf("image %v", img)
	}
	if c := img.RGBAAt(0, 0); c != (color.RGBA{255, 0, 0, 255}) {
		t.Fatalf("(0,0) %v", c)
	}
	if c := img.RGBAAt(1, 1); c != (color.RGBA{0, 0, 255, 255}) {
		t.Fatalf("(1,1) %v", c)
	}
	if c := img.RGBAAt(0, 3); c.A != 0 {
		t.Fatalf("undrawn pixel %v", c)
	}
}

func TestDecodeHLS(t *testing.T) {
	// DEC HLS puts blue at 0 degrees and red at 120.
	for _, tc := range []struct {
		hue  int
		want color.RGBA
	}{{0, color.RGBA{0, 0, 255, 255}}, {120, color.RGBA{255, 0, 0, 255}}, {240, color.RGBA{0, 255, 0, 255}}} {
		img := Decode([]byte("#5;1;"+strconv.Itoa(tc.hue)+";50;100~"), 0)
		if c := img.RGBAAt(0, 0); c != tc.want {
			t.Errorf("hue %d: %v, want %v", tc.hue, c, tc.want)
		}
	}
	img := Decode([]byte("#5;1;0;50;0~"), 0)
	if c := img.RGBAAt(0, 0); c.R != c.G || c.G != c.B {
		t.Errorf("zero saturation is not grey: %v", c)
	}
}

func TestDecodeDefaultPalette(t *testing.T) {
	img := Decode([]byte("#2~"), 0)
	if c := img.RGBAAt(0, 0); c != (color.RGBA{204, 33, 33, 255}) {
		t.Fatalf("register 2 %v", c)
	}
}

func TestDecodeEmpty(t *testing.T) {
	for _, s := range []string{"", "?", "!50?", "$-"} {
		if img := Decode([]byte(s), 0); img != nil {
			t.Errorf("%q: %v, want nil", s, img.Bounds())
		}
	}
}

func TestDecodeLimits(t *testing.T) {
	for _, s := range []string{
		"\"1;1;99999;99999#0~",
		"#0!999999999~",
		strings.Repeat("-", 200000) + "~",
	} {
		img := Decode([]byte(s), 100)
		if img != nil && (img.Bounds().Dx() > 100 || img.Bounds().Dy() > 100) {
			t.Errorf("%.20q: %v over the limit", s, img.Bounds())
		}
	}
}

// DecodeOptions bounds the pixel count, not only the sides: drawing past
// MaxPixels is dropped, and what was drawn before it is kept.
func TestDecodePixelBudget(t *testing.T) {
	const maxPixels = 300 * 300
	for _, s := range []string{
		"\"1;1;9999;9999#0~",
		strings.Repeat("!9999~-", 1666),
		strings.Repeat("!300~-", 100),
		strings.Repeat("~", 400) + "-" + strings.Repeat("!1000~$!50~-", 200),
	} {
		img := DecodeOptions([]byte(s), &Options{MaxPixels: maxPixels})
		if img == nil {
			continue
		}
		b := img.Bounds()
		if b.Dx()*b.Dy() > maxPixels || len(img.Pix) != b.Dx()*b.Dy()*4 {
			t.Errorf("%.20q: %v (%d bytes) over %d pixels", s, b, len(img.Pix), maxPixels)
		}
	}
	// The drawing that fits stays: 300 wide, as many bands as fit.
	img := DecodeOptions([]byte(strings.Repeat("#2!300~-", 100)), &Options{MaxPixels: maxPixels})
	if img == nil || img.Bounds() != image.Rect(0, 0, 300, 300) || img.RGBAAt(299, 299).A != 255 {
		t.Fatalf("image %v", img)
	}
	// Defaults: nil options.
	if img := DecodeOptions([]byte("#1~"), nil); img == nil || img.Bounds() != image.Rect(0, 0, 1, 6) {
		t.Fatalf("nil options: %v", img)
	}
}

func FuzzDecode(f *testing.F) {
	f.Add([]byte("#0;2;100;0;0#0~~~~$-#1;2;0;100;0!10~"))
	f.Add([]byte("\"1;1;20;20#3!20~-!20~"))
	f.Add([]byte("!999999999~"))
	f.Add([]byte("#255;1;360;50;100~"))
	f.Fuzz(func(t *testing.T, data []byte) {
		img := DecodeOptions(data, &Options{MaxSide: 500, MaxPixels: 300 * 300})
		if img == nil {
			return
		}
		b := img.Bounds()
		if b.Dx() <= 0 || b.Dy() <= 0 || b.Dx() > 500 || b.Dy() > 500 || b.Dx()*b.Dy() > 300*300 {
			t.Fatalf("image %v is over the limit", b)
		}
		if len(img.Pix) < b.Dx()*b.Dy()*4 {
			t.Fatalf("pixels %d for %v", len(img.Pix), b)
		}
	})
}

func TestDecodeRepeatColumnOverflow(t *testing.T) {
	// On 32-bit platforms the column used to overflow int and panic.
	data := "#1~" + strings.Repeat("!9999999?", 300) + "~"
	img := Decode([]byte(data), 0)
	if img == nil || img.Bounds().Dx() <= 0 {
		t.Fatalf("got %v", img)
	}
}

func TestHLSOutOfRangeClamped(t *testing.T) {
	for _, c := range [][3]int{{0, 1000, 0}, {0, 50, 1000}, {120, 100, 100}, {0, 200, 50}, {0, -50, 50}} {
		r, g, b := hls(c[0], c[1], c[2])
		r2, g2, b2 := hls(c[0], min(max(c[1], 0), 100), min(max(c[2], 0), 100))
		if r != r2 || g != g2 || b != b2 {
			t.Errorf("hls%v = %d %d %d, want clamped %d %d %d", c, r, g, b, r2, g2, b2)
		}
	}
	if r, g, b := hls(0, 1000, 0); r != 255 || g != 255 || b != 255 {
		t.Errorf("lum 1000 = %d %d %d", r, g, b)
	}
}
