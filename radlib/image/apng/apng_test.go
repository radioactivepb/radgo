package apng

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash/crc32"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/image/anim"
)

func hashPix(p []byte) string {
	b := append([]byte(nil), p...)
	for i := 0; i < len(b); i += 4 {
		if b[i+3] == 0 {
			b[i], b[i+1], b[i+2] = 0, 0, 0
		}
	}
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:8])
}

func TestGolden(t *testing.T) {
	f, _ := os.Open("testdata/golden.txt")
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if strings.HasPrefix(sc.Text(), "#") {
			continue
		}
		fields := strings.Fields(sc.Text())
		data, _ := os.ReadFile(filepath.Join("testdata", fields[0]))
		a, _, err := (&Decoder{}).DecodeAll(data)
		if err != nil {
			t.Fatalf("%s: %v", fields[0], err)
		}
		if len(a.Frames) != len(fields)-1 {
			t.Errorf("%s: %d frames, want %d", fields[0], len(a.Frames), len(fields)-1)
			continue
		}
		c := anim.NewCompositor(a)
		for i, want := range fields[1:] {
			m, _, _ := c.Next()
			if got := hashPix(m.Pix); got != want {
				t.Errorf("%s frame %d: %s, want %s", fields[0], i, got, want)
			}
		}
	}
}

func TestBlendOver(t *testing.T) {
	data, _ := os.ReadFile("testdata/a_RGBA_d0_b1.png")
	a, info, err := (&Decoder{}).DecodeAll(data)
	if err != nil || !info.Animated || info.NumPlays != 2 || len(a.Frames) != 5 {
		t.Fatalf("%v %+v", err, info)
	}
	if a.Frames[1].Duration != 80*time.Millisecond || a.Frames[1].Blend != anim.BlendOver {
		t.Fatalf("frame 1: %v %v", a.Frames[1].Duration, a.Frames[1].Blend)
	}
	c := anim.NewCompositor(a)
	c.Next()
	c.Next()
	m, _, _ := c.Next()
	// (200,60,50,120) over (200,30,50,255): alpha 255, green
	// (60*120 + 30*135) / 255 = 44.1.
	if got := m.NRGBAAt(12, 15); got != (color.NRGBA{200, 44, 50, 255}) {
		t.Fatalf("blended pixel %v", got)
	}
}

func TestDefaultHidden(t *testing.T) {
	data, _ := os.ReadFile("testdata/default_hidden.png")
	info, err := (&Decoder{}).Parse(data)
	if err != nil || !info.DefaultHidden || info.Frames != 3 {
		t.Fatalf("%v %+v", err, info)
	}
	img, err := Decode(bytes.NewReader(data))
	if err != nil || img.Bounds() != image.Rect(0, 0, 60, 40) {
		t.Fatal(err)
	}
}

func TestStillAndBroken(t *testing.T) {
	data, _ := os.ReadFile("testdata/still.png")
	a, info, err := (&Decoder{}).DecodeAll(data)
	if err != nil || info.Animated || len(a.Frames) != 1 {
		t.Fatalf("still: %v %+v", err, info)
	}
	// Break the sequence number of the second fcTL: the file must fall
	// back to its default image.
	data, _ = os.ReadFile("testdata/a_RGBA_d2_b0.png")
	b := append([]byte(nil), data...)
	n := 0
	for i := 8; i+8 < len(b); {
		l := int(binary.BigEndian.Uint32(b[i:]))
		if string(b[i+4:i+8]) == "fcTL" {
			n++
			if n == 2 {
				b[i+8+3] ^= 0x40
				break
			}
		}
		i += 12 + l
	}
	a, info, err = (&Decoder{}).DecodeAll(b)
	if err == nil && (info.Animated || len(a.Frames) != 1) {
		t.Fatalf("broken animation: %+v", info)
	}
}

func TestTruncated(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.png")
	for _, fn := range files {
		data, _ := os.ReadFile(fn)
		for n := 0; n < len(data); n += 5 {
			(&Decoder{}).DecodeAll(data[:n])
		}
	}
}

func FuzzDecode(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.png")
	for _, fn := range files {
		data, _ := os.ReadFile(fn)
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		(&Decoder{MaxPixels: 1 << 20}).DecodeAll(b)
	})
}

// Decode, which decodes only the first frame (#58), gives the same image
// as compositing the first frame DecodeAll returns, for every test file.
func TestDecodeMatchesFirstFrame(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.png")
	for _, fn := range files {
		data, _ := os.ReadFile(fn)
		a, _, err := (&Decoder{}).DecodeAll(data)
		if err != nil {
			t.Fatalf("%s: %v", fn, err)
		}
		want, _, _ := anim.NewCompositor(a).Next()
		got, err := Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%s: Decode: %v", fn, err)
		}
		g, ok := got.(*image.NRGBA)
		if !ok || g.Rect != want.Rect || !bytes.Equal(g.Pix, want.Pix) {
			t.Errorf("%s: Decode differs from the first composited frame", fn)
		}
	}
}

// A play count above 2^31-1 is outside the PNG integer range; it must not
// go negative on 32-bit platforms.
func TestNumPlaysClamped(t *testing.T) {
	data, err := os.ReadFile("testdata/a_RGBA_d0_b1.png")
	if err != nil {
		t.Fatal(err)
	}
	data = append([]byte(nil), data...)
	i := bytes.Index(data, []byte("acTL"))
	if i < 0 {
		t.Fatal("no acTL")
	}
	binary.BigEndian.PutUint32(data[i+8:], 0xFFFFFFFF)
	binary.BigEndian.PutUint32(data[i+12:], crc32.ChecksumIEEE(data[i:i+12]))
	_, info, err := (&Decoder{}).DecodeAll(data)
	if err != nil {
		t.Fatal(err)
	}
	if info.NumPlays != math.MaxInt32 {
		t.Fatalf("NumPlays = %d, want %d", info.NumPlays, math.MaxInt32)
	}
}
