package hls

import (
	"errors"
	"net/url"
	"strings"
	"testing"
)

// Every address of a playlist has the front of the playlist's own, so a short
// playlist at a long address could fill the memory.
func TestLongAddress(t *testing.T) {
	base, err := url.Parse("http://example.com/" + strings.Repeat("a", 60000) + "/index.m3u8")
	if err != nil {
		t.Fatal(err)
	}
	for _, tags := range []string{
		"#EXTINF:1,\na\n",
		"#EXT-X-MAP:URI=\"a\"\n",
		"#EXT-X-KEY:METHOD=AES-128,URI=\"a\"\n",
	} {
		if _, err := parsePlaylist(strings.NewReader("#EXTM3U\n"+strings.Repeat(tags, 2000)), base); !errors.Is(err, ErrTooLarge) {
			t.Errorf("2000 times %q: %v", tags, err)
		}
		if _, err := parsePlaylist(strings.NewReader("#EXTM3U\n"+strings.Repeat(tags, 1000)), base); err != nil {
			t.Errorf("1000 times %q: %v", tags, err)
		}
	}
	// The longest playlist with addresses of a usual length.
	base, _ = url.Parse("https://example.com/films/" + strings.Repeat("a", 200) + "/index.m3u8")
	if p, err := parsePlaylist(strings.NewReader("#EXTM3U\n"+strings.Repeat("#EXTINF:1,\nsegment-000000.ts\n", maxSegments)), base); err != nil || len(p.segments) != maxSegments {
		t.Errorf("a long film: %v", err)
	}
}
