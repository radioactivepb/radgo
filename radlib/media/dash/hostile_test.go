//go:build go1.25

package dash

import (
	"errors"
	"fmt"
	"hash/maphash"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

// Small manifests that would cost a lot are refused, or cost little.
func TestHostileManifest(t *testing.T) {
	base, _ := url.Parse(host + "/a/m.mpd")
	var reps strings.Builder
	for i := range 9999 {
		fmt.Fprintf(&reps, `<Representation id="%d" bandwidth="1"/>`, i)
	}
	set := func(s string) string {
		return `<MPD><Period duration="PT10S"><AdaptationSet contentType="video" codecs="avc1">` + s + `</AdaptationSet></Period></MPD>`
	}
	long := func(n int) string { return strings.Repeat("x", n) }
	for _, c := range []struct {
		name, doc string
		want      error
	}{
		{"periods", `<MPD>` + strings.Repeat(`<Period duration="PT1S"/>`, 100_000) + `</MPD>`, ErrTooLarge},
		{"a few periods", `<MPD>` + strings.Repeat(`<Period duration="PT1S"/>`, maxPeriods) + `</MPD>`, nil},
		{"init", set(`<SegmentTemplate duration="1" media="a" initialization="` + long(200<<10) + `"/>` + reps.String()), ErrTooLarge},
		{"inits", set(`<SegmentTemplate duration="1" media="a" initialization="` + long(8000) + `"/>` + reps.String()), ErrTooLarge},
		{"base", set(`<BaseURL>` + long(200<<10) + `</BaseURL>` + reps.String()), ErrTooLarge},
		{"bases", set(`<BaseURL>` + long(8000) + `</BaseURL>` + reps.String()), ErrTooLarge},
		{"list", set(`<BaseURL>` + long(8000) + `/</BaseURL><Representation><SegmentList duration="1">` + strings.Repeat(`<SegmentURL media="a"/>`, 50_000) + `</SegmentList></Representation>`), ErrTooLarge},
		{"sets", set(`</AdaptationSet><BaseURL>` + long(8000) + `</BaseURL>` + strings.Repeat(`<AdaptationSet><BaseURL>a</BaseURL></AdaptationSet>`, 100_000) + `<AdaptationSet>` + `<SegmentTemplate duration="1" media="a"/><Representation/>`), nil},
		{"codecs", strings.Replace(set(`<SegmentTemplate duration="1" media="a"/>`+reps.String()), "avc1", "avc1."+long(200<<10), 1), ErrTooLarge},
		{"ids", set(`<SegmentTemplate duration="1" media="` + strings.Repeat("$RepresentationID$", 400) + `"/><Representation id="` + long(1000) + `"/>`), ErrTooLarge},
		{"short", set(`<SegmentTemplate timescale="1000000000" duration="1" media="a"/><Representation/>`), ErrFormat},
		{"short ones listed", set(`<SegmentTemplate timescale="1000000" media="a"><SegmentTimeline><S d="1" r="5000"/></SegmentTimeline></SegmentTemplate><Representation/>`), ErrFormat},
		{"a short end", set(`<SegmentTemplate timescale="48000" media="a"><SegmentTimeline><S d="96000" r="3"/><S d="1"/></SegmentTimeline></SegmentTemplate><Representation/>`), nil},
	} {
		began := time.Now()
		m, err := parseManifest([]byte(c.doc), base)
		if !errors.Is(err, c.want) || err != nil && c.want == nil {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
		if m != nil {
			m.offered()
		}
		if d := time.Since(began); d > 10*time.Second {
			t.Errorf("%s: %v", c.name, d)
		}
	}
	runtime.GC()
}

// A server whose clock is centuries after the stream's start, or before it.
func TestHostileClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, c := range [][2]string{{"1900", "2199"}, {"2199", "1900"}} {
			h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/m.mpd" {
					http.NotFound(w, r)
					return
				}
				fmt.Fprintf(w, `<MPD type="dynamic" availabilityStartTime="%s-01-01T00:00:00Z"><UTCTiming schemeIdUri="urn:mpeg:dash:utc:direct:2014" value="%s-01-01T00:00:00Z"/>
<Period start="PT0S"><AdaptationSet contentType="video" codecs="avc1"><SegmentTemplate media="$Number$" duration="2"/><Representation id="1"/></AdaptationSet></Period></MPD>`, c[0], c[1])
			})
			if _, err := tryOpen(h, "/m.mpd", Options{}); err == nil {
				t.Error("a stream without segments")
			}
		}
	})
}

func TestFindFar(t *testing.T) {
	a := address{scale: 1, runs: []run{{0, 2, endless, 0}}, name: func(n, _ int64) (part, error) { return part{url: fmt.Sprint(n)}, nil }}
	for _, at := range []time.Duration{3 * maxTime, maxTime, 1<<63 - 1, -maxTime} {
		for _, exact := range []bool{false, true} {
			if _, ok, err := a.find(at, exact); !ok || err != nil {
				t.Errorf("%v: %v %v", at, ok, err)
			}
		}
	}
}

// A setup of megabytes isn't copied into every key frame.
func TestHostileSetup(t *testing.T) {
	setup := append([]byte{0x81, 0, 0, 0}, make([]byte, 1<<20)...)
	if p := bring(media.CodecAV1, []byte{1, 2, 3}, setup, nil, true); len(p) != 3 {
		t.Errorf("%d bytes", len(p))
	}
}

// Subtitles can't make a player ask for segments without end.
func TestHostileSubtitles(t *testing.T) {
	asked := 0
	f := &film{manifest: static("PT300000S")}
	plain := f.manifest
	f.manifest = func() string {
		return strings.Replace(plain(), `</Period>`, `<AdaptationSet mimeType="text/vtt" lang="en"><SegmentTemplate duration="1" media="t-$Number$"/><Representation id="t"/></AdaptationSet></Period>`, 1)
	}
	r := open(t, http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if strings.HasPrefix(q.URL.Path, "/t-") {
			asked++
			io.WriteString(w, "WEBVTT\n")
			return
		}
		f.ServeHTTP(w, q)
	}), "/m.mpd", Options{})
	if _, err := r.Subtitles(t.Context(), 3); !errors.Is(err, ErrTooLarge) || asked > maxTexts {
		t.Errorf("%v after %d", err, asked)
	}
}

// A text that stays is in every cue of its time, in each of many documents.
func TestHostileTexts(t *testing.T) {
	gather := func() *texts {
		return &texts{r: &Reader{}, out: &subtitle.Script{}, seen: map[seenCue]bool{}, seed: maphash.MakeSeed(), left: subtitle.DefaultMaxBytes}
	}
	var changes strings.Builder
	for i := range 900 {
		fmt.Fprintf(&changes, `<p begin="%dms" dur="1ms">a%d</p>`, i, i)
	}
	doc := `<tt><body end="2s"><div><p>` + strings.Repeat("x", 64000) + `</p>` + changes.String() + `</div></body></tt>`
	x, n := gather(), 0
	for ; n < 10; n++ {
		if err := x.parse([]byte(doc), time.Duration(n)*10*time.Second, &period{dur: -1}); err != nil {
			if !errors.Is(err, ErrTooLarge) {
				t.Error(err)
			}
			break
		}
	}
	if n > 2 {
		t.Errorf("%d documents of 57 MB each were kept", n)
	}
	// A text without an end, in a period that begins later.
	y := gather()
	err := y.parse([]byte(`<tt><body><div><p>a</p></div></body></tt>`), 10*time.Second, &period{start: 10 * time.Second, dur: 10 * time.Second})
	if c := y.out.Cues; err != nil || len(c) != 1 || c[0].Start != 10*time.Second || c[0].End != 20*time.Second {
		t.Errorf("%+v, %v", c, err)
	}
}
