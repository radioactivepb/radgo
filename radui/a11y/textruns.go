package a11y

import (
	"slices"
	"sync"
	"unicode/utf8"
)

// charStart is p as an offset into s: inside it, at the start of a
// character. A widget or a client may give any number.
func charStart(s string, p int) int {
	p = max(0, min(p, len(s)))
	for p > 0 && p < len(s) && !utf8.RuneStart(s[p]) {
		p--
	}
	return p
}

// textSpan returns the run of t that holds byte offset at; between runs
// it returns a plain run for the gap. The range is in whole characters,
// inside the text and, unless the text is empty, past at. An offset
// outside the text is taken as the nearest one inside.
func textSpan(t *Text, at int) TextRun {
	s := t.Value
	n := len(s)
	at = charStart(s, min(at, n-1))
	i, _ := slices.BinarySearchFunc(t.Runs, at, func(r TextRun, at int) int {
		if r.End <= at {
			return -1
		}
		return 1
	})
	start := 0
	if i > 0 {
		start = charStart(s, t.Runs[i-1].End)
	}
	r := TextRun{Start: start, End: n}
	if i < len(t.Runs) {
		if next := t.Runs[i]; charStart(s, next.Start) > at {
			r.End = charStart(s, next.Start)
		} else {
			r = next
			r.Start, r.End = charStart(s, r.Start), charStart(s, r.End)
		}
	}
	if r.End <= at && at < n { // a run that ends inside this character
		_, size := utf8.DecodeRuneInString(s[at:])
		r.End = at + size
	}
	return r
}

// textLink is one link of a text: its node and its byte range.
type textLink struct {
	id         uint64
	start, end int
}

// lastLinks keeps the links of the last text asked for: a client walking
// them asks about one text many times. A Text in a tree does not change.
var lastLinks struct {
	sync.Mutex
	t     *Text
	value string
	runs  int
	links []textLink
}

// textLinks returns t's links in order, each with the range of all its
// runs, in whole characters of the text. The caller must not change
// them.
func textLinks(t *Text) []textLink {
	c := &lastLinks
	c.Lock()
	defer c.Unlock()
	if c.t == t && c.value == t.Value && c.runs == len(t.Runs) {
		return c.links
	}
	var out []textLink
	for _, r := range t.Runs {
		if r.Link == 0 {
			continue
		}
		s, e := charStart(t.Value, r.Start), charStart(t.Value, r.End)
		if k := len(out) - 1; k >= 0 && out[k].id == r.Link {
			out[k].end = max(out[k].end, e)
			continue
		}
		out = append(out, textLink{r.Link, s, max(s, e)})
	}
	c.t, c.value, c.runs, c.links = t, t.Value, len(t.Runs), out
	return out
}
