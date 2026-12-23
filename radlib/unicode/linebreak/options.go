package linebreak

import "git.radon.win/radon/radgo/radlib/internal/utf8g"

// Dictionary finds word boundaries inside a run of complex-context text
// (Line_Break class SA: Thai, Lao, Khmer, Myanmar and similar scripts),
// which UAX #14 leaves to the implementation. A Dictionary must be safe
// for concurrent use.
//
// Experimental: new in 0.3.
type Dictionary interface {
	// WordBreaks appends to dst the indexes into run (counted in runes)
	// where a new word starts, excluding 0 and len(run), in increasing
	// order, and returns dst. run is one run of SA characters with the
	// combining marks attached to them, at most 1024 runes long (longer
	// runs are passed in overlapping pieces). A run starts with an SA
	// mark only when the mark has nothing to attach to (at the start of
	// the text or after a space), and a piece of a long run may start
	// with marks when the run holds hundreds of them. WordBreaks must not
	// keep run or modify it. A Dictionary that does not know the script
	// appends nothing.
	//
	// The breaker does not trust the result: it ignores indexes out of
	// range or not increasing, and indexes before a combining mark or
	// ZWJ or just after a ZWJ, so a faulty Dictionary cannot split a
	// character from its marks.
	WordBreaks(dst []int, run []rune) []int
}

// Options adjusts line breaking. A nil *Options means all defaults, the
// behaviour of [Segments], [Breaks] and [NewBreaker].
//
// Experimental: new in 0.3.
type Options struct {
	// Dictionary, if not nil, adds break opportunities inside runs of
	// SA characters at the word boundaries it reports. Breaks at the
	// edges of a run, and all other breaks, are unchanged, so the
	// result is always a superset of the breaks without a Dictionary.
	// Nil means none: SA characters are treated as AL (or CM for marks),
	// as UAX #14's default rule LB1 says.
	// git.radon.win/radon/radgo/radlib/unicode/linebreak/dict has a
	// Dictionary for Thai, Lao, Khmer and Myanmar.
	Dictionary Dictionary
}

const (
	maxWindow    = 1024 // runes passed to a Dictionary at once
	windowMargin = 64   // breaks this close to a cut window end are redone
)

// saRun is the Breaker's scratch for dictionary breaks: the current
// window of an SA run and the byte offsets of the breaks found in it.
type saRun struct {
	runes []rune
	offs  []int // byte offset of each rune in runes
	idx   []int // Dictionary output
	queue []int // byte offsets of the breaks still ahead, increasing
	qi    int
	end   int  // byte offset where the window's coverage ends
	cont  bool // the run goes on past end (the window was cut)
}

// queued reports whether a dictionary break is queued at byte offset pos,
// dropping queued offsets before it.
func queued(sa *saRun, pos int) bool {
	if sa == nil {
		return false
	}
	for sa.qi < len(sa.queue) && sa.queue[sa.qi] < pos {
		sa.qi++
	}
	if sa.qi < len(sa.queue) && sa.queue[sa.qi] == pos {
		sa.qi++
		return true
	}
	return false
}

func markClass(c uint8) bool { return c == clCM || c == clZWJ }

// saStart reports whether u, coming after the unit prev, can start an SA
// run: an SA character that is not a mark, or an SA mark that does not
// attach to prev (at the start of the text, after a space or a hard
// break: LB10 treats it as AL). An SA mark after other text attaches to
// that text (LB9) and is not part of the run.
func saStart(u unit, prev uint8) bool {
	if u.flags&flagSA == 0 {
		return false
	}
	return !markClass(u.cl) || prev == clSOT || hard(prev) || prev == clSP || prev == clZW
}

// startRun reads the SA run (or the rest of a cut one) starting at byte
// offset start, at most maxWindow runes, asks b.dict for its word breaks
// and queues those that pass the checks.
func startRun[T Text](b *Breaker[T], start int) {
	sa := b.sa
	s := b.s
	if sa == nil {
		// Sized to the text, which bounds the run's rune count, so a
		// short label does not pay for a whole window; append grows
		// the slices up to maxWindow for a long run.
		n := min(maxWindow, len(s)-start)
		sa = &saRun{
			runes: make([]rune, 0, n),
			offs:  make([]int, 0, n+1),
		}
		b.sa = sa
	}
	// A continued run may restart at a mark (when a long stretch of
	// marks has no base to restart at); it belongs to the run.
	marksOK := sa.cont && start == sa.end
	sa.runes, sa.offs = sa.runes[:0], sa.offs[:0]
	sa.queue, sa.qi = sa.queue[:0], 0
	sa.cont = false
	p := start
	for p < len(s) {
		r, n := utf8g.DecodeRune(s[p:])
		u := lookup(r)
		if u.flags&flagSA == 0 && !(markClass(u.cl) && (marksOK || len(sa.runes) > 0)) {
			break
		}
		if len(sa.runes) == maxWindow {
			sa.cont = true
			break
		}
		sa.runes = append(sa.runes, r)
		sa.offs = append(sa.offs, p)
		p += n
	}
	n := len(sa.runes)
	if n == 0 {
		sa.end = start
		return
	}
	sa.offs = append(sa.offs, p) // offs[n]: where the window's runes end
	// isBase reports whether a window may start at rune k (k <= n): not
	// at a mark and not just after a ZWJ.
	isBase := func(k int) bool {
		var r rune
		if k < n {
			r = sa.runes[k]
		} else {
			r, _ = utf8g.DecodeRune(s[p:])
		}
		return !markClass(lookup(r).cl) && lookup(sa.runes[k-1]).cl != clZWJ
	}
	cut := n
	if sa.cont {
		// End the window before a base character, so the next window
		// starts with one, if one is in the second half.
		for k := n; k > n/2; k-- {
			if isBase(k) {
				cut = k
				break
			}
		}
	}
	sa.idx = b.dict.WordBreaks(sa.idx[:0], sa.runes[:cut:cut])
	limit := cut
	if sa.cont {
		limit = cut - windowMargin
	}
	last := 0
	for _, i := range sa.idx {
		if i <= last || i >= limit {
			continue
		}
		if markClass(lookup(sa.runes[i]).cl) || lookup(sa.runes[i-1]).cl == clZWJ {
			continue
		}
		sa.queue = append(sa.queue, sa.offs[i])
		last = i
	}
	switch {
	case !sa.cont:
		sa.end = p
	case last >= cut/2:
		// Restart at the last kept break, so the next window sees the
		// words around the cut in full.
		sa.end = sa.offs[last]
	default:
		// No break kept in the second half: restart just before the
		// margin, so breaks dropped there are found again (a break at
		// a window's start is not reported), at a base character if
		// there is one in the second half, else at a mark. Either way
		// the next window starts at least cut/2 runes further on.
		k := limit - 1
		for j := limit - 1; j > cut/2; j-- {
			if isBase(j) {
				k = j
				break
			}
		}
		sa.end = sa.offs[k]
	}
}
