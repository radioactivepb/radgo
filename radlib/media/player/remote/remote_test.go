package remote_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/player"
	"git.radon.win/radon/radgo/radlib/media/player/remote"
)

const clip = "../testdata/clip.mkv" // 3 s

func serve(t *testing.T, h http.HandlerFunc) string {
	srv := httptest.NewServer(h)
	t.Cleanup(srv.CloseClientConnections)
	t.Cleanup(srv.Close)
	return srv.URL
}

type closer struct{ n atomic.Int32 }

func (c *closer) Close() error { c.n.Add(1); return nil }

// frame waits for a picture at or after a time.
func frame(t *testing.T, p *player.Player, at time.Duration) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if f := p.Frame(); f != nil {
			ok := f.Time >= at-40*time.Millisecond
			f.Release()
			if ok {
				return
			}
		}
	}
	t.Errorf("no picture of %v: %v %+v", at, p.Err(), p.Stats())
}

func TestFile(t *testing.T) {
	var token atomic.Value
	url := serve(t, func(w http.ResponseWriter, r *http.Request) {
		token.Store(r.Header.Get("X-Token"))
		http.ServeFile(w, r, clip)
	})
	own := &closer{}
	p, err := remote.Open(context.Background(), url+"/film", &remote.Options{
		Header: http.Header{"X-Token": {"secret"}},
		Player: &player.Options{Audio: player.Off, Closer: own},
	})
	if err != nil {
		t.Fatal(err)
	}
	if token.Load() != "secret" {
		t.Error("the header isn't sent")
	}
	if !p.CanSeek() {
		t.Error("it can't seek")
	}
	frame(t, p, 0)
	p.Seek(2 * time.Second)
	frame(t, p, 2*time.Second)
	if err := p.Close(); err != nil || own.n.Load() != 1 {
		t.Errorf("Close: %v, the program's closer ran %d times", err, own.n.Load())
	}
}

// A server that knows no ranges.
func TestOnce(t *testing.T) {
	data, err := os.ReadFile(clip)
	if err != nil {
		t.Fatal(err)
	}
	// More than the first block, which would do as a whole otherwise.
	data = append(data, "\xec\x48\x00\x00"...) // a Void element of 2 MiB
	data[len(data)-3] = 0x20
	data = append(data, make([]byte, 2<<20)...)
	url := serve(t, func(w http.ResponseWriter, r *http.Request) { w.Write(data) })
	p, err := remote.Open(context.Background(), url, &remote.Options{Player: &player.Options{Audio: player.Off}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.CanSeek() {
		t.Error("it can seek")
	}
	frame(t, p, 0)
}

func TestStream(t *testing.T) {
	files := http.FileServer(http.Dir("../../hls/testdata"))
	url := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fmp4/live" { // a playlist without its usual name
			r.URL.Path = "/fmp4/index.m3u8"
		}
		files.ServeHTTP(w, r)
	})
	for _, name := range []string{"/ts/index.m3u8", "/fmp4/index.m3u8", "/fmp4/live"} {
		p, err := remote.Open(context.Background(), url+name, nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if p.Track(media.KindAudio) == player.Off || p.Duration() < time.Second || !p.CanSeek() {
			t.Errorf("%s: tracks %v, %v long, seeks %v", name, p.Tracks(), p.Duration(), p.CanSeek())
		}
		for end := time.Now().Add(5 * time.Second); p.Buffered() < time.Second && time.Now().Before(end); {
			time.Sleep(time.Millisecond)
		}
		if p.Buffered() < time.Second {
			t.Errorf("%s: read up to %v", name, p.Buffered())
		}
		if err := p.Close(); err != nil {
			t.Error(err)
		}
	}
}

func TestErrors(t *testing.T) {
	for _, bad := range []string{"film.mkv", "file:///etc/passwd", "ftp://example.org/a", "http://", "://"} {
		if _, err := remote.Open(context.Background(), bad, nil); !errors.Is(err, remote.ErrScheme) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	own := &closer{}
	o := &remote.Options{Player: &player.Options{Closer: own}}
	if _, err := remote.Open(context.Background(), serve(t, http.NotFound), o); err == nil {
		t.Error("a file that isn't there opens")
	}
	text := serve(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "<html>no film</html>") })
	if _, err := remote.Open(context.Background(), text, o); !errors.Is(err, player.ErrUnsupported) {
		t.Errorf("a page: %v", err)
	}
	if own.n.Load() != 0 {
		t.Error("the program's closer ran although nothing opened")
	}
}

// Neither an opening nor a player hangs on a server that says nothing more.
func TestSilence(t *testing.T) {
	data, err := os.ReadFile(clip)
	if err != nil {
		t.Fatal(err)
	}
	for _, after := range []int{0, len(data) / 2} {
		url := serve(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "3000000")
			w.Write(data[:after])
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		})
		limit := 300 * time.Millisecond
		if after > 0 {
			limit = 20 * time.Second // a Mac takes seconds for its first decoder
		}
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		start := time.Now()
		p, err := remote.Open(ctx, url, &remote.Options{Player: &player.Options{Audio: player.Off}})
		cancel()
		if after == 0 {
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("silent from the start: %v", err)
			}
		} else if err != nil {
			t.Errorf("silent after half of it: %v", err)
		} else {
			frame(t, p, 0)
			p.Close()
		}
		if d := time.Since(start); d > limit+5*time.Second {
			t.Errorf("silent after %d bytes: it took %v", after, d)
		}
	}
}
