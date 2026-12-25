package pdfcanvas

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"regexp"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

// restrict returns a copy of a font file whose OS/2 fsType says restricted
// license embedding.
func restrict(t *testing.T, b []byte) []byte {
	t.Helper()
	be := binary.BigEndian
	out := bytes.Clone(b)
	for i := range int(be.Uint16(out[4:])) {
		if rec := out[12+16*i:]; string(rec[:4]) == "OS/2" {
			be.PutUint16(out[be.Uint32(rec[8:])+8:], 0x0002)
			return out
		}
	}
	t.Fatal("the test font has no OS/2 table")
	return nil
}

// Issue #293: a font whose license forbids embedding is not embedded. Its
// glyphs are drawn as paths with their text kept, so that printed text
// stays sharp, and copies as it would with the font embedded: the same
// characters in the same boxes, which is what viewers make words of.
func TestDrawGlyphsRestrictedFont(t *testing.T) {
	read := func(name string) []byte {
		b, err := os.ReadFile("../../text/testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	parse := func(b []byte) *text.Font {
		f, err := text.ParseCollection(b, 0)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	dejavu := read("dejavu.ttf")
	free, restricted := parse(dejavu), parse(restrict(t, dejavu))
	inter, cjk := parse(read("inter.otf")), parse(read("cjk-vf.ttc"))

	// draw draws src as widgets do and returns the file and its page.
	draw := func(t *testing.T, src string, fonts ...*text.Font) ([]byte, *pdf.Page) {
		var buf bytes.Buffer
		w := pdf.NewWriter(&buf, &pdf.WriterOptions{NoCompress: true})
		c := NewDocument(w).NewCanvas(w.NewPage(pdf.A4), &Options{Resolution: 1})
		text.NewRenderer().DrawString(c, text.NewFace(20, fonts...), src, 20, 40, gfx.RGB(0, 0, 0))
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		rd, err := pdf.Open(bytes.NewReader(buf.Bytes()), int64(buf.Len()), nil)
		if err != nil {
			t.Fatal(err)
		}
		pg, err := rd.Page(0)
		if err != nil {
			t.Fatal(err)
		}
		return buf.Bytes(), pg
	}
	fontName := regexp.MustCompile(`/FontName ?/[A-Z]{6}\+([^ />]+)`)

	for _, tc := range []struct {
		name, src    string
		before, rest []*text.Font // around the DejaVu Sans
		embedded     string       // the other font expected in the file
	}{
		{name: "latin", src: "Hello, fill World! AV To. iii"},
		{name: "after-embedded-font", src: "abc אבג def", before: []*text.Font{inter}, embedded: "Inter"},
		{name: "before-cff2-font", src: "fill 日日 ill", rest: []*text.Font{cjk}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fonts := func(f *text.Font) []*text.Font {
				return append(append(append([]*text.Font(nil), tc.before...), f), tc.rest...)
			}
			file, pg := draw(t, tc.src, fonts(restricted)...)
			if bytes.Contains(file, []byte("/Image")) {
				t.Error("the PDF holds an image: the glyphs were rasterized")
			}
			var other bool
			for _, m := range fontName.FindAllSubmatch(file, -1) {
				switch name := string(m[1]); {
				case strings.HasPrefix(name, "DejaVu"):
					t.Errorf("the restricted font is embedded as %s", name)
				case tc.embedded != "" && strings.HasPrefix(name, tc.embedded):
					other = true
				case name != "RadUIText":
					t.Errorf("unexpected font %s", name)
				}
			}
			if tc.embedded != "" && !other {
				t.Errorf("%s is not embedded", tc.embedded)
			}
			content, err := pg.Contents()
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(content, []byte(" Do\n")) || !bytes.Contains(file, []byte("/Subtype /Form")) {
				t.Errorf("no glyph outlines in the content:\n%s", content)
			}
			got, err := pg.Text()
			if err != nil {
				t.Fatal(err)
			}
			if got = strings.TrimSpace(got); got != tc.src {
				t.Errorf("page text %q, want %q", got, tc.src)
			}
			chars, err := pg.Chars()
			if err != nil {
				t.Fatal(err)
			}
			_, pg = draw(t, tc.src, fonts(free)...)
			want, err := pg.Chars()
			if err != nil {
				t.Fatal(err)
			}
			if len(chars) != len(want) {
				t.Fatalf("%d characters, %d with the font embedded", len(chars), len(want))
			}
			for i, c := range chars {
				if w := want[i]; c.Text != w.Text || math.Abs(c.X0-w.X0) > 0.1 || math.Abs(c.X1-w.X1) > 0.1 {
					t.Errorf("character %d is %q at %.2f to %.2f, with the font embedded %q at %.2f to %.2f", i, c.Text, c.X0, c.X1, w.Text, w.X0, w.X1)
				}
			}
		})
	}
}
