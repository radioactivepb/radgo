package bidi

import "git.radon.win/radon/radlib-go/internal/utf8g"

// Result holds the resolved levels of a text.
type Result struct {
	offsets []int // byte offset of each code point, plus len(text) at the end
	initial []Class
	levels  []uint8
	paras   []Paragraph
}

// Paragraph describes one paragraph of a Result.
type Paragraph struct {
	Start, End int   // byte range, including the paragraph separator if any
	Level      uint8 // paragraph embedding level: 0 left-to-right, 1 right-to-left
	first, end int   // code point range
}

// Run is a maximal run of text at one embedding level, in visual order.
type Run struct {
	Start, End int   // byte range in the original text
	Level      uint8 // odd levels are right-to-left
}

// RTL reports whether the run is displayed right to left.
func (r Run) RTL() bool { return r.Level&1 == 1 }

// Resolve computes embedding levels for s. Each paragraph (ended by a
// paragraph separator such as '\n' or U+2029) is resolved separately with
// base direction dir.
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

// Paragraphs returns the paragraphs of the text in order.
func (r *Result) Paragraphs() []Paragraph { return r.paras }

// Len returns the number of code points.
func (r *Result) Len() int { return len(r.initial) }

// Offset returns the byte offset of code point i; Offset(Len()) is the
// length of the text.
func (r *Result) Offset(i int) int { return r.offsets[i] }

// Level returns the resolved embedding level of code point i, before the
// line-based adjustments of rule L1.
func (r *Result) Level(i int) uint8 { return r.levels[i] }

// IsMixed reports whether any code point has an odd level, that is, whether
// the text needs reordering at all.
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
// visual (left-to-right display) order, applying rules L1 and L2. A line
// may not span paragraphs; a line that does is clipped to the paragraph
// containing start. Text in odd-level runs is displayed reversed, with
// mirrored glyphs (see Mirror).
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
// paragraph containing first, after rule L1, and their visual order
// (indices relative to first) after rule L2. first is clamped to 0, and end
// to the end of the paragraph; an empty or out-of-range line gives empty
// results.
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
