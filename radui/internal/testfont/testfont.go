// Package testfont gives tests a fixed set of fonts, so that what a test
// measures or paints does not depend on the fonts installed on the
// machine running it (#87: a desktop with Noto Sans got other widths,
// line heights and pixels than the machines the expected values came
// from; CI has no fonts at all and skipped those tests).
//
// The fonts are subsets of Inter 4.0 and DejaVu Sans 2.37, made with
// fontTools (see testdata/README.md). Tests only: nothing outside
// _test.go files may import this package, except packages
// widget/widgettest and internal/termscene, which are themselves for
// tests (#223).
package testfont

import (
	"embed"
	"os"
	"path/filepath"
	"sync"

	"git.radon.win/radon/radgo/radui/text"
)

//go:embed testdata/*.otf testdata/*.ttf
var files embed.FS

// Set is a theme's worth of font fallback lists, in the order
// widget.NewTheme loads them.
type Set struct {
	Regular, Bold, Mono, Italic, BoldItalic []*text.Font
}

var (
	once   sync.Once
	set    Set
	gap    *text.Font
	setErr error
)

func load() {
	parse := func(name string) *text.Font {
		if setErr != nil {
			return nil
		}
		b, err := files.ReadFile("testdata/" + name)
		if err != nil {
			setErr = err
			return nil
		}
		f, err := text.Parse(b)
		if err != nil {
			setErr = err
		}
		return f
	}
	// DejaVu Sans is the fallback for what Inter lacks (Hebrew, Greek
	// and Cyrillic past the subset, symbols), as on a desktop.
	dv := parse("dejavu-sans.ttf")
	set = Set{
		Regular:    []*text.Font{parse("inter-regular.otf"), dv},
		Bold:       []*text.Font{parse("inter-bold.otf"), dv},
		Mono:       []*text.Font{parse("dejavu-sans-mono.ttf"), dv},
		Italic:     []*text.Font{parse("inter-italic.otf"), dv},
		BoldItalic: []*text.Font{parse("inter-bolditalic.otf"), dv},
	}
	gap = parse("inter-gap.otf")
}

// Fonts returns the bundled fonts. They are parsed once and shared; a
// Font is safe to share between tests. The error is only for a broken
// build of this package.
func Fonts() (Set, error) {
	once.Do(load)
	return set, setErr
}

// LineGap returns Inter Regular with a line gap of 0.2 em (the subset
// itself has none, like most Linux UI fonts; macOS's have one), for
// tests of how lines and paragraphs are spaced.
func LineGap() (*text.Font, error) {
	once.Do(load)
	return gap, setErr
}

// Install puts LineGap's font, whose family "Inter Gap Test" has no
// italic, where a font scan finds the user's own fonts under the home
// directory home, so that a text.Catalog can be asked for its synthetic
// italic. The caller points HOME and LOCALAPPDATA at home and empties
// XDG_DATA_HOME.
func Install(home string) error {
	b, err := files.ReadFile("testdata/inter-gap.otf")
	if err != nil {
		return err
	}
	for _, d := range []string{".fonts", "Library/Fonts", "Microsoft/Windows/Fonts"} {
		d = filepath.Join(home, d)
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(d, "inter-gap.otf"), b, 0o644); err != nil {
			return err
		}
	}
	return nil
}
