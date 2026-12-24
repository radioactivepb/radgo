package text

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sysfont"
)

// lettersFont returns the test font at path with a cmap that has only
// letters. They get glyphs of their own, or all glyph 1 where box is set,
// as in a last resort font.
func lettersFont(t *testing.T, path, letters string, box bool) []byte {
	t.Helper()
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	be := binary.BigEndian
	runes := []rune(letters)
	cmap := be.AppendUint16(nil, 0)
	cmap = be.AppendUint16(cmap, 1)
	cmap = append(cmap, 0, 3, 0, 10, 0, 0, 0, 12) // Windows, UCS-4
	cmap = append(cmap, 0, 12, 0, 0)
	cmap = be.AppendUint32(cmap, uint32(16+12*len(runes)))
	cmap = be.AppendUint32(cmap, 0)
	cmap = be.AppendUint32(cmap, uint32(len(runes)))
	// Groups must ascend.
	for r := rune(0); r < 0x20000; r++ {
		for i, l := range runes {
			if l != r {
				continue
			}
			g := uint32(i + 1)
			if box {
				g = 1
			}
			cmap = be.AppendUint32(cmap, uint32(r))
			cmap = be.AppendUint32(cmap, uint32(r))
			cmap = be.AppendUint32(cmap, g)
		}
	}
	out := append([]byte(nil), src...)
	for i := range int(be.Uint16(out[4:])) {
		rec := out[12+16*i:]
		if string(rec[:4]) == "cmap" {
			for len(out)%4 != 0 {
				out = append(out, 0)
				rec = out[12+16*i:]
			}
			be.PutUint32(rec[8:], uint32(len(out)))
			be.PutUint32(rec[12:], uint32(len(cmap)))
			return append(out, cmap...)
		}
	}
	t.Fatal("no cmap")
	return nil
}

type lettersFamily struct {
	name, letters string
	box           bool
}

// lettersCatalog is a Catalog of DejaVu Sans and the given families.
func lettersCatalog(t *testing.T, fams ...lettersFamily) *Catalog {
	t.Helper()
	c := testCatalog(t, "dejavu.ttf")
	dir := t.TempDir()
	for i, fam := range fams {
		p := filepath.Join(dir, strconv.Itoa(i)+".ttf")
		if err := os.WriteFile(p, lettersFont(t, "testdata/dejavu.ttf", fam.letters, fam.box), 0o644); err != nil {
			t.Fatal(err)
		}
		f := sysfont.Font{Path: p, Info: c.all[0].Info}
		f.Family = fam.name
		c.all = append(c.all, f)
	}
	return c
}

func lettersOf(t *testing.T, lang string) string {
	t.Helper()
	for _, sc := range fallbackScripts {
		if sc.lang == lang {
			return sc.letters
		}
	}
	t.Fatalf("no script for %q", lang)
	return ""
}

// drawnWith returns the family that draws the script of lang.
func drawnWith(t *testing.T, c *Catalog, fonts []*Font, lang string) string {
	t.Helper()
	letters := lettersOf(t, lang)
	f := NewFace(14, fonts...).pick(string([]rune(letters)[0]))
	if !hasScript([]*Font{f}, letters) {
		return ""
	}
	for _, inst := range c.all {
		if c.opened[inst.Path+"#0"] == f {
			return inst.Family
		}
	}
	return "?"
}

// Issue #260: a script that no font of the fallback list has is drawn
// with any installed font that has it, whatever its name.
func TestScriptFallback(t *testing.T) {
	bengali, tamil, myanmar := lettersOf(t, "bn"), lettersOf(t, "ta"), lettersOf(t, "my")
	c := lettersCatalog(t,
		lettersFamily{"AAA Last Resort", bengali + tamil + myanmar, true},
		lettersFamily{"AAA Part of Bengali", bengali[:len("অক")], false},
		lettersFamily{"Someone's Bengali", bengali, false},
		lettersFamily{"Many Scripts", bengali + tamil, false},
		lettersFamily{"Padauk", myanmar, false},
	)
	for _, weight := range []int{400, 700} {
		fonts, err := c.load([]string{"DejaVu Sans"}, weight)
		if err != nil {
			t.Fatal(err)
		}
		if fonts[0].Family() != "DejaVu Sans" {
			t.Errorf("first font %q", fonts[0].Family())
		}
		for lang, want := range map[string]string{"bn": "Someone's Bengali", "ta": "Many Scripts", "my": "Padauk", "te": ""} {
			if got := drawnWith(t, c, fonts, lang); got != want {
				t.Errorf("weight %d: %s is drawn with %q, want %q", weight, lang, got, want)
			}
		}
		if len(fonts) != 4 {
			t.Errorf("weight %d: %d fonts, want DejaVu Sans and 3 more", weight, len(fonts))
		}
	}

	// Simplified Chinese before Japanese, though the Chinese font has more
	// scripts: a word is drawn with one font.
	hans, hant, ja, ko := lettersOf(t, "zh-cn"), lettersOf(t, "zh-tw"), lettersOf(t, "ja"), lettersOf(t, "ko")
	both := ""
	for _, r := range hans + hant + ja + ko {
		if !strings.ContainsRune(both, r) {
			both += string(r)
		}
	}
	c = lettersCatalog(t, lettersFamily{"AAA Japanese", ja + "国時", false}, lettersFamily{"Chinese", both, false})
	fonts, err := c.load([]string{"DejaVu Sans"}, 400)
	if err != nil {
		t.Fatal(err)
	}
	face := NewFace(14, fonts...)
	if a, b := face.pick("国"), face.pick("们"); a != b || !b.Has('们') {
		t.Errorf("国 and 们 come from two fonts")
	}

	// A font of the fallback list that has the script comes first.
	c = lettersCatalog(t, lettersFamily{"AAA", myanmar, false}, lettersFamily{"Noto Sans Myanmar", myanmar, false})
	if fonts, err = c.load([]string{"DejaVu Sans"}, 400); err != nil {
		t.Fatal(err)
	}
	if got := drawnWith(t, c, fonts, "my"); got != "Noto Sans Myanmar" || len(fonts) != 2 {
		t.Errorf("Myanmar is drawn with %q, %d fonts", got, len(fonts))
	}
}

// The letters of fallbackScripts are of one script each, and a last
// resort font is told by them.
func TestFallbackScriptsTable(t *testing.T) {
	seen := map[string]bool{}
	for _, sc := range fallbackScripts {
		if seen[sc.lang] || len([]rune(sc.letters)) < 5 {
			t.Errorf("%s: twice, or too few letters", sc.lang)
		}
		seen[sc.lang] = true
		for i, r := range sc.letters {
			if strings.ContainsRune(sc.letters[:i], r) {
				t.Errorf("%s: %q twice", sc.lang, r)
			}
		}
	}
}

// The systems radgo is made for come with fonts for these scripts.
func TestSystemScripts(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("which fonts there are depends on the distribution")
	}
	c := ScanFonts()
	fonts, err := c.UI(400)
	if err != nil {
		t.Skip(err)
	}
	for _, sc := range fallbackScripts {
		have := "none"
		for _, f := range fonts {
			if hasScript([]*Font{f}, sc.letters) {
				have = f.Family()
				break
			}
		}
		t.Logf("%s: %s", sc.lang, have)
		if have != "none" {
			continue
		}
		if f, ok := c.index.MatchText(sc.letters, nil, 400, false); ok {
			t.Errorf("%s has an installed font, %s, but no fallback", sc.lang, f.Family)
		}
	}
}

// Issue #271: on macOS a script is drawn with the font the system draws it
// with, and Arial Unicode MS, which has most of them, only draws what no
// other font has.
func TestMacScripts(t *testing.T) {
	all := ""
	for _, sc := range fallbackScripts {
		for _, r := range sc.letters {
			if !strings.ContainsRune(all, r) {
				all += string(r)
			}
		}
	}
	he, ar, hy, ka := lettersOf(t, "he"), lettersOf(t, "ar"), lettersOf(t, "hy"), lettersOf(t, "ka")
	c := lettersCatalog(t,
		lettersFamily{"Arial Unicode MS", all + "☂", false},
		lettersFamily{"Arial", he + ar, false},
		lettersFamily{"Helvetica Neue", ka, false},
		lettersFamily{"Bangla MN", lettersOf(t, "bn"), false},
		lettersFamily{"Kohinoor Bangla", lettersOf(t, "bn"), false},
		lettersFamily{".SF Bangla", lettersOf(t, "bn"), false},
		lettersFamily{"Kohinoor Telugu", lettersOf(t, "te"), false},
		lettersFamily{".SF Armenian", hy, false},
		lettersFamily{".SF Georgian", ka, false},
		lettersFamily{".SF Hebrew", he, false},
		lettersFamily{".SF Arabic", ar, false},
		lettersFamily{"Lao Sangam MN", lettersOf(t, "lo"), false},
		lettersFamily{"Hiragino Sans", lettersOf(t, "ja"), false},
		lettersFamily{"Hiragino Sans GB", lettersOf(t, "zh-cn"), false},
	)
	for _, primary := range []string{"Helvetica", "DejaVu Sans"} {
		fonts, err := c.load([]string{primary}, 400)
		if err != nil {
			t.Fatal(err)
		}
		for lang, want := range map[string]string{
			"hy": ".SF Armenian", "ka": ".SF Georgian", "ar": ".SF Arabic",
			"bn": ".SF Bangla", "te": "Kohinoor Telugu", "lo": "Lao Sangam MN", "zh-cn": "Hiragino Sans GB",
			"ta": "Arial Unicode MS",
		} {
			if got := drawnWith(t, c, fonts, lang); got != want {
				t.Errorf("%s: %s is drawn with %q, want %q", primary, lang, got, want)
			}
		}
	}
	// It draws the rest also where no script needs it.
	c = lettersCatalog(t, lettersFamily{"Arial Unicode MS", "\u2ff0", false})
	fonts, err := c.load([]string{"DejaVu Sans"}, 400)
	if err != nil {
		t.Fatal(err)
	}
	if last := fonts[len(fonts)-1]; len(fonts) != 2 || !last.Has('\u2ff0') {
		t.Errorf("Arial Unicode MS is not the last fallback of %d fonts", len(fonts))
	}
}
