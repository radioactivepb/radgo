package text

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/internal/deskfont"
	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/font/sysfont"
)

// SystemFonts loads the platform's default sans-serif UI font closest to
// weight (400 regular, 700 bold), followed by installed fallback fonts
// with wide coverage and one for each further script that an installed
// font has, ready for NewFace. A variable font with a weight
// axis (such as Cantarell, or Noto Sans CJK as Fedora installs it) is
// drawn at weight, clamped to the axis. It scans the
// font directories on every call, so call it once and keep the result. It
// returns an error when no fonts are installed or none can be parsed.
//
// Chinese, Japanese and Korean readers get the shapes of Han characters
// of their own region, by the languages of the system's settings (the
// locale's variables on Linux).
func SystemFonts(weight int) ([]*Font, error) {
	return ScanFonts().UI(weight)
}

// Catalog is one scan of the installed fonts. Loading several styles
// from one Catalog scans the font directories once. A Catalog is for one
// goroutine at a time; the Fonts it returns may be shared. It does not
// notice fonts installed later: scan again.
//
// All Catalogs of a process, and so all of its themes, share the Fonts of
// a file that has not changed, and a font file is in memory once. The first
// Font of a list is read when it is loaded, a fallback when text first needs
// a character of it: that takes a moment for a large one (10 ms for a
// Chinese font of 20 MB in the disk cache). Files are not kept open, so fonts can be updated
// and removed while an app runs: a Font that has read its file keeps what it
// has, and a fallback whose file is gone before it was needed is passed
// over. Fonts that nothing uses any more are given back to the garbage
// collector, with their files.
type Catalog struct {
	all    []sysfont.Font
	opened map[string]*Font // by path#index; weights are its Instances

	pingFang string // the file addPingFang took, "" for none

	// For the scripts that the fonts of fallbackFamilies lack.
	index   *sysfont.Index    // over all; made when a script needs a font
	scripts map[string]string // family by lang, for the scripts looked for; "" for none
	han     map[string]string // family by kind of Han characters, likewise
}

// ScanFonts scans the platform font directories and returns the Catalog.
// It does not fail where there are no fonts; the load methods then do.
//
// On a Mac where no PingFang is installed (macOS 15 and later keep theirs
// where it cannot be read), it also takes the PingFang.ttc that macOS has
// downloaded, where there is one that can be drawn with. Behind other fonts
// it draws only Chinese and Japanese text, not symbols, and it does not ask
// for the tall lines its file does: a line with Chinese is as tall as the
// first font makes it, unless that is one with very little room above or
// below the baseline. Loaded with Family as the first font, it keeps its own
// lines. No other font macOS downloaded is taken.
func ScanFonts() *Catalog {
	c := &Catalog{all: sysfont.Scan(), opened: map[string]*Font{}}
	c.addPingFang(macAssetsDir)
	return c
}

// UI returns the default sans-serif UI font closest to weight, then
// fallbacks, as SystemFonts does. weight is the CSS weight (400 regular,
// 700 bold). Repeated calls share the parsed fonts. It returns an error
// when the scan found no fonts or none could be parsed; a font file that
// cannot be parsed is skipped.
//
// On macOS the UI font is San Francisco, which a Face fits to its size as
// the system does; its companions for other scripts and Helvetica Neue are
// the first fallbacks. For the text of
// radui 0.4 use Family("Helvetica Neue", weight, false).
func (c *Catalog) UI(weight int) ([]*Font, error) {
	return c.ui(weight, false)
}

// ui is UI, upright or italic.
func (c *Catalog) ui(weight int, italic bool) ([]*Font, error) {
	names := []string{"SFNS.ttf"}
	if italic {
		names = []string{"SFNSItalic.ttf", "SFNS.ttf"}
	}
	for _, name := range names {
		i := slices.IndexFunc(c.all, func(f sysfont.Font) bool { return f.Path == filepath.Join(macFontDir, name) })
		if i < 0 {
			continue
		}
		f := c.all[i]
		if sf, err := c.open(f.Path, f.Index, weight); err == nil && sf.fits() {
			if italic && name == "SFNS.ttf" {
				sf = sf.oblique() // the upright file stands in
			}
			// Its companions for other scripts, before the Georgian of
			// Helvetica Neue. They are fallbacks, so never slanted.
			rest, err := c.loadFonts([]string{".SF Georgian"}, weight, false, false,
				".SF Armenian", ".SF Hebrew", ".SF Arabic", "Helvetica Neue")
			if err != nil {
				return []*Font{sf}, nil
			}
			return append([]*Font{sf}, rest...), nil
		}
	}
	return c.loadStyle(sysfont.SansSerif(), weight, italic)
}

// fits reports whether f can be drawn as the system's font: it has letters
// and an outline for each.
func (f *Font) fits() bool { return f.draws("Aag0") }

// draws reports whether f has a glyph with an outline for each of letters.
func (f *Font) draws(letters string) bool {
	var o sfnt.Outline
	for _, r := range letters {
		if g := f.glyph(r); g == 0 || f.data().sf.LoadGlyph(g, &o) != nil || len(o.Segments) == 0 {
			return false
		}
	}
	return true
}

// Family returns the installed family name, in the style closest to weight
// and italic, then fallbacks for what it lacks, as UI does. Where italic
// is wanted and the family has no italic or oblique style, nor an axis for
// one, the first Font is a synthetic italic of an upright one
// (Font.SyntheticSlant). It returns an error when the family is not
// installed or cannot be parsed.
//
// Experimental: new in 0.5.
func (c *Catalog) Family(name string, weight int, italic bool) ([]*Font, error) {
	f, ok := sysfont.Match(c.all, []string{name}, weight, italic)
	if !ok {
		return nil, fmt.Errorf("text: no font family %q", name)
	}
	if _, err := c.openNow(f.Path, f.Index, weight); err != nil {
		return nil, fmt.Errorf("text: %w", err)
	}
	return c.loadStyle([]string{name}, weight, italic)
}

// UIItalic is UI for the italic style: the default sans-serif font's
// italic closest to weight, then the same fallbacks (which are upright).
// Where the family has no italic or oblique style, nor an axis for one, as
// GNOME's Cantarell, the first Font is its upright style slanted to stand
// in for one (a synthetic italic, see Font.SyntheticSlant). Errors are as
// for UI.
func (c *Catalog) UIItalic(weight int) ([]*Font, error) {
	return c.ui(weight, true)
}

// Monospace returns the default monospace font closest to weight, then
// the same fallbacks as UI. Errors are as for UI.
//
// Text in columns needs a fixed-width font, and a system may name a
// proportional one as its monospace default (Fedora does in an Arabic
// locale). Such a default is passed over for the next fixed-width
// family and kept as the first fallback, for the letters that one lacks.
// The font chosen in the desktop's settings is not passed over.
func (c *Catalog) Monospace(weight int) ([]*Font, error) {
	fams := append(sysfont.Monospace(), "DejaVu Sans Mono", "Liberation Mono", "Noto Sans Mono")
	return c.monospace(fams, deskfont.Monospace(), weight)
}

// monospace is Monospace for the families fams, best first, and the
// family chosen in the desktop's settings ("" for none).
func (c *Catalog) monospace(fams []string, chosen string, weight int) ([]*Font, error) {
	match := func(fam string) (sysfont.Font, bool) {
		return sysfont.Match(c.all, []string{fam}, weight, false)
	}
	fixed := func(f sysfont.Font) bool {
		fo, err := c.open(f.Path, f.Index, weight)
		return err == nil && fo.fixedWidth()
	}
	def, ok := sysfont.Match(c.all, fams, weight, false)
	var own sysfont.Font
	hasOwn := false
	if chosen != "" {
		own, hasOwn = match(chosen)
	}
	if !ok || hasOwn && own.Family == def.Family || fixed(def) {
		return c.load(fams, weight)
	}
	// The chosen font may be further down the list, where it lacks the
	// locale's letters. It comes first, fixed-width or not.
	// One that cannot be opened is as if none were chosen.
	if _, err := c.openNow(own.Path, own.Index, weight); hasOwn && err == nil {
		return c.loadStyle([]string{chosen}, weight, false, def.Family)
	}
	for _, fam := range fams {
		if f, ok := match(fam); ok && fixed(f) {
			return c.loadStyle([]string{fam}, weight, false, def.Family)
		}
	}
	return c.load(fams, weight)
}

// openDefault returns font i of the file at path, the default instance of
// a variable one.
func (c *Catalog) openDefault(path string, i int) (*Font, error) {
	base := path + "#" + strconv.Itoa(i)
	f := c.opened[base]
	if f == nil {
		var err error
		if f, err = sharedFont(fontKey{path, i, systemSized(path), path == c.pingFang}); err != nil {
			return nil, err
		}
		c.opened[base] = f
	}
	if d := f.loaded.Load(); d != nil && d.err != nil {
		return nil, d.err
	}
	return f, nil
}

// openNow is open for a font that is not a mere fallback: it reads the
// file, and returns its error if there is one.
func (c *Catalog) openNow(path string, i, weight int) (*Font, error) {
	f, err := c.open(path, i, weight)
	if err == nil {
		err = f.data().err
	}
	if err != nil {
		return nil, err
	}
	return f, nil
}

// open returns font i of the file at path, at weight when it is a
// variable font with a weight axis. Fonts of one collection share the
// file's bytes (a CJK collection is tens of megabytes), and a font is
// opened once per weight it is drawn at. The file may not have been read
// (see shared.go).
func (c *Catalog) open(path string, i, weight int) (*Font, error) {
	f, err := c.openDefault(path, i)
	if err != nil {
		return nil, err
	}
	// Every variable font with a wght axis is drawn at weight: radlib's
	// Instance varies CFF2 and TrueType (gvar, HVAR, MVAR) alike
	// (radlib-go#162). Font.Instance clamps the weight to the axis and
	// returns one Font per distinct instance, so weights past an end of
	// the axis share the Font at that end, a font without the axis is
	// returned as it is, and every Catalog and app call for the same
	// weight shares one glyph cache entry per glyph.
	return f.Instance(map[string]float64{"wght": float64(weight)}), nil
}

func (c *Catalog) load(primary []string, weight int) ([]*Font, error) {
	return c.loadStyle(primary, weight, false)
}

// loadStyle loads the first installed family of primary, slanted if italic
// is wanted and it has none, then those of
// first and fallbackFamilies as its fallbacks, with the fonts for the Han
// characters of the user's languages before the other Han fonts, and then
// a font for each of fallbackScripts that none of these has, and
// lastFamily.
func (c *Catalog) loadStyle(primary []string, weight int, italic bool, first ...string) ([]*Font, error) {
	return c.loadFonts(primary, weight, italic, true, first...)
}

// loadFonts is loadStyle. read says to read the file of the first font, so
// that one that cannot be drawn with is passed over; without it the fonts
// are all fallbacks.
func (c *Catalog) loadFonts(primary []string, weight int, italic, read bool, first ...string) ([]*Font, error) {
	all := c.all
	if len(all) == 0 {
		return nil, errors.New("text: no fonts installed")
	}
	var out []*Font
	var used []string
	loadAt := func(fams []string, weight int) {
		f, ok := sysfont.Match(all, fams, weight, italic && len(used) == 0)
		if !ok {
			return
		}
		for _, u := range used {
			if strings.EqualFold(u, f.Family) {
				return
			}
		}
		open := c.open
		if read && len(out) == 0 {
			open = c.openNow
		}
		fo, err := open(f.Path, f.Index, weight)
		if err != nil || slices.Contains(out, fo) {
			return
		}
		if italic && len(used) == 0 && !f.Style.Italic {
			fo = fo.italicize()
		}
		used = append(used, f.Family)
		out = append(out, fo)
	}
	load := func(fams []string) { loadAt(fams, weight) }
	load(primary)
	for _, fam := range slices.Concat(first, fallbackFamilies) {
		if fam == firstHanFamily {
			for _, own := range c.hanFamilies(weight) {
				loadAt([]string{own}, hanWeight(own, weight))
			}
		}
		load([]string{fam})
	}
	out = append(out, c.scriptFonts(out, weight)...)
	load([]string{lastFamily})
	// Last resort: the first installed family whose font opens. A file
	// that cannot be read or parsed is skipped, as UI documents (#213).
	if len(out) == 0 {
		for _, fam := range sysfont.Families(all) {
			if load([]string{fam}); len(out) > 0 {
				break
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("text: no usable font found")
	}
	return out, nil
}

// fallbackFamilies are the fallback fonts with wide character coverage,
// in the order they are tried: Latin, Greek and Cyrillic first, then
// scripts the common UI fonts lack. The list serves every platform;
// families missing on a system are skipped. Within a script the Linux
// families come first, then macOS's, then Windows's, so a font on one
// system does not change the others' choice. For Han characters, which
// Chinese, Japanese and Korean fonts draw differently, Simplified
// Chinese comes before Japanese on each system (Noto Sans CJK SC, PingFang
// SC, Microsoft YaHei UI), then Traditional Chinese on Windows; loadStyle
// puts the fonts for the user's languages before firstHanFamily.
var fallbackFamilies = []string{
	"DejaVu Sans", "Noto Sans", "Liberation Sans",
	// San Francisco for other scripts, before the Georgian of Helvetica
	// Neue and the Hebrew and Arabic of Arial.
	".SF Armenian", ".SF Georgian", ".SF Hebrew", ".SF Arabic",
	"Helvetica Neue", "Arial",
	"Noto Sans Arabic", "Geeza Pro", "Noto Sans Hebrew", "Arial Hebrew",
	firstHanFamily, "Noto Sans CJK JP", "PingFang SC", "Hiragino Sans GB", "Hiragino Sans", "WenQuanYi Zen Hei",
	"Microsoft YaHei UI", "Yu Gothic UI", "Microsoft JhengHei UI",
	"Apple SD Gothic Neo", "Malgun Gothic",
	"Noto Sans Devanagari", ".SF Devanagari", "Kohinoor Devanagari", "Nirmala UI",
	"Noto Sans Thai", ".ThonburiUI", "Thonburi", "Leelawadee UI",
	"Noto Sans Lao", "Lao Sangam MN", "Lao UI",
	"Noto Sans Khmer", "Khmer Sangam MN", "Khmer UI",
	"Noto Sans Myanmar", "Myanmar Sangam MN", "Myanmar Text",
	"Noto Sans Symbols", "Noto Sans Symbols 2", "Apple Symbols", "Segoe UI Symbol", "Segoe UI Historic",
	// Colour emoji. Clusters in emoji style pick these first.
	"Noto Color Emoji", "Apple Color Emoji", "Twemoji Mozilla", "Twitter Color Emoji", "JoyPixels", "Segoe UI Emoji",
}

// firstHanFamily is the first font of fallbackFamilies with Han
// characters.
const firstHanFamily = "Noto Sans CJK SC"

// lastFamily has many scripts, in letters that fit no system's own, so it
// draws only what no other font has (#271).
const lastFamily = "Arial Unicode MS"
