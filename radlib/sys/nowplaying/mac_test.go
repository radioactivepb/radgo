package nowplaying

import (
	"bytes"
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestMacEnums(t *testing.T) {
	if toMPState(Stopped) != 3 || toMPState(Playing) != 1 || toMPState(Paused) != 2 {
		t.Error("state")
	}
	if toMPMediaType(Music) != 1 || toMPMediaType(Video) != 2 {
		t.Error("media type")
	}
	if toMPRepeat(LoopTrack) != 1 || fromMPRepeat(2) != LoopPlaylist || fromMPRepeat(5).valid() {
		t.Error("repeat")
	}
	if toMPShuffle(true) != 1 || toMPShuffle(false) != 0 || !fromMPShuffle(2) || fromMPShuffle(0) {
		t.Error("shuffle")
	}
}

func TestSecondsDuration(t *testing.T) {
	if d, ok := secondsDuration(100.5); !ok || d != 100*time.Second+500*time.Millisecond {
		t.Errorf("100.5: %v %v", d, ok)
	}
	for _, s := range []float64{-1, math.NaN(), math.Inf(1), 1e19} {
		if _, ok := secondsDuration(s); ok {
			t.Errorf("%v accepted", s)
		}
	}
}

func TestLocalArtPath(t *testing.T) {
	for in, want := range map[string]string{
		"file:///Users/a/cover%20x.jpg": "/Users/a/cover x.jpg",
		"file://localhost/tmp/c.png":    "/tmp/c.png",
		"file://server/share/c.png":     "",
		"https://example.com/c.png":     "",
		"file:///tmp/a%00b":             "",
		"file:relative.png":             "",
	} {
		if got := localArtPath(in); got != want {
			t.Errorf("localArtPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFetchArt(t *testing.T) {
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...)
	big := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, DefaultMaxArtBytes)...)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.png":
			w.Write(png)
		case "/big.png":
			w.Write(big)
		case "/text":
			w.Write([]byte("hello"))
		case "/redirect":
			http.Redirect(w, r, "file:///etc/passwd", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	if got := fetchArt(ctx, srv.URL+"/ok.png"); !bytes.Equal(got, png) {
		t.Errorf("ok.png: %d bytes", len(got))
	}
	for _, p := range []string{"/big.png", "/text", "/redirect", "/missing"} {
		if got := fetchArt(ctx, srv.URL+p); got != nil {
			t.Errorf("%s: %d bytes", p, len(got))
		}
	}
	if fetchArt(ctx, "ftp://example.com/x.png") != nil {
		t.Error("ftp accepted")
	}
}
