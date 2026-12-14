package vt

import (
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"git.radon.win/radon/radlib-go/v2/unicode/norm"
)

// A cell holds one rune, or a grapheme cluster: a base character followed
// by combining marks (and, later, emoji joined with ZWJ). Clusters are
// interned in a process-wide table and the cell's Rune holds
// clusterBase+index, so a Cell stays the same size whatever it holds.

const (
	clusterBase = 0x110000 // just past the last Unicode code point
	maxClusters = 1 << 20
	maxRunes    = 16 // per cluster; what comes after that many is dropped
)

// clusters is append-only. Adding one takes the lock; reading one doesn't:
// readers load the published slice, whose elements never change.
var clusters struct {
	sync.Mutex
	text []string // only under the lock
	ids  map[string]rune
	pub  atomic.Pointer[[]string]
}

func clusterAt(i int) (string, bool) {
	p := clusters.pub.Load()
	if p == nil || i >= len(*p) {
		return "", false
	}
	return (*p)[i], true
}

// IsCluster reports whether r stands for a cluster rather than a rune.
func IsCluster(r rune) bool { return r >= clusterBase }

// ClusterText returns the text a cell's Rune stands for.
func ClusterText(r rune) string {
	if !IsCluster(r) {
		return string(r)
	}
	if t, ok := clusterAt(int(r - clusterBase)); ok {
		return t
	}
	return "�"
}

// Base returns the first rune of what a cell holds: the character the
// marks sit on.
func Base(r rune) rune {
	if !IsCluster(r) {
		return r
	}
	b, _ := utf8.DecodeRuneInString(ClusterText(r))
	return b
}

// Text returns the cell's text: its rune or its whole cluster. A spacer
// (see spacer) reads as a blank.
func (c Cell) Text() string {
	if c.Rune == 0 && c.Width == 1 {
		return " "
	}
	return ClusterText(c.Rune)
}

// Spacer reports whether c is the blank left at the end of a row when a
// wide character didn't fit there and wrapped to the next: it is not part
// of the text.
func (c Cell) Spacer() bool { return isSpacer(c) }

// combine returns what a cell holding r becomes with mark appended. A pair
// that has a precomposed form (e + U+0301 = é, Hangul jamo and the syllable
// they make) becomes that single rune; anything else becomes a cluster.
//
// This is the common case of normalization form C, not all of it. Marks
// are kept in the order they arrive, so a mark that would have to pass one
// already there to compose does not: ê followed by a dot below stays those
// two rather than becoming ệ, as e, dot below, circumflex does. Both are
// drawn the same, since shaping normalizes the cluster.
func combine(r, mark rune) rune {
	if !IsCluster(r) {
		if c, ok := norm.Compose(r, mark); ok {
			return c
		}
	}
	var buf [maxRunes * utf8.UTFMax]byte
	text, n := buf[:0], 1
	clusters.Lock()
	defer clusters.Unlock()
	if !IsCluster(r) {
		text = utf8.AppendRune(text, r)
	} else if i := int(r - clusterBase); i < len(clusters.text) {
		text = append(text, clusters.text[i]...)
		n = utf8.RuneCount(text)
	} else {
		return r
	}
	if n >= maxRunes {
		return r
	}
	text = utf8.AppendRune(text, mark)
	if id, ok := clusters.ids[string(text)]; ok {
		return id
	}
	if len(clusters.text) >= maxClusters {
		return r
	}
	if clusters.ids == nil {
		clusters.ids = map[string]rune{}
	}
	id := rune(clusterBase + len(clusters.text))
	key := string(text)
	clusters.text = append(clusters.text, key)
	clusters.ids[key] = id
	pub := clusters.text
	clusters.pub.Store(&pub)
	return id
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
