package text

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"git.radon.win/radon/radlib-go/v2/font/sfnt"
	"git.radon.win/radon/radlib-go/v2/font/sysfont"
)

// SystemFonts loads the platform's default sans-serif UI font closest to
// weight (400 regular, 700 bold), followed by installed fallback fonts
// with wide coverage, ready for NewFace. A variable font with CFF2
// outlines (such as Noto Sans CJK as Fedora installs it) is drawn at
// weight; other variable fonts draw their default instance. It scans the
// font directories on every call, so call it once and keep the result. It
// returns an error when no fonts are installed or none can be parsed.
func SystemFonts(weight int) ([]*Font, error) {
	return ScanFonts().UI(weight)
}

// Catalog is one scan of the installed fonts. Loading several styles
// from one Catalog scans the font directories once and parses each font
// file once. A Catalog is for one goroutine at a time; the Fonts it
// returns may be shared. It does not notice fonts installed later: scan
// again.
type Catalog struct {
	all    []sysfont.Font
	opened map[string]*Font            // by path#index, and @weight for CFF2 variable fonts
	parsed map[string]*sfnt.Font       // by path#index
	files  map[string]*sfnt.Collection // one read per file, shared by its fonts
}

// ScanFonts scans the platform font directories and returns the Catalog.
// It does not fail where there are no fonts; the load methods then do.
func ScanFonts() *Catalog {
	return &Catalog{all: sysfont.Scan(), opened: map[string]*Font{},
		parsed: map[string]*sfnt.Font{}, files: map[string]*sfnt.Collection{}}
}

// UI returns the default sans-serif UI font closest to weight, then
// fallbacks, as SystemFonts does. weight is the CSS weight (400 regular,
// 700 bold). Repeated calls share the parsed fonts. It returns an error
// when the scan found no fonts or none could be parsed; a font file that
// cannot be parsed is skipped.
func (c *Catalog) UI(weight int) ([]*Font, error) {
	return c.load(sysfont.SansSerif(), weight)
}

// UIItalic is UI for the italic style: the default sans-serif font's
// italic closest to weight, then the same fallbacks (which are upright).
// Where the family has no italic, its upright style comes first. Errors
// are as for UI.
func (c *Catalog) UIItalic(weight int) ([]*Font, error) {
	return c.loadStyle(sysfont.SansSerif(), weight, true)
}

// Monospace returns the default monospace font closest to weight, then
// the same fallbacks as UI. Errors are as for UI.
func (c *Catalog) Monospace(weight int) ([]*Font, error) {
	return c.load(append(sysfont.Monospace(), "DejaVu Sans Mono", "Liberation Mono", "Noto Sans Mono"), weight)
}

// open returns font i of the file at path, at weight when it is a
// variable font with a weight axis. Fonts of one collection share the
// file's bytes (a CJK collection is tens of megabytes), and a font is
// opened once per weight it is drawn at.
func (c *Catalog) open(path string, i, weight int) (*Font, error) {
	base := path + "#" + strconv.Itoa(i)
	sf := c.parsed[base]
	if sf == nil {
		col := c.files[path]
		if col == nil {
			b, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			if col, err = sfnt.ParseCollection(b); err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}
			c.files[path] = col
		}
		var err error
		if sf, err = col.Font(i); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		c.parsed[base] = sf
	}
	key := base
	var at map[string]float64
	// Only CFF2 outlines vary with Instance (radlib draws a TrueType
	// variable font, gvar, at its default), so other fonts with a wght
	// axis are opened once, not once per weight with identical copies
	// (#105). IsCFF is also true of CFF1, which radlib never varies; a
	// CFF1 font with an fvar axis is malformed, and at worst gets
	// identical copies per weight. The weight is clamped to the axis
	// first, so weights past its ends share the instance at the end.
	//
	// TODO(radlib-go#162): this gate copies radlib's current limit.
	// When radlib's Instance varies gvar (TrueType) outlines, widen it
	// to every font with a wght axis, or TrueType variable fonts stay
	// at their default weight; TestCatalogWeightOnlyWhereItVaries must
	// change with it.
	if sf.IsCFF() {
		for _, a := range sf.Axes() {
			if a.Tag != "wght" {
				continue
			}
			w := max(a.Min, min(a.Max, float64(weight)))
			if w != a.Default {
				key += "@" + strconv.FormatFloat(w, 'g', -1, 64)
				at = map[string]float64{"wght": w}
			}
		}
	}
	if f := c.opened[key]; f != nil {
		return f, nil
	}
	if at != nil {
		sf = sf.Instance(at)
	}
	f := newFont(sf)
	c.opened[key] = f
	return f, nil
}

func (c *Catalog) load(primary []string, weight int) ([]*Font, error) {
	return c.loadStyle(primary, weight, false)
}

func (c *Catalog) loadStyle(primary []string, weight int, italic bool) ([]*Font, error) {
	all := c.all
	if len(all) == 0 {
		return nil, errors.New("text: no fonts installed")
	}
	var out []*Font
	var used []string
	load := func(fams []string) {
		f, ok := sysfont.Match(all, fams, weight, italic && len(used) == 0)
		if !ok {
			return
		}
		for _, u := range used {
			if strings.EqualFold(u, f.Family) {
				return
			}
		}
		fo, err := c.open(f.Path, f.Index, weight)
		if err != nil {
			return
		}
		used = append(used, f.Family)
		out = append(out, fo)
	}
	load(primary)
	for _, fam := range fallbackFamilies {
		load([]string{fam})
	}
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
// SC, Microsoft YaHei UI), then Traditional Chinese on Windows.
var fallbackFamilies = []string{
	"DejaVu Sans", "Noto Sans", "Liberation Sans", "Helvetica Neue", "Arial Unicode MS", "Arial",
	"Noto Sans Arabic", "Geeza Pro", "Noto Sans Hebrew", "Arial Hebrew",
	"Noto Sans CJK SC", "Noto Sans CJK JP", "PingFang SC", "Hiragino Sans", "WenQuanYi Zen Hei",
	"Microsoft YaHei UI", "Yu Gothic UI", "Microsoft JhengHei UI",
	"Apple SD Gothic Neo", "Malgun Gothic",
	"Noto Sans Devanagari", "Kohinoor Devanagari", "Nirmala UI",
	"Noto Sans Thai", "Thonburi", "Leelawadee UI",
	"Noto Sans Symbols", "Noto Sans Symbols 2", "Apple Symbols", "Segoe UI Symbol", "Segoe UI Historic",
	// Colour emoji. Clusters in emoji style pick these first.
	"Noto Color Emoji", "Apple Color Emoji", "Twemoji Mozilla", "Twitter Color Emoji", "JoyPixels", "Segoe UI Emoji",
}
