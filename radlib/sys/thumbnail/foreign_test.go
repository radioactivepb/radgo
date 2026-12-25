package thumbnail

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"errors"
	"image"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Thumbnails of a 60×40 picture as other programs on Ubuntu 24.04 wrote
// them, byte for byte. Tumbler 4.18.1 gives the time a fraction of a
// second and no Thumb::Size. KDE Frameworks 5.115 (KIO::PreviewJob)
// compresses a long URI into a zTXt chunk, and leaves ; [ ] as they are
// in it, which GLib and this package escape.
const (
	tumblerThumb = "iVBORw0KGgoAAAANSUhEUgAAADwAAAAoCAYAAACiu5n/AAAABHNCSVQICAgIfAhkiAAAACx0" +
		"RVh0VGh1bWI6OlVSSQBmaWxlOi8vL3RtcC9waWNzLWNySG9HRi9zbWFsbC5wbmegFsL3AAAA" +
		"HnRFWHRUaHVtYjo6TVRpbWUAMTcwMDAwMDAwMC4xMjM0NTZ8RcjaAAAAiElEQVRoge2WsQ2A" +
		"MBADjfTAWFkm+68ALe0nCPK2T6JIEYmTr8gG4MIgDR07gHh8q59jVBYAcEzd/gULpzhf+osP" +
		"8cIp5ISd9Pp44RQlF259+OVSkaiY5QxRMcsZBIWdNDdemB1BYSfNjaCwk+bGC7MjKOykuREU" +
		"dtLceGF2BIWdNDeCwk6amxsmGgTLmMenqQAAAABJRU5ErkJggg=="

	kioThumb = "iVBORw0KGgoAAAANSUhEUgAAADwAAAAoCAYAAACiu5n/AAAACXBIWXMAAA9hAAAPYQGoP6dp" +
		"AAAARXpUWHRTb2Z0d2FyZQAACJnzdnFVCMkozU3KS8zMUXBPzUstSizJL1LwzE1MTy1W0HD3" +
		"dNNRCPBz11Fw8g3QUdDT09MEALdkD0/82jMsAAAAF3RFWHRUaHVtYjo6TVRpbWUAMTcwMDAw" +
		"MDAwMBV0ayAAAAAZdEVYdFRodW1iOjpNaW1ldHlwZQBpbWFnZS9wbmc/slZOAAAAD3RFWHRU" +
		"aHVtYjo6U2l6ZQAxODdg30AUAAAAS3pUWHRUaHVtYjo6VVJJAAAImUvLzEm10tfXL8kt0C/I" +
		"TC7WTS7yyHd30y/OyC9RNTKINoy1BlLFpbm5qUVARkZ+TmZKYqVeQV46ADekE3m8vYkcAAAA" +
		"iElEQVRoge2WsQ2AMBADjfTAWFkm+68ALe0nCPK2T6JIEYmTr8gG4MIgDR07gHh8q59jVBYA" +
		"cEzd/gULpzhf+osP8cIp5ISd9Pp44RQlF259+OVSkaiY5QxRMcsZBIWdNDdemB1BYSfNjaCw" +
		"k+bGC7MjKOykuREUdtLceGF2BIWdNDeCwk6amxsmGgTLmMenqQAAAABJRU5ErkJggg=="
)

func TestThumbnailFromOtherPrograms(t *testing.T) {
	for _, c := range []struct {
		program, uri, name, data string
	}{
		{"Tumbler", "file:///tmp/pics-crHoGF/small.png",
			"3ff794f168ec573800e98a27064dea5b.png", tumblerThumb},
		{"KIO", "file:///tmp/pics-crHoGF/shot%20%5B1%5D%3B%20summer%20holiday.png",
			"fd960a1dc1e9beb8d4207635a2954e44.png", kioThumb},
	} {
		cache := thumbCache(t, "viewer")
		b, err := base64.StdEncoding.DecodeString(c.data)
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(cache.Dir(), "normal", c.name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		src := Source{URI: c.uri, MTime: time.Unix(1700000000, 123456000), Size: 187}
		if got, err := cache.Find(src, Normal); err != nil || got != p {
			t.Errorf("%s: Find = %q, %v, want %q", c.program, got, err, p)
			continue
		}
		img, err := cache.Load(src, Normal)
		if err != nil || img.Bounds().Size() != (image.Point{X: 60, Y: 40}) {
			t.Errorf("%s: Load: %v", c.program, err)
		}
		// Another second is another version of the file.
		src.MTime = src.MTime.Add(time.Second)
		if _, err := cache.Load(src, Normal); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: Load of a changed file: %v", c.program, err)
		}
		if err := cache.Delete(c.uri); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s: Delete left %s", c.program, c.name)
		}
	}
}

// TestThumbnailTextChunks has the compressed forms of a PNG text chunk.
func TestThumbnailTextChunks(t *testing.T) {
	deflated := func(s string) string {
		var b bytes.Buffer
		z := zlib.NewWriter(&b)
		z.Write([]byte(s))
		z.Close()
		return b.String()
	}
	ti, err := readInfo(thumbChunks(
		"zTXt", "Thumb::URI\x00\x00"+deflated("file:///z"),
		"iTXt", "Thumb::MTime\x00\x01\x00en\x00\x00"+deflated("12"),
		"iTXt", "Thumb::Size\x00\x00\x00\x00\x0034",
		"zTXt", "Software\x00\x00"+deflated("not inflated"),
	))
	want := map[string]string{"Thumb::URI": "file:///z", "Thumb::MTime": "12", "Thumb::Size": "34"}
	if err != nil || !maps.Equal(ti.text, want) {
		t.Errorf("text %v (%v), want %v", ti.text, err, want)
	}
	// A value that inflates past any URI is left out, not read whole.
	ti, err = readInfo(thumbChunks("zTXt", "Thumb::URI\x00\x00"+deflated(strings.Repeat("a", 1<<20))))
	if _, ok := ti.text["Thumb::URI"]; err != nil || ok {
		t.Errorf("huge value read (%v)", err)
	}
}
