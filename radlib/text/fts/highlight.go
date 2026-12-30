package fts

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// A Span is a byte range of text.
type Span struct{ Start, End int }

// Highlight returns the parts of text, the content of the named field,
// that q's words and phrases match, in order and without overlaps:
// the ranges to mark when showing a search result. Excluded words are
// not highlighted, and words restricted to another field are not either.
func (ix *Index) Highlight(q *Query, field, text string) []Span {
	type tok struct {
		term       string
		start, end int
	}
	var toks []tok
	ix.tok(text, func(t Token) { toks = append(toks, tok{t.Term, t.Start, t.End}) })
	if len(toks) == 0 {
		return nil
	}
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	var spans []Span
	var walk func(n *qnode, neg bool)
	walk = func(n *qnode, neg bool) {
		neg = neg != n.neg
		if n.op != opLeaf {
			for _, k := range n.kids {
				walk(k, neg)
			}
			return
		}
		if neg {
			return
		}
		lt, lf := ix.resolve(n)
		if lf >= 0 && ix.fields[lf] != field {
			return
		}
		terms := ix.leafTerms(lt)
		if len(terms) == 0 {
			return
		}
		match := func(i int, s string) bool {
			switch {
			case n.fuzzy > 0 && len(terms) == 1:
				return withinEdits(terms[i], s, n.fuzzy)
			case n.prefix && i == len(terms)-1:
				return strings.HasPrefix(s, terms[i])
			}
			return s == terms[i]
		}
	next:
		for i := 0; i+len(terms) <= len(toks); i++ {
			for j := range terms {
				if !match(j, toks[i+j].term) {
					continue next
				}
			}
			spans = append(spans, Span{toks[i].start, toks[i+len(terms)-1].end})
		}
	}
	walk(q.root, false)
	return mergeSpans(spans)
}

func mergeSpans(spans []Span) []Span {
	if len(spans) == 0 {
		return nil
	}
	slices.SortFunc(spans, func(a, b Span) int {
		if a.Start != b.Start {
			return a.Start - b.Start
		}
		return a.End - b.End
	})
	out := spans[:1]
	for _, s := range spans[1:] {
		last := &out[len(out)-1]
		if s.Start < last.End {
			last.End = max(last.End, s.End)
			continue
		}
		out = append(out, s)
	}
	return out
}

// Snippet cuts an excerpt of about maxLen bytes from text around the
// densest group of spans (from Highlight), for a result list. It cuts at
// spaces where it can, marks cut ends with "…", and turns line breaks and
// tabs into spaces. The returned spans locate the highlights within the
// excerpt. With no spans, the excerpt is the start of text.
func Snippet(text string, spans []Span, maxLen int) (string, []Span) {
	if maxLen <= 0 {
		maxLen = 160
	}
	start, end := 0, len(text)
	if len(text) > maxLen {
		// The window of maxLen bytes holding the most spans, starting at
		// a span, then centred on the spans it holds.
		best, bestN := 0, 0
		j := 0
		for i := range spans {
			for j < len(spans) && spans[j].End-spans[i].Start <= maxLen {
				j++
			}
			if j-i > bestN {
				best, bestN = i, j-i
			}
		}
		if bestN > 0 {
			lo, hi := spans[best].Start, spans[best+bestN-1].End
			slack := maxLen - (hi - lo)
			start = max(0, lo-slack/2)
			if start > 0 {
				start = cutLeft(text, start, lo)
			}
		}
		end = min(len(text), start+maxLen)
		if end < len(text) {
			end = cutRight(text, start, end)
			// Moving back to whitespace must not discard a selected hit.
			if bestN > 0 {
				end = max(end, spans[best+bestN-1].End)
			}
		}
	}
	var b strings.Builder
	off := 0
	if start > 0 {
		b.WriteString("…")
		off = len("…")
	}
	for i := start; i < end; i++ {
		c := text[i]
		if c == '\n' || c == '\r' || c == '\t' {
			c = ' '
		}
		b.WriteByte(c)
	}
	if end < len(text) {
		b.WriteString("…")
	}
	var out []Span
	for _, s := range spans {
		if s.End <= start || s.Start >= end {
			continue
		}
		out = append(out, Span{max(s.Start, start) - start + off, min(s.End, end) - start + off})
	}
	return b.String(), out
}

// cutLeft moves a cut at i forward to just after a space before limit, or
// at least to a rune boundary.
func cutLeft(text string, i, limit int) int {
	for i < len(text) && !utf8.RuneStart(text[i]) {
		i++
	}
	if k := strings.IndexAny(text[i:limit], " \t\n"); k >= 0 && i+k+1 <= limit {
		return i + k + 1
	}
	return i
}

// cutRight moves a cut at i back to a space after start, or at least to a
// rune boundary.
func cutRight(text string, start, i int) int {
	for i > start && !utf8.RuneStart(text[i]) {
		i--
	}
	if k := strings.LastIndexAny(text[start:i], " \t\n"); k > (i-start)/2 {
		return start + k
	}
	return i
}
