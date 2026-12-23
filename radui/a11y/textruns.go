package a11y

import "slices"

// textSpan returns the run of t that holds byte offset at, with its range
// clamped to the text; between runs it returns a plain run for the gap.
// An offset outside the text is taken as the nearest one inside.
func textSpan(t *Text, at int) TextRun {
	n := len(t.Value)
	at = max(0, min(at, n-1))
	i, _ := slices.BinarySearchFunc(t.Runs, at, func(r TextRun, at int) int {
		if r.End <= at {
			return -1
		}
		return 1
	})
	start := 0
	if i > 0 {
		start = max(0, min(t.Runs[i-1].End, n))
	}
	if i == len(t.Runs) {
		return TextRun{Start: start, End: n}
	}
	r := t.Runs[i]
	if r.Start > at {
		return TextRun{Start: start, End: max(start, min(r.Start, n))}
	}
	r.Start, r.End = max(0, r.Start), max(0, min(r.End, n))
	return r
}

// textLink is one link of a text: its node and its byte range.
type textLink struct {
	id         uint64
	start, end int
}

// textLinks returns t's links in order, each with the range of all its
// runs, clamped to the text.
func textLinks(t *Text) (out []textLink) {
	n := len(t.Value)
	for _, r := range t.Runs {
		if r.Link == 0 {
			continue
		}
		s, e := max(0, min(r.Start, n)), max(0, min(r.End, n))
		if k := len(out) - 1; k >= 0 && out[k].id == r.Link {
			out[k].end = max(out[k].end, e)
			continue
		}
		out = append(out, textLink{r.Link, s, max(s, e)})
	}
	return out
}
