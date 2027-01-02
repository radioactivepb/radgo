package subtitle

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

// The events of a script and those of a Matroska track keep what package ass
// draws from.
func TestASSEvent(t *testing.T) {
	const header = "[Script Info]\nPlayResX: 640\n\n[V4+ Styles]\nFormat: Name, Fontsize\nStyle: Sign, 40\n"
	const events = "\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n"
	check := func(what string, c Cue, order int) {
		t.Helper()
		e := c.ASS
		if e == nil || e.Script == nil {
			t.Fatalf("%s: no event", what)
		}
		got := *e
		got.Script = nil
		want := ASSEvent{ReadOrder: order, Layer: 3, Style: "Sign", Name: "Ann", MarginL: 1, MarginR: 2, MarginV: 4,
			Effect: "Banner;5", Text: `{\pos(1,2)}a, b`}
		if got != want {
			t.Errorf("%s: %+v, want %+v", what, got, want)
		}
		if c.Text != "a, b" {
			t.Errorf("%s: text %q", what, c.Text)
		}
	}

	// Fonts of 3 and 4 bytes.
	s := parse(t, header+"\n[Fonts]\nfontname: a_0.ttf\n!1)$\nfontname: b.ttf\n!1)$!1\n"+events+
		"Dialogue: 0,0:00:01.00,0:00:02.00,Sign,,0,0,0,,first\n"+
		`Dialogue: 3,0:00:01.00,0:00:02.00,Sign,Ann,1,2,4,Banner;5,{\pos(1,2)}a, b`+"\n")
	if len(s.Cues) != 2 {
		t.Fatal(len(s.Cues), "cues")
	}
	check("file", s.Cues[1], 1)
	fonts := s.Cues[0].ASS.Script.Fonts
	if len(fonts) != 2 || fonts[0].Name != "a_0.ttf" || string(fonts[0].Data) != "\x01\x02\x03" ||
		fonts[1].Name != "b.ttf" || string(fonts[1].Data) != "\x01\x02\x03\x01" {
		t.Errorf("fonts %q", fonts)
	}

	track := media.Track{Codec: media.CodecASS, Timescale: 1000, CodecPrivate: []byte(header + events)}
	cues := decode(t, track, media.Packet{PTS: 1000, Duration: 1000,
		Data: []byte(`17,3,Sign,Ann,1,2,4,Banner;5,{\pos(1,2)}a, b`)})
	if len(cues) != 1 || cues[0].Start != time.Second {
		t.Fatalf("%+v", cues)
	}
	check("track", cues[0], 17)
}

// A line of a font can look like the head of a section: it begins with [ and
// ends with ].
func TestASSFontLines(t *testing.T) {
	data := make([]byte, 3*20*8)
	for i := range data {
		data[i] = byte(i * 7)
	}
	copy(data[3*20:], []byte{58<<2 | 1}) // [
	data[2*3*20-1] = 60                  // ]
	var b strings.Builder
	for i := 0; i < len(data); i += 3 {
		if i > 0 && i%60 == 0 {
			b.WriteByte('\n')
		}
		v := uint(data[i])<<16 | uint(data[i+1])<<8 | uint(data[i+2])
		for k := 18; k >= 0; k -= 6 {
			b.WriteByte(byte(v>>k&63) + 33)
		}
	}
	text := b.String()
	if line := strings.Split(text, "\n")[1]; line[0] != '[' || line[len(line)-1] != ']' {
		t.Fatalf("the line is %q", line)
	}
	s := parse(t, "[Script Info]\nScriptType: v4.00+\n\n[Fonts]\nfontname: a.ttf\n"+text+
		"\n\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n"+
		"Dialogue: 0,0:00:01.00,0:00:02.00,Default,,0,0,0,,first\n")
	if len(s.Cues) != 1 || len(s.Cues[0].ASS.Script.Fonts) != 1 {
		t.Fatalf("%d cues", len(s.Cues))
	}
	if got := s.Cues[0].ASS.Script.Fonts[0].Data; !bytes.Equal(got, data) {
		t.Errorf("the font has %d bytes, want %d", len(got), len(data))
	}
}

// Cues that show nothing are left out, those with a shape are not.
func TestASSOnlyShapes(t *testing.T) {
	line := func(text string) string { return "Dialogue: 0,0:00:01.00,0:00:02.00,Default,,0,0,0,," + text + "\n" }
	s := parse(t, "[Script Info]\nScriptType: v4.00+\n\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n"+
		line(`{\pos(1,2)}`)+line(`{\p0\pbo3}`)+line(`{\pos(1,2)\p1}m 0 0 l 9 0 9 9`))
	if len(s.Cues) != 1 || s.Cues[0].Text != "" || s.Cues[0].ASS.ReadOrder != 2 {
		t.Errorf("%d cues: %+v", len(s.Cues), s.Cues)
	}
}
