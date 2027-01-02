package subtitle

import (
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
