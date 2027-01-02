package vt

import (
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/unicode/norm"
)

// A cell holds one rune, or a grapheme cluster: a base character followed
// by combining marks (and, later, emoji joined with ZWJ). Clusters are
// interned in a table of the Screen's own and the cell's Rune holds
// clusterBase+index, so a Cell stays the same size whatever it holds. The
// id means something only to the Screen that made the cell.

const (
	clusterBase = 0x110000 // just past the last Unicode code point
	maxRunes    = 16       // per cluster; what comes after that many is dropped
)

// maxClusters bounds a screen's cluster table. A variable so tests can
// fill the table quickly.
var maxClusters = 1 << 20

// clusterTable is a screen's table of clusters. When it is full, the ids no
// cell uses any more are reclaimed (see Screen.collectRefs).
type clusterTable struct {
	text []string // by id - clusterBase; "" for a reclaimed id
	ids  map[string]rune
	free []rune // reclaimed ids
	wait int    // misses to let pass before collecting again (see refill)
}

// full reports whether a new cluster needs the id of another.
func (t *clusterTable) full() bool { return len(t.free) == 0 && len(t.text) >= maxClusters }

// IsCluster reports whether r stands for a cluster rather than a rune, or
// for sized text (see Screen.SizedText).
func IsCluster(r rune) bool { return r >= clusterBase }

// ClusterText returns the text a cell's Rune stands for: the rune itself,
// or, for a cluster (see IsCluster), its text in s's cluster table. A
// cluster id means something only in the Screen whose cell holds it.
//
// For sized text (see Screen.SizedText) that is the text in the first cell
// of its block, and nothing in the others.
func (s *Screen) ClusterText(r rune) string {
	if !IsCluster(r) {
		return string(r)
	}
	if isSized(r) {
		if r%sizedIndex != 0 || isPad(r) {
			return ""
		}
		return s.sizedKey(r).text
	}
	if i := int(r - clusterBase); i < len(s.clusters.text) && s.clusters.text[i] != "" {
		return s.clusters.text[i]
	}
	return "\uFFFD"
}

// Base returns the first rune of what a cell of s holds: the character the
// marks sit on.
func (s *Screen) Base(r rune) rune {
	if !IsCluster(r) {
		return r
	}
	if isPad(r) {
		return ' '
	}
	if isSized(r) {
		b, _ := utf8.DecodeRuneInString(s.sizedKey(r).text)
		return b
	}
	b, _ := utf8.DecodeRuneInString(s.ClusterText(r))
	return b
}

// CellText returns the text of c, a cell of s: its rune or its whole
// cluster. A spacer (see Cell.Spacer) reads as a blank. The right half of a
// wide character has none: it gives "".
func (s *Screen) CellText(c Cell) string {
	if c.Width == 0 && c.Rune == 0 {
		return ""
	}
	if c.Rune == 0 && c.Width == 1 || isPad(c.Rune) {
		return " "
	}
	return s.ClusterText(c.Rune)
}

// Spacer reports whether c is the blank left at the end of a row when a
// wide character didn't fit there and wrapped to the next, or one of those
// left by a block of sized text (see Options.TextSizing), or the last cell of
// a line of double width (see Screen.LineSize): it is not part of the text.
func (c Cell) Spacer() bool { return isSpacer(c) || isPad(c.Rune) }

// combine returns what a cell holding r becomes with mark appended. A pair
// that has a precomposed form (e + U+0301 = é, Hangul jamo and the syllable
// they make) becomes that single rune; anything else becomes a cluster.
// When the table is full and no id can be reclaimed, r is returned: the
// mark is dropped.
//
// This is the common case of normalization form C, not all of it. Marks
// are kept in the order they arrive, so a mark that would have to pass one
// already there to compose does not: ê followed by a dot below stays those
// two rather than becoming ệ, as e, dot below, circumflex does. Both are
// drawn the same, since shaping normalizes the cluster.
func (s *Screen) combine(r, mark rune) rune {
	if !IsCluster(r) {
		if c, ok := norm.Compose(r, mark); ok {
			return c
		}
	}
	t := &s.clusters
	var buf [maxRunes * utf8.UTFMax]byte
	text, n := buf[:0], 1
	if !IsCluster(r) {
		text = utf8.AppendRune(text, r)
	} else if i := int(r - clusterBase); i < len(t.text) && t.text[i] != "" {
		text = append(text, t.text[i]...)
		n = utf8.RuneCount(text)
	} else {
		return r
	}
	if n >= maxRunes {
		return r
	}
	text = utf8.AppendRune(text, mark)
	if id, ok := t.ids[string(text)]; ok {
		return id
	}
	if t.full() {
		s.refill(&t.wait)
		if len(t.free) == 0 {
			return r
		}
	}
	if t.ids == nil {
		t.ids = map[string]rune{}
	}
	key := string(text)
	var id rune
	if len(t.free) > 0 {
		id = t.free[len(t.free)-1]
		t.free = t.free[:len(t.free)-1]
		t.text[id-clusterBase] = key
	} else {
		id = rune(clusterBase + len(t.text))
		t.text = append(t.text, key)
	}
	t.ids[key] = id
	return id
}

// refill is called when a table is full. It reclaims the ids no cell uses
// (collectRefs), unless the last collection freed little and not enough
// misses have passed since (wait, set by collectRefs, counts them down):
// so a screen whose table is all in use scans its cells once per many
// entries asked for, not once for each.
func (s *Screen) refill(wait *int) {
	if s.keepRefs {
		return
	}
	if *wait > 0 {
		*wait--
		return
	}
	s.collectRefs()
}

// isMark reports whether r, a character of no width, attaches to the
// character before it: combining marks, the zero width joiner and
// non-joiner, variation selectors, tag characters, and the Hangul jamo that
// complete a syllable. The other characters of no width are controls and
// invisible format characters (zero width space, direction marks, byte
// order mark), which end a cluster and are not kept.
func isMark(r rune) bool {
	return isMarkBreak(r)
}
