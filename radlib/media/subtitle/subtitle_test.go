package subtitle

import (
	"errors"
	"image/color"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

const ms = time.Millisecond

func parse(t *testing.T, s string) *Script {
	t.Helper()
	sc, err := Parse(strings.NewReader(s))
	if err != nil {
		t.Fatal(err)
	}
	return sc
}

type shot struct {
	start, end time.Duration
	text       string
}

func shots(cues []Cue) []shot {
	var out []shot
	for _, c := range cues {
		out = append(out, shot{c.Start, c.End, c.Text})
	}
	return out
}

func check(t *testing.T, cues []Cue, want ...shot) {
	t.Helper()
	if got := shots(cues); !reflect.DeepEqual(got, want) {
		t.Fatalf("cues:\n got %v\nwant %v", got, want)
	}
}

func TestSRT(t *testing.T) {
	s := parse(t, "\uFEFF1\r\n00:00:01,000 --> 00:00:02,500\r\nHello <i>there</i>\r\nsecond <3 line\r\n\r\n"+
		"2\r\n00:00:03.000 --> 00:00:04.000 X1:10 X2:20\r\n{\\an8}<font color=\"#FF8000\" face='DejaVu Sans'>top</font> {not a tag}\r\n")
	if s.Format != SRT {
		t.Fatal(s.Format)
	}
	check(t, s.Cues,
		shot{1000 * ms, 2500 * ms, "Hello there\nsecond <3 line"},
		shot{3000 * ms, 4000 * ms, "top {not a tag}"})
	want := []Run{{Text: "Hello "}, {Text: "there", Style: Style{Italic: true}}, {Text: "\nsecond <3 line"}}
	if !reflect.DeepEqual(s.Cues[0].Runs, want) {
		t.Errorf("runs %+v", s.Cues[0].Runs)
	}
	c := s.Cues[1]
	if c.Align != Top || c.Runs[0].Color != (color.NRGBA{255, 128, 0, 255}) || c.Runs[0].Font != "DejaVu Sans" || c.Runs[1].Style != (Style{}) {
		t.Errorf("%+v", c)
	}
}

// Files without numbers, without empty lines, with empty lines inside a cue
// and with a number as the text of one.
func TestSRTSloppy(t *testing.T) {
	s := parse(t, "00:01,000 --> 00:02,000\nno hours\n00:00:03,000 --> 00:00:04,000\n1984\n\n00:00:05,000 --> 00:00:06,000\n\nafter a gap\n\nand another\n3\n00:00:07,000 --> 00:00:08,000\n7\n")
	check(t, s.Cues,
		shot{1000 * ms, 2000 * ms, "no hours"},
		shot{3000 * ms, 4000 * ms, "1984"},
		shot{5000 * ms, 6000 * ms, "after a gap\nand another"},
		shot{7000 * ms, 8000 * ms, "7"})
}

func TestLegacyEncodings(t *testing.T) {
	// Windows-1252 and UTF-16 with a byte order mark.
	s := parse(t, "1\n00:00:01,000 --> 00:00:02,000\nD\xe9j\xe0 vu, gar\xe7on: \xe0 c\xf4t\xe9 de la fen\xeatre.\n")
	if got := s.Cues[0].Text; got != "Déjà vu, garçon: à côté de la fenêtre." {
		t.Errorf("%q", got)
	}
	u := "\xff\xfe"
	for _, r := range "1\n00:00:01,000 --> 00:00:02,000\nЖук\n" {
		u += string([]byte{byte(r), byte(r >> 8)})
	}
	check(t, parse(t, u).Cues, shot{1000 * ms, 2000 * ms, "Жук"})
}

func TestWebVTT(t *testing.T) {
	s := parse(t, "WEBVTT - title\nKind: captions\n\nSTYLE\n::cue { color: red }\n\nNOTE\nnot shown\n\nintro\n00:01.000 --> 00:02.000 line:10% position:25% align:start\n<v Roger><c.yellow.bg_blue>Hi &amp; bye</c></v> <00:01.500><b>now</b>\n\n00:00:03.000 --> 00:00:04.000 line:-1 align:end\n<ruby>漢<rt>kan</rt></ruby>\n00:00:05.000 --> 00:00:06.000\nnext without an empty line\n")
	if s.Format != WebVTT {
		t.Fatal(s.Format)
	}
	check(t, s.Cues,
		shot{1000 * ms, 2000 * ms, "Hi & bye now"},
		shot{3000 * ms, 4000 * ms, "漢"},
		shot{5000 * ms, 6000 * ms, "next without an empty line"})
	c := s.Cues[0]
	if c.Align != TopLeft || c.Position == nil || *c.Position != (Point{0.25, 0.1}) {
		t.Errorf("placing %v %+v", c.Align, c.Position)
	}
	if c.Runs[0].Color != (color.NRGBA{255, 255, 0, 255}) || c.Runs[0].Back != (color.NRGBA{0, 0, 255, 255}) || !c.Runs[len(c.Runs)-1].Bold {
		t.Errorf("runs %+v", c.Runs)
	}
	if c := s.Cues[1]; c.Align != BottomRight || c.Position == nil || c.Position.Y != 1 {
		t.Errorf("placing %v %+v", c.Align, c.Position)
	}
	if c := s.Cues[2]; c.Align != Bottom || c.Position != nil || c.Runs != nil {
		t.Errorf("%+v", c)
	}
}

const script = `[Script Info]
; a comment
Title: Test
PlayResX: 640
PlayResY: 360

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Default,Arial,36,&H00FFFFFF,&H000000FF,&H00000000,&H80000000,0,0,0,0,100,100,0,0,1,2,2,2,64,64,18,1
Style: Sign,Verdana,18,&H000080FF,&H000000FF,&H00101010,&H00000000,-1,0,0,0,100,100,0,0,1,2,0,8,0,0,0,1

[Fonts]
fontname: x.ttf
ABCD

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Comment: 0,0:00:00.00,0:00:09.00,Default,,0,0,0,,not shown
Dialogue: 1,0:00:02.00,0:00:05.00,Sign,,0,0,0,,{\pos(320,90)\fs36\t(0,100,\fs72)}A sign, with a comma
Dialogue: 0,0:00:01.50,0:00:03.00,Default,,0,0,36,,plain {\i1}slanted{\i0}\Nsecond\hline{a comment}
Dialogue: 0,0:00:06.00,0:00:07.00,Default,,0,0,0,,{\an5\1c&H0000FF&\alpha&H80&}red{\r} back {\p1}m 0 0 l 1 1{\p0}drawn
`

func TestASS(t *testing.T) {
	s := parse(t, script)
	if s.Format != ASS || s.Title != "Test" {
		t.Fatal(s.Format, s.Title)
	}
	check(t, s.Cues,
		shot{1500 * ms, 3000 * ms, "plain slanted\nsecond\u00a0line"},
		shot{2000 * ms, 5000 * ms, "A sign, with a comma"},
		shot{6000 * ms, 7000 * ms, "red back drawn"})
	def := Style{Font: "Arial", Size: 0.1, Color: color.NRGBA{255, 255, 255, 255}, Outline: color.NRGBA{0, 0, 0, 255}, Back: color.NRGBA{0, 0, 0, 127}}
	c := s.Cues[0]
	if c.Runs[0].Style != def || !c.Runs[1].Italic || c.MarginVertical != 0.1 || c.MarginLeft != 0.1 || c.Align != Bottom {
		t.Errorf("%+v", c)
	}
	c = s.Cues[1]
	if c.Layer != 1 || c.Align != Top || c.Position == nil || *c.Position != (Point{0.5, 0.25}) {
		t.Errorf("%+v %v", c, c.Position)
	}
	if st := c.Runs[0].Style; !st.Bold || st.Font != "Verdana" || st.Size != 0.1 || st.Color != (color.NRGBA{255, 128, 0, 255}) {
		t.Errorf("%+v", st)
	}
	c = s.Cues[2]
	if c.Align != Center || c.Runs[0].Color != (color.NRGBA{255, 0, 0, 127}) || c.Runs[1].Style != def {
		t.Errorf("%+v", c)
	}
	// Lower layers first, whatever started first.
	at := s.At(2500 * ms)
	check(t, at, shot{1500 * ms, 3000 * ms, "plain slanted\nsecond\u00a0line"}, shot{2000 * ms, 5000 * ms, "A sign, with a comma"})
}

func TestSSA(t *testing.T) {
	s := parse(t, "[Script Info]\n[V4 Styles]\nStyle: Default,Arial,20,16777215,255,0,0,-1,0,1,2,2,6,10,10,10,0,1\n[Events]\nDialogue: Marked=0,0:00:01.00,0:00:02.00,*Default,,0,0,0,,top\n")
	c := s.Cues[0]
	if c.Align != Top || c.Runs[0].Color != (color.NRGBA{255, 255, 255, 255}) || !c.Runs[0].Bold {
		t.Errorf("%+v", c)
	}
}

func TestAt(t *testing.T) {
	s := parse(t, "00:00:00,000 --> 00:01:00,000\nlong\n\n00:00:01,000 --> 00:00:02,000\na\n\n00:00:03,000 --> 00:00:04,000\nb\n")
	for _, c := range []struct {
		at   time.Duration
		want string
	}{{-1, ""}, {0, "long"}, {1500 * ms, "long a"}, {2000 * ms, "long"}, {3000 * ms, "long b"}, {time.Minute, ""}} {
		var got []string
		for _, q := range s.At(c.at) {
			got = append(got, q.Text)
		}
		if g := strings.Join(got, " "); g != c.want {
			t.Errorf("At(%v) = %q, want %q", c.at, g, c.want)
		}
	}
}

func TestLimits(t *testing.T) {
	srt := "00:00:01,000 --> 00:00:02,000\na\n\n00:00:03,000 --> 00:00:04,000\nb\n"
	for _, o := range []ReadOptions{{MaxBytes: 10}, {MaxCues: 1}} {
		_, err := ParseOptions(strings.NewReader(srt), &o)
		if !errors.Is(err, ErrTooLarge) || !errors.Is(err, media.ErrTooLarge) {
			t.Errorf("%+v: %v", o, err)
		}
	}
	if _, err := ParseOptions(strings.NewReader(srt), &ReadOptions{MaxBytes: -1, MaxCues: -1}); err != nil {
		t.Error(err)
	}
	for _, s := range []string{"", "not subtitles", "\x00\x01\x02"} {
		if _, err := Parse(strings.NewReader(s)); !errors.Is(err, ErrFormat) {
			t.Errorf("%q: %v", s, err)
		}
	}
	// A cue with very many styles keeps its text.
	s := parse(t, "00:00:01,000 --> 00:00:02,000\n"+strings.Repeat("<i>x</i>y", 4000)+"\n")
	if c := s.Cues[0]; len(c.Text) != 8000 || len(c.Runs) > maxCueRuns {
		t.Error(len(c.Text), len(c.Runs))
	}
}

func decode(t *testing.T, tr media.Track, p media.Packet) []Cue {
	t.Helper()
	d, err := NewDecoder(tr)
	if err != nil {
		t.Fatal(err)
	}
	cues, err := d.Decode(p)
	if err != nil {
		t.Fatal(err)
	}
	return cues
}

func box(name string, body ...string) string {
	b := strings.Join(body, "")
	n := len(b) + 8
	return string([]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}) + name + b
}

func TestDecoder(t *testing.T) {
	text := media.Track{Codec: media.CodecText, Timescale: 1000}
	c := decode(t, text, media.Packet{PTS: 1000, Duration: 500, Data: []byte("a <b>b</b>")})
	check(t, c, shot{1000 * ms, 1500 * ms, "a b"})
	// No duration: the cue stays for a while.
	check(t, decode(t, text, media.Packet{PTS: 1000, Data: []byte("a")}), shot{1000 * ms, 6000 * ms, "a"})

	ass := media.Track{Codec: media.CodecASS, Timescale: 1000, CodecPrivate: []byte(script[:strings.Index(script, "Comment:")])}
	c = decode(t, ass, media.Packet{PTS: 2000, Duration: 1000, Data: []byte(`7,2,Sign,,0,0,0,,{\i1}one, two`)})
	check(t, c, shot{2000 * ms, 3000 * ms, "one, two"})
	if c[0].Layer != 2 || c[0].Align != Top || !c[0].Runs[0].Italic || c[0].Runs[0].Font != "Verdana" {
		t.Errorf("%+v", c[0])
	}

	// MP4 timed text: a red bold second word, by characters, and the
	// empty sample of a pause.
	entry := box("tx3g", strings.Repeat("\x00", 8),
		"\x00\x00\x00\x00", "\x01\xff", "\x00\x00\x00\x00", strings.Repeat("\x00", 8),
		"\x00\x00\x00\x00\x00\x01\x00\x12\xff\xff\xff\xff")
	tx := media.Track{Codec: media.CodecText, Timescale: 1000, CodecPrivate: []byte(entry)}
	styl := box("styl", "\x00\x01", "\x00\x03\x00\x06\x00\x01\x01\x12\xff\x00\x00\xff")
	c = decode(t, tx, media.Packet{PTS: 0, Duration: 2000, Data: []byte("\x00\x07né two" + styl)})
	check(t, c, shot{0, 2000 * ms, "né two"})
	want := []Run{{Text: "né "}, {Text: "two", Style: Style{Bold: true, Color: color.NRGBA{255, 0, 0, 255}}}}
	if c[0].Align != Bottom || !reflect.DeepEqual(c[0].Runs, want) {
		t.Errorf("%v %+v", c[0].Align, c[0].Runs)
	}
	if c := decode(t, tx, media.Packet{Duration: 100, Data: []byte{0, 0}}); c != nil {
		t.Error(c)
	}

	vtt := media.Track{Codec: media.CodecWebVTT, Timescale: 1000}
	// D_WEBVTT: name, settings, text.
	c = decode(t, vtt, media.Packet{Duration: 1000, Data: []byte("name\nalign:start\n<i>hi</i>")})
	check(t, c, shot{0, 1000 * ms, "hi"})
	if c[0].Align != BottomLeft {
		t.Error(c[0].Align)
	}
	// S_TEXT/WEBVTT: the text.
	vtt2 := vtt
	vtt2.CodecPrivate = []byte("WEBVTT\n")
	check(t, decode(t, vtt2, media.Packet{Duration: 1000, Data: []byte("one\ntwo\nthree")}), shot{0, 1000 * ms, "one\ntwo\nthree"})
	// MP4: boxes.
	sample := box("vttc", box("sttg", "line:0"), box("payl", "up")) + box("vttc", box("payl", "down"))
	c = decode(t, vtt, media.Packet{Duration: 1000, Data: []byte(sample)})
	check(t, c, shot{0, 1000 * ms, "up"}, shot{0, 1000 * ms, "down"})
	if c[0].Align != Top {
		t.Error(c[0].Align)
	}
	if c := decode(t, vtt, media.Packet{Duration: 1000, Data: []byte(box("vtte"))}); c != nil {
		t.Error(c)
	}

	for _, codec := range []string{media.CodecPGS, media.CodecVobSub, "images", ""} {
		if _, err := NewDecoder(media.Track{Codec: codec, Timescale: 1000}); !errors.Is(err, media.ErrUnsupported) || !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("%q: %v", codec, err)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte("1\n00:00:01,000 --> 00:00:02,000\n<i>a</i> {\\an8}<font color=red>b\n"))
	f.Add([]byte("WEBVTT\n\nx\n00:01.000 --> 00:02.000 line:-2 position:3%\n<c.red>a&amp;</c><ruby>b<rt>c</ruby>\n"))
	f.Add([]byte(script))
	f.Add([]byte("[Events]\nDialogue: 0,0:00:01.00,0:00:02.00,Default,,0,0,0,,{\\pos(1,2)\\p1}m 0 0 l 9 0 9 9"))
	f.Fuzz(func(t *testing.T, data []byte) {
		s, err := ParseOptions(strings.NewReader(string(data)), &ReadOptions{MaxBytes: 1 << 20, MaxCues: 1000})
		if err != nil {
			return
		}
		for _, c := range s.Cues {
			checkCue(t, c)
		}
		if len(s.Cues) > 0 {
			s.At(s.Cues[0].Start)
		}
	})
}

func checkCue(t *testing.T, c Cue) {
	t.Helper()
	if c.Text == "" && !c.drawn() || c.End <= c.Start || c.Align < 1 || c.Align > 9 {
		t.Fatalf("bad cue %+v", c)
	}
	if c.Runs == nil {
		return
	}
	var all strings.Builder
	for _, r := range c.Runs {
		all.WriteString(r.Text)
	}
	if all.String() != c.Text {
		t.Fatalf("runs %q of text %q", all.String(), c.Text)
	}
}

func FuzzDecode(f *testing.F) {
	f.Add(uint8(0), []byte("<i>a</i>"), []byte{})
	f.Add(uint8(1), []byte("\x00\x02hi\x00\x00\x00\x16styl\x00\x01\x00\x00\x00\x02\x00\x01\x01\x12\xff\x00\x00\xff"), []byte(box("tx3g", strings.Repeat("\x00", 38))))
	f.Add(uint8(2), []byte(box("vttc", box("payl", "up"))), []byte("WEBVTT"))
	f.Add(uint8(3), []byte(`1,0,Sign,,0,0,0,,{\pos(1,2)\fs+2}x`), []byte(script))
	f.Fuzz(func(t *testing.T, kind uint8, data, private []byte) {
		codec := []string{media.CodecText, media.CodecText, media.CodecWebVTT, media.CodecASS}[kind%4]
		d, err := NewDecoder(media.Track{Codec: codec, Timescale: 1000, CodecPrivate: private})
		if err != nil {
			return
		}
		cues, err := d.Decode(media.Packet{Duration: 10, Data: data})
		if err != nil {
			return
		}
		for _, c := range cues {
			checkCue(t, c)
		}
	})
}

// A script's sizes stay numbers that a program can draw with, however the
// tags pile up and however small a picture the script claims.
func TestASSSizeBounded(t *testing.T) {
	for _, resY := range []string{"288", "1e-300"} {
		in := "[Script Info]\nPlayResX: 384\nPlayResY: " + resY + "\n[V4+ Styles]\nFormat: Name, Fontsize\nStyle: Default,20\n[Events]\n" +
			"Dialogue: 0,0:00:01.00,0:00:02.00,Default,,0,0,0,,{" + strings.Repeat(`\fs+999`, 400) + "}big\n"
		s, err := Parse(strings.NewReader(in))
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range s.Cues[0].Runs {
			if !(r.Size >= 0 && r.Size <= maxSize) {
				t.Errorf("PlayResY %s: size %v", resY, r.Size)
			}
		}
	}
}

// Styles stay with their letters when most of a text is blanks that go.
func TestStylesBetweenBlanks(t *testing.T) {
	blanks := strings.Repeat(" ", 1000)
	d, err := NewDecoder(media.Track{Kind: media.KindSubtitle, Codec: media.CodecText, Timescale: 1000})
	if err != nil {
		t.Fatal(err)
	}
	cues, err := d.Decode(media.Packet{Duration: 1000, Data: []byte("<i>" + blanks + "</i>" + blanks + "a<b>b</b><font face=F>c" + blanks + "</font><u>" + blanks + "</u>")})
	if err != nil || len(cues) != 1 {
		t.Fatal(cues, err)
	}
	want := []Run{{Text: "a"}, {"b", Style{Bold: true}}, {"c", Style{Font: "F"}}}
	if c := cues[0]; c.Text != "abc" || !slices.Equal(c.Runs, want) {
		t.Errorf("%q %v", c.Text, c.Runs)
	}
}
