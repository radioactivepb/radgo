package text

import (
	"fmt"
	"os"

	"git.radon.win/radon/radlib-go/font/sfnt"
)

// Font is a parsed font file. It is immutable and safe to share between
// faces, layouts and goroutines.
type Font struct {
	sf     *sfnt.Font
	upem   float64
	family string
}

// Parse parses a TrueType or OpenType font. For a collection it returns the
// first font; use ParseCollection for the others. The font keeps b, which
// must not be modified afterwards.
func Parse(b []byte) (*Font, error) {
	sf, err := sfnt.Parse(b)
	if err != nil {
		return nil, err
	}
	return newFont(sf), nil
}

// ParseCollection parses font i of a collection (.ttc/.otc). A plain font
// file is a collection of one.
func ParseCollection(b []byte, i int) (*Font, error) {
	c, err := sfnt.ParseCollection(b)
	if err != nil {
		return nil, err
	}
	sf, err := c.Font(i)
	if err != nil {
		return nil, err
	}
	return newFont(sf), nil
}

// Open reads and parses font i of the file at path.
func Open(path string, i int) (*Font, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	f, err := ParseCollection(b, i)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return f, nil
}

func newFont(sf *sfnt.Font) *Font {
	upem := float64(sf.UnitsPerEm())
	if upem <= 0 {
		upem = 1000
	}
	fam := sf.Name(sfnt.NameTypographicFamily)
	if fam == "" {
		fam = sf.Name(sfnt.NameFamily)
	}
	return &Font{sf: sf, upem: upem, family: fam}
}

// Sfnt returns the underlying font file.
func (f *Font) Sfnt() *sfnt.Font { return f.sf }

// Family returns the font's family name.
func (f *Font) Family() string { return f.family }

// Has reports whether the font maps r to a glyph.
func (f *Font) Has(r rune) bool { return f.sf.GlyphIndex(r) != 0 }
