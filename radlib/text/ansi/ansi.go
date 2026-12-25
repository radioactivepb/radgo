package ansi

import (
	"iter"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/unicode/linebreak"
	"git.radon.win/radon/radgo/radlib/unicode/segment"
	"git.radon.win/radon/radgo/radlib/unicode/width"
)

// Model says how the other side counts cells.
type Model int

const (
	// Runes adds up the width of each code point (width.Runes), as wcwidth
	// does. Most terminals place text this way.
	Runes Model = iota
	// Clusters counts each grapheme cluster once (width.String), as
	// terminals with mode 2027 do.
	Clusters
)

// MaxSequence is the longest escape sequence, in bytes, that is read as a
// sequence. A longer one counts as text.
const MaxSequence = 4096

const esc = 0x1b

// seqLen returns the length of the escape sequence at s[i], which must be
// ESC, or 0 when there is none there.
func seqLen(s string, i int) int {
	if i+1 >= len(s) {
		return 0
	}
	end := min(len(s), i+MaxSequence)
	c := s[i+1]
	switch {
	case c == '[':
		j := i + 2
		for j < end && s[j] >= 0x30 && s[j] <= 0x3f {
			j++
		}
		for j < end && s[j] >= 0x20 && s[j] <= 0x2f {
			j++
		}
		if j < end && s[j] >= 0x40 && s[j] <= 0x7e {
			return j + 1 - i
		}
		return 0
	case c == ']' || c == 'P' || c == '_' || c == '^' || c == 'X':
		for j := i + 2; j < end; j++ {
			switch s[j] {
			case 0x07:
				if c == ']' { // BEL is part of the other strings
					return j + 1 - i
				}
			case esc:
				if j+1 < len(s) && s[j+1] == '\\' {
					if j+2-i > MaxSequence {
						return 0
					}
					return j + 2 - i
				}
				return 0 // not ended by ST
			}
		}
		return 0
	case c >= 0x20 && c <= 0x2f:
		j := i + 1
		for j < end && s[j] >= 0x20 && s[j] <= 0x2f {
			j++
		}
		if j < end && s[j] >= 0x30 && s[j] <= 0x7e {
			return j + 1 - i
		}
		return 0
	case c >= 0x30 && c <= 0x7e:
		return 2
	}
	return 0
}

// split calls text for each run of text and seq for each escape sequence
// of s, in order, with the offset in s where each starts.
func split(s string, text, seq func(string, int)) {
	start := 0
	for i := 0; i < len(s); {
		if s[i] != esc {
			i++
			continue
		}
		n := seqLen(s, i)
		if start < i {
			text(s[start:i], start)
		}
		if n == 0 {
			// A stray ESC is dropped: a terminal would read it together
			// with whatever is written after it.
			i++
		} else {
			seq(s[i:i+n], i)
			i += n
		}
		start = i
	}
	if start < len(s) {
		text(s[start:], start)
	}
}

// Strip returns s without its escape sequences, and without any ESC that
// does not start one.
func Strip(s string) string {
	if strings.IndexByte(s, esc) < 0 {
		return s
	}
	var b strings.Builder
	split(s, func(t string, _ int) { b.WriteString(t) }, func(string, int) {})
	return b.String()
}

// Width returns the cells s takes in model m, escape sequences excluded.
func Width(s string, m Model) int {
	p := Strip(s)
	if m == Clusters {
		return width.String(p)
	}
	return width.Runes(p)
}

func clusterWidth(c string, m Model) int {
	if m == Clusters {
		return width.Cluster(c)
	}
	return width.Runes(c)
}

// layout is s with its escape sequences taken out: plain is the text, and
// at[k] is the offset in s of plain[k] (at[len(plain)] is len(s)).
type layout struct {
	plain string
	at    []int
}

func newLayout(s string) layout {
	var b strings.Builder
	at := make([]int, 0, len(s)+1)
	split(s, func(t string, off int) {
		b.WriteString(t)
		for k := range len(t) {
			at = append(at, off+k)
		}
	}, func(string, int) {})
	at = append(at, len(s))
	return layout{b.String(), at}
}

// Truncate returns s cut to at most cells cells in model m, with tail
// appended when it cut anything. s is returned unchanged when it fits.
// Escape sequences before the cut are kept and the ones after it are
// dropped; when the cut is inside SGR styling or an OSC 8 link, a reset
// (ESC [ 0 m) and a link end are written before tail. A grapheme cluster
// is never split. When tail alone is wider than cells, it is cut too
// (with no tail of its own). The result's [Width] is at most cells, and
// is 0 for cells <= 0.
func Truncate(s string, cells int, tail string, m Model) string {
	if cells < 0 {
		cells = 0
	}
	if Width(s, m) <= cells {
		return s
	}
	tw := Width(tail, m)
	if tw > cells {
		tail = Truncate(tail, cells, "", m)
		tw = Width(tail, m)
	}
	budget := cells - tw
	l := newLayout(s)
	var cuts []int // plain offsets after each kept cluster
	used := 0
	for g := range segment.Graphemes(l.plain) {
		w := clusterWidth(g, m)
		if used+w > budget {
			break
		}
		used += w
		prev := 0
		if len(cuts) > 0 {
			prev = cuts[len(cuts)-1]
		}
		cuts = append(cuts, prev+len(g))
	}
	for k := len(cuts); ; k-- {
		cut := 0
		if k > 0 {
			cut = cuts[k-1]
		}
		r := truncated(s, l, cut, tail)
		// The tail can join the last kept cluster (a VS16 or ZWJ at its
		// start) and make it wider: then keep one cluster less.
		if k == 0 || Width(r, m) <= cells {
			return r
		}
	}
}

// truncated returns s cut after cut bytes of its plain text, with tail.
func truncated(s string, l layout, cut int, tail string) string {
	end := 0 // keep the sequences before the last kept byte only
	if cut > 0 {
		end = l.at[cut-1] + 1
	}
	var st state
	var b strings.Builder
	split(s[:end], func(t string, _ int) { b.WriteString(t) }, func(q string, _ int) {
		b.WriteString(q)
		st.apply(q)
	})
	b.WriteString(st.close())
	b.WriteString(tail)
	return b.String()
}

// Wrap splits s into lines of at most cells cells in model m. Lines end at
// line break opportunities (Unicode UAX 14, through unicode/linebreak),
// and always at a newline; a word longer than cells is split between
// grapheme clusters. Spaces at the end of a line are dropped, and the
// newline characters are not part of the lines. A final newline does
// not start an empty line. SGR styling and an OSC 8 link open at the end
// of a line are closed there and opened again at the start of the next,
// so each line can be printed on its own. A cluster wider than cells
// takes a line of its own; cells < 1 means no limit, so only newlines end
// lines. Empty s gives no lines.
func Wrap(s string, cells int, m Model) []string {
	return slices.Collect(WrapSeq(s, cells, m))
}

// WrapSeq yields the lines of [Wrap] one at a time. A line can repeat all
// the styling open at its start, so a short s with a long link can give
// far more text than s holds: a caller with a limit on its output counts
// the bytes it receives and stops.
func WrapSeq(s string, cells int, m Model) iter.Seq[string] {
	return func(yield func(string) bool) {
		if s == "" {
			return
		}
		spans := plan(newLayout(s).plain, cells, m)
		if len(spans) == 0 {
			// Only escape sequences: one empty line that keeps them.
			spans = []span{{}}
		}
		var st state
		var b strings.Builder
		cur := 0
		stopped := false
		finish := func() {
			b.WriteString(st.close())
			stopped = stopped || !yield(b.String())
			b.Reset()
			if !stopped {
				b.WriteString(st.open())
			}
		}
		pos := 0 // plain offset
		split(s, func(t string, _ int) {
			for k := 0; k < len(t) && !stopped; k++ {
				p := pos + k
				for cur+1 < len(spans) && p >= spans[cur+1].a && !stopped {
					finish()
					cur++
				}
				if p >= spans[cur].a && p < spans[cur].b && !stopped {
					// Copy the rest of this span within t in one go.
					e := min(len(t), k+spans[cur].b-p)
					b.WriteString(t[k:e])
					k = e - 1
				}
			}
			pos += len(t)
		}, func(q string, _ int) {
			if stopped {
				return
			}
			b.WriteString(q)
			st.apply(q)
		})
		for cur+1 < len(spans) && !stopped {
			finish()
			cur++
		}
		if !stopped {
			b.WriteString(st.close())
			yield(b.String())
		}
	}
}

// span is one output line as a range of plain text.
type span struct{ a, b int }

func isHardBreak(r rune) bool {
	return r == '\n' || r == '\r' || r == 0x0b || r == 0x0c || r == 0x85 || r == 0x2028 || r == 0x2029
}

// plan cuts plain into line spans. A span ends at the end of its content:
// spaces at the end of a line are not part of it.
func plan(plain string, cells int, m Model) []span {
	var spans []span
	start, end, used := 0, 0, 0
	limit := cells >= 1
	emit := func(next int) {
		spans = append(spans, span{start, end})
		start, end, used = next, next, 0
	}
	pos := 0
	for seg := range linebreak.Segments(plain) {
		t := seg.Text
		body := strings.TrimRightFunc(t, isHardBreak)
		content := strings.TrimRight(body, " ")
		cw := 0
		for g := range segment.Graphemes(content) {
			cw += clusterWidth(g, m)
		}
		if limit && end > start && used+cw > cells {
			emit(pos)
		}
		if limit && used+cw > cells {
			// A word longer than a line: split it between clusters.
			off := pos
			for g := range segment.Graphemes(content) {
				w := clusterWidth(g, m)
				if used+w > cells {
					if end > start {
						emit(off)
					} else {
						// Only indentation so far, and it leaves no
						// room: drop it.
						start, end, used = off, off, 0
					}
				}
				used += w
				off += len(g)
				end = off
			}
		} else if content != "" {
			used += cw
			end = pos + len(content)
		}
		used += width.Runes(body[len(content):])
		pos += len(t)
		if len(body) < len(t) {
			emit(pos)
			if pos == len(plain) {
				start = -1 // a final newline starts no line
			}
		}
	}
	if start >= 0 && start < len(plain) {
		spans = append(spans, span{start, end})
	}
	return spans
}

// Cut splits s into pieces of at most cells cells in model m, between
// grapheme clusters, the way a terminal wraps a long line (not at word
// boundaries). Escape sequences stay in the piece where they appear and
// styling is not closed or repeated: the pieces are meant to be written
// one after another, as rows. Newlines are not treated specially. A
// cluster wider than cells takes a piece of its own; cells < 1 means no
// limit. Empty s gives one empty piece.
//
// Experimental: the name may change. [strings.Cut], and Cut in other
// packages for terminal text, take one part out of a string; this splits s
// into rows.
func Cut(s string, cells int, m Model) []string {
	if cells < 1 {
		return []string{s}
	}
	var out []string
	var b strings.Builder
	used := 0
	split(s, func(t string, _ int) {
		for g := range segment.Graphemes(t) {
			w := clusterWidth(g, m)
			if used > 0 && used+w > cells {
				out = append(out, b.String())
				b.Reset()
				used = 0
			}
			b.WriteString(g)
			used += w
		}
	}, func(q string, _ int) { b.WriteString(q) })
	return append(out, b.String())
}

// Isolate makes each of pieces safe to print on its own: SGR styling and
// an OSC 8 link open at the end of a piece are closed there and opened
// again at the start of the next, as [Wrap] does between lines. Use it
// after splitting styled text, at line breaks for example:
//
//	for line := range ansi.Isolate(strings.SplitSeq(s, "\n")) { ... }
//
// The result yields one string for each piece, before it asks for the
// next piece. Escape sequences are read within one piece, so a sequence
// that a split cut in two is dropped as an incomplete one is (see the
// package comment). Many pieces inside one long sequence of styling
// repeat it in each: a caller with a limit on its output counts the bytes
// it receives and stops, as with [WrapSeq].
func Isolate(pieces iter.Seq[string]) iter.Seq[string] {
	return func(yield func(string) bool) {
		var st state
		for p := range pieces {
			open := st.open()
			if open == "" && strings.IndexByte(p, esc) < 0 {
				if !yield(p) {
					return
				}
				continue
			}
			var b strings.Builder
			b.WriteString(open)
			split(p, func(t string, _ int) { b.WriteString(t) }, func(q string, _ int) {
				b.WriteString(q)
				st.apply(q)
			})
			b.WriteString(st.close())
			if !yield(b.String()) {
				return
			}
		}
	}
}
