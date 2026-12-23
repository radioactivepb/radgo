package fontconfig

import (
	"slices"
	"strings"
)

// glob is a compiled <selectfont> glob: '*' is any run of bytes (slashes
// too), '?' one byte, everything else itself. A glob is split at its
// stars into an anchored prefix, an anchored suffix and the segments
// between, which are found leftmost-first in order. That is exact for
// globs (taking the leftmost match of a segment leaves the most room for
// the rest) and costs O(len(s) + len(g)) per match, with the segment
// search below, instead of backtracking.
type glob struct {
	star     bool // has a '*'; else pre is the whole glob
	pre, suf string
	mid      []segment
	minLen   int // bytes any match needs
}

// segment is a part of a glob between two stars.
type segment struct {
	s string
	// For a segment with '?' (at most 64 bytes): bit j of q is set when
	// s[j] is '?', and lits lists, by byte, the positions holding it.
	q    uint64
	lits []litMask
}

type litMask struct {
	c byte
	m uint64
}

// maxWildSegment is the longest segment between stars that may hold a
// '?' (the bit-parallel search uses one bit per byte).
const maxWildSegment = 64

// compileGlob compiles g; ok is false for a glob this package does not
// evaluate (a '?' in a segment longer than maxWildSegment between stars).
func compileGlob(g string) (glob, bool) {
	// Collapse runs of stars: "a**b" matches what "a*b" does.
	for strings.Contains(g, "**") {
		g = strings.ReplaceAll(g, "**", "*")
	}
	parts := strings.Split(g, "*")
	if len(parts) == 1 {
		return glob{pre: g, minLen: len(g)}, true
	}
	gl := glob{star: true, pre: parts[0], suf: parts[len(parts)-1]}
	gl.minLen = len(gl.pre) + len(gl.suf)
	for _, p := range parts[1 : len(parts)-1] {
		seg := segment{s: p}
		if strings.IndexByte(p, '?') >= 0 {
			if len(p) > maxWildSegment {
				return glob{}, false
			}
			for j := 0; j < len(p); j++ {
				if p[j] == '?' {
					seg.q |= 1 << j
					continue
				}
				i, found := slices.BinarySearchFunc(seg.lits, p[j], func(l litMask, c byte) int { return int(l.c) - int(c) })
				if !found {
					seg.lits = slices.Insert(seg.lits, i, litMask{c: p[j]})
				}
				seg.lits[i].m |= 1 << j
			}
		}
		gl.mid = append(gl.mid, seg)
		gl.minLen += len(p)
	}
	return gl, true
}

// equalWild reports whether pattern (with '?' wildcards, no stars)
// matches s, which has the same length.
func equalWild(pattern, s string) bool {
	for i := 0; i < len(pattern); i++ {
		if pattern[i] != '?' && pattern[i] != s[i] {
			return false
		}
	}
	return true
}

// index returns the first position of seg in s, or -1.
func (seg *segment) index(s string) int {
	if seg.q == 0 {
		return strings.Index(s, seg.s)
	}
	// Shift-and: bit j of d is set when seg.s[:j+1] matches the text
	// ending at i.
	m := len(seg.s)
	done := uint64(1) << (m - 1)
	var d uint64
	for i := 0; i < len(s); i++ {
		d = (d<<1 | 1) & (seg.q | seg.lit(s[i]))
		if d&done != 0 {
			return i - m + 1
		}
	}
	return -1
}

// lit returns the positions of byte c in the segment (binary search of
// lits, which is sorted and holds at most 64 bytes).
func (seg *segment) lit(c byte) uint64 {
	lo, hi := 0, len(seg.lits)
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		switch l := seg.lits[m].c; {
		case l == c:
			return seg.lits[m].m
		case l < c:
			lo = m + 1
		default:
			hi = m
		}
	}
	return 0
}

func (g *glob) match(s string) bool {
	if len(s) < g.minLen {
		return false
	}
	if !g.star {
		return len(s) == len(g.pre) && equalWild(g.pre, s)
	}
	if !equalWild(g.pre, s[:len(g.pre)]) || !equalWild(g.suf, s[len(s)-len(g.suf):]) {
		return false
	}
	rest := s[len(g.pre) : len(s)-len(g.suf)]
	for i := range g.mid {
		seg := &g.mid[i]
		j := seg.index(rest)
		if j < 0 {
			return false
		}
		rest = rest[j+len(seg.s):]
	}
	return true
}

// globMatch reports whether glob g matches s.
func globMatch(g, s string) bool {
	c, ok := compileGlob(g)
	return ok && c.match(s)
}
