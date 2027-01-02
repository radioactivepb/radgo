package remote_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/dash"
	"git.radon.win/radon/radgo/radlib/media/mp4"
	"git.radon.win/radon/radgo/radlib/media/player"
	"git.radon.win/radon/radgo/radlib/media/player/remote"
	"git.radon.win/radon/radgo/radlib/video/decode"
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
			// Not one from before a seek back, which is there until the new one is.
			ok := f.Time >= at-40*time.Millisecond && f.Time <= at+500*time.Millisecond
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

// The quality of an MPEG-DASH stream changes while it plays.
func TestDASH(t *testing.T) {
	t.Run("VP9", func(t *testing.T) { dashSizes(t, "vp9", &decode.Options{OnlySoftware: true}) })
	t.Run("H.264", func(t *testing.T) {
		d, err := decode.Open(h264Track(t), nil)
		if err != nil {
			t.Skip(err)
		}
		t.Log(d.Info())
		d.Close()
		dashSizes(t, "number", nil)
	})
}

func dashSizes(t *testing.T, dir string, dec *decode.Options) {
	files := http.FileServer(http.Dir("../../dash/testdata/" + dir))
	url := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Token") != "secret" {
			t.Errorf("%s is asked for without the header", r.URL)
		}
		if r.URL.Path == "/film" { // without its usual name
			r.URL.Path = "/m.mpd"
		}
		files.ServeHTTP(longer{w}, r)
		if strings.HasSuffix(r.URL.Path, ".m4s") {
			// Enough to measure the speed with: a box that says nothing.
			w.Write(append([]byte("\x00\x00\x80\x00free"), make([]byte, 0x8000-8)...))
		}
	})
	for _, name := range []string{"/m.mpd", "/film"} {
		p, err := remote.Open(context.Background(), url+name, &remote.Options{
			Header: http.Header{"X-Token": {"secret"}},
			Player: &player.Options{Audio: player.Off, Decode: dec},
			DASH:   &dash.Options{StartSpeed: 50_000},
		})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if p.Duration() != 6*time.Second || !p.CanSeek() {
			t.Errorf("%s: %v long, seeks %v", name, p.Duration(), p.CanSeek())
		}
		// wait returns how wide the picture of a moment is.
		wait := func(at time.Duration, step bool) (w int) {
			t.Helper()
			for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
				if f := p.Frame(); f != nil {
					ok, w, shown := f.Time == at, f.Width, f.RenderWidth
					f.Release()
					if ok {
						if shown != 192 {
							t.Errorf("%s: a picture of %d pixels shown as %d", name, w, shown)
						}
						return w
					}
				}
				if step {
					p.Step()
				}
			}
			t.Fatalf("%s: no picture of %v: %v %+v", name, at, p.Err(), p.Stats())
			return 0
		}
		// The first segment is small, the next one isn't.
		for at := time.Duration(0); at < 2200*time.Millisecond; at += 40 * time.Millisecond {
			want := 96
			if at >= 2*time.Second {
				want = 192
			}
			if w := wait(at, at > 0); w != want {
				t.Errorf("%s: at %v a picture of %d pixels, want %d", name, at, w, want)
			}
		}
		for _, at := range []time.Duration{5 * time.Second, time.Second} {
			if err := p.Seek(at); err != nil {
				t.Fatal(err)
			}
			wait(at, false)
		}
		if err := p.Close(); err != nil {
			t.Error(err)
		}
	}
}

// Where nothing decodes the best picture, another codec is taken. Subtitles come
// by themselves.
func TestDASHCodec(t *testing.T) {
	const h264 = `<AdaptationSet mimeType="video/mp4" codecs="avc1.64000c"><SegmentTemplate duration="2" initialization="number/i1.mp4" media="number/1-00$Number$.m4s"/>
		<Representation id="h" bandwidth="1" width="1920" height="1080"/></AdaptationSet>`
	const vp9 = `<AdaptationSet mimeType="video/mp4" codecs="vp09.00.10.08"><SegmentTemplate duration="2" initialization="vp9/i1.mp4" media="vp9/1-$Number$.m4s"/>
		<Representation id="v" bandwidth="60000" width="192" height="128"/></AdaptationSet>`
	const text = `<AdaptationSet mimeType="text/vtt" lang="fr"><Representation id="f"><BaseURL>none.vtt</BaseURL></Representation></AdaptationSet>
		<AdaptationSet mimeType="text/vtt" lang="de"><Representation id="d"><BaseURL>de.vtt</BaseURL></Representation></AdaptationSet>`
	files := http.FileServer(http.Dir("../../dash/testdata"))
	url := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/m.mpd" {
			io.WriteString(w, `<MPD mediaPresentationDuration="PT6S"><Period>`+h264+vp9+text+`</Period></MPD>`)
			return
		}
		if r.URL.Path == "/de.vtt" {
			io.WriteString(w, "WEBVTT\n\n00:00.000 --> 00:05.000\nHallo\n")
			return
		}
		files.ServeHTTP(w, r)
	})
	p, err := remote.Open(context.Background(), url+"/m.mpd", &remote.Options{Player: &player.Options{}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	want := media.CodecVP9
	if d, err := decode.Open(h264Track(t), nil); err == nil {
		d.Close()
		want = media.CodecH264
	}
	if got := p.Tracks()[0].Codec; got != want {
		t.Errorf("it plays %s, want %s", got, want)
	}
	frame(t, p, 0)
	for end := time.Now().Add(10 * time.Second); len(p.Tracks()) < 2; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the subtitles didn't come")
		}
	}
	sub := p.Tracks()[1]
	if sub.Kind != media.KindSubtitle || sub.Language != "de" {
		t.Errorf("%+v", sub)
	}
	if err := p.SetTrack(media.KindSubtitle, sub.ID); err != nil {
		t.Fatal(err)
	}
	if c, _ := p.Cues(); len(c) != 1 || c[0].Text != "Hallo" {
		t.Errorf("cues %+v", c)
	}
}

// An advertisement in another codec plays in between, and a seek goes over it.
func TestDASHChange(t *testing.T) {
	if d, err := decode.Open(h264Track(t), nil); err != nil {
		t.Skip(err)
	} else {
		d.Close()
	}
	set := func(codecs, init, media string) string {
		return `<Period duration="PT6S"><AdaptationSet mimeType="video/mp4" codecs="` + codecs + `"><SegmentTemplate duration="2" initialization="` + init + `" media="` + media + `"/><Representation id="v" bandwidth="1" width="192" height="128"/></AdaptationSet></Period>`
	}
	vp9, h264 := set("vp09.00.10.08", "vp9/i1.mp4", "vp9/1-$Number$.m4s"), set("avc1.64000c", "number/i1.mp4", "number/1-00$Number$.m4s")
	files := http.FileServer(http.Dir("../../dash/testdata"))
	url := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/m.mpd" {
			io.WriteString(w, `<MPD type="static">`+vp9+h264+vp9+`</MPD>`)
			return
		}
		files.ServeHTTP(w, r)
	})
	p, err := remote.Open(context.Background(), url+"/m.mpd", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, at := range []time.Duration{5800 * time.Millisecond, 11800 * time.Millisecond, 8 * time.Second, time.Second} {
		p.Seek(at)
		frame(t, p, at)
		for i := 1; i <= 10; i++ { // over the change, for the first two
			now := at + time.Duration(i)*40*time.Millisecond
			for end := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
				p.Step()
				f := p.Frame()
				got := f.Time
				f.Release()
				if got == now {
					break
				}
				if got > now || time.Now().After(end) {
					t.Fatalf("a picture of %v, want %v: %v %+v", got, now, p.Err(), p.Stats())
				}
			}
		}
	}
}

// A live stream plays near its newest moment and goes back.
func TestDASHLive(t *testing.T) {
	files := http.FileServer(http.Dir("../../dash/testdata/vp9"))
	start := time.Now().Add(-6 * time.Second)
	url := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/m.mpd" {
			io.WriteString(w, `<MPD type="dynamic" availabilityStartTime="`+start.UTC().Format(time.RFC3339Nano)+`"><Period start="PT0S">
				<AdaptationSet mimeType="video/mp4" codecs="vp09.00.10.08"><SegmentTemplate duration="2" initialization="i1.mp4" media="1-$Number$.m4s"/><Representation id="v" bandwidth="1" width="192" height="128"/></AdaptationSet></Period></MPD>`)
			return
		}
		files.ServeHTTP(w, r)
	})
	p, err := remote.Open(context.Background(), url+"/m.mpd", &remote.Options{DASH: &dash.Options{LiveDelay: 1500 * time.Millisecond}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	from, to := p.Window()
	if from != 0 || to < 4*time.Second || to > 6*time.Second || p.Duration() != 0 || !p.CanSeek() || p.Position() != 4*time.Second {
		t.Errorf("from %v to %v, at %v", from, to, p.Position())
	}
	frame(t, p, 4*time.Second)
	p.Seek(3 * time.Second)
	frame(t, p, 3*time.Second)
	p.Seek(time.Second)
	frame(t, p, time.Second)
}

// A manifest can list any number of subtitles.
func TestDASHManySubtitles(t *testing.T) {
	var sets strings.Builder
	for i := range 100 {
		fmt.Fprintf(&sets, `<AdaptationSet mimeType="text/vtt" lang="de"><Representation id="t%d"><BaseURL>t%d.vtt</BaseURL></Representation></AdaptationSet>`, i, i)
	}
	files := http.FileServer(http.Dir("../../dash/testdata/vp9"))
	var asked atomic.Int32
	url := serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/m.mpd":
			b, _ := os.ReadFile("../../dash/testdata/vp9/m.mpd")
			io.WriteString(w, strings.Replace(string(b), "</Period>", sets.String()+"</Period>", 1))
		case strings.HasSuffix(r.URL.Path, ".vtt"):
			asked.Add(1)
			io.WriteString(w, "WEBVTT\n\n00:00.000 --> 00:05.000\nHallo\n")
		default:
			files.ServeHTTP(w, r)
		}
	})
	p, err := remote.Open(context.Background(), url+"/m.mpd", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for end := time.Now().Add(10 * time.Second); len(p.Tracks()) < 2+64 && time.Now().Before(end); time.Sleep(time.Millisecond) {
	}
	time.Sleep(50 * time.Millisecond)
	if n := asked.Load(); n != 64 {
		t.Errorf("%d subtitle files were asked for, want 64", n)
	}
}

// longer is an answer that goes on after a file server's.
type longer struct{ http.ResponseWriter }

func (l longer) WriteHeader(code int) {
	l.Header().Del("Content-Length")
	l.ResponseWriter.WriteHeader(code)
}

func h264Track(t *testing.T) media.Track {
	f, err := os.Open("../../dash/testdata/number/i1.mp4")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := mp4.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	return r.Tracks()[0]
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

// A live HTTP Live Streaming stream plays near its newest moment and goes back.
func TestHLSLive(t *testing.T) {
	files := http.FileServer(http.Dir("../../dash/testdata/vp9"))
	url := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/live.m3u8" {
			files.ServeHTTP(w, r)
			return
		}
		io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-MAP:URI=\"i1.mp4\"\n")
		for i := range 6 {
			if i == 3 {
				io.WriteString(w, "#EXT-X-DISCONTINUITY\n")
			}
			fmt.Fprintf(w, "#EXTINF:2,\n1-%d.m4s\n", i%3+1)
		}
	})
	p, err := remote.Open(context.Background(), url+"/live.m3u8", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	from, to := p.Window()
	if from != 2*time.Second || to != 6*time.Second || p.Duration() != 0 || !p.CanSeek() || p.Position() != 6*time.Second {
		t.Errorf("from %v to %v, %v long, at %v", from, to, p.Duration(), p.Position())
	}
	frame(t, p, 6*time.Second)
	p.Seek(3 * time.Second)
	frame(t, p, 3*time.Second)
	p.Seek(0) // what there is
	frame(t, p, 2*time.Second)
}
