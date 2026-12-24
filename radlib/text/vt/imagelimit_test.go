package vt

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"math"
	"runtime"
	"strings"
	"testing"
)

// Regression tests for B1 of the v2-219-vt review: one image must not
// take more than the screen's image budget, kept or while decoding.

// allocDuring returns how many bytes f allocated.
func allocDuring(f func()) uint64 {
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	f()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}

func TestImageBudgetPerImage(t *testing.T) {
	const limit = 1 << 20

	var gray bytes.Buffer // 1000 x 1000 16-bit grey: 2 MB as Gray16, 4 MB as RGBA
	if err := png.Encode(&gray, image.NewGray16(image.Rect(0, 0, 1000, 1000))); err != nil {
		t.Fatal(err)
	}
	var z bytes.Buffer // 2000 x 2000 RGBA, 16 MB inflated
	zw := zlib.NewWriter(&z)
	zw.Write(make([]byte, 2000*2000*4))
	zw.Close()
	// 2000 x 2400 sixel pixels (19 MB) from a few KB.
	sixel := "\x1bPq#1" + strings.Repeat("!2000~-", 400) + "\x1b\\"

	for _, tc := range []struct {
		name  string
		input string
		reply string // in the kitty reply; "" for sixel, which has none
	}{
		{"kitty png gray16", "\x1b_Ga=t,f=100,i=1;" + base64.StdEncoding.EncodeToString(gray.Bytes()) + "\x1b\\", "EFBIG"},
		{"kitty raw zlib", "\x1b_Ga=t,f=32,s=2000,v=2000,o=z,i=1;" + base64.StdEncoding.EncodeToString(z.Bytes()) + "\x1b\\", "EFBIG"},
		{"sixel", sixel, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reply []byte
			s := NewScreen(80, 24, &Options{MaxImageBytes: limit, OnReply: func(b []byte) { reply = append(reply, b...) }})
			in := []byte(tc.input)
			alloc := allocDuring(func() { s.Write(in) })
			if s.gfx.bytes > limit {
				t.Errorf("kept %d bytes of images, limit %d", s.gfx.bytes, limit)
			}
			// The input itself is buffered and decoded from base64; past
			// that, decoding may take a few times the limit.
			if max := uint64(2*len(in) + 6*limit); alloc > max {
				t.Errorf("allocated %d bytes, want at most %d", alloc, max)
			}
			if tc.reply != "" && !strings.Contains(string(reply), tc.reply) {
				t.Errorf("reply %q, want %s", reply, tc.reply)
			}
		})
	}
}

// A zlib stream that inflates past the limit is refused, not cut short
// to a prefix that may happen to be enough pixels (S2).
func TestKittyZlibOverLimitRefused(t *testing.T) {
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	zw.Write(make([]byte, 64*64*4+1)) // one byte more than a 64 x 64 image
	zw.Close()
	c := &kittyCmd{format: 32, w: 64, h: 64, compress: 'z'}
	if _, err := decodeImage(c, z.Bytes(), 64*64*4); err == nil || !strings.HasPrefix(err.Error(), "EFBIG") {
		t.Fatalf("err = %v, want EFBIG", err)
	}
	c.w, c.h = 32, 32 // the data fits the limit; extra data after the pixels is fine
	if _, err := decodeImage(c, z.Bytes(), 64*64*4+1); err != nil {
		t.Fatal(err)
	}
}

// An image alone over the budget is not kept, and does not push out the
// images already there.
func TestAddImageRefusesOversize(t *testing.T) {
	s := NewScreen(10, 5, &Options{MaxImageBytes: 1 << 10})
	small := &Image{ID: 1, Pix: image.NewRGBA(image.Rect(0, 0, 8, 8))}
	if !s.addImage(small) {
		t.Fatal("small image refused")
	}
	if s.addImage(&Image{ID: 2, Pix: image.NewRGBA(image.Rect(0, 0, 17, 16))}) {
		t.Fatal("image over the budget kept")
	}
	if s.gfx.images[1] != small || s.gfx.bytes != 8*8*4 {
		t.Fatalf("images %v, %d bytes", s.gfx.images, s.gfx.bytes)
	}
}

// The parser lets go of a big string buffer once the string ends or is
// aborted, not only when the next one starts (S1).
func TestParserReleasesBigStrings(t *testing.T) {
	big := strings.Repeat("A", 2<<20)
	for _, tc := range []struct{ name, in string }{
		{"apc", "\x1b_Ga=q,i=1;" + big + "\x1b\\"},
		{"dcs", "\x1bPq" + big + "\x1b\\"},
		{"apc cancelled", "\x1b_G" + big + "\x18"},
		{"apc aborted by escape", "\x1b_G" + big + "\x1b[m"},
		{"osc", "\x1b]52;c;" + big + "\x07"},
	} {
		s := NewScreen(10, 5, nil)
		feed(s, tc.in)
		if c := cap(s.parser.str); c > keepStr {
			t.Errorf("%s: string buffer of %d bytes kept", tc.name, c)
		}
		if c := cap(s.parser.osc); c > keepOSC {
			t.Errorf("%s: OSC buffer of %d bytes kept", tc.name, c)
		}
	}
}

// A MaxImageBytes over the default is the limit for one image too (#253),
// and what is over it is refused before it is decoded.
func TestLargeImageBudgetPerImage(t *testing.T) {
	photo := func(w, h int) string {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
			t.Fatal(err)
		}
		return "\x1b_Ga=T,f=100,i=1;" + base64.StdEncoding.EncodeToString(b.Bytes()) + "\x1b\\"
	}
	for _, tc := range []struct {
		name   string
		budget int
		w, h   int
		want   string
	}{
		{"24 megapixels", 128 << 20, 6000, 4000, "OK"},
		{"over the budget", 80 << 20, 6000, 4000, "EFBIG"},
		{"over the default", 0, 6000, 4000, "EFBIG"},
		{"too wide", 1 << 30, 10001, 10, "EFBIG"},
	} {
		var reply []byte
		s := NewScreen(80, 24, &Options{MaxImageBytes: tc.budget, OnReply: func(b []byte) { reply = append(reply, b...) }})
		in := []byte(photo(tc.w, tc.h))
		alloc := allocDuring(func() { s.Write(in) })
		if !strings.Contains(string(reply), tc.want) {
			t.Errorf("%s: reply %q, want %s", tc.name, reply, tc.want)
		}
		if tc.want == "EFBIG" && (alloc > 1<<20 || s.gfx.bytes != 0) {
			t.Errorf("%s: refused, but %d bytes were allocated and %d kept", tc.name, alloc, s.gfx.bytes)
		}
	}
}

// The room for an image read from a file grows with the budget, to what the
// largest image takes without compression, and never under the default. So
// does the room in a command that asks for the largest image as pixels.
func TestPayloadLimit(t *testing.T) {
	for _, tc := range []struct {
		budget int
		want   int64
	}{
		{1 << 10, maxPayload},
		{0, maxPayload},
		{320 << 20, 320 << 20},
		{math.MaxInt, maxImageSide * maxImageSide * 4},
	} {
		s := NewScreen(10, 5, &Options{MaxImageBytes: tc.budget})
		if got := s.payloadLimit(); got != tc.want {
			t.Errorf("budget %d: payload limit %d, want %d", tc.budget, got, tc.want)
		}
		enc := int64(base64.StdEncoding.EncodedLen(int(tc.want)))
		side := int(math.Sqrt(float64(s.imageLimit() / 4)))
		enc = min(enc, int64(base64.StdEncoding.EncodedLen(side*side*4)))
		ctrl := fmt.Sprintf("Ga=t,f=32,s=%d,v=%d;", side, side)
		if got := int64(max(s.apcLimit([]byte(ctrl)), maxStr)); got < enc || s.base64Limit(parseKitty(ctrl[1:len(ctrl)-1])) < enc {
			t.Errorf("budget %d: %d bytes of string, too few for %d in base64", tc.budget, got, enc)
		}
		if got := s.apcLimit([]byte(ctrl)); tc.want == maxPayload && got > maxStr {
			t.Errorf("budget %d: %d bytes of string, more than the usual %d", tc.budget, got, maxStr)
		}
		if !s.chargeWork(maxPayload) {
			t.Errorf("budget %d: no frame work allowed", tc.budget)
		}
	}
}
