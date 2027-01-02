//go:build go1.25

package dash

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/net/retry"
)

// wire is a connection to a handler, without a network, whose speed a test
// sets: it works in the bubbles of testing/synctest.
type wire struct {
	h     http.Handler
	speed func() float64 // bits per second; nil: no limit
	mu    sync.Mutex
	free  time.Time // when what was sent is through
}

func (w *wire) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, req)
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	resp := rec.Result()
	resp.Request = req
	if w.speed != nil {
		resp.Body = &slow{resp.Body, w, req.Context()}
	}
	return resp, nil
}

type slow struct {
	io.ReadCloser
	w   *wire
	ctx context.Context
}

func (s *slow) Read(p []byte) (int, error) {
	n, err := s.ReadCloser.Read(p[:min(len(p), 2000)])
	s.w.mu.Lock()
	if now := time.Now(); s.w.free.Before(now) {
		s.w.free = now
	}
	s.w.free = s.w.free.Add(time.Duration(float64(n) * 8 / s.w.speed() * float64(time.Second)))
	wait := time.Until(s.w.free)
	s.w.mu.Unlock()
	select {
	case <-time.After(wait):
	case <-s.ctx.Done():
		return 0, s.ctx.Err()
	}
	return n, err
}

// files serves testdata, and what is in the map.
func files(more map[string]string) http.Handler {
	dir := http.FileServer(http.Dir("testdata"))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s, ok := more[r.URL.Path]; ok {
			io.WriteString(w, s)
			return
		}
		dir.ServeHTTP(w, r)
	})
}

const host = "http://example.org"

func open(t testing.TB, h http.Handler, name string, opt Options) *Reader {
	t.Helper()
	r, err := tryOpen(h, name, opt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func tryOpen(h http.Handler, name string, opt Options) (*Reader, error) {
	w, ok := h.(*wire)
	if !ok {
		w = &wire{h: h}
	}
	opt.Client = &http.Client{Transport: w}
	if opt.Retry == nil {
		opt.Retry = &retry.Options{MaxAttempts: 1}
	}
	return Open(context.Background(), host+name, &opt)
}

func (w *wire) ServeHTTP(http.ResponseWriter, *http.Request) {}

type stats struct {
	n           map[media.Kind]int
	first, last map[media.Kind]time.Duration
	hidden      int
	path        []string // of the picture's representations
}

// read reads up to the time stop, checking that each track's times go forward
// and that the tracks keep together.
func read(t *testing.T, r *Reader, stop time.Duration) stats {
	t.Helper()
	s := stats{n: map[media.Kind]int{}, first: map[media.Kind]time.Duration{}, last: map[media.Kind]time.Duration{}}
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
		if p.Discard {
			s.hidden++
			continue
		}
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
		if tr.Kind == media.KindVideo {
			if v := r.Playing()[0].ID; len(s.path) == 0 || s.path[len(s.path)-1] != v {
				if s.path = append(s.path, v); !p.Key && len(s.path) > 1 {
					t.Errorf("another representation at %v, without a key frame", at)
				}
			}
			if at >= stop {
				return s
			}
		}
	}
}

// indexOf finds a sidx box in a file of testdata, or a WebM file's Cues, and
// returns the range of its bytes and where the file's start ends.
func indexOf(t testing.TB, name string) (span string, start int) {
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if path.Ext(name) == ".mp4" {
		i := bytes.Index(data, []byte("sidx")) - 4
		return fmt.Sprintf("%d-%d", i, i+int(binary.BigEndian.Uint32(data[i:]))-1), i
	}
	r := matroska.NewElementReader(bytes.NewReader(data))
	for {
		e, err := r.Next()
		if err != nil {
			t.Fatal(err)
		}
		switch e.ID {
		case idSegment:
			continue
		case 0x1F43B675: // the first cluster
			if start == 0 {
				start = int(e.Offset)
			}
		case idCues:
			if span = fmt.Sprintf("%d-%d", e.Offset, e.End()-1); start == 0 {
				start = int(e.Offset)
			}
			return span, start
		}
		r.Skip(e.Size)
	}
}

// onDemand is a manifest for files that have an index.
func onDemand(t testing.TB, dir, ext string, index bool) string {
	var b strings.Builder
	b.WriteString(`<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT6S"><BaseURL>` + dir + `/</BaseURL><Period>`)
	rep := func(id int, more, codec string) {
		name := fmt.Sprintf("m-stream%d.mp4", id)
		if ext == "webm" {
			name = fmt.Sprintf("%d.webm", id)
		}
		fmt.Fprintf(&b, `<Representation id="%d" %s codecs="%s"><BaseURL>%s</BaseURL>`, id, more, codec, name)
		if index {
			span, start := indexOf(t, dir+"/"+name)
			fmt.Fprintf(&b, `<SegmentBase indexRange="%s"><Initialization range="0-%d"/></SegmentBase>`, span, start-1)
		}
		b.WriteString(`</Representation>`)
	}
	v, a := "avc1.64000a", "mp4a.40.2"
	if ext == "webm" {
		v, a = "vp9", "opus"
	}
	b.WriteString(`<AdaptationSet mimeType="video/` + ext + `">`)
	rep(0, `bandwidth="20000" width="96" height="64"`, v)
	rep(1, `bandwidth="60000" width="192" height="128"`, v)
	b.WriteString(`</AdaptationSet><AdaptationSet mimeType="audio/` + ext + `" lang="en">`)
	rep(2, `bandwidth="16000"`, a)
	b.WriteString(`</AdaptationSet></Period></MPD>`)
	return b.String()
}

func TestSegments(t *testing.T) {
	h := files(map[string]string{
		"/sidx.mpd":  onDemand(t, "file", "mp4", true),
		"/bare.mpd":  onDemand(t, "file", "mp4", false),
		"/cues.mpd":  onDemand(t, "webm", "webm", true),
		"/whole.mpd": onDemand(t, "webm", "webm", false),
	})
	for name, sound := range map[string]int{
		"/time/m.mpd": 142, "/number/m.mpd": 142, "/file/m.mpd": 142, "/sidx.mpd": 142, "/bare.mpd": 142, "/cues.mpd": 301, "/whole.mpd": 301,
	} {
		t.Run(name, func(t *testing.T) {
			r := open(t, h, name, Options{Fixed: true})
			if r.Live() || r.Duration() != 6*time.Second {
				t.Errorf("Live %v, Duration %v", r.Live(), r.Duration())
			}
			tr := r.Tracks()
			if len(tr) != 2 || tr[0].ID != 1 || tr[1].ID != 2 || tr[0].Width != 192 || tr[0].DisplayWidth != 0 && tr[0].DisplayWidth != 192 {
				t.Fatalf("%+v", tr)
			}
			s := read(t, r, endless)
			if s.n[media.KindVideo] != 150 || s.n[media.KindAudio] < sound-2 || s.n[media.KindAudio] > sound+1 || s.hidden > 0 {
				t.Errorf("%v packets, %d hidden; want 150 and about %d", s.n, s.hidden, sound)
			}
			if fmt.Sprint(s.path) != "[1]" {
				t.Errorf("representations %v", s.path)
			}
			for _, at := range []time.Duration{0, 1900 * time.Millisecond, 2 * time.Second, 5 * time.Second, time.Minute, 3 * time.Second} {
				if err := r.Seek(0, at); err != nil {
					t.Fatal(err)
				}
				want := min(at, 5*time.Second).Truncate(2 * time.Second)
				seen := map[media.Kind]bool{}
				for len(seen) < 2 {
					p, err := r.ReadPacket()
					if err != nil {
						t.Fatalf("Seek(%v): %v", at, err)
					}
					tr := r.Tracks()[p.Track-1]
					if seen[tr.Kind] {
						continue
					}
					seen[tr.Kind] = true
					got := media.ToDuration(p.PTS, tr.Timescale)
					if got < want-300*time.Millisecond || got > want+100*time.Millisecond || tr.Kind == media.KindVideo && !p.Key {
						t.Errorf("Seek(%v): %v at %v, key %v; want %v", at, tr.Kind, got, p.Key, want)
					}
				}
			}
		})
	}
}

// film is a stream as long as a test wants, made of the 6 s in testdata/number
// over and over.
type film struct {
	manifest func() string
	// pad is how large a second of each representation is, in bytes: what is
	// missing is filled up.
	pad  map[string]int
	gone func(id string, n int) bool
}

var film2s = map[string]int64{"0": 12800, "1": 12800, "2": 24000}

func (f *film) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := path.Base(r.URL.Path)
	if name == "m.mpd" {
		io.WriteString(w, f.manifest())
		return
	}
	if id, ok := strings.CutPrefix(name, "i"); ok {
		http.ServeFile(w, r, "testdata/number/i"+id)
		return
	}
	// ID-number.m4s, of which number 0 begins at 0.
	id, rest, _ := strings.Cut(name, "-")
	n, err := strconv.Atoi(strings.TrimSuffix(rest, ".m4s"))
	if err != nil || n < 0 || f.gone != nil && f.gone(id, n) {
		http.NotFound(w, r)
		return
	}
	data, err := os.ReadFile(fmt.Sprintf("testdata/number/%s-%03d.m4s", id, n%3+1))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	i := bytes.Index(data, []byte("tfdt")) + 8
	binary.BigEndian.PutUint64(data[i:], binary.BigEndian.Uint64(data[i:])+uint64(int64(n/3)*6*film2s[id]))
	if want := 2*f.pad[id] - len(data); want >= 8 {
		free := make([]byte, want)
		binary.BigEndian.PutUint32(free, uint32(want))
		copy(free[4:], "free")
		data = append(data, free...)
	}
	w.Write(data)
}

const filmSets = `
<AdaptationSet contentType="video" mimeType="video/mp4"><SegmentTemplate timescale="1000" duration="2000" startNumber="0" initialization="i$RepresentationID$.mp4" media="$RepresentationID$-$Number$.m4s"/>
<Representation id="0" codecs="avc1.64000a" bandwidth="800000" width="96" height="64"/>
<Representation id="1" codecs="avc1.64000c" bandwidth="4000000" width="192" height="128"/></AdaptationSet>
<AdaptationSet contentType="audio" mimeType="audio/mp4"><SegmentTemplate timescale="1000" duration="2000" startNumber="0" initialization="i$RepresentationID$.mp4" media="$RepresentationID$-$Number$.m4s"/>
<Representation id="2" codecs="mp4a.40.2" bandwidth="64000"/></AdaptationSet>`

var filmPad = map[string]int{"0": 100_000, "1": 500_000, "2": 8_000}

func static(length string) func() string {
	return func() string {
		return `<MPD type="static" mediaPresentationDuration="` + length + `"><Period>` + filmSets + `</Period></MPD>`
	}
}

// The quality follows the connection's speed.
func TestSpeed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var rate atomic.Int64
		rate.Store(20e6)
		w := &wire{h: &film{manifest: static("PT60S"), pad: filmPad}, speed: func() float64 { return float64(rate.Load()) }}
		r := open(t, w, "/m.mpd", Options{})
		tr := r.Tracks()[0]
		if tr.Width != 96 || tr.DisplayWidth != 192 || tr.DisplayHeight != 128 {
			t.Errorf("the track is %d x %d, shown as %d x %d", tr.Width, tr.Height, tr.DisplayWidth, tr.DisplayHeight)
		}
		s := read(t, r, 20*time.Second)
		if fmt.Sprint(s.path) != "[0 1]" {
			t.Errorf("a fast connection: %v", s.path)
		}
		if v := r.Speed(); v < 15e6 || v > 21e6 {
			t.Errorf("Speed %d, want about 20 million", v)
		}
		rate.Store(1.5e6)
		began := time.Now()
		s = read(t, r, 40*time.Second)
		if fmt.Sprint(s.path) != "[1 0]" {
			t.Errorf("a slow one: %v", s.path)
		}
		// 20 s at 0.9 Mbit/s, and one segment that was begun in the larger
		// size: given up once it was late, it costs a few seconds only.
		if d := time.Since(began); d > 20*time.Second {
			t.Errorf("20 s of film took %v", d)
		}
		rate.Store(20e6)
		s = read(t, r, endless)
		if fmt.Sprint(s.path) != "[0 1]" {
			t.Errorf("fast again: %v", s.path)
		}
	})
}

// A decoder finds what it needs in the packets after a change.
func TestSetup(t *testing.T) {
	r := open(t, &film{manifest: static("PT12S"), pad: filmPad}, "/m.mpd", Options{})
	before := 0
	first := r.Tracks()[0].CodecPrivate
	for {
		p, err := r.ReadPacket()
		if err != nil {
			break
		}
		if p.Track != 1 || !p.Key {
			continue
		}
		id := r.Playing()[0].ID
		init, err := os.ReadFile("testdata/number/i" + id + ".mp4")
		if err != nil {
			t.Fatal(err)
		}
		i := bytes.Index(init, []byte("avcC"))
		setup := init[i+4 : i-4+int(binary.BigEndian.Uint32(init[i-4:]))]
		_, sets := parameterSets(setup, false)
		has := bytes.HasPrefix(p.Data[4:], sets[0]) && bytes.Contains(p.Data, sets[1])
		if id == "0" && !bytes.Equal(first, setup) {
			t.Error("the track's setup isn't that of the first representation")
		}
		if has != (id == "1") {
			t.Errorf("representation %s: the packet has its setup: %v", id, has)
		}
		if id == "1" {
			before++
		}
	}
	if before == 0 {
		t.Error("the representation never changed")
	}
}

func TestLimits(t *testing.T) {
	f := &film{manifest: static("PT6S")}
	for _, c := range []struct {
		o    Options
		want string
	}{{Options{Fixed: true}, "[1]"}, {Options{Fixed: true, MaxHeight: 64}, "[0]"}, {Options{MaxBandwidth: 1e6}, "[0]"}, {Options{MaxHeight: 10}, "[0]"},
		{Options{StartSpeed: 1e8}, "[1]"}, {Options{Playable: func(v Representation) bool { return v.Height != 64 }}, "[1]"}} {
		if s := read(t, open(t, f, "/m.mpd", c.o), endless); fmt.Sprint(s.path) != c.want {
			t.Errorf("%+v: %v, want %s", c.o, s.path, c.want)
		}
	}
}

// Two periods, of which the second shows the middle of its file and the first
// is cut off within a segment.
func TestPeriods(t *testing.T) {
	part := func(id, dur, offset, number string) string {
		s := strings.ReplaceAll(filmSets, `startNumber="0"`, `startNumber="`+number+`" presentationTimeOffset="`+offset+`"`)
		return `<Period id="` + id + `" duration="` + dur + `">` + s + `</Period>`
	}
	m := `<MPD type="static">` + part("a", "PT5S", "0", "0") + part("b", "PT6S", "4000", "2") + `</MPD>`
	r := open(t, &film{manifest: func() string { return m }}, "/m.mpd", Options{Fixed: true})
	if r.Duration() != 11*time.Second {
		t.Errorf("Duration %v", r.Duration())
	}
	s := read(t, r, endless)
	if n := s.n[media.KindVideo]; n != 275 || s.hidden > 3 {
		t.Errorf("%d pictures and %d hidden ones, want 275 and at most 3", n, s.hidden)
	}
	if n := s.n[media.KindAudio]; n < 250 || n > 262 {
		t.Errorf("%d sounds", n)
	}
	for _, at := range []time.Duration{7500 * time.Millisecond, 4500 * time.Millisecond} {
		if err := r.Seek(0, at); err != nil {
			t.Fatal(err)
		}
		for {
			p, err := r.ReadPacket()
			if err != nil {
				t.Fatal(err)
			}
			if p.Track == 1 {
				want := map[bool]time.Duration{true: 4 * time.Second, false: 7 * time.Second}[at < 5*time.Second]
				if got := media.ToDuration(p.PTS, 12800); got != want || !p.Key {
					t.Errorf("Seek(%v): a picture at %v, want %v", at, got, want)
				}
				break
			}
		}
	}
}

// What a period has in no format of the one before goes on in another one.
func TestFormatChange(t *testing.T) {
	set := func(mime, codecs, init, media string) string {
		return `<AdaptationSet mimeType="` + mime + `" codecs="` + codecs + `"><SegmentTemplate duration="2" initialization="` + init + `" media="` + media + `"/><Representation id="` + codecs + `"/></AdaptationSet>`
	}
	h264 := set("video/mp4", "avc1.64000c", "number/i1.mp4", "number/1-00$Number$.m4s")
	vp9 := set("video/mp4", "vp09.00.10.08", "vp9/i1.mp4", "vp9/1-$Number$.m4s")
	aac := set("audio/mp4", "mp4a.40.2", "number/i2.mp4", "number/2-00$Number$.m4s")
	opus := set("audio/mp4", "opus", "vp9/i2.mp4", "vp9/2-$Number$.m4s")
	h := files(map[string]string{"/m.mpd": `<MPD type="static"><Period duration="PT6S">` + h264 + aac + `</Period><Period duration="PT4S">` + vp9 + opus + `</Period>
		<Period duration="PT6S">` + vp9 + h264 + aac + `</Period></MPD>`})
	r := open(t, h, "/m.mpd", Options{})
	// next returns what ReadPacket says of the formats up to a moment.
	next := func(stop time.Duration) (said []string) {
		last := map[int]time.Duration{}
		for {
			p, err := r.ReadPacket()
			var c *media.FormatChange
			if errors.As(err, &c) {
				if !errors.Is(err, media.ErrUnsupported) || r.Tracks()[c.Track.ID-1].Codec != c.Track.Codec {
					t.Errorf("%v, with the tracks %+v", err, r.Tracks())
				}
				said = append(said, fmt.Sprintf("%s after %v", c.Track.Codec, last[c.Track.ID].Round(100*time.Millisecond)))
				if before, ok := last[c.Track.ID]; ok {
					last[c.Track.ID] = before - 200*time.Millisecond // sound can begin with what isn't heard
				}
				continue
			}
			if err == io.EOF {
				return said
			} else if err != nil {
				t.Fatal(err)
			}
			at := media.ToDuration(p.DTS, r.Tracks()[p.Track-1].Timescale)
			if before, ok := last[p.Track]; ok && !p.Discard && (at <= before || at > before+400*time.Millisecond) {
				t.Errorf("track %d: %v after %v", p.Track, at, before)
			}
			if last[p.Track] = at; at >= stop {
				return said
			}
		}
	}
	for _, c := range []struct {
		at, stop time.Duration // at < 0: no Seek
		want     string
	}{
		{-1, endless, "[opus after 5.9s vp9 after 5.9s aac after 10s]"}, // VP9 is there still
		{7 * time.Second, 8 * time.Second, "[opus after 0s]"},
		{time.Second, 2 * time.Second, "[h264 after 0s aac after 0s]"},
		{3 * time.Second, 4 * time.Second, "[]"},
		{12 * time.Second, endless, "[]"}, // with H.264, which it had last
	} {
		if c.at >= 0 {
			if err := r.Seek(0, c.at); err != nil {
				t.Fatal(err)
			}
		}
		if got := fmt.Sprint(next(c.stop)); got != c.want {
			t.Errorf("from %v: %s, want %s", c.at, got, c.want)
		}
	}
}

// liveManifest lists the film as if it had begun at start.
func liveManifest(start time.Time, more, sets string) string {
	return `<MPD type="dynamic" availabilityStartTime="` + start.Format(time.RFC3339) + `" ` + more + `>` + sets + `</MPD>`
}

func TestLive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// This computer's clock is 20 s behind the server's.
		const ahead = 20 * time.Second
		server := func() time.Time { return time.Now().Add(ahead) }
		start := server().Add(-100 * time.Second)
		f := &film{pad: filmPad}
		f.manifest = func() string {
			return liveManifest(start, `timeShiftBufferDepth="PT30S" suggestedPresentationDelay="PT8S"`,
				`<Period id="p" start="PT0S">`+filmSets+`</Period><UTCTiming schemeIdUri="urn:mpeg:dash:utc:direct:2014" value="`+server().Format(time.RFC3339Nano)+`"/>`)
		}
		f.gone = func(id string, n int) bool {
			made := start.Add(time.Duration(n+1) * 2 * time.Second)
			if server().Before(made) {
				t.Errorf("segment %s-%d was asked for %v too soon", id, n, made.Sub(server()))
				return true
			}
			return server().After(made.Add(32 * time.Second))
		}
		w := &wire{h: f, speed: func() float64 { return 20e6 }}
		r := open(t, w, "/m.mpd", Options{})
		// 30 s are kept, of which the oldest segment doesn't count; it begins
		// 8 s behind and up to a segment before.
		begin := r.Begin()
		if from, to := r.Window(); !r.Live() || r.Duration() != 0 || from < 0 || from > time.Second || to-from != 20*time.Second || begin > to || begin <= to-2*time.Second {
			t.Errorf("Live %v, Duration %v, Window %v to %v, Begin %v", r.Live(), r.Duration(), from, to, begin)
		}
		began := time.Now()
		if s := read(t, r, begin+3*time.Second); s.first[media.KindVideo] > begin || s.first[media.KindVideo] < begin-200*time.Millisecond {
			t.Errorf("begins at %v, not %v", s.first, begin)
		}
		if d := time.Since(began); d > time.Second {
			t.Errorf("what was there took %v", d)
		}
		read(t, r, begin+60*time.Second)
		// It begins at most 8 s and a segment behind.
		if d := time.Since(began); d < 49*time.Second || d > 62*time.Second {
			t.Errorf("60 s of a live stream took %v", d)
		}
		// Away for longer than segments are kept: it goes on with what there is.
		time.Sleep(100 * time.Second)
		for {
			p, err := r.ReadPacket()
			if err != nil {
				t.Fatal(err)
			}
			if p.Track == 1 && media.ToDuration(p.PTS, 12800) > begin+100*time.Second {
				break
			}
		}
		for _, at := range []time.Duration{0, time.Hour, -time.Hour, 155 * time.Second} {
			from, to := r.Window()
			if err := r.Seek(0, at); err != nil {
				t.Fatal(err)
			}
			want := max(from, min(at, to))
			seen := map[int]time.Duration{}
			for len(seen) < 2 {
				p, err := r.ReadPacket()
				if err != nil {
					t.Fatalf("after Seek(%v): %v", at, err)
				}
				if _, ok := seen[p.Track]; !ok {
					seen[p.Track] = media.ToDuration(p.PTS, r.Tracks()[p.Track-1].Timescale)
				}
			}
			if v, a := seen[1], seen[2]; v > want || v <= want-2*time.Second || a < v-300*time.Millisecond || a > v+100*time.Millisecond {
				t.Errorf("Seek(%v) in %v to %v: the picture at %v, the sound at %v", at, from, to, v, a)
			}
		}
		// And it goes on from the newest one.
		_, to := r.Window()
		r.Seek(0, to)
		began = time.Now()
		read(t, r, to+30*time.Second)
		if d := time.Since(began); d < 20*time.Second || d > 32*time.Second {
			t.Errorf("30 s after a seek took %v", d)
		}
	})
}

// Where a manifest names several servers, the next one is asked when one fails.
func TestServers(t *testing.T) {
	for _, c := range []struct {
		name string
		// how the first server fails from its third segment on
		fail func(w http.ResponseWriter, r *http.Request)
		most int // requests that may go there in vain
		time time.Duration
	}{
		{"gone", http.NotFound, 1, time.Second},
		{"broken", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }, 1, time.Second},
		// The sound and the picture can both be waiting for it.
		{"silent", func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, 4, 30 * time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var mu sync.Mutex
				got := map[string]int{}
				f := &film{pad: filmPad, manifest: func() string {
					return strings.Replace(static("PT40S")(), "<Period>", `<BaseURL>http://b.example/x/</BaseURL><BaseURL priority="2">http://c.example/x/</BaseURL><BaseURL priority="0" serviceLocation="a">http://a.example/x/</BaseURL><Period>`, 1)
				}}
				r := open(t, &wire{h: http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
					mu.Lock()
					got[q.Host]++
					n := got[q.Host]
					mu.Unlock()
					if q.Host == "a.example" && n > 8 {
						c.fail(w, q)
						return
					}
					f.ServeHTTP(w, q)
				})}, "/m.mpd", Options{Fixed: true})
				began := time.Now()
				if s := read(t, r, endless); s.n[media.KindVideo] != 1000 {
					t.Errorf("%v", s.n)
				}
				if d := time.Since(began); d > c.time {
					t.Errorf("it took %v", d)
				}
				if a := got["a.example"]; a > 8+2*c.most || got["c.example"] > 0 || got["b.example"] < 30 {
					t.Errorf("requests: %v", got)
				}
			})
		})
	}
	// All of them: the error is that of the first.
	r, err := tryOpen(files(map[string]string{"/m": strings.Replace(static("PT4S")(), "<Period>", `<BaseURL>http://b.example/x/</BaseURL><BaseURL>http://a.example/x/</BaseURL><Period>`, 1)}), "/m", Options{})
	var status *StatusError
	if !errors.As(err, &status) || status.StatusCode != 404 {
		t.Errorf("%v, %v", r, err)
	}
}

// timeline is the film's sets with n segments from first on.
func timeline(first, n int) string {
	s := ""
	for _, l := range strings.Split(filmSets, "\n") {
		if strings.Contains(l, "SegmentTemplate") {
			l = strings.Replace(l, ` duration="2000" startNumber="0"`, fmt.Sprintf(` startNumber="%d"`, first), 1)
			l = strings.Replace(l, `.m4s"/>`, fmt.Sprintf(`.m4s"><SegmentTimeline><S t="%d" d="2000" r="%d"/></SegmentTimeline></SegmentTemplate>`, first*2000, n-1), 1)
		}
		s += l
	}
	return s
}

// A live stream whose manifest lists the segments, goes on in another period
// and ends.
func TestLiveTimeline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now().Add(-40 * time.Second)
		f := &film{}
		fetched := 0
		f.manifest = func() string {
			fetched++
			if fetched == 4 {
				return "a proxy's page of an error"
			}
			made := int(time.Since(start) / (2 * time.Second))
			a := `<Period id="a" start="PT0S">` + timeline(made-10, 10) + `</Period>`
			more := `minimumUpdatePeriod="PT2S"`
			if made > 30 {
				// The second period begins at 60 s, with the film's second 60.
				a = `<Period id="a" start="PT0S">` + timeline(made-10, 40-made) + `</Period>`
				b := strings.ReplaceAll(timeline(30, min(made, 36)-30), `timescale="1000"`, `timescale="1000" presentationTimeOffset="60000"`)
				if made >= 40 {
					a = ""
				}
				if a += `<Period id="b" start="PT60S">` + b + `</Period>`; made >= 36 {
					more = `mediaPresentationDuration="PT72S"`
				}
			}
			return liveManifest(start, more, a)
		}
		r := open(t, f, "/m.mpd", Options{Fixed: true})
		began := time.Now()
		s := read(t, r, endless)
		// Three segments behind 40 s it begins, and it ends at 72.
		if n := s.n[media.KindVideo]; n != (72-34)*25 {
			t.Errorf("%d pictures, want %d", n, (72-34)*25)
		}
		if d := time.Since(began); d < 31*time.Second || d > 36*time.Second {
			t.Errorf("it took %v", d)
		}
		if fetched < 12 || fetched > 50 {
			t.Errorf("the manifest was asked for %d times", fetched)
		}
	})
}

// While nobody reads, the manifest isn't asked for, but the window goes on. A
// ReadPacket that waits can be interrupted for a Seek.
func TestLivePause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now().Add(-60 * time.Second)
		f := &film{manifest: func() string {
			made := int(time.Since(start) / (2 * time.Second))
			return liveManifest(start, `minimumUpdatePeriod="PT2S" timeShiftBufferDepth="PT20S"`, `<Period start="PT0S">`+timeline(made-10, 10)+`</Period>`)
		}}
		r := open(t, f, "/m.mpd", Options{Fixed: true})
		if from, to := r.Window(); from != 0 || to != 12*time.Second || r.Begin() != 12*time.Second {
			t.Errorf("the window is %v to %v, it begins at %v", from, to, r.Begin())
		}
		time.Sleep(5 * time.Minute)
		from, _ := r.Window()
		if d := from - 5*time.Minute; d < -4*time.Second || d > 4*time.Second {
			t.Errorf("after 5 minutes the window begins at %v", from)
		}
		next := func(want time.Duration) {
			t.Helper()
			for {
				p, err := r.ReadPacket()
				if err != nil {
					t.Fatal(err)
				}
				if p.Track != 1 {
					continue
				}
				if at := media.ToDuration(p.PTS, 12800); at < want-2*time.Second || at > want+2*time.Second {
					t.Errorf("a picture at %v, want %v", at, want)
				}
				return
			}
		}
		if err := r.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
		next(from)
		began := time.Now()
		for time.Since(began) < 100*time.Millisecond { // up to where it has to wait
			if _, err := r.ReadPacket(); err != nil {
				t.Fatal(err)
			}
		}
		time.AfterFunc(100*time.Millisecond, r.Interrupt)
		began = time.Now()
		for {
			if _, err := r.ReadPacket(); errors.Is(err, media.ErrInterrupted) {
				break
			} else if err != nil {
				t.Fatal(err)
			}
		}
		if d := time.Since(began); d > 110*time.Millisecond {
			t.Errorf("interrupted after %v", d)
		}
		if _, err := r.ReadPacket(); err != nil {
			t.Errorf("after it: %v", err)
		}
	})
}

// A live stream that loses a segment goes on, and one that stops is an error.
func TestLiveTrouble(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now().Add(-40 * time.Second)
		f := &film{manifest: func() string { return liveManifest(start, "", `<Period start="PT0S">`+filmSets+`</Period>`) }}
		f.gone = func(id string, n int) bool { return id == "1" && n == 22 || n > 30 }
		r := open(t, f, "/m.mpd", Options{Fixed: true})
		pictures := 0
		for {
			p, err := r.ReadPacket()
			var status *StatusError
			if errors.As(err, &status) && status.StatusCode == 404 {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			if p.Track == 1 {
				pictures++
			}
		}
		// The sound's end can come before that of the picture.
		if want := (31 - 17 - 1) * 50; pictures > want || pictures < want-2 {
			t.Errorf("%d pictures, want %d", pictures, want)
		}

		r.Close()
		f = &film{manifest: func() string {
			return liveManifest(start, `minimumUpdatePeriod="PT2S"`, `<Period start="PT0S">`+timeline(10, 10)+`</Period>`)
		}}
		r = open(t, f, "/m.mpd", Options{})
		began := time.Now()
		for {
			if _, err := r.ReadPacket(); err != nil {
				if !errors.Is(err, ErrFormat) {
					t.Error(err)
				}
				break
			}
		}
		if d := time.Since(began); d < 20*time.Second || d > 2*time.Minute {
			t.Errorf("it gave up after %v", d)
		}
	})
}

func TestClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now().Add(-40 * time.Second)
		f := &film{manifest: func() string { return liveManifest(start, "", `<Period start="PT0S">`+filmSets+`</Period>`) }}
		r := open(t, f, "/m.mpd", Options{})
		time.AfterFunc(20*time.Second, func() { r.Close() })
		for {
			if _, err := r.ReadPacket(); err != nil {
				if !errors.Is(err, context.Canceled) {
					t.Error(err)
				}
				break
			}
		}
		if _, err := r.ReadPacket(); !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		w := &wire{h: f, speed: func() float64 { return 100 }}
		if _, err := Open(ctx, host+"/m.mpd", &Options{Client: &http.Client{Transport: w}}); !errors.Is(err, context.DeadlineExceeded) {
			t.Error(err)
		}
	})
}

func TestErrors(t *testing.T) {
	wrap := func(set string) string {
		return `<MPD type="static" mediaPresentationDuration="PT6S"><Period>` + set + `</Period></MPD>`
	}
	const rest = `<SegmentTemplate duration="2" initialization="number/i1.mp4" media="number/1-00$Number$.m4s"/><Representation id="1"/></AdaptationSet>`
	set := func(s string) string { return wrap(`<AdaptationSet mimeType="video/mp4" codecs="avc1">` + s + rest) }
	h := files(map[string]string{
		"/good":      set(""),
		"/page":      "<html><body>Sign in</body></html>",
		"/empty":     `<MPD type="static"></MPD>`,
		"/drm":       set(`<ContentProtection schemeIdUri="urn:mpeg:dash:mp4protection:2011" value="cenc"/>`),
		"/text":      wrap(strings.Replace(`<AdaptationSet mimeType="text/vtt">`+rest, "1-00", "x", 1)),
		"/file":      set(`<BaseURL>file:///etc/</BaseURL>`),
		"/missing":   set(`<BaseURL>nowhere/</BaseURL>`),
		"/essential": set(`<EssentialProperty schemeIdUri="urn:example:depth" value="1"/>`),
		"/xlink":     `<MPD type="static" xmlns:xlink="http://www.w3.org/1999/xlink"><Period xlink:href="p.xml"/></MPD>`,
		"/endless":   strings.Replace(set(""), ` mediaPresentationDuration="PT6S"`, "", 1),
	})
	if s := read(t, open(t, h, "/good", Options{}), endless); s.n[media.KindVideo] != 150 {
		t.Fatalf("%v", s.n)
	}
	for name, want := range map[string]error{
		"/page": ErrFormat, "/empty": ErrFormat, "/drm": ErrProtected, "/text": ErrUnsupported, "/file": ErrFormat,
		"/essential": ErrUnsupported, "/xlink": ErrUnsupported, "/endless": nil,
	} {
		r, err := tryOpen(h, name, Options{})
		if want == nil {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", name, err, want)
		}
		if r != nil {
			t.Errorf("%s: a Reader with an error", name)
		}
	}
	for _, name := range []string{"/missing", "/none.mpd"} {
		var status *StatusError
		if _, err := tryOpen(h, name, Options{}); !errors.As(err, &status) || status.StatusCode != 404 {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := tryOpen(h, "/good", Options{MaxSegment: 1000}); !errors.Is(err, media.ErrTooLarge) {
		t.Errorf("a large segment: %v", err)
	}
	if _, err := Open(context.Background(), "file:///etc/passwd", nil); !errors.Is(err, ErrFormat) {
		t.Error(err)
	}
}

func TestSubtitles(t *testing.T) {
	const vtt = "WEBVTT\n\n00:01.000 --> 00:02.000\nOne\n\n00:04.000 --> 00:09.000\nTwo\n"
	set := func(lang, file string) string {
		return `<AdaptationSet mimeType="text/vtt" lang="` + lang + `"><Representation id="` + lang + `"><BaseURL>` + file + `</BaseURL></Representation></AdaptationSet>`
	}
	period := `<Period duration="PT6S">` + filmSets + set("en", "s.vtt") + set("fr", "none.vtt") + `</Period>`
	f := &film{manifest: func() string { return `<MPD type="static">` + period + period + `</MPD>` }}
	r := open(t, http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path == "/s.vtt" {
			io.WriteString(w, vtt)
			return
		}
		f.ServeHTTP(w, q)
	}), "/m.mpd", Options{})
	reps := r.Representations()
	if len(reps) != 5 || reps[3].Kind != media.KindSubtitle || reps[3].Language != "en" {
		t.Fatalf("%+v", reps)
	}
	s, err := r.Subtitles(context.Background(), 3)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range s.Cues {
		got = append(got, fmt.Sprint(c.Text, " ", c.Start, " ", c.End))
	}
	if want := "[One 1s 2s Two 4s 6s One 7s 8s Two 10s 12s]"; fmt.Sprint(got) != want {
		t.Errorf("%v, want %v", got, want)
	}
	for _, i := range []int{-1, 0, 5} {
		if _, err := r.Subtitles(context.Background(), i); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%d: %v", i, err)
		}
	}
	if _, err := r.Subtitles(context.Background(), 4); err == nil {
		t.Error("subtitles that aren't there")
	}
}
