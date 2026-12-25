package gifanim

import (
	"bytes"
	"encoding/binary"
	"image"
	"os"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/image/anim"
)

func read(t testing.TB, name string) []byte {
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func hashes(a *anim.Animation) string {
	c := anim.NewCompositor(a)
	var hs []string
	for {
		img, _, ok := c.Next()
		if !ok {
			return strings.Join(hs, ",")
		}
		hs = append(hs, canvasHash(img.Pix))
	}
}

// Canvas hashes from Pillow 13.0.0 (fully transparent pixels zeroed).
// Pillow and browsers agree on these files.
var golden = []struct {
	file          string
	w, h, loop    int
	hashes        string
	durations     []int // ms
	disposeSecond anim.Dispose
}{
	{"loop.gif", 24, 20, 0, "3b689411fcab,f7bd75ff0e15,662c95f1f065,d736bc24c1ae,356e8c3a8611", []int{50, 10, 0, 120, 70}, anim.DisposeNone},
	{"loop3.gif", 24, 20, 4, "3b689411fcab,248342cdf7d0,a4e37e98566c,9f17f98adc9d,a2b6fce44db2", []int{80, 80, 80, 80, 80}, anim.DisposeBackground},
	{"opaque.gif", 40, 32, 1, "a7456c77678b,0418d97b2f8c,033256227d58", []int{100, 100, 100}, anim.DisposeNone},
	{"still.gif", 40, 32, 1, "a7456c77678b", []int{0}, anim.DisposeNone},
}

func TestGolden(t *testing.T) {
	for _, g := range golden {
		a, info, err := DecodeAll(read(t, g.file))
		if err != nil {
			t.Fatalf("%s: %v", g.file, err)
		}
		if a.Width != g.w || a.Height != g.h || a.LoopCount != g.loop || info.Frames != len(g.durations) || info.Truncated {
			t.Errorf("%s: %dx%d loop %d info %+v", g.file, a.Width, a.Height, a.LoopCount, info)
		}
		if h := hashes(a); h != g.hashes {
			t.Errorf("%s: canvases\n got %s\nwant %s", g.file, h, g.hashes)
		}
		for i, d := range g.durations {
			if a.Frames[i].Duration != time.Duration(d)*time.Millisecond {
				t.Errorf("%s: frame %d duration %v", g.file, i, a.Frames[i].Duration)
			}
		}
		if len(a.Frames) > 1 && a.Frames[1].Dispose != g.disposeSecond {
			t.Errorf("%s: dispose %v", g.file, a.Frames[1].Dispose)
		}
	}
	img, _, err := Decode(read(t, "opaque.gif"))
	if err != nil || img.Bounds() != image.Rect(0, 0, 40, 32) || canvasHash(img.Pix) != "a7456c77678b" {
		t.Errorf("Decode: %v %v", err, img.Bounds())
	}
}

// Every cut keeps the complete frames, and a frame cut short keeps the
// pixels it has.
func TestTruncated(t *testing.T) {
	for _, name := range []string{"loop.gif", "opaque.gif"} {
		b := read(t, name)
		full, _, _ := DecodeAll(b)
		prev := 0
		for n := 0; n < len(b); n++ {
			a, info, err := DecodeAll(b[:n])
			if err != nil {
				continue
			}
			if !info.Truncated && n < len(b)-1 {
				t.Errorf("%s cut %d: not reported truncated", name, n)
			}
			if len(a.Frames) < prev {
				t.Errorf("%s cut %d: %d frames after %d", name, n, len(a.Frames), prev)
			}
			prev = len(a.Frames)
			// Every frame but the last must equal the full decode.
			for i := 0; i < len(a.Frames)-1; i++ {
				if !bytes.Equal(a.Frames[i].Image.Pix, full.Frames[i].Image.Pix) {
					t.Errorf("%s cut %d: frame %d differs", name, n, i)
				}
			}
			// The last frame's opaque pixels agree with the full frame.
			last := len(a.Frames) - 1
			p, q := a.Frames[last].Image.Pix, full.Frames[last].Image.Pix
			for i := 0; i < len(p); i += 4 {
				if p[i+3] != 0 && !bytes.Equal(p[i:i+4], q[i:i+4]) {
					t.Fatalf("%s cut %d: partial frame pixel %d differs", name, n, i/4)
				}
			}
		}
		if prev != len(full.Frames) {
			t.Errorf("%s: %d frames at the longest cut", name, prev)
		}
	}
	// A cut in the middle of the first frame's data shows its top rows.
	b := read(t, "still.gif")
	a, _, err := DecodeAll(b[:len(b)/2+20])
	if err != nil {
		t.Fatal(err)
	}
	if a.Frames[0].Image.Pix[3] != 255 {
		t.Error("partial frame lost its first pixel")
	}
}

func TestScreenFixups(t *testing.T) {
	// Logical screen smaller than the first frame: the screen grows.
	b := append([]byte(nil), read(t, "opaque.gif")...)
	binary.LittleEndian.PutUint16(b[6:], 20)
	binary.LittleEndian.PutUint16(b[8:], 16)
	a, _, err := DecodeAll(b)
	if err != nil || a.Width != 40 || a.Height != 32 || hashes(a) != "a7456c77678b,0418d97b2f8c,033256227d58" {
		t.Errorf("small screen: %v %dx%d", err, a.Width, a.Height)
	}
	// GIF87a: the first frame sets the screen, even when smaller.
	b = append([]byte(nil), read(t, "still.gif")...)
	copy(b, "GIF87a")
	binary.LittleEndian.PutUint16(b[6:], 400)
	a, _, err = DecodeAll(b)
	if err != nil || a.Width != 40 {
		t.Errorf("GIF87a: %v %d", err, a.Width)
	}
	// Frames past the screen are clipped by the compositor.
	b = append([]byte(nil), read(t, "loop.gif")...)
	i := bytes.LastIndexByte(b[:bytes.LastIndex(b, []byte{0x21, 0xF9})+20], 0x2C)
	binary.LittleEndian.PutUint16(b[i+1:], 20)
	a, _, err = DecodeAll(b)
	if err != nil || hashes(a) == "" {
		t.Error(err)
	}
}

func TestNoPalette(t *testing.T) {
	// Drop the global color table: Firefox draws with opaque white.
	b := read(t, "still.gif")
	n := 3 << (b[10]&7 + 1)
	nb := append([]byte(nil), b[:13]...)
	nb[10] &^= 0x80
	nb = append(nb, b[13+n:]...)
	a, _, err := DecodeAll(nb)
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range a.Frames[0].Image.Pix {
		if v != 255 {
			t.Fatalf("byte %d = %d", i, v)
		}
	}
}

func TestLimits(t *testing.T) {
	d := Decoder{MaxPixels: 24*20 + 100}
	if _, _, err := d.DecodeAll(read(t, "loop.gif")); err != ErrTooLarge {
		t.Errorf("got %v", err)
	}
	for _, in := range [][]byte{nil, []byte("GIF89a"), []byte("GIF90a\x01\x00\x01\x00\x00\x00\x00;"), []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;")} {
		if _, _, err := DecodeAll(in); err == nil {
			t.Errorf("accepted %q", in)
		}
	}
}

func FuzzDecode(f *testing.F) {
	for _, g := range golden {
		f.Add(read(f, g.file))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		d := Decoder{MaxPixels: 1 << 20}
		if a, _, err := d.DecodeAll(b); err == nil {
			hashes(a)
		}
	})
}
