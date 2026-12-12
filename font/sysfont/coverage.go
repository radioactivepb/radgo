package sysfont

import (
	"strings"
	"sync"

	"git.radon.win/radon/radlib-go/font/sfnt"
)

// maxCachedRunes bounds how many characters' answers a Coverage keeps.
// Past it the answers are dropped and rebuilt as they are asked for.
const maxCachedRunes = 1 << 14

// Coverage finds which fonts contain a character, for picking a fallback
// font when the chosen one lacks it (as fontconfig's
// `fc-match :charset=...` does).
//
// A font contains a character when its cmap maps it to a glyph other
// than glyph 0 (sfnt.Font.Coverage). Coverage reads each font's cmap the
// first time a query needs it (sfnt.ReadCoverage; the table directory,
// maxp and cmap only) and keeps it as ranges, and it remembers the
// answers for recently asked characters, so repeated lookups are cheap.
// The first Fonts call, or a Match that has to look past the families
// it is given, reads the cmap of every font, which is about as costly as
// Scan. A font that cannot be read again contains nothing. Fonts changed
// on disk after NewCoverage are not noticed; make a new Coverage after a
// new Scan.
//
// A Coverage is safe for concurrent use.
type Coverage struct {
	fonts    []Font
	byFamily map[string][]int // lower-case family to indices in fonts

	mu     sync.Mutex
	sets   [][]sfnt.RuneRange // per font; nil until read (or empty)
	read   []bool
	byRune map[rune][]int32 // indices of the fonts containing a rune
}

// NewCoverage returns a Coverage over fonts, usually from Scan. It reads
// no files. The slice must not be changed while the Coverage is used.
func NewCoverage(fonts []Font) *Coverage {
	c := &Coverage{
		fonts:    fonts,
		byFamily: map[string][]int{},
		sets:     make([][]sfnt.RuneRange, len(fonts)),
		read:     make([]bool, len(fonts)),
		byRune:   map[rune][]int32{},
	}
	for i, f := range fonts {
		k := strings.ToLower(f.Family)
		c.byFamily[k] = append(c.byFamily[k], i)
	}
	return c
}

// set returns font i's coverage, reading it the first time. c.mu is held.
func (c *Coverage) set(i int) []sfnt.RuneRange {
	if !c.read[i] {
		c.sets[i] = readCoverage(c.fonts[i])
		c.read[i] = true
	}
	return c.sets[i]
}

func readCoverage(f Font) []sfnt.RuneRange {
	fh, err := openFont(f.Path)
	if err != nil {
		return nil
	}
	defer fh.Close()
	if fi, err := fh.Stat(); err != nil || fi.IsDir() || !readable(fi.Mode()) {
		return nil
	}
	rs, err := sfnt.ReadCoverage(fh, f.Index)
	if err != nil {
		return nil
	}
	return rs
}

// covering returns the indices of the fonts that contain r. c.mu is held.
func (c *Coverage) covering(r rune) []int32 {
	if idx, ok := c.byRune[r]; ok {
		return idx
	}
	idx := []int32{}
	for i := range c.fonts {
		if sfnt.Covers(c.set(i), r) {
			idx = append(idx, int32(i))
		}
	}
	if len(c.byRune) >= maxCachedRunes {
		clear(c.byRune)
	}
	c.byRune[r] = idx
	return idx
}

// Fonts returns the fonts that contain r, in the order of the slice
// given to NewCoverage.
func (c *Coverage) Fonts(r rune) []Font {
	c.mu.Lock()
	defer c.mu.Unlock()
	idx := c.covering(r)
	out := make([]Font, len(idx))
	for k, i := range idx {
		out[k] = c.fonts[i]
	}
	return out
}

// Match returns a font that contains r. It tries the families in order
// first, as the package-level Match does, and then every font; in
// each case it picks the face closest to weight and italic, as Match
// does, and among equally close faces the first in the slice given to
// NewCoverage. Only the cmaps of the named families are read when one
// of them contains r.
func (c *Coverage) Match(r rune, families []string, weight int, italic bool) (Font, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var cand []int
	for _, fam := range families {
		cand = cand[:0]
		for _, i := range c.byFamily[strings.ToLower(fam)] {
			if sfnt.Covers(c.set(i), r) {
				cand = append(cand, i)
			}
		}
		if i := closest(c.fonts, cand, weight, italic); i >= 0 {
			return c.fonts[i], true
		}
	}
	cand = cand[:0]
	for _, i := range c.covering(r) {
		cand = append(cand, int(i))
	}
	if i := closest(c.fonts, cand, weight, italic); i >= 0 {
		return c.fonts[i], true
	}
	return Font{}, false
}
