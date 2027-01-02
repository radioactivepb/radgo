package player

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

// A file with thousands of cues at one moment, or one of megabytes, must not
// have them all laid out.
func TestShownBounded(t *testing.T) {
	tr := &textTrack{}
	tr.add(subtitle.Cue{Start: 0, End: time.Hour, Text: strings.Repeat("a", maxShownText+1)})
	for range 5000 {
		tr.add(subtitle.Cue{Start: time.Second, End: time.Hour, Text: "b"})
	}
	x := &texts{tracks: map[int]*textTrack{1: tr}}
	if cues, _ := x.at(1, 0); len(cues) != 0 {
		t.Errorf("a cue of %d bytes is shown", len(cues[0].Text))
	}
	if cues, _ := x.at(1, 2*time.Second); len(cues) != maxShown {
		t.Errorf("%d cues, want %d", len(cues), maxShown)
	}
}

// A styled script has more events at a moment than a plain one.
func TestShownStyled(t *testing.T) {
	tr := &textTrack{}
	for i := range 2 * maxShownASS {
		tr.add(subtitle.Cue{End: time.Hour, Text: "b", ASS: &subtitle.ASSEvent{ReadOrder: i, Text: strings.Repeat("x", 100)}})
	}
	x := &texts{tracks: map[int]*textTrack{1: tr}}
	if cues, _ := x.at(1, 0); len(cues) != maxShownASS {
		t.Errorf("%d events, want %d", len(cues), maxShownASS)
	}
	long := strings.Repeat("x", maxShownASSText/10) // one for all: a 32-bit process can't have thousands
	for i := range tr.cues {
		tr.cues[i].ASS.Text = long
	}
	if cues, _ := x.at(1, 0); len(cues) != 9 {
		t.Errorf("%d long events, want 9", len(cues))
	}
}

func TestSubtitleFonts(t *testing.T) {
	data, err := os.ReadFile("../matroska/testdata/styled.mkv")
	if err != nil {
		t.Fatal(err)
	}
	for name, r := range map[string]io.Reader{
		"ReaderAt": bytes.NewReader(data),
		"Seeker":   struct{ io.ReadSeeker }{bytes.NewReader(data)},
		"stream":   struct{ io.Reader }{bytes.NewReader(data)},
	} {
		p, err := Open(r, nil)
		if err != nil {
			t.Fatal(name, err)
		}
		fonts := p.SubtitleFonts()
		if name == "stream" {
			if fonts != nil {
				t.Errorf("%s: %d fonts", name, len(fonts))
			}
		} else if len(fonts) != 1 || fonts[0].Name != "sans-bold.ttf" || len(fonts[0].Data) < 20000 {
			t.Errorf("%s: %d fonts", name, len(fonts))
		}
		p.Close()
	}
	p, err := OpenFile("testdata/clip.mkv", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if f := p.SubtitleFonts(); f != nil {
		t.Errorf("%d fonts in a file without", len(f))
	}
}

// fakeFiles is a container of files that are only listed.
type fakeFiles []media.Attachment

func (f fakeFiles) Attachments() []media.Attachment { return f }

func (f fakeFiles) ReadAttachment(i int) ([]byte, error) {
	if f[i].Name == "broken.ttf" {
		return nil, io.ErrUnexpectedEOF
	}
	return []byte{1}, nil
}

func TestWhichFonts(t *testing.T) {
	f := fakeFiles{
		{Name: "cover.jpg", MediaType: "image/jpeg", Size: 1},
		{Name: "a.TTF", MediaType: "application/octet-stream", Size: 1},
		{Name: "b", MediaType: "application/vnd.ms-opentype", Size: 1},
		{Name: "broken.ttf", Size: 1},
		{Name: "huge.otf", MediaType: "font/otf", Size: maxFontBytes + 1},
		{Name: "c.otf", MediaType: "font/otf", Size: 1},
	}
	var names []string
	for _, f := range readFonts(f) {
		names = append(names, f.Name)
	}
	if got := strings.Join(names, " "); got != "a.TTF b c.otf" {
		t.Errorf("fonts %s", got)
	}
	for range maxFonts {
		f = append(f, f[1])
	}
	if n := len(readFonts(f)); n != maxFonts {
		t.Errorf("%d fonts, want %d", n, maxFonts)
	}
}

// What is kept of a packet is counted, and the rest of it let go.
func TestStyledBytes(t *testing.T) {
	long := strings.Repeat("e", 1<<18)
	for name, c := range map[string]struct {
		data string
		want int
	}{
		"blanks": {"0,0,Default,,0,0,0,,x" + strings.Repeat(" ", 1<<18), 0},
		"name":   {"0,0,Default," + long + ",0,0,0,,x", 1 << 18},
		"effect": {"0,0,Default,,0,0,0," + long + ",x", 1 << 18},
		"style":  {"0,0," + long + ",,0,0,0,,x", 1 << 18},
	} {
		x := newTexts([]media.Track{{ID: 1, Kind: media.KindSubtitle, Codec: media.CodecASS, Timescale: 1000, CodecPrivate: []byte("[Script Info]\n")}})
		var a, b runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&a)
		for i := range 10 {
			x.put(media.Packet{Track: 1, Pos: int64(i), PTS: int64(i), Duration: 10, Data: []byte(c.data)})
		}
		runtime.GC()
		runtime.ReadMemStats(&b)
		if n := x.bytes - 10*c.want; n < 0 || n > 10*1000 {
			t.Errorf("%s: counted %d bytes", name, x.bytes)
		}
		if kept := int(b.HeapAlloc) - int(a.HeapAlloc); kept > 2*x.bytes+2<<20 {
			t.Errorf("%s: %d bytes are kept, counted as %d", name, kept, x.bytes)
		}
		runtime.KeepAlive(x)
	}
}

// Cues can come in any order, and all of them backwards.
func TestLateCues(t *testing.T) {
	tr := &textTrack{}
	x := &texts{tracks: map[int]*textTrack{1: tr}}
	n := 0
	add := func(at time.Duration) {
		tr.add(subtitle.Cue{Start: at * time.Second, End: time.Hour, Text: strconv.Itoa(n)})
		n++
	}
	order := func() string {
		cues, _ := x.at(1, time.Hour-1)
		var s []string
		for _, c := range cues {
			s = append(s, c.Text)
		}
		return strings.Join(s, " ")
	}
	for _, at := range []time.Duration{5, 9, 3, 5, 1, 9, 3} {
		add(at)
	}
	if got, want := order(), "4 2 6 0 3 1 5"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
	add(4)
	add(10)
	if got, want := order(), "4 2 6 7 0 3 1 5 8"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
	// This takes a minute if each is put in its place by itself.
	for i := range maxCues / 2 {
		add(-time.Duration(i))
	}
	x.at(1, 0)
	if !slices.IsSortedFunc(tr.cues, func(a, b subtitle.Cue) int { return cmp.Compare(a.Start, b.Start) }) || len(tr.cues) != n {
		t.Errorf("%d cues of %d are not in order", len(tr.cues), n)
	}
}

// The styles of a text count, and not only its letters.
func TestManyRuns(t *testing.T) {
	dec, err := subtitle.NewDecoder(media.Track{ID: 1, Kind: media.KindSubtitle, Codec: media.CodecTTML, Timescale: 1})
	if err != nil {
		t.Fatal(err)
	}
	x := &texts{tracks: map[int]*textTrack{1: {dec: dec, seen: map[place]struct{}{}}}}
	var doc strings.Builder
	doc.WriteString(`<tt><body><div><p>`)
	for i := range 250 {
		fmt.Fprintf(&doc, `<span color="#%06x">x</span>`, i+1)
	}
	doc.WriteString(`</p>`)
	for i := range 4000 {
		fmt.Fprintf(&doc, `<p begin="%dms" dur="1ms">%d</p>`, i, i)
	}
	doc.WriteString(`</div></body></tt>`)
	n := 0
	for ; n < 5 && x.put(media.Packet{Track: 1, Pos: int64(n), Duration: 100, Data: []byte(doc.String())}); n++ {
	}
	if n > 2 { // about 100 MB each
		t.Errorf("%d packets of a million runs were kept", n)
	}
}

// The same for every format, and for the names of fonts.
func TestKeptBytes(t *testing.T) {
	blanks := strings.Repeat(" ", 1<<18)
	for name, c := range map[string]struct{ codec, data string }{
		"ASS":         {media.CodecASS, "0,0,Default,,0,0,0,,x" + blanks},
		"ASS font":    {media.CodecASS, `0,0,Default,,0,0,0,,{\fnA}x` + blanks},
		"text":        {media.CodecText, blanks + "x"},
		"text font":   {media.CodecText, "<font face=A>x</font>" + blanks},
		"WebVTT":      {media.CodecWebVTT, blanks + "<b>x</b>"},
		"many styles": {media.CodecText, strings.Repeat("<b>x</b>y", 1<<15)},
		"many fonts":  {media.CodecASS, "0,0,Default,,0,0,0,," + strings.Repeat(`{\fn`+strings.Repeat("a", 200)+`}x{\fnb}y`, 1<<10)},
	} {
		x := newTexts([]media.Track{{ID: 1, Kind: media.KindSubtitle, Codec: c.codec, Timescale: 1000, CodecPrivate: []byte("[Script Info]\n")}})
		var a, b runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&a)
		for i := range 20 {
			if !x.put(media.Packet{Track: 1, Pos: int64(i), PTS: int64(i), Duration: 10, Data: []byte(c.data)}) {
				t.Errorf("%s: no cue", name)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&b)
		if kept := int(b.HeapAlloc) - int(a.HeapAlloc); kept > 2*x.bytes+1<<20 {
			t.Errorf("%s: %d bytes are kept, counted as %d", name, kept, x.bytes)
		}
		runtime.KeepAlive(x)
	}
}
