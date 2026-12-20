package webp

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/image/anim"
)

// testdata holds files from libwebp-test-data (BSD licence) and a few made
// with Pillow; golden.txt has hashes of what libwebp decodes.
func TestGolden(t *testing.T) {
	f, err := os.Open("testdata/golden.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "#") || line == "" {
			continue
		}
		fields := strings.Fields(line)
		name, want := fields[0], fields[1:]
		data, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		a, _, err := (&Decoder{}).DecodeAll(data)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if len(a.Frames) != len(want) {
			t.Errorf("%s: %d frames, want %d", name, len(a.Frames), len(want))
			continue
		}
		c := anim.NewCompositor(a)
		for i, w := range want {
			canvas, _, _ := c.Next()
			if got := hashPix(canvas.Pix); got != w {
				t.Errorf("%s frame %d: hash %s, want %s", name, i, got, w)
			}
		}
		n++
	}
	if n < 30 {
		t.Fatalf("only %d golden files", n)
	}
}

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

func TestImageDecode(t *testing.T) {
	data, _ := os.ReadFile("testdata/test.webp")
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil || format != "webp" {
		t.Fatalf("image.Decode: %v %q", err, format)
	}
	if img.Bounds() != image.Rect(0, 0, 128, 128) {
		t.Fatalf("bounds %v", img.Bounds())
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width != 128 || cfg.Height != 128 {
		t.Fatalf("DecodeConfig: %v %+v", err, cfg)
	}
}

func TestInfo(t *testing.T) {
	data, _ := os.ReadFile("testdata/anim_ll.webp")
	info, err := (&Decoder{}).Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Animated || info.Frames != 6 || info.LoopCount != 3 || !info.Lossless || info.Width != 80 || info.Height != 60 {
		t.Fatalf("%+v", info)
	}
	a, _, _ := (&Decoder{}).DecodeAll(data)
	if a.Frames[0].Duration.Milliseconds() != 50 {
		t.Errorf("duration %v", a.Frames[0].Duration)
	}
}

func TestMaxPixels(t *testing.T) {
	data, _ := os.ReadFile("testdata/test.webp")
	if _, _, err := (&Decoder{MaxPixels: 128*128 - 1}).DecodeImage(data); err != errTooBig {
		t.Fatalf("got %v, want errTooBig", err)
	}
}

// Every prefix of a valid file must fail cleanly or decode, never panic.
func TestTruncated(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.webp")
	for _, fn := range files {
		data, _ := os.ReadFile(fn)
		step := 1
		if len(data) > 2000 {
			step = len(data) / 500
		}
		for n := 0; n < len(data); n += step {
			cut := append([]byte(nil), data[:n]...)
			if n >= 8 {
				// Keep the RIFF size consistent so the codec, not the
				// container check, sees the truncation.
				binary.LittleEndian.PutUint32(cut[4:], uint32(n-8))
			}
			(&Decoder{}).DecodeAll(cut)
		}
	}
}

// A VP8L header claiming 16384x16384 with a meta prefix image whose groups
// cannot fit in the stream must be rejected before large allocations.
func TestHostileGroups(t *testing.T) {
	var bw bitWriter
	bw.put(0x2f, 8)
	bw.put(16383, 14)
	bw.put(16383, 14)
	bw.put(0, 1)
	bw.put(0, 3)
	bw.put(0, 1) // no transform
	bw.put(0, 1) // no color cache
	bw.put(1, 1) // meta prefix codes
	bw.put(0, 3) // bits = 2
	// Meta image: no cache, then 5 simple codes for a single literal
	// pixel with green=0xff, red=0xff (group 0xffff).
	bw.put(0, 1)
	for k := 0; k < 5; k++ {
		bw.put(1, 1) // simple
		bw.put(0, 1) // one symbol
		bw.put(1, 1) // 8-bit symbol
		v := uint32(0xff)
		if k == 4 {
			v = 0
		}
		bw.put(v, 8)
	}
	riff := wrap("VP8L", bw.bytes())
	if _, _, err := (&Decoder{}).DecodeAll(riff); err == nil {
		t.Fatal("decoded hostile stream")
	}
}

type bitWriter struct {
	buf  []byte
	acc  uint64
	nacc uint
}

func (w *bitWriter) put(v uint32, n uint) {
	w.acc |= uint64(v) << w.nacc
	w.nacc += n
	for w.nacc >= 8 {
		w.buf = append(w.buf, byte(w.acc))
		w.acc >>= 8
		w.nacc -= 8
	}
}

func (w *bitWriter) bytes() []byte {
	if w.nacc > 0 {
		return append(w.buf, byte(w.acc))
	}
	return w.buf
}

func wrap(id string, payload []byte) []byte {
	var b bytes.Buffer
	b.WriteString("RIFF")
	n := 4 + 8 + len(payload) + len(payload)&1
	binary.Write(&b, binary.LittleEndian, uint32(n))
	b.WriteString("WEBP")
	b.WriteString(id)
	binary.Write(&b, binary.LittleEndian, uint32(len(payload)))
	b.Write(payload)
	if len(payload)&1 == 1 {
		b.WriteByte(0)
	}
	return b.Bytes()
}

func FuzzDecode(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.webp")
	for _, fn := range files {
		data, _ := os.ReadFile(fn)
		if len(data) < 4096 {
			f.Add(data)
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		d := &Decoder{MaxPixels: 1 << 20}
		d.DecodeAll(data)
		d.DecodeImage(data)
	})
}
