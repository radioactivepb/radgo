package main

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Index holds every note's text for searching. A notes folder has
// hundreds or a few thousand notes, so a scan of lowercased text per
// query is fast enough and always current.
type Index struct {
	docs map[string]indexed
}

type indexed struct {
	text, lower, title string
}

// Hit is one search result.
type Hit struct {
	Path    string
	Title   string
	Snippet string // text around the first match
	Score   int
}

// NewIndex returns an empty index.
func NewIndex() *Index { return &Index{docs: map[string]indexed{}} }

// Set adds or replaces a note.
func (x *Index) Set(rel, text string) {
	x.docs[rel] = indexed{text: text, lower: fold(text), title: fold(Title(rel))}
}

// Remove drops a note.
func (x *Index) Remove(rel string) { delete(x.docs, rel) }

// Has reports whether a note is indexed.
func (x *Index) Has(rel string) bool { _, ok := x.docs[rel]; return ok }

// Len returns the number of notes indexed.
func (x *Index) Len() int { return len(x.docs) }

func fold(s string) string { return strings.ToLower(s) }

// terms splits a query into lowercased words; "quoted phrases" stay
// whole.
func terms(q string) []string {
	var out []string
	q = fold(q)
	for q != "" {
		q = strings.TrimLeftFunc(q, unicode.IsSpace)
		if q == "" {
			break
		}
		if q[0] == '"' {
			end := strings.IndexByte(q[1:], '"')
			if end < 0 {
				end = len(q) - 1
			}
			if p := strings.TrimSpace(q[1 : 1+end]); p != "" {
				out = append(out, p)
			}
			q = q[min(len(q), end+2):]
			continue
		}
		end := strings.IndexFunc(q, unicode.IsSpace)
		if end < 0 {
			end = len(q)
		}
		out = append(out, q[:end])
		q = q[end:]
	}
	return out
}

// Search returns the notes containing every term of q, best first:
// matches in the title count most, then how often the terms occur.
func (x *Index) Search(q string, limit int) []Hit {
	ts := terms(q)
	if len(ts) == 0 {
		return nil
	}
	var hits []Hit
	for rel, d := range x.docs {
		score, first := 0, -1
		ok := true
		for _, t := range ts {
			inTitle := strings.Contains(d.title, t)
			n := strings.Count(d.lower, t)
			if n == 0 && !inTitle {
				ok = false
				break
			}
			if inTitle {
				score += 100
			}
			score += min(n, 20)
			if i := strings.Index(d.lower, t); i >= 0 && (first < 0 || i < first) {
				first = i
			}
		}
		if !ok {
			continue
		}
		hits = append(hits, Hit{Path: rel, Title: Title(rel), Snippet: snippet(d.text, d.lower, first), Score: score})
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return lessName(hits[i].Title, hits[j].Title)
	})
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

// snippet returns about 80 characters of text around byte at, on one
// line. lower must have the same byte offsets as text, which holds for
// strings.ToLower on the scripts notes use; where it does not, the
// snippet falls back to the start.
func snippet(text, lower string, at int) string {
	if len(lower) != len(text) || at < 0 {
		at = 0
	}
	start := max(0, at-30)
	for start > 0 && !utf8.RuneStart(text[start]) {
		start--
	}
	end := min(len(text), start+90)
	for end < len(text) && !utf8.RuneStart(text[end]) {
		end++
	}
	s := strings.Join(strings.Fields(text[start:end]), " ")
	if start > 0 {
		s = "…" + s
	}
	if end < len(text) {
		s += "…"
	}
	return s
}
