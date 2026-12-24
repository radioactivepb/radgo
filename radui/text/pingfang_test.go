package text

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"

	"git.radon.win/radon/radgo/radlib/font/sysfont"
)

// setTable returns font with its table tag replaced by data.
func setTable(t *testing.T, font []byte, tag string, data []byte) []byte {
	t.Helper()
	be := binary.BigEndian
	out := append([]byte(nil), font...)
	for len(out)%4 != 0 {
		out = append(out, 0)
	}
	for i := range int(be.Uint16(out[4:])) {
		if rec := out[12+16*i:]; string(rec[:4]) == tag {
			be.PutUint32(rec[8:], uint32(len(out)))
			be.PutUint32(rec[12:], uint32(len(data)))
			return append(out, data...)
		}
	}
	t.Fatalf("no table %q", tag)
	return nil
}

// cjkStandIn is DejaVu Sans renamed to family, at weight, whose cmap has the
// letters of the Han scripts, "Aag0" and more with outlines of its own.
func cjkStandIn(t *testing.T, family string, weight int, more ...rune) []byte {
	t.Helper()
	src, err := os.ReadFile("testdata/dejavu.ttf")
	if err != nil {
		t.Fatal(err)
	}
	dejavu, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	be := binary.BigEndian

	letters := append([]rune("Aag0中"), more...)
	for _, lang := range []string{"zh-cn", "zh-tw", "ja"} {
		letters = append(letters, []rune(lettersOf(t, lang))...)
	}
	slices.Sort(letters)
	letters = slices.Compact(letters)
	others := []rune("BCDEFGHIJKLMNOPQRSTUVWXYZbcdefhijklmnopqrstuvwxyz123456789")
	cmap := be.AppendUint16(nil, 0)
	cmap = be.AppendUint16(cmap, 1)
	cmap = append(cmap, 0, 3, 0, 10, 0, 0, 0, 12) // Windows, UCS-4
	cmap = append(cmap, 0, 12, 0, 0)
	cmap = be.AppendUint32(cmap, uint32(16+12*len(letters)))
	cmap = be.AppendUint32(cmap, 0)
	cmap = be.AppendUint32(cmap, uint32(len(letters)))
	for _, r := range letters {
		from := r
		if r > 127 {
			from, others = others[0], others[1:]
		}
		g := uint32(dejavu.Sfnt().GlyphIndex(from))
		cmap = be.AppendUint32(cmap, uint32(r))
		cmap = be.AppendUint32(cmap, uint32(r))
		cmap = be.AppendUint32(cmap, g)
	}

	str := func(s string) []byte {
		var b []byte
		for _, u := range utf16.Encode([]rune(s)) {
			b = be.AppendUint16(b, u)
		}
		return b
	}
	fam, sub := str(family), str("Regular")
	name := be.AppendUint16(nil, 0)
	name = be.AppendUint16(name, 2)
	name = be.AppendUint16(name, 6+2*12)
	off := 0
	for i, s := range [][]byte{fam, sub} {
		for _, v := range []int{3, 1, 0x409, i + 1, len(s), off} {
			name = be.AppendUint16(name, uint16(v))
		}
		off += len(s)
	}
	name = append(append(name, fam...), sub...)

	os2 := slices.Clone(dejavu.Sfnt().Table("OS/2"))
	be.PutUint16(os2[4:], uint16(weight))

	out := setTable(t, src, "cmap", cmap)
	out = setTable(t, out, "name", name)
	return setTable(t, out, "OS/2", os2)
}

// collection puts fonts into one .ttc.
func collection(fonts ...[]byte) []byte {
	be := binary.BigEndian
	out := []byte("ttcf\x00\x01\x00\x00")
	out = be.AppendUint32(out, uint32(len(fonts)))
	out = append(out, make([]byte, 4*len(fonts))...)
	for i, f := range fonts {
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
		base := len(out)
		be.PutUint32(out[12+4*i:], uint32(base))
		out = append(out, f...)
		// Table offsets count from the start of the file.
		for k := range int(be.Uint16(f[4:])) {
			rec := out[base+12+16*k:]
			be.PutUint32(rec[8:], be.Uint32(rec[8:])+uint32(base))
		}
	}
	return out
}

// pingFangTTC has the regular faces of pingFangFamilies, and a semibold
// one of PingFang SC.
func pingFangTTC(t *testing.T) []byte {
	t.Helper()
	var fonts [][]byte
	for _, fam := range pingFangFamilies {
		fonts = append(fonts, cjkStandIn(t, fam, 400))
	}
	return collection(append(fonts, cjkStandIn(t, "PingFang SC", 600))...)
}

// asset writes data as folder/asset/AssetData/name below root, as macOS
// keeps a downloaded font, and returns its path.
func asset(t *testing.T, root, folder, asset, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(root, folder, asset, "AssetData", name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// macHanCatalog is a Catalog with stand-ins for the fonts for Han
// characters that macOS 15 has in its font folders.
func macHanCatalog(t *testing.T) *Catalog {
	t.Helper()
	all := lettersOf(t, "zh-cn") + lettersOf(t, "zh-tw") + lettersOf(t, "ja")
	seen := ""
	for _, r := range all {
		if !strings.ContainsRune(seen, r) {
			seen += string(r)
		}
	}
	var fams []lettersFamily
	for _, name := range []string{"Hiragino Sans GB", "Heiti TC", "Hiragino Sans"} {
		fams = append(fams, lettersFamily{name, seen, false})
	}
	return lettersCatalog(t, fams...)
}

// hanFace returns the family and the file of the font that draws 国 or 國,
// for a user of langs.
func hanFace(t *testing.T, c *Catalog, weight int, langs ...string) (string, sysfont.Font) {
	t.Helper()
	speaking(t, langs...)
	c.han, c.scripts = nil, nil
	fonts, err := c.load([]string{"DejaVu Sans"}, weight)
	if err != nil {
		t.Fatal(err)
	}
	face := NewFace(14, fonts...)
	if a := face.pick("a"); a != fonts[0] {
		t.Errorf("%q: Latin is not drawn with the first font", langs)
	}
	f := face.pick("国")
	for _, s := range c.all {
		if c.opened[s.Path+"#"+strconv.Itoa(s.Index)] == f {
			return s.Family, s
		}
	}
	return "?", sysfont.Font{}
}

// Issue #315: the PingFang macOS has downloaded draws Chinese.
func TestDownloadedPingFang(t *testing.T) {
	root := t.TempDir()
	p := asset(t, root, "com_apple_MobileAsset_Font8", "1a2b.asset", "PingFang.ttc", pingFangTTC(t))
	without, with := macHanCatalog(t), macHanCatalog(t)
	with.addPingFang(root)
	for _, tt := range []struct {
		lang, before, after string
	}{
		{"en-US", "Hiragino Sans GB", "PingFang SC"},
		{"zh-Hans-CN", "Hiragino Sans GB", "PingFang SC"},
		{"zh-Hant-TW", "Heiti TC", "PingFang TC"},
		{"zh-Hant-HK", "Heiti TC", "PingFang HK"},
		{"zh-Hant-MO", "Heiti TC", "PingFang MO"},
		{"yue-Hant-MO", "Heiti TC", "PingFang MO"},
		{"ja-JP", "Hiragino Sans", "Hiragino Sans"},
	} {
		if got, _ := hanFace(t, without, 400, tt.lang); got != tt.before {
			t.Errorf("%s without it: %q, want %q", tt.lang, got, tt.before)
		}
		got, f := hanFace(t, with, 400, tt.lang)
		if got != tt.after {
			t.Errorf("%s: %q, want %q", tt.lang, got, tt.after)
		}
		if strings.HasPrefix(tt.after, "PingFang") && f.Path != p {
			t.Errorf("%s: drawn from %s", tt.lang, f.Path)
		}
	}
	if got, f := hanFace(t, with, 700, "zh-CN"); got != "PingFang SC" || f.Style.Weight != 600 {
		t.Errorf("bold: %q at %d, want PingFang SC at 600", got, f.Style.Weight)
	}
}

// vertical returns font with its ascent and descent, in its own units (2048
// to the em for DejaVu), in every table that says them.
func vertical(t *testing.T, font []byte, ascent, descent uint16) []byte {
	t.Helper()
	f, err := Parse(font)
	if err != nil {
		t.Fatal(err)
	}
	be := binary.BigEndian
	hhea, os2 := slices.Clone(f.Sfnt().Table("hhea")), slices.Clone(f.Sfnt().Table("OS/2"))
	be.PutUint16(hhea[4:], ascent)
	be.PutUint16(hhea[6:], -descent)
	be.PutUint16(os2[68:], ascent)   // sTypoAscender
	be.PutUint16(os2[70:], -descent) // sTypoDescender
	be.PutUint16(os2[74:], ascent)   // usWinAscent
	be.PutUint16(os2[76:], descent)  // usWinDescent
	return setTable(t, setTable(t, font, "hhea", hhea), "OS/2", os2)
}

// Behind other fonts it draws Chinese and Japanese text only: a symbol stays
// with its font, and the line as tall as it was.
func TestDownloadedPingFangSymbols(t *testing.T) {
	const symbols, cjk = "①★℃♀㎡한", "国あ。，"
	// PingFang alone has the last one.
	font := vertical(t, cjkStandIn(t, "PingFang SC", 400, []rune(symbols+cjk+"☃")...), 4000, 1000)
	root := t.TempDir()
	asset(t, root, "com_apple_MobileAsset_Font8", "a.asset", "PingFang.ttc", collection(font))
	catalog := func() *Catalog {
		return lettersCatalog(t, lettersFamily{"Hiragino Sans GB", "们这国说时" + "あ。，" + symbols, false})
	}
	face := func(c *Catalog) *Face {
		speaking(t, "en-US")
		fonts, err := c.load([]string{"DejaVu Sans"}, 400)
		if err != nil {
			t.Fatal(err)
		}
		fonts[0] = lettersPrimary(t)
		return NewFace(14, fonts...)
	}
	without, c := face(catalog()), catalog()
	c.addPingFang(root)
	with := face(c)
	for _, r := range symbols {
		s := string(r)
		if a, b := without.pick(s).Family(), with.pick(s); a != b.Family() || b.pingFang {
			t.Errorf("%s: drawn with %q, before %q", s, b.Family(), a)
		}
		if a, b := without.Layout("a "+s, Options{}).Height, with.Layout("a "+s, Options{}).Height; a != b {
			t.Errorf("%s: a line %v high, before %v", s, b, a)
		}
		if f := with.pick(s + "\uFE0E"); f.pingFang {
			t.Errorf("%s as text: drawn with PingFang", s)
		}
	}
	for _, r := range cjk + "☃" {
		if f := with.pick(string(r)); !f.pingFang {
			t.Errorf("%c: drawn with %q, want PingFang", r, f.Family())
		}
	}

	// Asked for by name it draws all it has.
	fonts, err := c.Family("PingFang SC", 400, false)
	if err != nil {
		t.Fatal(err)
	}
	if f := NewFace(14, fonts...).pick("★"); f != fonts[0] {
		t.Errorf("as the first font: ★ is drawn with %q", f.Family())
	}
}

// Behind other fonts the downloaded PingFang leaves a line as tall as the
// first font makes it, though its file asks for far more; as the first font
// it keeps what its file says.
func TestDownloadedPingFangLines(t *testing.T) {
	const size = 14
	const em = 2048.0 // of DejaVu
	root := t.TempDir()
	pf := vertical(t, cjkStandIn(t, "PingFang SC", 400, '「'), 4000, 1000)
	asset(t, root, "com_apple_MobileAsset_Font8", "a.asset", "PingFang.ttc", collection(pf))
	c := lettersCatalog(t, lettersFamily{"Hiragino Sans GB", "们这国说时", false})
	c.addPingFang(root)
	speaking(t, "en-US")
	fonts, err := c.load([]string{"DejaVu Sans"}, 400)
	if err != nil {
		t.Fatal(err)
	}
	latin := lettersPrimary(t)
	fonts[0] = latin
	face := NewFace(size, fonts...)
	if f := face.pick("国"); !f.pingFang {
		t.Fatalf("国 is drawn with %q", f.Family())
	}

	for _, s := range [][2]string{
		{"a", "a 国「"},
		{"a", "国"},
		{"a\na\na", "a\n国\na"},
	} {
		a, b := face.Layout(s[0], Options{}), face.Layout(s[1], Options{})
		if a.Height != b.Height {
			t.Errorf("%q: %v high, %q %v", s[1], b.Height, s[0], a.Height)
		}
		for i := range a.Lines {
			x, y := a.Lines[i], b.Lines[i]
			if x.Y != y.Y || x.Ascent != y.Ascent || x.Descent != y.Descent {
				t.Errorf("%q line %d: baseline %v, ascent %v, descent %v; want %v, %v, %v",
					s[1], i, y.Y, y.Ascent, y.Descent, x.Y, x.Ascent, x.Descent)
			}
			_, top, bottom := a.Caret(a.Lines[i].Start)
			if _, top2, bottom2 := b.Caret(b.Lines[i].Start); top2 != top || bottom2 != bottom {
				t.Errorf("%q line %d: caret %v to %v, want %v to %v", s[1], i, top2, bottom2, top, bottom)
			}
		}
	}

	for _, pos := range []Position{0, Superscript, Subscript} {
		rich := func(s string) *RichLayout {
			return LayoutRich([]Span{
				{Text: "a ", Style: Style{Face: face}},
				{Text: s, Style: Style{Face: face, Position: pos}},
			}, Options{})
		}
		a, b := rich("a"), rich("国")
		if a.Height != b.Height || a.Lines[0].Y != b.Lines[0].Y {
			t.Errorf("rich, position %d: %v high with the baseline at %v, want %v and %v",
				pos, b.Height, b.Lines[0].Y, a.Height, a.Lines[0].Y)
		}
	}

	// A first font with less room than the ideographs take makes way for
	// them, and no more.
	small, err := Parse(vertical(t, lettersFont(t, "testdata/dejavu.ttf", " a", false), 1024, 100))
	if err != nil {
		t.Fatal(err)
	}
	fonts[0] = small
	ln := NewFace(size, fonts...).Layout("a国", Options{}).Lines[0]
	if math.Abs(ln.Ascent-pingFangAscent*size) > 1e-9 || math.Abs(ln.Descent-pingFangDescent*size) > 1e-9 {
		t.Errorf("beside a low font: ascent %v, descent %v, want %v, %v",
			ln.Ascent, ln.Descent, pingFangAscent*size, pingFangDescent*size)
	}

	// Asked for by name, it is the first font and keeps its lines.
	named, err := c.Family("PingFang SC", 400, false)
	if err != nil {
		t.Fatal(err)
	}
	own := NewFace(size, named...)
	want := Metrics{Ascent: 4000 / em * size, Descent: 1000 / em * size}
	if m := own.Metrics(); m.Ascent != want.Ascent || m.Descent != want.Descent {
		t.Errorf("by name: metrics %+v, want %+v", m, want)
	}
	for _, s := range []string{"a", "国"} {
		ln := own.Layout(s, Options{}).Lines[0]
		if ln.Ascent != want.Ascent || ln.Descent != want.Descent {
			t.Errorf("by name, %q: ascent %v, descent %v, want %v, %v", s, ln.Ascent, ln.Descent, want.Ascent, want.Descent)
		}
		rl := LayoutRich([]Span{{Text: s, Style: Style{Face: own}}}, Options{})
		if ln := rl.Lines[0]; ln.Ascent != want.Ascent || ln.Descent != want.Descent {
			t.Errorf("by name, rich %q: ascent %v, descent %v", s, ln.Ascent, ln.Descent)
		}
	}
}

// lettersPrimary is DejaVu Sans with only the letter a and a space.
func lettersPrimary(t *testing.T) *Font {
	t.Helper()
	f, err := Parse(lettersFont(t, "testdata/dejavu.ttf", " a", false))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// The file is mapped once, however often the fonts are scanned, and again
// when macOS has replaced it.
func TestDownloadedPingFangMapped(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("read, not mapped")
	}
	root := t.TempDir()
	p := asset(t, root, "com_apple_MobileAsset_Font8", "a.asset", "PingFang.ttc", pingFangTTC(t))
	first, err := mapFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := mapFile(p); err != nil || &again[0] != &first[0] {
		t.Errorf("mapped twice (%v)", err)
	}
	c := macHanCatalog(t)
	c.addPingFang(root)
	other := pingFangTTC(t)
	if err := os.WriteFile(p+".new", append(other, 0, 0, 0, 0), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(p+".new", p); err != nil {
		t.Skip(err)
	}
	if got, err := mapFile(p); err != nil || len(got) != len(other)+4 {
		t.Errorf("after a new file: %d bytes, %v", len(got), err)
	}
	// Fonts of the old file still draw.
	if got, _ := hanFace(t, c, 400, "zh-CN"); got != "PingFang SC" {
		t.Errorf("drawn with %q", got)
	}
	for what, path := range map[string]string{"a folder": root, "no file": p + ".none"} {
		if _, err := mapFile(path); err == nil {
			t.Errorf("%s is mapped", what)
		}
	}
}

// Of the folder, only the faces of PingFang.ttc are taken.
func TestDownloadedPingFangAlone(t *testing.T) {
	root := t.TempDir()
	const font8 = "com_apple_MobileAsset_Font8"
	ttc := collection(cjkStandIn(t, "PingFang SC", 400), cjkStandIn(t, ".PingFang UI Text SC", 400))
	p := asset(t, root, font8, "a.asset", "PingFang.ttc", ttc)
	asset(t, root, font8, "a.asset", "Other.ttf", cjkStandIn(t, "Other", 400))
	asset(t, root, font8, "b.asset", "Songti.ttc", collection(cjkStandIn(t, "Songti SC", 400)))
	asset(t, root, "com_apple_MobileAsset_Else", "c.asset", "PingFang.ttc", ttc)
	asset(t, root, font8, "d.other", "PingFang.ttc", ttc)

	if got := pingFangFiles(root); !slices.Equal(got, []string{p}) {
		t.Errorf("files: %q, want %q", got, p)
	}
	c := macHanCatalog(t)
	n := len(c.all)
	c.addPingFang(root)
	if len(c.all) != n+1 || c.all[n].Family != "PingFang SC" || c.all[n].Path != p {
		t.Errorf("added %+v", c.all[n:])
	}
}

// A file that cannot be drawn with is left alone: the fonts stay as they
// were.
func TestDownloadedPingFangUnusable(t *testing.T) {
	good := cjkStandIn(t, "PingFang SC", 400)
	// Read, but without outlines.
	blank := slices.Clone(good)
	be := binary.BigEndian
	for i := range int(be.Uint16(blank[4:])) {
		if rec := blank[12+16*i:]; string(rec[:4]) == "loca" {
			clear(blank[be.Uint32(rec[8:]):][:be.Uint32(rec[12:])])
		}
	}
	// As the system's own: outlines in hvgl only.
	hvgl := []byte(strings.Replace(string(good), "glyf", "hvgl", 1))
	for what, data := range map[string][]byte{
		"no outlines": collection(blank),
		"hvgl":        collection(hvgl),
		"not a font":  []byte("not a font"),
		"cut short":   collection(good)[:200],
		"no PingFang": collection(cjkStandIn(t, "Another", 400)),
	} {
		root := t.TempDir()
		asset(t, root, "com_apple_MobileAsset_Font8", "a.asset", "PingFang.ttc", data)
		c := macHanCatalog(t)
		n := len(c.all)
		c.addPingFang(root)
		if len(c.all) != n {
			t.Errorf("%s: added %+v", what, c.all[n:])
		}
		if got, _ := hanFace(t, c, 400, "zh-CN"); got != "Hiragino Sans GB" {
			t.Errorf("%s: drawn with %q", what, got)
		}
	}
}

// The highest numbered folder comes first, and one whose file cannot be
// drawn with is passed over.
func TestDownloadedPingFangFolders(t *testing.T) {
	root := t.TempDir()
	ttc := collection(cjkStandIn(t, "PingFang SC", 400))
	p8 := asset(t, root, "com_apple_MobileAsset_Font8", "a.asset", "PingFang.ttc", ttc)
	p10 := asset(t, root, "com_apple_MobileAsset_Font10", "a.asset", "PingFang.ttc", ttc)
	p9 := asset(t, root, "com_apple_MobileAsset_Font9", "a.asset", "PingFang.ttc", []byte("damaged"))
	if got, want := pingFangFiles(root), []string{p10, p9, p8}; !slices.Equal(got, want) {
		t.Errorf("files: %q, want %q", got, want)
	}
	used := func() string {
		c := macHanCatalog(t)
		c.addPingFang(root)
		f, _ := sysfont.Match(c.all, []string{"PingFang SC"}, 400, false)
		return f.Path
	}
	if got := used(); got != p10 {
		t.Errorf("used %s, want %s", got, p10)
	}
	if err := os.WriteFile(p10, []byte("damaged"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := used(); got != p8 {
		t.Errorf("used %s, want %s", got, p8)
	}
}

// An installed PingFang is kept, and the folder is not read forever.
func TestDownloadedPingFangNotTaken(t *testing.T) {
	root := t.TempDir()
	asset(t, root, "com_apple_MobileAsset_Font8", "a.asset", "PingFang.ttc", pingFangTTC(t))

	c := lettersCatalog(t, lettersFamily{"PingFang SC", "们这国说时", false})
	n := len(c.all)
	c.addPingFang(root)
	if len(c.all) != n {
		t.Errorf("beside an installed PingFang: added %+v", c.all[n:])
	}

	for _, dir := range []string{"", filepath.Join(root, "none")} {
		c = macHanCatalog(t)
		n = len(c.all)
		c.addPingFang(dir)
		if len(c.all) != n {
			t.Errorf("%q: added %+v", dir, c.all[n:])
		}
	}

	old := maxAssetEntries
	t.Cleanup(func() { maxAssetEntries = old })
	maxAssetEntries = 1 // the folder, not what is in it
	if got := pingFangFiles(root); len(got) != 0 {
		t.Errorf("past the limit: %q", got)
	}
	maxAssetEntries = 2
	if got := pingFangFiles(root); len(got) != 1 {
		t.Errorf("within the limit: %q", got)
	}
}

// ScanFonts looks for the file, on macOS only.
func TestScanFontsPingFang(t *testing.T) {
	if assetsDir("linux") != "" || assetsDir("windows") != "" || assetsDir("darwin") == "" {
		t.Error("the folder is macOS's")
	}
	root := t.TempDir()
	p := asset(t, root, "com_apple_MobileAsset_Font8", "a.asset", "PingFang.ttc", pingFangTTC(t))
	old := macAssetsDir
	t.Cleanup(func() { macAssetsDir = old })
	macAssetsDir = root
	c := ScanFonts()
	f, ok := sysfont.Match(c.all, []string{"PingFang TC"}, 400, false)
	if !ok {
		t.Fatal("no PingFang TC")
	}
	if f.Path != p {
		t.Skip("a PingFang is installed here: " + f.Path)
	}
	fonts, err := c.Family("PingFang TC", 400, false)
	if err != nil || fonts[0].Family() != "PingFang TC" {
		t.Errorf("Family: %v", err)
	}
}

// Of Hong Kong's and Macau's languages, the first says which.
func TestReadsMacau(t *testing.T) {
	for langs, want := range map[string]bool{
		"":               false,
		"zh-HK":          false,
		"zh-MO":          true,
		"en zh-Hant-MO":  true,
		"zh-HK zh-MO":    false,
		"zh-TW ja zh-MO": true,
		"zh-Hans-MO":     false,
		"not!a yue-MO":   true,
	} {
		if got := readsMacau(strings.Fields(langs)); got != want {
			t.Errorf("readsMacau(%q) = %v, want %v", langs, got, want)
		}
	}
}
