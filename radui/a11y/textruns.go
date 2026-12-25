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

// part is the ID of the node that r ties to its place in the text: its
// link or its picture, or 0.
func (r TextRun) part() uint64 {
	if r.Link != 0 {
		return r.Link
	}
	return r.Image
}

// textPart is one link or picture of a text: its node and its byte range.
type textPart struct {
	id         uint64
	start, end int
}

// lastParts keeps the parts of the last text asked for: a client walking
// them asks about one text many times. A Text in a tree does not change.
var lastParts struct {
	sync.Mutex
	t     *Text
	value string
	runs  int
	parts []textPart
	links []textPart // the parts that are links
}

// textParts returns t's links and pictures in order, each with the range
// of all its runs, in whole characters of the text. The caller must not
// change them.
func textParts(t *Text) []textPart {
	parts, _ := partsOf(t)
	return parts
}

// textLinks returns those of t's textParts that are links.
func textLinks(t *Text) []textPart {
	_, links := partsOf(t)
	return links
}

func partsOf(t *Text) (parts, links []textPart) {
	c := &lastParts
	c.Lock()
	defer c.Unlock()
	if c.t == t && c.value == t.Value && c.runs == len(t.Runs) {
		return c.parts, c.links
	}
	for _, r := range t.Runs {
		id := r.part()
		if id == 0 {
			continue
		}
		s, e := charStart(t.Value, r.Start), charStart(t.Value, r.End)
		parts = addPart(parts, textPart{id, s, max(s, e)})
		if r.Link != 0 {
			links = addPart(links, textPart{id, s, max(s, e)})
		}
	}
	c.t, c.value, c.runs, c.parts, c.links = t, t.Value, len(t.Runs), parts, links
	return parts, links
}

// addPart adds p to parts, or to the last of them if it is of the same
// node.
func addPart(parts []textPart, p textPart) []textPart {
	if k := len(parts) - 1; k >= 0 && parts[k].id == p.id {
		parts[k].end = max(parts[k].end, p.end)
		return parts
	}
	return append(parts, p)
}
