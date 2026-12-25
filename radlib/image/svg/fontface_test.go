package svg

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/compress/brotli"
	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
)

func dataFont(t testing.TB, path, mime string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Skip(err)
	}
	return "url(data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(b) + ")"
}

const (
	dejavuPath = "../../font/shape/testdata/dejavu-shape.ttf"
	monoPath   = "../../font/shape/testdata/jbmono-calt.ttf"
	variePath  = "../../font/shape/testdata/notosans-vf-layout.ttf"
	cffPath    = "../../font/woff/testdata/cff.otf"
)

// faceNames lists the font family that draws each character of text,
// with the given font-family and attributes.
func faceNames(t *testing.T, fonts FontSource, css, family, attrs, text string) []string {
	t.Helper()
	if fonts == nil {
		fonts = NewFontSet(nil, nil)
	}
	root, err := ParseElement(strings.NewReader(textHead + `<style>` + css + `</style><text font-family="` + family + `" ` + attrs + `>` + text + `</text></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	c := &conv{opts: &Options{Fonts: fonts}, st: newStyler(root, &Options{}, &imageBudget{}), textChars: &n, img: &imageBudget{bytes: maxImageBytes}}
	s := c.st.style(root.children[1], c.st.style(root, nil))
	n = 1000
	d := c.collectText(root.children[1], s)
	c.positions(d)
	c.inherit(d)
	st := c.spanStyle(d, 0)
	var out []string
	for _, r := range text {
		name := "-"
		if f := c.runeFace(st, r, nil); f != nil && f.GlyphIndex(r) != 0 {
			name = f.Name(sfnt.NameFamily)
		}
		out = append(out, name)
	}
	return out
}

func face(family, url string, more ...string) string {
	return "@font-face{font-family:" + family + ";src:" + url + ";" + strings.Join(more, ";") + "}"
}

func TestFontFaceMatching(t *testing.T) {
	dv := dataFont(t, dejavuPath, "font/ttf")
	mono := dataFont(t, monoPath, "font/ttf")
	noto := dataFont(t, variePath, "font/ttf")
	const d, m, n = "DejaVu Sans", "JetBrains Mono", "Noto Sans"
	installed := testFonts(t)
	// The serif is not the first font that has the letters.
	monoSerif := NewFontSet(installed.fonts, &FontSetOptions{Generic: map[string][]string{"serif": {m}}})
	for _, tc := range []struct {
		name, css, family, attrs, text string
		fonts                          FontSource
		want                           []string
	}{
		{name: "a family of its own", css: face("X", mono), family: "X", text: "H", want: []string{m}},
		{name: "quoted, any case", css: face("'My  Font'", mono), family: "'my  font'", text: "H", want: []string{m}},
		{name: "before an installed font of the name", css: face("'DejaVu Sans'", mono), family: "DejaVu Sans", text: "H", fonts: installed, want: []string{m}},
		{name: "not the installed one for other characters", css: face("'DejaVu Sans'", mono, "unicode-range:U+48"), family: "DejaVu Sans, Noto Sans", text: "Ha", fonts: installed, want: []string{m, n}},
		{name: "list order, installed first", css: face("X", mono), family: "Noto Sans, X", text: "Ha1", fonts: installed, want: []string{m, n, m}},
		{name: "unicode-range", css: face("X", mono, "unicode-range:U+41-5A, U+3?") + face("Y", dv), family: "X, Y", text: "Ha1", want: []string{m, d, m}},
		{name: "later rules win", css: face("X", dv) + face("X", mono, "unicode-range:U+61"), family: "X", text: "Ha", want: []string{d, m}},
		{name: "a failed face falls back to an earlier one", css: face("X", dv) + face("X", "url(data:,x)"), family: "X", text: "H", want: []string{d}},
		{name: "many failed faces", css: face("X", dv) + face("X", mono, "unicode-range:U+61") + strings.Repeat(face("X", "url(data:,x)"), 100), family: "X", text: "HaH1a", want: []string{d, m, d, d, m}},
		{name: "only the best descriptors", css: face("X", dv, "font-weight:400", "unicode-range:U+48") + face("X", mono, "font-weight:700", "unicode-range:U+61") + face("Y", noto),
			family: "X, Y", attrs: `font-weight="700"`, text: "Aa", want: []string{n, m}},
		{name: "weight 400 takes 500 first", css: face("X", dv, "font-weight:300") + face("X", mono, "font-weight:500"), family: "X", text: "H", want: []string{m}},
		{name: "weight 500 falls below before above", css: face("X", dv, "font-weight:300") + face("X", mono, "font-weight:600"), family: "X", attrs: `font-weight="500"`, text: "H", want: []string{d}},
		{name: "weight above 500", css: face("X", dv, "font-weight:300") + face("X", mono, "font-weight:600"), family: "X", attrs: `font-weight="501"`, text: "H", want: []string{m}},
		{name: "weight ranges", css: face("X", dv, "font-weight:100 450") + face("X", mono, "font-weight:900 451"), family: "X", attrs: `font-weight="800"`, text: "H", want: []string{m}},
		{name: "stretch before weight", css: face("X", dv, "font-stretch:condensed", "font-weight:700") + face("X", mono, "font-width:125% 150%"), family: "X", attrs: `font-weight="700" font-stretch="expanded"`, text: "H", want: []string{m}},
		{name: "normal stretch takes narrower", css: face("X", dv, "font-stretch:condensed") + face("X", mono, "font-stretch:expanded"), family: "X", text: "H", want: []string{d}},
		{name: "italic", css: face("X", dv) + face("X", mono, "font-style:italic"), family: "X", attrs: `font-style="italic"`, text: "H", want: []string{m}},
		{name: "italic takes oblique next", css: face("X", dv, "font-style:oblique 20deg") + face("X", mono), family: "X", attrs: `font-style="italic"`, text: "H", want: []string{d}},
		{name: "a face that hardly leans is upright", css: face("X", dv, "font-style:oblique 0deg 10deg") + face("X", mono, "font-style:italic"), family: "X", attrs: `font-style="oblique"`, text: "H", want: []string{m}},
		{name: "a rule cannot take a generic family", css: face("'serif'", dv), family: "serif", text: "H", fonts: monoSerif, want: []string{m}},
		{name: "without a font the serif comes next", css: face("X", "url(data:,x)"), family: "X", text: "Ha", fonts: monoSerif, want: []string{m, m}},
		{name: "media rules", css: "@media screen{" + face("X", mono) + "}@media print{" + face("X", dv) + "}@supports (color:red){@layer a{" + face("Y", dv) + "}}", family: "X, Y", text: "H", want: []string{m}},
		{name: "unknown formats and tech are skipped", css: face("X", dv+" format('embedded-opentype'), "+dv+" tech(color-svg), url(data:,x), "+mono+" format(truetype) tech(variations)"), family: "X", text: "H", want: []string{m}},
		{name: "local needs the full name", css: face("X", "local('DejaVu'), local(NoSuch Face), local('JetBrains Mono Regular'), "+dv), family: "X", text: "H", fonts: installed, want: []string{m}},
		{name: "PostScript name", css: face("X", "local(JetBrainsMono-Regular)"), family: "X", text: "H", fonts: installed, want: []string{m}},
		{name: "invalid descriptors are ignored", css: face("X", mono, "font-weight:2000", "unicode-range:all", "font-style:sideways"), family: "X", text: "H", want: []string{m}},
		{name: "a family whose faces all fail", css: face("'DejaVu Sans'", "url(data:,x)"), family: "DejaVu Sans, Noto Sans", text: "a", fonts: installed, want: []string{n}},
		{name: "rule without src", css: "@font-face{font-family:'Noto Sans'}", family: "Noto Sans", text: "a", fonts: installed, want: []string{n}},
	} {
		if got := faceNames(t, tc.fonts, tc.css, tc.family, tc.attrs, tc.text); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// A character no face of a large group has does not ask each of them
// (#320): 8 families of 512 faces cost little more than of 1.
func TestFontFaceManyRanges(t *testing.T) {
	lookUp := func(faces int) time.Duration {
		var css strings.Builder
		req := FontRequest{Weight: 400, Stretch: 100}
		for f := range 8 {
			name := fmt.Sprintf("f%d", f)
			req.Families = append(req.Families, name)
			css.WriteString(face(name, "url(data:,)", "unicode-range:U+0-10FFFF"))
			css.WriteString(strings.Repeat(face(name, "url(data:,)", "unicode-range:U+1"), faces-1))
		}
		root, err := ParseElement(strings.NewReader(textHead + `<style>` + css.String() + `</style></svg>`))
		if err != nil {
			t.Fatal(err)
		}
		c := &conv{opts: &Options{Fonts: NewFontSet(nil, nil)}, st: newStyler(root, &Options{}, &imageBudget{}), img: &imageBudget{bytes: maxImageBytes}}
		fr := c.fontRules()
		start := time.Now()
		for r := range rune(30_000) {
			if f, _ := c.listFace(fr, req, 0x4E00+r, 0); f != nil {
				t.Fatalf("a face for %U", 0x4E00+r)
			}
		}
		return time.Since(start)
	}
	if one, many := lookUp(1), lookUp(512); many > 20*one+100*time.Millisecond {
		t.Errorf("512 faces in a family took %v, 1 took %v", many, one)
	}
}

// onlyFonts draws body with no fonts but the document's.
func onlyFonts(t *testing.T, body string, opts *Options) *Document {
	t.Helper()
	if opts == nil {
		opts = &Options{}
	}
	opts.Fonts = NewFontSet(nil, nil)
	return buildText(t, body, opts)
}

func TestFontFaceLoad(t *testing.T) {
	calls := map[string]int{}
	load := func(u string) ([]byte, error) {
		calls[u]++
		switch {
		case strings.HasSuffix(u, "/mono.ttf"):
			return os.ReadFile(monoPath)
		case strings.HasSuffix(u, ".woff"), strings.HasSuffix(u, ".woff2"):
			return os.ReadFile("../../font/woff/testdata/sub" + u[strings.LastIndex(u, "."):])
		}
		return nil, errors.New("not found")
	}
	body := `<style>` + face("X", "url(no.ttf), url('mono.ttf')") + face("Y", "url(no.ttf)") + face("Z", "url(unused.ttf)") +
		face("R", "url(range.ttf)", "unicode-range:U+4E00") + `</style>
<text y="50" font-family="X">Hi</text><text y="70" font-family="Y, R, X">Hi</text><text y="90" font-weight="bold" font-family="X">Hi</text>`
	doc := onlyFonts(t, body, &Options{Load: load, BaseURL: "http://example.com/a/doc.svg"})
	if n := len(textGroups(doc)); n != 3 {
		t.Errorf("%d texts drawn", n)
	}
	want := map[string]int{"http://example.com/a/no.ttf": 1, "http://example.com/a/mono.ttf": 1}
	if fmt.Sprint(calls) != fmt.Sprint(want) {
		t.Errorf("loads %v, want %v", calls, want)
	}
	for _, name := range []string{"sub.woff", "sub.woff2"} {
		doc = onlyFonts(t, `<style>`+face("W", "url("+name+") format('"+name[4:]+"')")+`</style><text y="50" font-size="40" font-family="W">H</text>`, &Options{Load: load})
		if ink(doc) == 0 {
			t.Errorf("%s: nothing drawn", name)
		}
	}
	// Without Load only data: URLs work.
	doc = onlyFonts(t, `<style>`+face("X", "url(mono.ttf)")+`</style><text y="50" font-family="X">H</text>`, nil)
	if len(textGroups(doc)) != 0 {
		t.Error("loaded without Load")
	}
}

// TestFontFaceSheets checks rules from Options.Sheets, whose URLs are
// relative to the sheet.
func TestFontFaceSheets(t *testing.T) {
	sheet := cascade.NewSheet(face("X", "url(f/mono.ttf)"), cascade.Author)
	sheet.URL = "http://example.com/css/site.css"
	var got []string
	doc := onlyFonts(t, `<text y="50" font-family="X">H</text>`, &Options{Sheets: []*cascade.Sheet{sheet}, BaseURL: "http://example.com/page", Load: func(u string) ([]byte, error) {
		got = append(got, u)
		return os.ReadFile(monoPath)
	}})
	if len(textGroups(doc)) != 1 || !slices.Equal(got, []string{"http://example.com/css/f/mono.ttf"}) {
		t.Errorf("loads %q, %d texts", got, len(textGroups(doc)))
	}
}

// TestFontFaceImage checks that an SVG used as an image has its own
// rules, loads only data: URLs, and gets no rules from outside.
func TestFontFaceImage(t *testing.T) {
	draw := func(inner, outer string) float64 {
		img := `<svg xmlns="http://www.w3.org/2000/svg" width="200" height="100"><style>` + inner + `</style><text y="70" font-size="60" font-family="X">H</text></svg>`
		doc := onlyFonts(t, `<style>`+outer+`</style><image width="200" height="100" href="data:image/svg+xml;base64,`+base64.StdEncoding.EncodeToString([]byte(img))+`"/>`,
			&Options{Load: func(string) ([]byte, error) { return os.ReadFile(monoPath) }})
		return ink(doc)
	}
	mono := dataFont(t, monoPath, "font/ttf")
	if draw(face("X", mono), "") == 0 {
		t.Error("a data: font in an image was not drawn")
	}
	if draw(face("X", "url(mono.ttf)"), "") != 0 {
		t.Error("an image loaded a font")
	}
	if draw("", face("X", mono)) != 0 {
		t.Error("an image got the document's rules")
	}
	// The same request in both documents keeps each one's faces.
	img := `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100"><style>` + face("X", mono) + `</style><text y="70" font-size="60" font-family="X">H</text></svg>`
	both := onlyFonts(t, `<style>`+face("X", dataFont(t, dejavuPath, "font/ttf"))+`</style><text x="100" y="70" font-size="60" font-family="X">H</text><image width="100" height="100" href="data:image/svg+xml;base64,`+base64.StdEncoding.EncodeToString([]byte(img))+`"/>`, nil)
	ps := textGroups(both)
	if len(ps) != 1 {
		t.Fatalf("%d texts", len(ps))
	}
	var inner *Image
	for _, ch := range both.Root.Children[0].(*Group).Children {
		if im, ok := ch.(*Image); ok {
			inner = im
		}
	}
	if inner == nil {
		t.Fatal("no image")
	}
	a, b := ps[0].Children[0].(*Path).Data.Bounds(), textGroups(inner.SVG)[0].Children[0].(*Path).Data.Bounds()
	if a.W == b.W {
		t.Errorf("both draw H %v wide", a.W)
	}
}

// TestFontFaceHostile checks broken fonts and rule sets made to be slow.
func TestFontFaceHostile(t *testing.T) {
	good, err := os.ReadFile(dejavuPath)
	if err != nil {
		t.Skip(err)
	}
	r := rand.New(rand.NewPCG(3, 4))
	draw := func(b []byte) {
		css := face("X", "url(data:font/ttf;base64,"+base64.StdEncoding.EncodeToString(b)+")")
		onlyFonts(t, `<style>`+css+`</style><text y="50" font-weight="bold" font-family="X">Hello</text>`, nil).Rasterize(20, 20)
	}
	for _, path := range []string{dejavuPath, "../../font/woff/testdata/sub.woff", "../../font/woff/testdata/sub.woff2"} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for range 40 {
			draw(b[:r.IntN(len(b))+1])
			c := slices.Clone(b)
			for range 1 + r.IntN(20) {
				c[r.IntN(min(len(c), 1<<r.IntN(17)+1))] = byte(r.Uint32())
			}
			draw(c)
		}
	}

	start := time.Now()
	var b strings.Builder
	b.WriteString(`<style>`)
	for i := range 100_000 {
		fmt.Fprintf(&b, "@font-face{font-family:X;src:url(%d.ttf);unicode-range:U+%X}", i, 0x4E00+i%5000)
	}
	b.WriteString(face("R", dataFont(t, dejavuPath, "font/ttf"), "unicode-range:"+strings.Repeat("U+41,U+48,", 50_000)+"U+61"))
	b.WriteString(`</style><text y="50" font-family="X, R">Ha`)
	for i := range 5000 {
		b.WriteRune(rune(0x4E00 + i))
	}
	b.WriteString(`</text>`)
	loads := 0
	doc := onlyFonts(t, b.String(), &Options{Load: func(string) ([]byte, error) { loads++; return good[:100], nil }})
	if len(textGroups(doc)) != 1 || loads > maxFontLoads {
		t.Errorf("%d texts, %d loads", len(textGroups(doc)), loads)
	}
	if d := time.Since(start); d > 30*time.Second {
		t.Errorf("took %v", d)
	}
	t.Log("100,000 rules and ranges:", time.Since(start))
}

// woff2Zeros is a WOFF2 file with one table of n zero bytes, whose header
// does not say how large the font is. n is 128 to 16383.
func woff2Zeros(t *testing.T, n int) []byte {
	t.Helper()
	comp, err := brotli.Encode(make([]byte, n), nil)
	if err != nil {
		t.Fatal(err)
	}
	f := make([]byte, 48, 64+len(comp))
	copy(f, "wOF2")
	binary.BigEndian.PutUint32(f[4:], 0x00010000)
	binary.BigEndian.PutUint16(f[12:], 1) // tables
	binary.BigEndian.PutUint32(f[20:], uint32(len(comp)))
	f = append(f, 0, byte(n>>7|0x80), byte(n&0x7f)) // cmap, not transformed, of n bytes
	f = append(f, comp...)
	for len(f)%4 != 0 {
		f = append(f, 0)
	}
	binary.BigEndian.PutUint32(f[8:], uint32(len(f)))
	return f
}

// TestFontFaceBudget checks that fonts count against the byte budget,
// packed and unpacked, and against the faces a document may open.
func TestFontFaceBudget(t *testing.T) {
	packed, err := os.ReadFile("../../font/woff/testdata/sub.woff2")
	if err != nil {
		t.Skip(err)
	}
	n := 0
	for _, tc := range []struct {
		left int64
		ok   bool
	}{{maxImageBytes, true}, {int64(len(packed)) - 1, false}, {int64(len(packed)), false}, {int64(len(packed)) + 100, false}} {
		c := &conv{img: &imageBudget{bytes: tc.left}, textChars: &n}
		if f := c.parseFont(packed); (f != nil) != tc.ok {
			t.Errorf("%d bytes left: loaded %v", tc.left, f != nil)
		}
		if c.img.bytes < 0 || tc.ok && c.img.bytes >= tc.left-int64(len(packed)) {
			t.Errorf("%d bytes left: %d after", tc.left, c.img.bytes)
		}
	}
	// A font that claims more than what is left is turned down unread:
	// only the file counts (#320). One that claims to fit and unpacks to
	// more takes half of what is left.
	for _, tc := range []struct {
		name       string
		font       []byte
		left, want int64
	}{
		{"larger than what is left", packed, 100, 100},
		{"claims nothing", woff2Zeros(t, 4000), 4010, 2005},
		{"claims nothing, one byte left", woff2Zeros(t, 4000), 1, 0},
	} {
		c := &conv{img: &imageBudget{bytes: int64(len(tc.font)) + tc.left}, textChars: &n}
		if f := c.parseFont(tc.font); f != nil || c.img.bytes != tc.want {
			t.Errorf("%s: loaded %v, %d bytes left, want %d", tc.name, f != nil, c.img.bytes, tc.want)
		}
	}
	var css, texts strings.Builder
	mono := dataFont(t, monoPath, "font/ttf")
	for i := range 2 * maxFaces {
		css.WriteString(face(fmt.Sprintf("f%d", i), mono))
		fmt.Fprintf(&texts, `<text y="50" font-family="f%d">H</text>`, i)
	}
	doc := onlyFonts(t, `<style>`+css.String()+`</style>`+texts.String(), nil)
	if got := len(textGroups(doc)); got != maxFaces {
		t.Errorf("%d faces drew text, want %d", got, maxFaces)
	}
}

// TestFontFaceFontSet checks that a FontSet without fonts, which draws a
// document's own, takes lists with nothing declared.
func TestFontFaceFontSet(t *testing.T) {
	doc := onlyFonts(t, `<style>`+face("X", dataFont(t, monoPath, "font/ttf"), "unicode-range:U+48")+`</style>
<text y="50" font-family="X, serif">Ha</text><text y="80">plain</text>`, nil)
	if n := len(textGroups(doc)); n != 1 {
		t.Errorf("%d texts", n)
	}
}

// TestSyntheticBoldFaces checks which faces are thickened: CFF outlines
// grow too, and a variable font's wght axis is used instead.
func TestSyntheticBoldFaces(t *testing.T) {
	css := `<style>@font-face{font-family:C;src:` + dataFont(t, cffPath, "font/otf") + `}
@font-face{font-family:V;src:` + dataFont(t, variePath, "font/ttf") + `}
@font-face{font-family:V4;font-weight:400;src:` + dataFont(t, variePath, "font/ttf") + `}
@font-face{font-family:B;font-weight:700;src:` + dataFont(t, dejavuPath, "font/ttf") + `}
@font-face{font-family:R;font-weight:100 500;src:` + dataFont(t, dejavuPath, "font/ttf") + `}
@font-face{font-family:W;font-weight:100 900;src:` + dataFont(t, dejavuPath, "font/ttf") + `}</style>`
	set := &Options{Fonts: NewFontSet(nil, nil)}
	draw := func(fam, text, attrs string) float64 {
		return ink(buildText(t, css+`<text x="5" y="70" font-size="60" font-family="`+fam+`" `+attrs+`>`+text+`</text>`, set))
	}
	const bold, none = `font-weight="700"`, `font-weight="700" style="font-synthesis:none"`
	for _, tc := range []struct {
		family, text string
		thick        bool
	}{
		{"C", "H", true},  // CFF outlines run the other way
		{"V", "a", false}, // the axis makes it bold
		{"V4", "a", true}, // the rule holds the axis at 400
		{"B", "H", false}, // the rule says it is bold
		{"R", "H", true},
		{"W", "H", false},
	} {
		with, without := draw(tc.family, tc.text, bold), draw(tc.family, tc.text, none)
		if without == 0 {
			t.Errorf("%s: nothing drawn", tc.family)
		}
		if tc.thick && !(with > without*1.05) || !tc.thick && with != without {
			t.Errorf("%s: covers %v, %v without synthesis; want thickened %v", tc.family, with, without, tc.thick)
		}
	}
}

// TestFontFaceEmoji checks that a colour font declared by a rule draws
// colour glyphs, also when a text font with the character is listed
// before it and the character asks for colour.
func TestFontFaceEmoji(t *testing.T) {
	css := face("T", dataFont(t, "testdata/resvg/fonts/NotoSans-Regular.subset.ttf", "font/ttf")) +
		face("E", dataFont(t, "testdata/resvg/fonts/NotoColorEmojiCOLR.subset.ttf", "font/ttf"), "unicode-range:U+1F000-1FAFF")
	for _, fam := range []string{"E", "T, E"} {
		doc := onlyFonts(t, `<style>`+css+`</style><text y="50" font-size="20" font-family="`+fam+`">🐶</text>`, nil)
		n := 0
		for _, g := range textGroups(doc) {
			for _, ch := range g.Children {
				if _, ok := ch.(*Glyph); ok {
					n++
				}
			}
		}
		if n != 1 {
			t.Errorf("%s: %d colour glyphs", fam, n)
		}
	}
}

// TestFontWork checks that fonts a document brings cannot use more than
// its share of work, however the text is cut up.
func TestFontWork(t *testing.T) {
	c := &conv{opts: &Options{Fonts: testFonts(t)}}
	st := &spanStyle{}
	k, _ := testFonts(t).match(FontRequest{Families: []string{"DejaVu Sans"}, Weight: 400}, 'H')
	f := testFonts(t).load(k)
	ch := &textChunk{spans: []textSpan{{st: st}}}
	tc := c.textCache()
	tc.shapeWork = 10
	for range 20 {
		if gs := c.shapeItem(ch, []rune("Hi"), shapeItem{end: 2, face: f}); len(gs) != 2 {
			t.Fatalf("%d glyphs", len(gs))
		}
	}
	if tc.shapeWork != 0 {
		t.Errorf("%d work left", tc.shapeWork)
	}
	// Outlines past the budgets are not even read.
	id := f.GlyphIndex('H')
	tc.loadsLeft = 0
	if c.glyphOutline(f, id) != nil || len(tc.outlines) != 0 {
		t.Error("outline read past the number of loads")
	}
	tc.loadsLeft, tc.glyphSegsLeft = 5, 3
	if c.glyphOutline(f, id) != nil || len(tc.outlines) != 0 || tc.glyphSegsLeft != 0 {
		t.Error("outline over the budget kept")
	}
}

// TestSpacesOfSmallFonts: a font made for one document often has only the
// space, which stands for the other kinds.
func TestSpacesOfSmallFonts(t *testing.T) {
	data, err := os.ReadFile(monoPath)
	if err != nil {
		t.Fatal(err)
	}
	f, err := sfnt.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range "\u00a0\u2003\u2009\u202f\u3000" {
		if f.GlyphIndex(r) != 0 {
			t.Errorf("the font has %U", r)
		}
		if !shows(f, r) {
			t.Errorf("%U is not shown", r)
		}
	}
	for _, r := range "\u200b\u2011" {
		if shows(f, r) {
			t.Errorf("%U is shown", r)
		}
	}
	// Another font is there, and its space is narrower.
	fonts := oneFont{dejavuPath}
	width := func(text string) float64 {
		d, err := ParseString(textHead+`<style>`+face("Small", dataFont(t, monoPath, "font/ttf"))+`</style><text font-family="Small" font-size="100" y="100">`+text+`</text></svg>`, &Options{Fonts: fonts})
		if err != nil {
			t.Fatal(err)
		}
		gs := textGroups(d)
		if len(gs) != 1 {
			t.Fatalf("%q: %d groups", text, len(gs))
		}
		return groupBounds(gs[0]).W
	}
	if got, want := width("a\u00a0a"), width("a a"); got != want {
		t.Errorf("with a non-breaking space the text is %v wide, want %v as with a space", got, want)
	}
}

// oneFont is a font source that has the font of one file.
type oneFont struct{ path string }

func (o oneFont) Face(_ FontRequest, r rune) *sfnt.Font {
	data, err := os.ReadFile(o.path)
	if err != nil {
		return nil
	}
	f, err := sfnt.Parse(data)
	if err != nil || r != 0 && f.GlyphIndex(r) == 0 {
		return nil
	}
	return f
}
