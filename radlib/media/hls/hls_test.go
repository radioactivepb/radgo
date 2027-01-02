package hls_test

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/hls"
	"git.radon.win/radon/radgo/radlib/net/retry"
)

func serve(t testing.TB, h http.Handler) string {
	if h == nil {
		h = http.FileServer(http.Dir("testdata"))
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL
}

func open(t testing.TB, url string, opt *hls.Options) *hls.Reader {
	t.Helper()
	r, err := hls.Open(context.Background(), url, opt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

type stats struct {
	n           map[media.Kind]int
	first, last map[media.Kind]time.Duration
	data        map[media.Kind][]byte
}

// drain reads to the end, checking that each track's times go forward and
// that the tracks keep together.
func drain(t *testing.T, r *hls.Reader) stats {
	t.Helper()
	s := stats{map[media.Kind]int{}, map[media.Kind]time.Duration{}, map[media.Kind]time.Duration{}, map[media.Kind][]byte{}}
	var latest time.Duration
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			return s
		}
		if err != nil {
			t.Fatal(err)
		}
		tr := r.Tracks()[p.Track-1]
		at := media.ToDuration(p.DTS, tr.Timescale)
		if s.n[tr.Kind] == 0 {
			s.first[tr.Kind] = at
		} else if at <= s.last[tr.Kind] {
			t.Fatalf("%v: %v after %v", tr.Kind, at, s.last[tr.Kind])
		} else if at-s.last[tr.Kind] > 200*time.Millisecond {
			t.Errorf("%v: a gap from %v to %v", tr.Kind, s.last[tr.Kind], at)
		}
		if at < latest-2*time.Second {
			t.Errorf("%v at %v comes after %v", tr.Kind, at, latest)
		}
		latest = max(latest, at)
		if p.Pos != -1 {
			t.Errorf("Pos %d", p.Pos)
		}
		s.n[tr.Kind]++
		s.last[tr.Kind] = at
		s.data[tr.Kind] = append(s.data[tr.Kind], p.Data...)
	}
}

func check(t *testing.T, s stats) {
	t.Helper()
	if s.n[media.KindVideo] != 150 || s.n[media.KindAudio] != 131 {
		t.Errorf("%d pictures and %d sounds, want 150 and 131", s.n[media.KindVideo], s.n[media.KindAudio])
	}
	for k, at := range s.first {
		if at < -200*time.Millisecond || at > 200*time.Millisecond {
			t.Errorf("%v begins at %v", k, at)
		}
		if end := s.last[k]; end < 5700*time.Millisecond || end > 6200*time.Millisecond {
			t.Errorf("%v ends at %v", k, end)
		}
	}
}

func seek(t *testing.T, r *hls.Reader, at, want time.Duration) {
	t.Helper()
	if err := r.Seek(0, at); err != nil {
		t.Fatal(err)
	}
	for {
		p, err := r.ReadPacket()
		if err != nil {
			t.Fatalf("Seek(%v): %v", at, err)
		}
		tr := r.Tracks()[p.Track-1]
		if tr.Kind != media.KindVideo {
			continue
		}
		got := media.ToDuration(p.PTS, tr.Timescale)
		if !p.Key || got < want-200*time.Millisecond || got > want+200*time.Millisecond {
			t.Errorf("Seek(%v): picture at %v, key %v; want %v", at, got, p.Key, want)
		}
		return
	}
}

func TestSegments(t *testing.T) {
	base := serve(t, nil)
	for _, dir := range []string{"ts", "fmp4", "aes"} {
		t.Run(dir, func(t *testing.T) {
			r := open(t, base+"/"+dir+"/index.m3u8", nil)
			if r.Live() || r.Duration() != 6*time.Second || r.Chosen() != -1 {
				t.Errorf("Live %v, Duration %v, Chosen %d", r.Live(), r.Duration(), r.Chosen())
			}
			tracks := r.Tracks()
			if len(tracks) != 2 || tracks[0].ID != 1 || tracks[1].ID != 2 {
				t.Fatalf("%+v", tracks)
			}
			for _, tr := range tracks {
				if len(tr.CodecPrivate) == 0 || tr.Codec != media.CodecH264 && tr.Codec != media.CodecAAC {
					t.Errorf("%s with %d bytes of setup", tr.Codec, len(tr.CodecPrivate))
				}
			}
			all := drain(t, r)
			check(t, all)
			if len(r.Tracks()) != 2 {
				t.Errorf("%d tracks at the end", len(r.Tracks()))
			}
			seek(t, r, 4500*time.Millisecond, 4*time.Second)
			seek(t, r, 2*time.Second, 2*time.Second)
			seek(t, r, 0, 0)
			seek(t, r, time.Hour, 4*time.Second)
			seek(t, r, -time.Hour, 0)
			// After the seeks the whole stream reads as before.
			if err := r.Seek(0, 0); err != nil {
				t.Fatal(err)
			}
			again := drain(t, r)
			check(t, again)
			for k := range all.data {
				if !bytes.Equal(all.data[k], again.data[k]) {
					t.Errorf("%v differs after seeking", k)
				}
			}
		})
	}
}

func TestMaster(t *testing.T) {
	base := serve(t, nil)
	url := base + "/split/master.m3u8"
	r := open(t, url, &hls.Options{MaxHeight: 100})
	if r.Chosen() != 0 || len(r.Variants()) != 2 || len(r.Renditions()) != 3 {
		t.Fatalf("variant %d of %d, %d renditions", r.Chosen(), len(r.Variants()), len(r.Renditions()))
	}
	if v := r.Variants()[0]; v.Width != 96 || v.Height != 64 || v.Bandwidth != 90000 || v.Codecs != "avc1.64000a,mp4a.40.2" {
		t.Errorf("%+v", v)
	}
	tr := r.Tracks()
	if len(tr) != 2 || tr[0].Kind != media.KindVideo || tr[1].Kind != media.KindAudio || tr[1].Language != "en" || tr[1].Name != "English" {
		t.Fatalf("%+v", tr)
	}
	english := drain(t, r)
	check(t, english)
	seek(t, r, 3*time.Second, 2*time.Second)

	subs, err := r.Subtitles(context.Background(), 2)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range subs.Cues {
		got = append(got, fmt.Sprintf("%s %v", c.Text, c.Start.Round(100*time.Millisecond)))
	}
	if strings.Join(got, ", ") != "One 1s, Two 2.5s, Three 4s" {
		t.Errorf("cues %q", got)
	}
	if _, err := r.Subtitles(context.Background(), 0); !errors.Is(err, hls.ErrUnsupported) {
		t.Errorf("Subtitles of sound: %v", err)
	}

	french := open(t, url, &hls.Options{MaxBandwidth: 100000, Language: "FR"})
	if tr := french.Tracks(); tr[1].Language != "fr" || tr[1].Name != "Français" {
		t.Fatalf("%+v", tr)
	}
	s := drain(t, french)
	check(t, s)
	if bytes.Equal(s.data[media.KindAudio], english.data[media.KindAudio]) {
		t.Error("the same sound in both languages")
	}

	// The biggest variant is missing from the server.
	_, err = hls.Open(context.Background(), url, nil)
	var status *hls.StatusError
	if !errors.As(err, &status) || status.StatusCode != 404 {
		t.Errorf("missing variant: %v", err)
	}
	if _, err := hls.Open(context.Background(), url, &hls.Options{Choose: func([]hls.Variant) int { return 7 }}); !errors.Is(err, hls.ErrUnsupported) {
		t.Errorf("no such variant: %v", err)
	}
}

// A key tag without an IV means the segment's number.
func TestSequenceIV(t *testing.T) {
	key := []byte("another-test-key")
	var list strings.Builder
	list.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:7\n#EXT-X-KEY:METHOD=AES-128,URI=\"k\"\n")
	files := map[string][]byte{"/k": key}
	for i := range 3 {
		data, err := os.ReadFile(fmt.Sprintf("testdata/ts/%d.ts", i))
		if err != nil {
			t.Fatal(err)
		}
		pad := 16 - len(data)%16
		data = append(data, bytes.Repeat([]byte{byte(pad)}, pad)...)
		iv := make([]byte, 16)
		binary.BigEndian.PutUint64(iv[8:], uint64(7+i))
		block, _ := aes.NewCipher(key)
		cipher.NewCBCEncrypter(block, iv).CryptBlocks(data, data)
		files[fmt.Sprintf("/%d.ts", i)] = data
		fmt.Fprintf(&list, "#EXTINF:2,\n%d.ts\n", i)
	}
	list.WriteString("#EXT-X-ENDLIST\n")
	files["/index.m3u8"] = []byte(list.String())
	base := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "f", time.Time{}, bytes.NewReader(files[r.URL.Path]))
	}))
	check(t, drain(t, open(t, base+"/index.m3u8", nil)))
}

// Segments can be parts of one file.
func TestByteRanges(t *testing.T) {
	var all []byte
	var list strings.Builder
	list.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:2\n")
	for i := range 3 {
		data, err := os.ReadFile(fmt.Sprintf("testdata/ts/%d.ts", i))
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&list, "#EXTINF:2,\n#EXT-X-BYTERANGE:%d", len(data))
		if i == 0 {
			list.WriteString("@0")
		}
		list.WriteString("\nall.ts\n")
		all = append(all, data...)
	}
	list.WriteString("#EXT-X-ENDLIST\n")
	for _, ranges := range []bool{true, false} {
		base := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path != "/all.ts":
				io.WriteString(w, list.String())
			case ranges:
				http.ServeContent(w, r, "f", time.Time{}, bytes.NewReader(all))
			default:
				w.Write(all) // a server that knows no ranges
			}
		}))
		check(t, drain(t, open(t, base+"/index.m3u8", nil)))
	}
}

// A live stream is followed until it ends.
func TestLive(t *testing.T) {
	var asked atomic.Int32
	var mu sync.Mutex
	end := 2
	base := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/live.m3u8" {
			http.FileServer(http.Dir("testdata/ts")).ServeHTTP(w, r)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if asked.Add(1) > 2 {
			end = 3
		}
		// The window holds two segments and slides.
		first := end - 2
		fmt.Fprintf(w, "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:%d\n", first)
		for i := first; i < end; i++ {
			fmt.Fprintf(w, "#EXTINF:2,\n%d.ts\n", i)
		}
		if end == 3 {
			io.WriteString(w, "#EXT-X-ENDLIST\n")
		}
	}))
	r := open(t, base+"/live.m3u8", nil)
	if !r.Live() || r.Duration() != 0 {
		t.Errorf("Live %v, Duration %v", r.Live(), r.Duration())
	}
	s := drain(t, r)
	if s.n[media.KindVideo] != 150 || s.first[media.KindVideo] > 200*time.Millisecond {
		t.Errorf("%d pictures from %v", s.n[media.KindVideo], s.first[media.KindVideo])
	}
}

// Close ends a wait for a live stream that does not grow.
func TestCloseWhileWaiting(t *testing.T) {
	base := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/live.m3u8" {
			http.FileServer(http.Dir("testdata/ts")).ServeHTTP(w, r)
			return
		}
		io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\n0.ts\n")
	}))
	r := open(t, base+"/live.m3u8", nil)
	time.AfterFunc(200*time.Millisecond, func() { r.Close() })
	for {
		_, err := r.ReadPacket()
		if err == nil {
			continue
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		break
	}
	if _, err := r.ReadPacket(); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

func TestOpenErrors(t *testing.T) {
	lists := map[string]string{
		"/drm":    "#EXTM3U\n#EXT-X-KEY:METHOD=SAMPLE-AES,URI=\"skd://x\",KEYFORMAT=\"com.apple.streamingkeydelivery\"\n#EXTINF:2,\nts/0.ts\n#EXT-X-ENDLIST\n",
		"/file":   "#EXTM3U\n#EXTINF:2,\nfile:///etc/passwd\n#EXT-X-ENDLIST\n",
		"/html":   "<html></html>",
		"/empty":  "#EXTM3U\n",
		"/junk":   "#EXTM3U\n#EXTINF:2,\njunk\n#EXT-X-ENDLIST\n",
		"/silent": "",
	}
	stop := make(chan struct{})
	base := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/silent":
			select {
			case <-stop:
			case <-r.Context().Done():
			}
		case r.URL.Path == "/junk" || lists[r.URL.Path] != "":
			io.WriteString(w, lists[r.URL.Path])
		default:
			io.WriteString(w, "not a video")
		}
	}))
	t.Cleanup(func() { close(stop) })
	once := &hls.Options{Retry: &retry.Options{MaxAttempts: 1}}
	for path, want := range map[string]error{
		"/drm": hls.ErrProtected, "/file": hls.ErrFormat, "/html": hls.ErrFormat,
		"/empty": hls.ErrFormat, "/junk": hls.ErrUnsupported,
	} {
		if _, err := hls.Open(context.Background(), base+path, once); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", path, err, want)
		}
	}
	if _, err := hls.Open(context.Background(), "file:///etc/passwd", nil); !errors.Is(err, hls.ErrFormat) {
		t.Errorf("a file: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := hls.Open(ctx, base+"/silent", once); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("silent server: %v", err)
	}
	if _, err := hls.Open(context.Background(), base+"/silent", &hls.Options{IdleTimeout: 100 * time.Millisecond, Retry: once.Retry}); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("silent server: %v", err)
	}
}

// After a discontinuity the times go on from where the playlist is, whatever
// the segments' own clocks say.
func TestDiscontinuity(t *testing.T) {
	for _, dir := range []string{"ts", "fmp4"} {
		t.Run(dir, func(t *testing.T) {
			list := "#EXTM3U\n#EXT-X-TARGETDURATION:2\n"
			if dir == "fmp4" {
				list += "#EXT-X-MAP:URI=\"init.mp4\"\n"
			}
			ext := map[string]string{"ts": "ts", "fmp4": "m4s"}[dir]
			for n := range 2 {
				if n > 0 {
					list += "#EXT-X-DISCONTINUITY\n"
				}
				for i := range 3 {
					list += fmt.Sprintf("#EXTINF:2,\n%d.%s\n", i, ext)
				}
			}
			list += "#EXT-X-ENDLIST\n"
			base := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/twice.m3u8" {
					io.WriteString(w, list)
					return
				}
				http.FileServer(http.Dir("testdata/"+dir)).ServeHTTP(w, r)
			}))
			r := open(t, base+"/twice.m3u8", nil)
			s := drain(t, r)
			if s.n[media.KindVideo] != 300 || s.n[media.KindAudio] != 262 || len(r.Tracks()) != 2 {
				t.Errorf("%d pictures, %d sounds, %d tracks", s.n[media.KindVideo], s.n[media.KindAudio], len(r.Tracks()))
			}
			for k, end := range s.last {
				if end < 11700*time.Millisecond || end > 12200*time.Millisecond {
					t.Errorf("%v ends at %v", k, end)
				}
			}
			seek(t, r, 9*time.Second, 8*time.Second)
			seek(t, r, 3*time.Second, 2*time.Second)
		})
	}
}

// The header of fragmented MP4 is the same for all segments, so it is
// fetched once.
func TestHeaderFetchedOnce(t *testing.T) {
	var n atomic.Int32
	files := http.FileServer(http.Dir("testdata"))
	r := open(t, serve(t, http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if strings.HasSuffix(q.URL.Path, "init.mp4") {
			n.Add(1)
		}
		files.ServeHTTP(w, q)
	}))+"/fmp4/index.m3u8", nil)
	check(t, drain(t, r))
	if n.Load() != 1 {
		t.Errorf("the header was fetched %d times", n.Load())
	}
}

// A short playlist can name a great many segments with nothing in them, and
// each would be a request.
func TestManySubtitleSegments(t *testing.T) {
	var asked atomic.Int32
	files := http.FileServer(http.Dir("testdata"))
	r := open(t, serve(t, http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		switch q.URL.Path {
		case "/split/subs.m3u8":
			io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:2\n"+strings.Repeat("#EXTINF:2,\na\n", 50001)+"#EXT-X-ENDLIST\n")
		case "/split/a":
			asked.Add(1)
			io.WriteString(w, "WEBVTT\n")
		default:
			files.ServeHTTP(w, q)
		}
	}))+"/split/master.m3u8", &hls.Options{MaxHeight: 100})
	if _, err := r.Subtitles(t.Context(), 2); !errors.Is(err, hls.ErrTooLarge) || asked.Load() != 0 {
		t.Errorf("%v after %d segments", err, asked.Load())
	}
}

// A live stream of two-second segments, ts/0 to 2 again and again. It lists
// those from its number first up to, but not including, end.
func sliding(t *testing.T, first, end *atomic.Int32) string {
	return serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/live.m3u8" {
			http.FileServer(http.Dir("testdata/ts")).ServeHTTP(w, r)
			return
		}
		from := int(first.Load())
		fmt.Fprintf(w, "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:%d\n#EXT-X-DISCONTINUITY-SEQUENCE:%d\n", from, from/3)
		for i := from; i < int(end.Load()); i++ {
			if i%3 == 0 && i > from {
				io.WriteString(w, "#EXT-X-DISCONTINUITY\n")
			}
			fmt.Fprintf(w, "#EXTINF:2,\n%d.ts\n", i%3)
		}
	}))
}

// A live stream goes back as far as its playlist reaches.
func TestLiveSeek(t *testing.T) {
	var first, end atomic.Int32
	end.Store(6)
	r := open(t, sliding(t, &first, &end)+"/live.m3u8", nil)
	const s = time.Second
	if from, to := r.Window(); r.Begin() != 6*s || from != 2*s || to != 6*s {
		t.Fatalf("begins at %v, window %v to %v", r.Begin(), from, to)
	}
	p, err := r.ReadPacket()
	if err != nil {
		t.Fatal(err)
	}
	if at := media.ToDuration(p.PTS, r.Tracks()[p.Track-1].Timescale); at < 5800*time.Millisecond || at > 6200*time.Millisecond {
		t.Errorf("the first packet is at %v", at)
	}
	seek(t, r, 4*s, 4*s)
	seek(t, r, 0, 2*s) // the oldest may be gone
	seek(t, r, time.Hour, 6*s)
	// The server goes on; a Seek after a while sees where it is now.
	first.Store(3)
	end.Store(9)
	time.Sleep(1100 * time.Millisecond)
	seek(t, r, 0, 8*s)
	if from, to := r.Window(); from != 8*s || to != 12*s {
		t.Errorf("window %v to %v", from, to)
	}
	// So long that nothing is left of what was listed.
	first.Store(30)
	end.Store(36)
	time.Sleep(1100 * time.Millisecond)
	seek(t, r, 0, 62*s)
	if from, to := r.Window(); from != 62*s || to != 66*s {
		t.Errorf("window %v to %v", from, to)
	}
}

// Interrupt ends a wait for the server, and nothing is lost by it.
func TestInterrupt(t *testing.T) {
	var grown atomic.Bool
	held := make(chan struct{})
	base := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/live.m3u8" && !grown.Load():
			io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\n0.ts\n")
			return
		case r.URL.Path == "/live.m3u8":
			io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\n0.ts\n#EXTINF:2,\n1.ts\n#EXTINF:2,\n2.ts\n#EXT-X-ENDLIST\n")
			return
		case r.URL.Path == "/1.ts":
			select {
			case <-held:
			case <-r.Context().Done():
				return
			}
		}
		http.FileServer(http.Dir("testdata/ts")).ServeHTTP(w, r)
	}))
	r := open(t, base+"/live.m3u8", nil)
	var pictures, interrupted int
	interrupt := time.AfterFunc(200*time.Millisecond, r.Interrupt)
	defer interrupt.Stop()
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			break
		}
		if errors.Is(err, media.ErrInterrupted) {
			switch interrupted++; interrupted {
			case 1: // waiting for the playlist to grow
				grown.Store(true)
				interrupt.Reset(2 * time.Second)
			case 2: // waiting for a segment
				close(held)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if r.Tracks()[p.Track-1].Kind == media.KindVideo {
			pictures++
		}
	}
	if interrupted != 2 || pictures != 150 {
		t.Errorf("%d interrupts, %d pictures", interrupted, pictures)
	}
}
