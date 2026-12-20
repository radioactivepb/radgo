package main

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

// A long title of multi-byte characters is cut on a character boundary
// (bug hunt 2, B6).
func TestSafeNameRuneBoundary(t *testing.T) {
	for _, first := range []string{"a" + strings.Repeat("日本語", 20), strings.Repeat("é", 60), "ab" + strings.Repeat("😀", 50)} {
		title := firstLineTitle(first + "\nbody")
		n := safeName(title, "Untitled")
		if !utf8.ValidString(n) || len(n) > 120 || !strings.HasPrefix(title, n) || n == "" {
			t.Errorf("safeName(%q) = %q (%d bytes, valid %v)", title, n, len(n), utf8.ValidString(n))
		}
	}
	// A cut that lands after a space trims it again.
	if n := safeName(strings.Repeat("x", 119)+" 日", "Untitled"); n != strings.Repeat("x", 119) {
		t.Errorf("safeName = %q", n)
	}
}

// bombPNG is a tiny PNG that declares a w×h RGBA picture.
func bombPNG(w, h uint32) []byte {
	var b bytes.Buffer
	chunk := func(typ string, data []byte) {
		binary.Write(&b, binary.BigEndian, uint32(len(data)))
		b.WriteString(typ)
		b.Write(data)
		c := crc32.NewIEEE()
		c.Write([]byte(typ))
		c.Write(data)
		binary.Write(&b, binary.BigEndian, c.Sum32())
	}
	b.WriteString("\x89PNG\r\n\x1a\n")
	ih := make([]byte, 13)
	binary.BigEndian.PutUint32(ih, w)
	binary.BigEndian.PutUint32(ih[4:], h)
	ih[8], ih[9] = 8, 6 // 8-bit RGBA
	chunk("IHDR", ih)
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	zw.Write(make([]byte, 100))
	zw.Close()
	chunk("IDAT", z.Bytes())
	chunk("IEND", nil)
	return b.Bytes()
}

// A picture that declares a huge size is refused before it is decoded,
// and the failure is cached (bug hunt 2, B3: a 72-byte PNG made the
// decoder allocate about 1 GB, on every preview refresh).
func TestLoadImageTooLarge(t *testing.T) {
	a, dir := newTestApp(t, map[string]string{"a.md": "# A\n\n![x](bomb.png) ![y](ok.png)\n"})
	a.cur = "a.md"
	if err := os.WriteFile(filepath.Join(dir, "bomb.png"), bombPNG(16000, 16000), 0o644); err != nil {
		t.Fatal(err)
	}
	var ok bytes.Buffer
	png.Encode(&ok, image.NewRGBA(image.Rect(0, 0, 3, 2)))
	if err := os.WriteFile(filepath.Join(dir, "ok.png"), ok.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	if img := a.loadImage("bomb.png"); img != nil {
		t.Error("the bomb decoded")
	}
	runtime.ReadMemStats(&m1)
	if d := m1.TotalAlloc - m0.TotalAlloc; d > 64<<20 {
		t.Errorf("refusing the bomb allocated %d MB", d>>20)
	}
	if _, cached := a.images[filepath.Join(dir, "bomb.png")]; !cached {
		t.Error("failure not cached")
	}
	if img := a.loadImage("ok.png"); img == nil || img.Bounds().Dx() != 3 {
		t.Errorf("ok.png = %v", img)
	}
}
