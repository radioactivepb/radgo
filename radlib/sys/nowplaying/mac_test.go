package nowplaying

import (
	"bytes"
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// syscallMkfifo makes a named pipe with mkfifo(1), where there is one.
func syscallMkfifo(path string) error { return exec.Command("mkfifo", path).Run() }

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
		case "/named", "/named-hop":
			switch {
			case !strings.HasPrefix(r.UserAgent(), "Example/"):
				http.Error(w, "who are you?", http.StatusForbidden)
			case r.URL.Path == "/named-hop":
				http.Redirect(w, r, "/named", http.StatusFound)
			default:
				w.Write(png)
			}
		case "/hop":
			http.Redirect(w, r, "/ok.png", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	for _, p := range []string{"/ok.png", "/hop"} {
		if got := fetchArt(ctx, srv.URL+p, nil); !bytes.Equal(got, png) {
			t.Errorf("%s: %d bytes", p, len(got))
		}
	}
	for _, p := range []string{"/big.png", "/text", "/redirect", "/missing"} {
		if got := fetchArt(ctx, srv.URL+p, nil); got != nil {
			t.Errorf("%s: %d bytes", p, len(got))
		}
	}
	named := http.Header{"User-Agent": {"Example/1.0"}}
	for _, p := range []string{"/named", "/named-hop"} {
		if fetchArt(ctx, srv.URL+p, nil) != nil {
			t.Errorf("%s: a cover without the header", p)
		}
		if got := fetchArt(ctx, srv.URL+p, named); !bytes.Equal(got, png) {
			t.Errorf("%s with a User-Agent: %d bytes", p, len(got))
		}
	}
	if fetchArt(ctx, "ftp://example.com/x.png", nil) != nil {
		t.Error("ftp accepted")
	}
}

func TestReadArtFile(t *testing.T) {
	dir := t.TempDir()
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...)
	good := filepath.Join(dir, "c.png")
	os.WriteFile(good, png, 0o600)
	text := filepath.Join(dir, "t.txt")
	os.WriteFile(text, []byte("hello"), 0o600)
	if got := readArtFile(good); !bytes.Equal(got, png) {
		t.Errorf("good: %d bytes", len(got))
	}
	for _, p := range []string{text, dir, filepath.Join(dir, "missing")} {
		if readArtFile(p) != nil {
			t.Errorf("%s read", p)
		}
	}
	if runtime.GOOS != "windows" {
		fifo := filepath.Join(dir, "fifo")
		if err := syscallMkfifo(fifo); err == nil {
			start := time.Now()
			if readArtFile(fifo) != nil || time.Since(start) > time.Second {
				t.Error("a named pipe was opened")
			}
		}
	}
}
