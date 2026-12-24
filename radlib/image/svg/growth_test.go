package svg

import (
	"encoding/base64"
	"encoding/binary"
	"os"
	"runtime"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

const colrPath = "testdata/resvg/fonts/NotoColorEmojiCOLR.subset.ttf"

// growingFont returns the font at path as a url() whose 'ccmp' feature
// turns r into n copies of its glyph.
func growingFont(t testing.TB, path string, r rune, n int) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Skip(err)
	}
	f, err := sfnt.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	be := binary.BigEndian
	var gsub []byte
	u16 := func(vs ...int) {
		for _, v := range vs {
			gsub = be.AppendUint16(gsub, uint16(v))
		}
	}
	id := int(f.GlyphIndex(r))
	u16(1, 0, 10, 30, 44) // the version and where the three lists are
	u16(1)
	gsub = append(gsub, "DFLT"...)
	u16(8, 4, 0, 0, 0xFFFF, 1, 0) // the default language has feature 0
	u16(1)
	gsub = append(gsub, "ccmp"...)
	u16(8, 0, 1, 0)       // it has lookup 0
	u16(1, 4, 2, 0, 1, 8) // of type 2, with one subtable
	u16(1, 8, 1, 14, 1, 1, id, n)
	for range n {
		u16(id)
	}
	// The table goes at the end of the file, and the directory's entry for
	// GSUB, or for one that is not needed, says so.
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	entry := -1
	for i := range int(be.Uint16(b[4:])) {
		switch e := 12 + 16*i; string(b[e : e+4]) {
		case "GSUB":
			entry = e
		case "GPOS", "GDEF":
			if entry < 0 {
				entry = e
			}
		}
	}
	if entry < 0 {
		t.Fatal("no table to replace")
	}
	copy(b[entry:], "GSUB")
	be.PutUint32(b[entry+8:], uint32(len(b)))
	be.PutUint32(b[entry+12:], uint32(len(gsub)))
	b = append(b, gsub...)
	return "url(data:font/ttf;base64," + base64.StdEncoding.EncodeToString(b) + ")"
}

// A font that makes thousands of glyphs of each character takes a bounded
// amount of memory for the whole document, however the text is cut up
// (#314).
func TestTextGrowth(t *testing.T) {
	const chars = 256
	build := func(path string, r rune, n int, opts *Options) (doc *Document, alloc uint64) {
		t.Helper()
		// An x for each character makes each a text chunk.
		body := `<style>` + face("X", growingFont(t, path, r, n)) + `</style><text font-family="X" x="` +
			strings.Repeat("1 ", chars) + `">` + strings.Repeat(string(r), chars) + `</text>`
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		doc = onlyFonts(t, body, opts)
		runtime.ReadMemStats(&m1)
		return doc, m1.TotalAlloc - m0.TotalAlloc
	}
	for _, tc := range []struct {
		name, path string
		r          rune
	}{
		{"outlines", dejavuPath, 'H'},
		{"colour glyphs", colrPath, '🐶'},
	} {
		doc, alloc := build(tc.path, tc.r, 16000, nil)
		if len(textGroups(doc)) == 0 {
			t.Errorf("%s: no text", tc.name)
		}
		// Without a bound on glyphs this is 2.6 and 5.3 GB, and up to 0.8 GB
		// of it is in use at once.
		if alloc > 600<<20 {
			t.Errorf("%s: allocated %d MB for %d characters", tc.name, alloc>>20, chars)
		}
	}
	// The bound is on the glyphs, and a negative MaxTextChars lifts it.
	const each = 1000
	doc, _ := build(colrPath, '🐶', each, &Options{MaxNodes: -1})
	if n := countNodes(doc.Root); n > defaultMaxTextChars+chars*4+each || n < defaultMaxTextChars/2 {
		t.Errorf("%d nodes, want about %d", n, defaultMaxTextChars)
	}
	doc, _ = build(colrPath, '🐶', each, &Options{MaxNodes: -1, MaxTextChars: -1})
	if n := countNodes(doc.Root); n < chars*each {
		t.Errorf("without a limit: %d nodes, want %d", n, chars*each)
	}
}
