// Package sarun splits runs of complex-context text (Line_Break class SA:
// Thai, Lao, Khmer, Myanmar and similar scripts) with a dictionary. Packages
// linebreak and segment share it: each collects the characters of a run by
// its own rules, and a Run asks the dictionary about them, checks the answer
// and keeps the breaks.
package sarun

// A Dictionary has the method of linebreak.Dictionary and
// segment.Dictionary, which document it.
type Dictionary interface {
	WordBreaks(dst []int, run []rune) []int
}

const (
	// MaxWindow is the number of runes given to a Dictionary at once.
	MaxWindow = 1024

	margin = 64 // breaks this close to a cut window's end are redone
)

const zwj = 0x200D

// Run is the current window of a run and the breaks found in it. To use
// it, call Reset, then Add for each character until it returns false or
// the run ends, then Split.
type Run struct {
	// End is the byte offset where the window's coverage ends. When
	// Cont is set the run goes on past it, and the next window starts
	// there.
	End  int
	Cont bool

	runes []rune
	offs  []int // byte offset of each rune in runes
	idx   []int // Dictionary output
	queue []int // byte offsets of the breaks still ahead, increasing
	qi    int
}

// New returns a Run for a text with textLen bytes left. The size bounds
// the rune count, so a short label does not pay for a whole window; the
// slices grow up to MaxWindow for a long run.
func New(textLen int) *Run {
	n := min(MaxWindow, textLen)
	return &Run{runes: make([]rune, 0, n), offs: make([]int, 0, n+1)}
}

// Reset empties the window and drops the breaks.
func (w *Run) Reset() {
	w.runes, w.offs = w.runes[:0], w.offs[:0]
	w.queue, w.qi = w.queue[:0], 0
	w.Cont = false
}

// Len is the number of characters in the window.
func (w *Run) Len() int { return len(w.runes) }

// Add appends the character r at byte offset off. It returns false, and
// sets Cont, when the window is full.
func (w *Run) Add(r rune, off int) bool {
	if len(w.runes) == MaxWindow {
		w.Cont = true
		return false
	}
	w.runes = append(w.runes, r)
	w.offs = append(w.offs, off)
	return true
}

// Split finds the breaks in the window, which must not be empty. end is the
// byte offset after its last character, and next, when Cont is set, the
// character there. isMark reports whether a character is a combining mark or
// ZWJ. A break before a mark or after a ZWJ is dropped, and so is an index
// out of range or not increasing, whatever d returns. A break at the
// window's start is not reported.
func (w *Run) Split(d Dictionary, end int, next rune, isMark func(rune) bool) {
	n := len(w.runes)
	w.offs = append(w.offs, end)
	// isBase reports whether a window may start at rune k (k <= n): not
	// at a mark and not just after a ZWJ.
	isBase := func(k int) bool {
		r := next
		if k < n {
			r = w.runes[k]
		}
		return !isMark(r) && w.runes[k-1] != zwj
	}
	cut := n
	if w.Cont {
		// End the window before a base character, so the next window
		// starts with one, if one is in the second half.
		for k := n; k > n/2; k-- {
			if isBase(k) {
				cut = k
				break
			}
		}
	}
	w.idx = d.WordBreaks(w.idx[:0], w.runes[:cut:cut])
	limit := cut
	if w.Cont {
		limit = cut - margin
	}
	last := 0
	for _, i := range w.idx {
		if i <= last || i >= limit || !isBase(i) {
			continue
		}
		w.queue = append(w.queue, w.offs[i])
		last = i
	}
	switch {
	case !w.Cont:
		w.End = end
	case last >= cut/2:
		// Restart at the last kept break, so the next window sees the
		// words around the cut in full.
		w.End = w.offs[last]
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
		w.End = w.offs[k]
	}
}

// Next takes the next break off the queue; ok is false when none is left.
func (w *Run) Next() (off int, ok bool) {
	if w.qi == len(w.queue) {
		return 0, false
	}
	off = w.queue[w.qi]
	w.qi++
	return off, true
}

// At reports whether there is a break at byte offset off, and drops the
// breaks up to it.
func (w *Run) At(off int) bool {
	for w.qi < len(w.queue) && w.queue[w.qi] < off {
		w.qi++
	}
	if w.qi < len(w.queue) && w.queue[w.qi] == off {
		w.qi++
		return true
	}
	return false
}
