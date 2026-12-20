package mp4

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

// paspStsd returns an stsd payload for a 640x360 AV1 track whose pasp box
// holds the pixel aspect ratio h:v.
func paspStsd(t *testing.T, h, v uint32) []byte {
	t.Helper()
	var w buf
	tr := media.Track{Kind: media.KindVideo, Codec: media.CodecAV1, Width: 640, Height: 360, DisplayWidth: 1280, DisplayHeight: 360}
	if err := writeStsd(&w, tr); err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(w.b, []byte("pasp"))
	if i < 0 {
		t.Fatal("no pasp box written")
	}
	binary.BigEndian.PutUint32(w.b[i+4:], h)
	binary.BigEndian.PutUint32(w.b[i+8:], v)
	return w.b[8:] // payload after the stsd box header
}

// TestPaspDisplayWidthOverflow is the regression test for issue #173:
// Width*h overflowed int on 32-bit platforms (GOARCH=386) and gave a
// wrong or negative DisplayWidth; on 64-bit the result did not fit an
// int32. It is computed in int64 and clamped to [1, MaxInt32].
func TestPaspDisplayWidthOverflow(t *testing.T) {
	for _, c := range []struct {
		h, v uint32
		want int
	}{
		{2, 1, 1280},
		{1<<31 - 1, 1, math.MaxInt32},
		{1<<32 - 1, 1, math.MaxInt32},
		{1<<31 - 1, 1 << 20, 640 * (1<<31 - 1) / (1 << 20)},
		{1, 1<<32 - 1, 1},
	} {
		var tr media.Track
		tr.Kind = media.KindVideo
		if err := parseStsd(&tr, paspStsd(t, c.h, c.v)); err != nil {
			t.Fatalf("%d:%d: %v", c.h, c.v, err)
		}
		if tr.DisplayWidth != c.want || tr.DisplayHeight != 360 {
			t.Errorf("pasp %d:%d: display %dx%d, want %dx360", c.h, c.v, tr.DisplayWidth, tr.DisplayHeight, c.want)
		}
	}
}

// TestPaspWriteRoundTrip: the Writer's pasp terms DisplayWidth*Height and
// Width*DisplayHeight used to be truncated to 32 bits, so a large display
// size was written as a wrong (or zero) aspect ratio. They are now
// reduced and, if still too large, scaled down, so writing then reading
// gives back the display size (within 32-bit precision).
func TestPaspWriteRoundTrip(t *testing.T) {
	for _, c := range []struct{ w, h, dw, dh int }{
		{640, 360, 1280, 360},
		{640, 360, 1 << 24, 360},
		{640, 360, math.MaxInt32, 360},
		{65521, 65519, math.MaxInt32, 65497}, // coprime: needs scaling
		{65535, 1, 1, math.MaxInt32},         // tiny ratio: v clamps, h stays >= 1
		{1920, 1080, 1920, 1080},
		{720, 576, 1024, 576},
	} {
		tr := media.Track{Kind: media.KindVideo, Codec: media.CodecAV1, Width: c.w, Height: c.h, DisplayWidth: c.dw, DisplayHeight: c.dh}
		var w buf
		if err := writeStsd(&w, tr); err != nil {
			t.Fatal(err)
		}
		i := bytes.Index(w.b, []byte("pasp"))
		if i < 0 {
			t.Fatalf("%+v: no pasp box", c)
		}
		h, v := binary.BigEndian.Uint32(w.b[i+4:]), binary.BigEndian.Uint32(w.b[i+8:])
		if h == 0 || v == 0 {
			t.Errorf("%dx%d at %dx%d: pasp %d:%d has a zero term", c.w, c.h, c.dw, c.dh, h, v)
			continue
		}
		var got media.Track
		got.Kind = media.KindVideo
		if err := parseStsd(&got, w.b[8:]); err != nil {
			t.Fatal(err)
		}
		// Reading gives DisplayHeight = Height and DisplayWidth =
		// Width*h/v, which should be dw*h/dh scaled to Height.
		want := min(max(float64(c.dw)*float64(c.h)/float64(c.dh), 1), math.MaxInt32)
		if int64(c.dw)*int64(c.h) == int64(c.w)*int64(c.dh) { // square pixels: no display size is read
			if h != v {
				t.Errorf("%dx%d at %dx%d: pasp %d:%d, want 1:1", c.w, c.h, c.dw, c.dh, h, v)
			}
			continue
		}
		if got.DisplayHeight != c.h || math.Abs(float64(got.DisplayWidth)-want) > 1+want*1e-6 {
			t.Errorf("%dx%d at %dx%d: pasp %d:%d reads back as %dx%d, want ~%.0fx%d",
				c.w, c.h, c.dw, c.dh, h, v, got.DisplayWidth, got.DisplayHeight, want, c.h)
		}
	}
}

// TestPaspRatio checks the reduction and scaling directly, including
// products past 64 bits. A ratio past what 32-bit terms can express
// saturates: the larger term keeps 32 significant bits and the smaller
// one is clamped to 1.
func TestPaspRatio(t *testing.T) {
	for _, c := range []struct {
		dw, dh, w, h int
		hs, vs       uint32
	}{
		{1280, 360, 640, 360, 2, 1},
		{1024, 576, 720, 576, 64, 45},
		{math.MaxInt32, 360, 640, 360, math.MaxInt32, 640},
		{1 << 24, 360, 640, 360, 1 << 17, 5},
		{1, math.MaxInt32, math.MaxInt32, 1, 1, 4294967292},     // 1:(2^31-1)^2
		{math.MaxInt32, 2, 3, math.MaxInt32 - 2, 4294967288, 1}, // ~7.7e17:1
	} {
		hs, vs := paspRatio(c.dw, c.dh, c.w, c.h)
		if hs != c.hs || vs != c.vs {
			t.Errorf("paspRatio(%d, %d, %d, %d) = %d:%d, want %d:%d", c.dw, c.dh, c.w, c.h, hs, vs, c.hs, c.vs)
		}
	}
	// Coprime terms that need scaling keep the ratio to 32-bit precision.
	dw, dh, w, h := math.MaxInt32, 65497, 65521, 65519
	hs, vs := paspRatio(dw, dh, w, h)
	want := float64(dw) * float64(h) / (float64(w) * float64(dh))
	if got := float64(hs) / float64(vs); math.Abs(got-want) > want*1e-6 {
		t.Errorf("paspRatio(%d, %d, %d, %d) = %d:%d = %g, want %g", dw, dh, w, h, hs, vs, got, want)
	}
	// On 64-bit the products pass 2^64; they must not wrap.
	if hs, vs := paspRatio(math.MaxInt, 1, 1, math.MaxInt); hs < 1<<31 || vs != 1 {
		t.Errorf("paspRatio(MaxInt, 1, 1, MaxInt) = %d:%d, want saturated (>= 2^31):1", hs, vs)
	}
}
