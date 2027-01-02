package dash

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

var base, _ = url.Parse("https://example.org/a/b.mpd")

func TestDuration(t *testing.T) {
	for s, want := range map[string]time.Duration{
		"": never, "PT0S": 0, "PT1H2M3.5S": time.Hour + 2*time.Minute + 3500*time.Millisecond, "P1DT1S": 24*time.Hour + time.Second,
		"PT888.053S": 888053 * time.Millisecond, "PT90M": 90 * time.Minute, "P1Y": 365 * 24 * time.Hour,
	} {
		if d, err := parseDuration(s); err != nil || d != want {
			t.Errorf("%q: %v, %v, want %v", s, d, err, want)
		}
	}
	for _, s := range []string{"P", "5", "PT5", "PT-5S", "P5S", "PT5D", "PTS", "-PT5S", "P1000Y", "PT1e9S", "PT.S", "PT99999999999999999999S"} {
		if d, err := parseDuration(s); !errors.Is(err, ErrFormat) {
			t.Errorf("%q: %v, %v", s, d, err)
		}
	}
}

func TestTemplate(t *testing.T) {
	r := &rep{Representation: Representation{ID: "v1", Bandwidth: 5000}}
	for s, want := range map[string]string{
		"a.mp4": "a.mp4", "$RepresentationID$/$Number$.m4s": "v1/42.m4s", "$Number%05d$": "00042", "$Time%03d$": "123456", "$$-$Bandwidth$": "$-5000", "$Number%d$": "42",
	} {
		if got, err := fill(s, r, 42, 123456); err != nil || got != want {
			t.Errorf("%q: %q, %v, want %q", s, got, err, want)
		}
	}
	for _, s := range []string{"$Number", "$SubNumber$", "$Number%05x$", "$Number%99999d$", "$Number%s$"} {
		if got, err := fill(s, r, 1, 1); err == nil {
			t.Errorf("%q: %q", s, got)
		}
	}
}

// segments lists the first segments of a representation in a manifest.
func segments(t *testing.T, period, address string) (list []string, a *rep) {
	t.Helper()
	m, err := parseManifest([]byte(`<MPD `+period+`><Period><AdaptationSet mimeType="video/mp4"><Representation id="v">`+address+`</Representation></AdaptationSet></Period></MPD>`), base)
	if err != nil {
		t.Fatal(err)
	}
	a = m.periods[0].sets[0].reps[0]
	for at, exact := time.Duration(0), true; len(list) < 6; exact = false {
		s, ok, err := a.find(at, exact)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		if s.end <= at {
			t.Fatalf("a segment up to %v after %v", s.end, at)
		}
		list = append(list, fmt.Sprintf("%s %v-%v", strings.TrimPrefix(s.url, "https://example.org/a/"), s.start, s.end))
		at = s.end
	}
	return list, a
}

func TestAddresses(t *testing.T) {
	const ten = `type="static" mediaPresentationDuration="PT10S"`
	for _, c := range []struct{ period, address, want string }{
		{ten, `<SegmentTemplate media="$Number$" timescale="10" duration="40"/>`, "[1 0s-4s 2 4s-8s 3 8s-12s]"},
		{ten, `<SegmentTemplate media="$Number$" timescale="10" duration="40" startNumber="0" endNumber="1"/>`, "[0 0s-4s 1 4s-8s]"},
		{ten, `<SegmentTemplate media="$Number$-$Time$" timescale="10" presentationTimeOffset="100"><SegmentTimeline><S t="100" d="30" r="1"/><S d="20"/><S t="190" d="10"/></SegmentTimeline></SegmentTemplate>`,
			"[1-100 0s-3s 2-130 3s-6s 3-160 6s-8s 4-190 9s-10s]"},
		{ten, `<SegmentTemplate media="$Time$"><SegmentTimeline><S t="0" d="3" r="-1"/></SegmentTimeline></SegmentTemplate>`, "[0 0s-3s 3 3s-6s 6 6s-9s 9 9s-12s]"},
		{ten, `<SegmentTemplate media="$Time$"><SegmentTimeline><S t="0" d="3" r="-1"/><S t="6" d="4"/></SegmentTimeline></SegmentTemplate>`, "[0 0s-3s 3 3s-6s 6 6s-10s]"},
		{`type="dynamic" availabilityStartTime="2026-01-01T00:00:00"`, `<SegmentTemplate media="$Number$" duration="100"/>`,
			"[1 0s-1m40s 2 1m40s-3m20s 3 3m20s-5m0s 4 5m0s-6m40s 5 6m40s-8m20s 6 8m20s-10m0s]"},
		{ten, `<SegmentList duration="5"><SegmentURL media="x"/><SegmentURL media="y" mediaRange="5-9"/></SegmentList>`, "[x 0s-5s y 5s-10s]"},
		{ten, `<SegmentList><SegmentURL media="x"/></SegmentList>`, "[x 0s-10s]"},
		// Durations that were rounded don't repeat or leave out a segment.
		{ten, `<SegmentTemplate media="$Number$" timescale="30000" duration="100100"/>`, "[1 0s-3.336666666s 2 3.336666666s-6.673333333s 3 6.673333333s-10.01s]"},
	} {
		if got, _ := segments(t, c.period, c.address); fmt.Sprint(got) != c.want {
			t.Errorf("%s:\n%v, want\n%v", c.address, got, c.want)
		}
	}
	_, a := segments(t, ten, `<SegmentList duration="5"><Initialization range="0-4"/><SegmentURL mediaRange="5-9"/><SegmentURL mediaRange="10-"/></SegmentList>`)
	if want := (part{url: "https://example.org/a/b.mpd", off: 0, length: 5}); *a.init != want {
		t.Errorf("init %+v", *a.init)
	}
	if s, _, _ := a.find(6*time.Second, true); s.off != 10 || s.length != -1 {
		t.Errorf("%+v", s)
	}
	// Whoever seeks to just before a segment's end gets that segment.
	if s, _, _ := a.find(5*time.Second-time.Millisecond, true); s.start != 0 {
		t.Errorf("%+v", s)
	}
	if s, _, _ := a.find(5*time.Second-time.Millisecond, false); s.start != 5*time.Second {
		t.Errorf("%+v", s)
	}
}

// What a level doesn't say it has from the one above.
func TestInheritance(t *testing.T) {
	m, err := parseManifest([]byte(`<MPD mediaPresentationDuration="PT10S"><BaseURL>https://other.example/x/</BaseURL><Period><BaseURL>p/</BaseURL>
		<SegmentTemplate timescale="10" duration="50"/>
		<AdaptationSet mimeType="video/mp4" codecs="avc1.1" frameRate="30000/1001" lang="en"><Role schemeIdUri="urn:mpeg:dash:role:2011" value="main"/><Label>Film</Label>
		<SegmentTemplate media="$RepresentationID$/$Number$" initialization="i$RepresentationID$"/>
		<Representation id="a" bandwidth="5" width="16" height="9"/>
		<Representation id="b" codecs="avc1.2"><BaseURL>b/</BaseURL><SegmentTemplate startNumber="7"/></Representation>
		<Representation id="c"><BaseURL>c.mp4</BaseURL><SegmentBase indexRange="100-199"/></Representation>
		</AdaptationSet></Period></MPD>`), base)
	if err != nil {
		t.Fatal(err)
	}
	r := m.periods[0].sets[0].reps
	if want := (Representation{ID: "a", Kind: media.KindVideo, Bandwidth: 5, Codecs: "avc1.1", MimeType: "video/mp4", Width: 16, Height: 9,
		FrameRate: 30000. / 1001, Language: "en", Label: "Film", Roles: []string{"main"}}); !reflect.DeepEqual(r[0].Representation, want) {
		t.Errorf("%+v", r[0].Representation)
	}
	for i, want := range []string{"https://other.example/x/p/a/2", "https://other.example/x/p/b/b/8"} {
		if s, _, err := r[i].find(6*time.Second, true); err != nil || s.url != want || s.start != 5*time.Second {
			t.Errorf("%+v, %v", s, err)
		}
	}
	if r[1].Codecs != "avc1.2" || r[2].init.length != 100 || *r[2].index != (part{url: "https://other.example/x/p/c.mp4", off: 100, length: 100}) {
		t.Errorf("%+v %+v", r[1], r[2])
	}
}

func box(name string, b []byte) []byte {
	return append(append(binary.BigEndian.AppendUint32(nil, uint32(len(b)+8)), name...), b...)
}

func TestSidx(t *testing.T) {
	a := &address{scale: 1000, zero: 2000, file: &part{url: "f", off: 0, length: -1}}
	entry := func(b []byte, index bool, size, dur uint32) []byte {
		if index {
			size |= 1 << 31
		}
		return binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(b, size), dur), 0x90000000)
	}
	head := func(n uint16, skip uint32) []byte {
		b := make([]byte, 24)
		binary.BigEndian.PutUint32(b[8:], 100)  // timescale
		binary.BigEndian.PutUint32(b[12:], 200) // earliest time
		binary.BigEndian.PutUint32(b[16:], skip)
		binary.BigEndian.PutUint16(b[22:], n)
		return b
	}
	b := entry(entry(entry(head(3, 10), false, 1000, 300), true, 50, 100), false, 500, 200)
	data := append(box("free", make([]byte, 12)), box("sidx", b)...)
	segs, more, err := a.sidx(data, 100)
	if err != nil {
		t.Fatal(err)
	}
	first := int64(100 + len(data) + 10)
	if want := []segment{{part{url: "f", off: first, length: 1000}, 0, 3 * time.Second}, {part{url: "f", off: first + 1050, length: 500}, 4 * time.Second, 6 * time.Second}}; !reflect.DeepEqual(segs, want) {
		t.Errorf("%+v, want %+v", segs, want)
	}
	if want := []part{{url: "f", off: first + 1000, length: 50}}; !reflect.DeepEqual(more, want) {
		t.Errorf("%+v", more)
	}
	for i := range data {
		if _, _, err := a.sidx(data[:i], 0); err == nil {
			t.Fatalf("no error for %d bytes", i)
		}
	}
}

func TestChoice(t *testing.T) {
	r := &Reader{}
	v := func(id, codecs string, height int, rate int64) *rep {
		return &rep{Representation: Representation{ID: id, Kind: media.KindVideo, Codecs: codecs, Height: height, Bandwidth: rate}}
	}
	ids := func(all []*rep) (s string) {
		for _, v := range all {
			s += v.ID
		}
		return s
	}
	group := func(id string, also []string, reps ...*rep) *set {
		return &set{id: id, kind: media.KindVideo, also: also, primary: true, reps: reps}
	}
	p := &period{sets: []*set{
		group("1", []string{"3"}, v("a", "avc1.64", 360, 1000), v("b", "avc1.64", 1080, 6000)),
		group("2", nil, v("c", "vp09.00", 360, 600), v("d", "vp09.00", 1080, 3000)),
		group("3", nil, v("e", "avc3.64", 2160, 20000)),
		{id: "4", kind: media.KindVideo, trick: true, reps: []*rep{v("t", "avc1.64", 4000, 1)}},
	}}
	for _, c := range []struct {
		o           Options
		codec, want string
	}{
		{Options{}, "", "e"}, {Options{MaxHeight: 1080}, "", "cd"}, {Options{MaxHeight: 1080}, media.CodecH264, "ab"},
		{Options{MaxHeight: 1080, Playable: func(v Representation) bool { return v.Codecs[0] == 'a' }}, "", "ab"},
		{Options{MaxBandwidth: 700}, "", "c"}, {Options{MaxBandwidth: 10}, media.CodecH264, "a"},
	} {
		r.opt = c.o
		if got, err := r.pictures(p, c.codec); err != nil || ids(got) != c.want {
			t.Errorf("%+v: %q, %v, want %q", c.o, ids(got), err, c.want)
		}
	}
	// Sets that can take each other's place are one.
	p.sets[0].reps = append(p.sets[0].reps, v("f", "avc1.64", 2160, 19000))
	r.opt = Options{}
	if got, _ := r.pictures(p, media.CodecH264); ids(got) != "e" && ids(got) != "abfe" {
		t.Errorf("%q", ids(got))
	}

	all := []*rep{v("1", "", 360, 1000), v("2", "", 720, 3000), v("3", "", 1080, 6000)}
	for _, c := range []struct {
		now   *rep
		speed int64
		want  string
	}{{nil, 100, "1"}, {nil, 4200, "2"}, {all[1], 8100, "2"}, {all[1], 8300, "3"}, {all[2], 7000, "3"}, {all[2], 6000, "2"}, {all[2], 2000, "1"}} {
		if got := r.opt.pick(all, c.now, c.speed, 200); got.ID != c.want {
			t.Errorf("at %d: %s, want %s", c.speed, got.ID, c.want)
		}
	}

	s := func(lang, role, codecs string, rates ...int64) *set {
		x := &set{kind: media.KindAudio, primary: role == "main"}
		for _, n := range rates {
			x.reps = append(x.reps, &rep{Representation: Representation{ID: fmt.Sprint(lang, role, n), Kind: media.KindAudio, Codecs: codecs, Language: lang, Bandwidth: n, Roles: []string{role}}})
		}
		return x
	}
	p = &period{sets: []*set{s("en", "commentary", "opus", 64), s("de", "alternate", "opus", 64), s("en-US", "main", "opus", 64, 128, 256), s("fra", "dub", "opus", 32)}}
	for _, c := range []struct {
		lang   string
		budget int64
		want   string
	}{{"", 130, "en-USmain128"}, {"", 10, "en-USmain64"}, {"de", 130, "dealternate64"}, {"fr", 1, "fradub32"}, {"fr-CA", 1, "fradub32"}, {"ja", 1000, "en-USmain256"}, {"en-US", 1000, "en-USmain256"}} {
		r.opt.Language = c.lang
		if v, err := r.sound(p, nil, c.budget); err != nil || v.ID != c.want {
			t.Errorf("%q: %+v, %v, want %s", c.lang, v, err, c.want)
		}
	}
	before, _ := r.sound(p, p.sets[1].reps[0], 1000)
	if before.ID != "dealternate64" {
		t.Errorf("the sound changes to %s in another period", before.ID)
	}
}

func TestBring(t *testing.T) {
	setup := func(size byte, sps, pps string) []byte {
		b := []byte{1, 100, 0, 10, 0xfc | (size - 1), 0xe1, 0, byte(len(sps))}
		b = append(append(b, sps...), 1, 0, byte(len(pps)))
		return append(b, pps...)
	}
	first := setup(4, "\x67one", "\x68one")
	data := []byte("\x00\x02\x09\xf0\x00\x05\x65abcd")
	got := bring(media.CodecH264, data, setup(2, "\x67two", "\x68two"), first, true)
	if want := "\x00\x00\x00\x02\x09\xf0\x00\x00\x00\x04\x67two\x00\x00\x00\x04\x68two\x00\x00\x00\x05\x65abcd"; string(got) != want {
		t.Errorf("%q, want %q", got, want)
	}
	if got = bring(media.CodecH264, data, setup(2, "\x67two", "\x68two"), first, false); string(got) != "\x00\x00\x00\x02\x09\xf0\x00\x00\x00\x05\x65abcd" {
		t.Errorf("%q", got)
	}
	av1c := []byte("\x81\x00\x0c\x00\x0a\x01S")
	if got = bring(media.CodecAV1, []byte("\x12\x00\x32\x01F"), av1c, nil, true); string(got) != "\x12\x00\x0a\x01S\x32\x01F" {
		t.Errorf("%q", got)
	}
	if got = bring(media.CodecAV1, []byte("\x12\x00\x0a\x01T"), av1c, nil, true); string(got) != "\x12\x00\x0a\x01T" {
		t.Errorf("%q", got)
	}
}

func FuzzManifest(f *testing.F) {
	for _, name := range []string{"time", "number", "file"} {
		data, err := os.ReadFile("testdata/" + name + "/m.mpd")
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data, int64(3e9))
	}
	f.Add([]byte(liveLike), int64(5e9))
	f.Fuzz(func(t *testing.T, data []byte, at int64) {
		m, err := parseManifest(data, base)
		if err != nil {
			return
		}
		if at < 0 {
			at = 0
		}
		r := &Reader{man: m}
		r.liveStart(m)
		for _, p := range m.periods {
			if p.start < 0 || p.end() < p.start {
				t.Fatalf("a period from %v to %v", p.start, p.end())
			}
			r.pictures(p, "")
			r.sound(p, nil, 1)
			for _, s := range p.sets {
				for _, v := range s.reps {
					v.known()
					to, exact := time.Duration(at)%(2*maxTime), true
					for range 5 {
						s, ok, err := v.find(to, exact)
						if !ok || err != nil {
							break
						}
						if s.end <= to && s.start < maxTime {
							t.Fatalf("after %v comes the segment %+v", to, s)
						}
						to, exact = s.end, false
					}
				}
			}
		}
	})
}

const liveLike = `<MPD type="dynamic" availabilityStartTime="2020-01-01T00:00:00Z" minimumUpdatePeriod="PT2S" timeShiftBufferDepth="PT1M"><Period id="1" start="PT0S">
<AdaptationSet mimeType="video/mp4" codecs="avc1"><SegmentTemplate timescale="90000" presentationTimeOffset="5" media="$Time$"><SegmentTimeline><S t="5" d="180000" r="4"/><S d="90000"/></SegmentTimeline></SegmentTemplate><Representation id="a" bandwidth="5"/></AdaptationSet>
<AdaptationSet mimeType="audio/mp4" codecs="mp4a"><SegmentTemplate timescale="48000" duration="96000" media="$Number$"/><Representation id="b"/></AdaptationSet></Period></MPD>`

func FuzzIndex(f *testing.F) {
	for _, name := range []string{"file/m-stream0.mp4", "webm/0.webm", "webm/1.webm"} {
		data, err := os.ReadFile("testdata/" + name)
		if err != nil {
			f.Fatal(err)
		}
		if i := bytes.Index(data, []byte("sidx")); i > 0 {
			f.Add(data[:100], data[i-4:i+72])
		}
		if i := bytes.Index(data, []byte("\x1c\x53\xbb\x6b")); i > 0 {
			f.Add(data[:min(i, 600)], data[i:min(len(data), i+200)])
		}
	}
	f.Fuzz(func(t *testing.T, head, data []byte) {
		a := &address{scale: 1000, file: &part{url: "f", off: 0, length: -1}}
		segs, more, _ := a.sidx(data, 500)
		for _, p := range more {
			if p.off < 0 || p.length < 0 {
				t.Fatalf("%+v", p)
			}
		}
		findIndex(data)
		c, err := a.cues(head, data, 500, 6*time.Second)
		if err != nil {
			c = nil
		}
		for _, s := range append(segs, c...) {
			if s.end <= s.start || s.off < 0 || s.length == 0 {
				t.Fatalf("%+v", s)
			}
		}
	})
}

func FuzzBring(f *testing.F) {
	f.Add([]byte("\x00\x02\x09\xf0\x00\x05\x65abcd"), []byte("\x01\x64\x00\x0a\xff\xe1\x00\x02\x67a\x01\x00\x02\x68a"), byte(0))
	f.Add([]byte("\x12\x00\x32\x01F"), []byte("\x81\x00\x0c\x00\x0a\x01S"), byte(2))
	f.Fuzz(func(t *testing.T, data, setup []byte, codec byte) {
		c := []string{media.CodecH264, media.CodecH265, media.CodecAV1}[codec%3]
		first := append([]byte("\x01\x64\x00\x0a\xfd\xe0\x00"), make([]byte, 20)...)
		if out := bring(c, data, setup, first, true); len(out) > 2*len(data)+2*len(setup)+1000 {
			t.Fatalf("%d bytes from %d", len(out), len(data))
		}
		bring(c, data, setup, first, false)
	})
}
