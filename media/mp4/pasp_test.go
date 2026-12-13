package mp4

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"

	"git.radon.win/radon/radlib-go/media"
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
