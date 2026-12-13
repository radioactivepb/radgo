package bidi

import "git.radon.win/radon/radlib-go/v2/internal/utf8g"

// Result holds the resolved levels of a text, one per code point, and the
// byte offset of each code point. Create one with [Resolve]. The zero
// Result is equivalent to Resolve(""): its Len is 0, it has no paragraphs,
// and Offset(0) is 0. A Result is read-only and safe for concurrent use.
type Result struct {
	offsets []int // byte offset of each code point, plus len(text) at the end
	initial []Class
	levels  []uint8
	paras   []Paragraph
}

// Paragraph describes one paragraph of a [Result]. Paragraphs tile the
// text in order: the first starts at byte 0, each starts where the previous
// one ends, and the last ends at the text length.
type Paragraph struct {
	// Start and End are the paragraph's byte range in the text, End
	// exclusive. The range includes the paragraph separator (class [B],
	// such as '\n', "\r" or U+2029) that ends it, if any. "\r\n" is one
	// separator: it ends the paragraph, and its '\n' belongs to that
	// paragraph (and takes its level), not to a paragraph of its own.
	Start, End int
	// Level is the paragraph embedding level: 0 left-to-right, 1
	// right-to-left.
	Level      uint8
	first, end int // code point range
}

// Run is a maximal run of text at one embedding level, as returned in
// visual order by [Result.VisualRuns]. Its bytes are contiguous in the
// original (logical) text.
type Run struct {
	// Start and End are the run's byte range in the original text, End
	// exclusive.
	Start, End int
	// Level is the resolved embedding level after rule L1; odd levels are
	// right-to-left. The maximum is 126.
	Level uint8
}

// RTL reports whether the run is displayed right to left (its level is
// odd): draw its code points in reverse order, mirrored with [Mirror].
func (r Run) RTL() bool { return r.Level&1 == 1 }

// Resolve computes embedding levels for s, which is UTF-8 text (invalid
// bytes count as one code point each, class [ON]). Each paragraph (ended
// by a paragraph separator of class [B]: LF, CR, U+001C to U+001E, NEL
// (U+0085) or U+2029) is resolved separately with base direction dir. The
// pair "\r\n" is one separator (one newline function, Unicode section
// 5.8), not two. It never fails; empty s
// gives a Result with no paragraphs. s is not retained. Time and memory are
// linear in len(s).
func Resolve[T Text](s T, dir Direction) *Result {
	res := &Result{}
	var brk []bracket
	hasBrackets := false
	for i := 0; i < len(s); {
		r, n := utf8g.DecodeRune(s[i:])
		res.offsets = append(res.offsets, i)
		res.initial = append(res.initial, LookupClass(r))
		b := bracketOf(r)
		if b.typ != 0 {
			hasBrackets = true
		}
		brk = append(brk, b)
		i += n
	}
	res.offsets = append(res.offsets, len(s))
	if !hasBrackets {
		brk = nil
	}
	res.levels = make([]uint8, len(res.initial))
	start := 0
	for i := 0; i <= len(res.initial); i++ {
		if i < len(res.initial) && res.initial[i] != B {
			continue
		}
		end := i
		if i < len(res.initial) {
			end = i + 1
			// "\r\n" is one paragraph separator, not two.
			if s[res.offsets[i]] == '\r' && end < len(res.initial) && s[res.offsets[end]] == '\n' {
				end++
				i++
			}
		}
		if end == start {
			break
		}
		var pb []bracket
		if brk != nil {
			pb = brk[start:end]
		}
		p := newParagraph(res.initial[start:end], pb, dir)
		copy(res.levels[start:end], p.levels)
		res.paras = append(res.paras, Paragraph{
			Start: res.offsets[start], End: res.offsets[end], Level: p.level, first: start, end: end,
		})
		start = end
	}
	return res
}

// Paragraphs returns the paragraphs of the text in order (none for empty
// text). The slice is shared with r; do not modify it.
func (r *Result) Paragraphs() []Paragraph { return r.paras }

// Len returns the number of code points in the text (invalid UTF-8 bytes
// count one each).
func (r *Result) Len() int { return len(r.initial) }

// Offset returns the byte offset of code point i, for 0 <= i <= Len();
// Offset(Len()) is the length of the text. It panics for i outside
// [0, Len()]. The zero Result is equivalent to Resolve(""), so its
// Offset(0) is 0.
func (r *Result) Offset(i int) int {
	if len(r.offsets) == 0 && i == 0 {
		return 0
	}
	return r.offsets[i]
}

// Level returns the resolved embedding level of code point i, for
// 0 <= i < Len(), before the line-based adjustments of rule L1. It panics
// for other i. Characters removed by rule X9 (embedding controls and [BN])
// report the level of the character before them, or the paragraph level
// when they start the paragraph. For display use
// [Result.VisualRuns] or [Result.LineLevels] instead, which apply L1.
func (r *Result) Level(i int) uint8 { return r.levels[i] }

// IsMixed reports whether any code point has a level other than 0. When it
// is false every paragraph is plain left-to-right text that displays in
// logical order and needs no reordering. When it is true the text may
// need reordering (an even level above 0 alone, as from an embedding,
// does not change the order).
func (r *Result) IsMixed() bool {
	for _, l := range r.levels {
		if l != 0 {
			return true
		}
	}
	return false
}

// index returns the code point index that starts at byte offset off,
// or the next one after it.
func (r *Result) index(off int) int {
	lo, hi := 0, len(r.offsets)-1
	for lo < hi {
		m := (lo + hi) / 2
		if r.offsets[m] < off {
			lo = m + 1
		} else {
			hi = m
		}
	}
	return lo
}

// paraOf returns the paragraph holding code point i, or the first one
// when none does. Laying out a document asks this once per line, so it is
// a binary search.
func (r *Result) paraOf(i int) Paragraph {
	lo, hi := 0, len(r.paras)
	for lo < hi {
		m := (lo + hi) / 2
		if r.paras[m].end <= i {
			lo = m + 1
		} else {
			hi = m
		}
	}
	switch {
	case lo < len(r.paras) && i >= r.paras[lo].first:
		return r.paras[lo]
	case len(r.paras) > 0:
		return r.paras[0]
	}
	return Paragraph{}
}

// VisualRuns returns the runs of the line occupying bytes [start, end) in
// visual (left-to-right display) order, applying rules L1 and L2. Offsets
// inside a code point are rounded up to the next code point boundary;
// offsets past the text are clamped. A line may not span paragraphs; a
// line that does is clipped to the paragraph containing start. It returns
// nil for an empty line. Text in odd-level runs is displayed reversed,
// with mirrored glyphs (see [Run.RTL] and [Mirror]). Adjacent code points
// of the same level are merged into one run. The returned slice is newly
// allocated.
func (r *Result) VisualRuns(start, end int) []Run {
	a, b := r.index(start), r.index(end)
	if a >= b {
		return nil
	}
	para := r.paraOf(a)
	b = min(b, para.end)
	lv := lineLevels(r.initial, r.levels, para.Level, a, b)
	order := reorder(lv)
	var runs []Run
	for _, k := range order {
		i := a + k
		s, e := r.offsets[i], r.offsets[i+1]
		if n := len(runs); n > 0 && runs[n-1].Level == lv[k] {
			last := &runs[n-1]
			if last.End == s && !last.RTL() {
				last.End = e
				continue
			}
			if last.Start == e && last.RTL() {
				last.Start = s
				continue
			}
		}
		runs = append(runs, Run{s, e, lv[k]})
	}
	return runs
}

// LineLevels returns the levels of code points [first, end) of the
// paragraph containing first, after rule L1, and their visual order after
// rule L2. first and end are code point indices (see [Result.Offset] to map
// them to bytes). levels[k] is the level of code point first+k; order lists
// indices relative to first, leftmost displayed first, so code point
// first+order[0] is drawn at the left. first is clamped to 0, and end to the
// end of the paragraph; an empty or out-of-range line gives nil results.
// Both slices are newly allocated and have the same length.
//
// Use it instead of [Result.VisualRuns] when you lay out per code point (for
// example to place a caret).
func (r *Result) LineLevels(first, end int) (levels []uint8, order []int) {
	first = max(first, 0)
	if first >= len(r.initial) {
		return nil, nil
	}
	para := r.paraOf(first)
	end = min(end, para.end)
	if end <= first {
		return nil, nil
	}
	levels = lineLevels(r.initial, r.levels, para.Level, first, end)
	return levels, reorder(levels)
}
