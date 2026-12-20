package fontset

import "git.radon.win/radon/radlib-go/v2/font/sfnt"

// Coverage is the set of code points a font's character map supports. It
// is built once per font file and face index, from the cmap's ranges, and
// is immutable and safe for concurrent use.
//
// Representation: a two-level bitmap. The top level has one entry per
// 256-code-point page (4352 pages for U+0-10FFFF); each entry points to a
// 32-byte bitmap, or to one of two shared pages meaning "all" or "none".
// Has is two loads and a bit test, with no allocation; a typical Latin
// font costs well under 1 KiB, a CJK font about 100 KiB.
//
// The zero Coverage covers nothing.
type Coverage struct {
	pages []*[32]byte
	n     int
}

// BuildCoverage reads f's character map. It enumerates the cmap's groups
// through the sfnt proposal P1 (DESIGN.md); maxGroups bounds the work
// (0 means DefaultLimits.MaxCmapGroups). Code points mapped to glyph 0
// are not covered.
func BuildCoverage(f *sfnt.Font, maxGroups int) (*Coverage, error) { panic("unimplemented") }

// NewCoverage builds a Coverage from ranges, for tests and for the
// persistent scan cache. Ranges need not be sorted.
func NewCoverage(ranges []RuneRange) *Coverage { panic("unimplemented") }

// Has reports whether r is covered. A nil Coverage covers nothing.
func (c *Coverage) Has(r rune) bool {
	if c == nil || r < 0 || int(r>>8) >= len(c.pages) {
		return false
	}
	p := c.pages[r>>8]
	return p != nil && p[(r&0xff)>>3]&(1<<(r&7)) != 0
}

// HasAll reports whether every code point of s is covered, ignoring
// default ignorable code points (ZWJ, ZWNJ, variation selectors, which
// the shaper hides) and treating invalid UTF-8 as U+FFFD. This is the
// cluster test of CSS Fonts 4 section 5.3 step 1.1; the canonical
// equivalence step 1.2 is done by List, which knows the normalizer.
func (c *Coverage) HasAll(s string) bool { panic("unimplemented") }

// Len returns the number of covered code points.
func (c *Coverage) Len() int {
	if c == nil {
		return 0
	}
	return c.n
}

// Ranges returns the covered code points as a normalized RangeSet, for
// the persistent cache and for tests.
func (c *Coverage) Ranges() RangeSet { panic("unimplemented") }

// Intersects reports whether c covers any code point of s; it lets the
// unicode-range loader skip faces whose range the font does not even
// cover.
func (c *Coverage) Intersects(s RangeSet) bool { panic("unimplemented") }
