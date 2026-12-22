package emojipicker

import (
	"runtime"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/unicode/emoji"
	"git.radon.win/radon/radgo/radui/text"
)

func TestCanDrawTestFont(t *testing.T) {
	font, err := text.Open("../../text/testdata/colr.ttf", 0)
	if err != nil {
		t.Fatal(err)
	}
	f := text.NewFace(24, font)
	color, plain := 0, 0
	for r := 'A'; r <= 'Z'; r++ {
		id := font.Sfnt().GlyphIndex(r)
		if id == 0 {
			continue
		}
		want := font.IsColorGlyph(id)
		if got := CanDraw(f, string(r)); got != want {
			t.Errorf("CanDraw(%q) = %v, want %v", r, got, want)
		}
		if want {
			color++
		} else {
			plain++
		}
	}
	if color == 0 || plain == 0 {
		t.Fatalf("test font has %d colour and %d plain letters; want both", color, plain)
	}
	// A sequence that shapes to the glyph of its first code point (the
	// tags are dropped as default-ignorable) is not drawn.
	for r := 'A'; r <= 'Z'; r++ {
		if id := font.Sfnt().GlyphIndex(r); id != 0 && font.IsColorGlyph(id) {
			if CanDraw(f, string(r)+"\U000E0067\U000E007F") {
				t.Errorf("%q with tags drew as one glyph", r)
			}
			if !CanDraw(f, string(r)+"\uFE0F") {
				t.Errorf("%q with VS16 not drawn", r)
			}
			break
		}
	}
	if CanDraw(f, "AA") {
		t.Error("two glyphs drawn as one")
	}
	if CanDraw(f, "") || CanDraw(nil, "A") {
		t.Error("empty string or nil face")
	}
	if CanDraw(f, "\u263A") {
		t.Error("a code point the font lacks")
	}
}

// The system-font check: it runs where an emoji font is installed and
// logs the coverage, so a drop shows in the CI log.
func TestCanDrawSystemFonts(t *testing.T) {
	fs, err := text.SystemFonts(400)
	if err != nil {
		t.Skip("no system fonts:", err)
	}
	f := text.NewFace(26, fs...)
	if !CanDraw(f, "\U0001F600") {
		t.Skip("no colour emoji font installed")
	}
	// What the desktop's own emoji font lets the shaper draw as one
	// glyph. Apple Color Emoji joins sequences with a morx table, which
	// font/shape does not read. Segoe UI Emoji has no flags (only the two
	// letters) and builds families from several glyphs. The picker hides
	// what is false here, so an answer that turns true is news too.
	mac, win := runtime.GOOS == "darwin", runtime.GOOS == "windows"
	for _, c := range []struct {
		name, s string
		want    bool
	}{
		{"grinning face", "\U0001F600", true},
		{"smiling face with VS16", "\u263A\uFE0F", true},
		{"skin tone", "\U0001F44D\U0001F3FD", !mac},
		{"family", "\U0001F468\u200D\U0001F469\u200D\U0001F467", !mac && !win},
		{"keycap", "#\uFE0F\u20E3", !mac},
		{"flag", "\U0001F1FA\U0001F1F8", !mac && !win},
	} {
		if got := CanDraw(f, c.s); got != c.want {
			r := f.Shape(c.s, false)
			t.Errorf("%s: CanDraw(%q) = %v, want %v (%d glyphs: %+v)", c.name, c.s, got, c.want, len(r.Glyphs), r.Glyphs)
		}
	}
	if CanDraw(f, "\U0001F600\u200D\U0001F431") { // a made-up ZWJ pair
		t.Error("a made-up ZWJ sequence drew as one glyph")
	}
	if CanDraw(f, "\U0001F600\U000E0067\U000E007F") { // a made-up tag sequence
		t.Error("a made-up tag sequence drew as one glyph")
	}
	start := time.Now()
	total, drawn := 0, 0
	fl := newFilter(nil)
	fl.setFace(f)
	for _, g := range pickGroups() {
		for _, e := range g.Emoji() {
			total++
			if fl.ok(e) {
				drawn++
			}
		}
	}
	t.Logf("system fonts draw %d of %d base emoji in %v", drawn, total, time.Since(start))
}

func TestFilter(t *testing.T) {
	calls := 0
	fl := newFilter(func(e *emoji.Emoji) bool { calls++; return e.Group().Name() != "Flags" })
	grin, flag := emoji.Lookup("\U0001F600"), emoji.Lookup("\U0001F1FA\U0001F1F8")
	for range 3 {
		if !fl.ok(grin) || fl.ok(flag) || fl.ok(nil) {
			t.Fatal("Show answers")
		}
	}
	if calls != 2 {
		t.Fatalf("Show called %d times, want 2 (answers kept)", calls)
	}
	// Without Show and without a face nothing is offered, and nothing
	// is kept, so a face set later decides.
	fl = newFilter(nil)
	if fl.ok(grin) || len(fl.known) != 0 {
		t.Fatal("offered without a face")
	}
	font, err := text.Open("../../text/testdata/colr.ttf", 0)
	if err != nil {
		t.Fatal(err)
	}
	fl.setFace(text.NewFace(20, font))
	if fl.ok(grin) || len(fl.known) != 1 {
		t.Fatal("the test font has no emoji")
	}
	fl.setFace(text.NewFace(30, font))
	if len(fl.known) != 0 {
		t.Fatal("a new face kept the CanDraw answers")
	}
}
