package sfnt

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"slices"
)

// RuneRange is an inclusive range of characters, Lo through Hi.
type RuneRange struct{ Lo, Hi rune }

// RangeSet is a set of characters as sorted ranges that neither overlap
// nor touch, as Font.Coverage and ReadCoverage return it. The empty set
// contains nothing.
type RangeSet []RuneRange

// Contains reports whether r is in s, by binary search. s must be
// sorted and disjoint, as Font.Coverage returns it.
func (s RangeSet) Contains(r rune) bool {
	i, _ := slices.BinarySearchFunc(s, r, func(x RuneRange, r rune) int {
		switch {
		case x.Hi < r:
			return -1
		case x.Lo > r:
			return 1
		}
		return 0
	})
	return i < len(s) && s[i].Lo <= r && r <= s[i].Hi
}

// DefaultMaxCmapGroups is the ReadCoverage limit on character map groups
// and on the ranges of the result when maxGroups is 0. Real fonts stay
// far below it (a full CJK font has a few thousand groups).
const DefaultMaxCmapGroups = 1 << 16

// ErrTooLarge is returned by ReadCoverage for a character map past its
// maxGroups limit.
var ErrTooLarge = errors.New("sfnt: too large")

// maxCmapRead bounds how much of a cmap table ReadCoverage reads. A
// format 12 table giving every Unicode code point its own group is
// about 13 MiB.
const maxCmapRead = 16 << 20

// Coverage returns the characters, up to U+10FFFF, for which GlyphIndex
// returns a glyph other than 0. It is computed from the cmap each call;
// callers that test many characters keep the result.
func (f *Font) Coverage() RangeSet { return f.cmap.coverage(f.numGlyphs) }

// ReadCoverage returns what Font.Coverage returns for font i in a font
// file or collection, reading only the table directory, maxp and cmap
// (at most 16 MiB of it). Like ReadInfo, it is much cheaper than Parse
// for scanning many fonts, but it does not check that the font has the
// other tables Parse needs. A font with no cmap covers nothing.
//
// maxGroups bounds the work and the result: a character map subtable
// with more than maxGroups groups (format 12 or 13) or segments (format
// 4), or a result of more than maxGroups ranges, gives an error wrapping
// ErrTooLarge. Zero means DefaultMaxCmapGroups; a negative value means
// no limit. If r has a Size() int64 method, its result is taken as the
// file size.
func ReadCoverage(r io.ReaderAt, i int, maxGroups int) (RangeSet, error) {
	if maxGroups == 0 {
		maxGroups = DefaultMaxCmapGroups
	}
	f, _, _, _, err := readDirectory(r, i, map[uint32]int64{tag("maxp"): 6, tag("cmap"): maxCmapRead})
	if err != nil {
		return nil, err
	}
	if maxp := f.tables[tag("maxp")]; len(maxp) >= 6 {
		f.numGlyphs = int(maxp.u16(4))
	}
	if c := f.tables[tag("cmap")]; c != nil {
		f.cmap = parseCmap(c)
	}
	if n := f.cmap.groups(); maxGroups > 0 && n > maxGroups {
		return nil, fmt.Errorf("%w: cmap has %d groups, limit %d", ErrTooLarge, n, maxGroups)
	}
	cov := f.Coverage()
	if maxGroups > 0 && len(cov) > maxGroups {
		return nil, fmt.Errorf("%w: cmap coverage has %d ranges, limit %d", ErrTooLarge, len(cov), maxGroups)
	}
	return cov, nil
}

// groups returns the number of groups (formats 12 and 13) or segments
// (format 4) the chosen subtable declares and lookup can reach; 1 for
// formats 0 and 6.
func (c cmapTable) groups() int {
	switch c.format {
	case 0, 6:
		return 1
	case 4:
		return int(c.sub.u16(6)) / 2
	case 12, 13:
		return c.groupCount()
	}
	return 0
}

// coverage lists the characters lookup maps to a glyph in [1, numGlyphs).
func (c cmapTable) coverage(numGlyphs int) RangeSet {
	if c.sub == nil || numGlyphs <= 1 {
		return nil
	}
	var out RangeSet
	add := func(lo, hi rune) {
		if n := len(out); n > 0 && out[n-1].Hi+1 >= lo {
			out[n-1].Hi = max(out[n-1].Hi, hi)
			return
		}
		out = append(out, RuneRange{lo, hi})
	}
	valid := func(r rune) bool {
		g := c.lookup(r)
		return g != 0 && int(g) < numGlyphs
	}
	if groups, ok := c.sortedGroups(); ok {
		// Format 12 or 13 with sorted, disjoint groups, where the binary
		// search in lookupCode finds each group's own characters.
		s := c.sub
		for _, g := range groups {
			start, end, id := s.u32(g), min(s.u32(g+4), maxRune), s.u32(g+8)
			if c.format == 13 {
				if id != 0 && id < uint32(numGlyphs) {
					add(rune(start), rune(end))
				}
				continue
			}
			// Glyph id+k for character start+k: keep 1 <= id+k < numGlyphs.
			if id >= uint32(numGlyphs) {
				continue
			}
			lo := start
			if id == 0 {
				lo++
			}
			hi := min(end, start+(uint32(numGlyphs)-1-id))
			if lo <= hi {
				add(rune(lo), rune(hi))
			}
		}
	} else {
		// Ask lookup about every character the subtable names, so that
		// overlapping or unsorted ranges give what GlyphIndex gives.
		for _, iv := range c.candidates() {
			for r := iv.Lo; r <= iv.Hi; r++ {
				if valid(r) {
					add(r, r)
				}
			}
		}
	}
	if c.symbol {
		// lookup also finds U+0000-00FF at U+F000-F0FF.
		var low []RuneRange
		for r := rune(0); r < 0x100; r++ {
			if valid(r) {
				low = append(low, RuneRange{r, r})
			}
		}
		out = normalize(append(out, low...))
	}
	return out
}

// maxRune is the last Unicode code point.
const maxRune = 0x10ffff

// groupCount is the number of format 12/13 groups lookupCode searches.
func (c cmapTable) groupCount() int {
	s := c.sub
	n := (len(s) - 16) / 12
	if k := int64(s.u32(12)); k < int64(n) {
		n = int(k)
	}
	return max(n, 0)
}

// sortedGroups returns the offsets of a format 12 or 13 subtable's
// groups when they are sorted and disjoint (ignoring groups that start
// past U+10FFFF).
func (c cmapTable) sortedGroups() ([]int, bool) {
	if c.format != 12 && c.format != 13 {
		return nil, false
	}
	n := c.groupCount()
	out := make([]int, 0, n)
	var prevEnd int64 = -1
	for m := 0; m < n; m++ {
		g := 16 + 12*m
		start, end := c.sub.u32(g), c.sub.u32(g+4)
		if start > end || int64(start) <= prevEnd {
			return nil, false
		}
		prevEnd = int64(end)
		if start <= maxRune {
			out = append(out, g)
		}
	}
	return out, true
}

// candidates returns the characters up to U+10FFFF the subtable names,
// as sorted, disjoint ranges.
func (c cmapTable) candidates() []RuneRange {
	s := c.sub
	var out []RuneRange
	switch c.format {
	case 0:
		out = append(out, RuneRange{0, 0xff})
	case 6:
		first, count := rune(s.u16(6)), rune(s.u16(8))
		if count > 0 {
			out = append(out, RuneRange{first, first + count - 1})
		}
	case 4:
		segX2 := int(s.u16(6))
		if 14+4*segX2+2 > len(s) {
			return nil
		}
		for m := 0; m < segX2/2; m++ {
			end, start := rune(s.u16(14+2*m)), rune(s.u16(16+segX2+2*m))
			if start <= end {
				out = append(out, RuneRange{start, end})
			}
		}
	case 12, 13:
		for m := range c.groupCount() {
			g := 16 + 12*m
			start, end := s.u32(g), min(s.u32(g+4), maxRune)
			if start <= end {
				out = append(out, RuneRange{rune(start), rune(end)})
			}
		}
	}
	return normalize(out)
}

// normalize sorts ranges and merges those that overlap or touch.
func normalize(rs []RuneRange) []RuneRange {
	slices.SortFunc(rs, func(a, b RuneRange) int { return cmp.Compare(a.Lo, b.Lo) })
	out := rs[:0]
	for _, r := range rs {
		if n := len(out); n > 0 && out[n-1].Hi+1 >= r.Lo {
			out[n-1].Hi = max(out[n-1].Hi, r.Hi)
			continue
		}
		out = append(out, r)
	}
	return out
}
