package dwg

import (
	"bytes"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/cad/drawing"
	"git.radon.win/radon/radlib-go/cad/dxf"
)

// Characters beyond U+FFFF are stored as a surrogate pair of \U+XXXX
// escapes, byte for byte as cad/dxf writes them for R2000, so cad/dxf
// reads the same string back (issue #93).
func TestNonBMPEscape(t *testing.T) {
	const s = "a😀b𝄞"
	const want = `a\U+D83D\U+DE00b\U+D834\U+DD1E`
	if got := string(escape(s)); got != want {
		t.Fatalf("escape(%q) = %q, want %q", s, got, want)
	}
	d := &drawing.Drawing{
		Layers:   []drawing.Layer{{Name: "L😀"}},
		Entities: []drawing.Entity{&drawing.Text{Style: drawing.Style{Layer: "L😀"}, Height: 1, Value: s}},
	}
	got, _ := roundTrip(t, d)
	// The test reader returns the stored escapes; once it decodes them
	// as cad/dxf does (issue #72), it returns s.
	te := got.Entities[0].(*drawing.Text)
	if te.Value != want && te.Value != s {
		t.Fatalf("stored TEXT %q, want %q", te.Value, want)
	}
	// cad/dxf writes the same bytes for R2000 and reads them back as s.
	var buf bytes.Buffer
	if err := dxf.Write(&buf, d, &dxf.Options{Version: dxf.R2000}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "\n"+want+"\r\n") && !strings.Contains(buf.String(), "\n"+want+"\n") {
		t.Fatalf("cad/dxf R2000 output does not hold %q", want)
	}
	dd, err := dxf.Read(&buf, nil)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, e := range dd.Entities {
		if e, ok := e.(*drawing.Text); ok && e.Value == s {
			found = true
		}
	}
	if !found {
		t.Fatalf("cad/dxf read back %v, want TEXT %q", dd.Entities, s)
	}
}

// The EED string of a text style is never cut inside a surrogate pair.
func TestEEDCutSurrogatePair(t *testing.T) {
	for pad := 0; pad < 16; pad++ {
		s := escape(strings.Repeat("a", 240+pad) + "😀😀")
		n := eedCut(s, 255)
		got := string(s[:n])
		if strings.Count(got, `\U+D83D`) != strings.Count(got, `\U+DE00`) {
			t.Fatalf("pad %d: pair split in %q", pad, got[len(got)-14:])
		}
		if n < 255-13 { // a pair is 14 bytes
			t.Fatalf("pad %d: cut at %d, too early", pad, n)
		}
	}
}
