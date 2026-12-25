package main

import (
	"net/url"
	"path"
	"strings"
	"sync"

	"git.radon.win/radon/radgo/radlib/doc/markdown"
	"git.radon.win/radon/radgo/radlib/text/fts"
)

// Index is the notes' full-text index: radlib-go's text/fts over each
// note's title and body, plus the body's text for result snippets. The
// body is indexed as plain text (Markdown syntax removed), so snippets
// read like the preview and searches do not match link targets.
// Searches understand phrases ("brown fox"), OR, -word, prefixes
// (app*), typos (aple~) and title:word, ignore case and accents, and
// treat the word being typed as a prefix.
type Index struct {
	mu    sync.Mutex
	fts   *fts.Index
	docs  map[string]string   // rel → plain text
	links map[string][]string // rel → its link destinations
}

// Hit is one search result.
type Hit struct {
	Path    string
	Title   string
	Snippet string  // text around the best group of matches
	Score   float64 // higher is better, within one search
}

// titleWeight makes a match in a note's title count this many times a
// match in its body.
const titleWeight = 4

// NewIndex returns an empty index.
func NewIndex() *Index {
	return &Index{fts: fts.New(nil), docs: map[string]string{}, links: map[string][]string{}}
}

// Set adds or replaces a note, given its Markdown.
func (x *Index) Set(rel, text string) {
	text, links := parseNote(text)
	x.mu.Lock()
	x.docs[rel], x.links[rel] = text, links
	x.mu.Unlock()
	x.fts.Add(rel, fts.Field{Name: "title", Text: Title(rel)}, fts.Field{Name: "body", Text: text})
}

// parseNote returns the text of a Markdown note without its syntax (one
// line per block, table cells separated by spaces) and the destinations
// of its links.
func parseNote(md string) (text string, links []string) {
	doc := markdown.Parse([]byte(md), &markdown.GFM)
	doc.Walk(func(n *markdown.Node, entering bool) bool {
		if entering && n.Kind == markdown.Link {
			links = append(links, n.Destination)
		}
		return true
	})
	return strings.ReplaceAll(doc.Text(), "\t", " "), links
}

// Linked reports whether a note links to the note rel. A destination
// counts as written and with its %-escapes resolved, and in any case:
// Linked keeps a link from breaking, so it errs towards yes.
func (x *Index) Linked(rel string) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	for from, links := range x.links {
		for _, dest := range links {
			if strings.EqualFold(linkedNote(from, dest), rel) {
				return true
			}
			if u, err := url.PathUnescape(dest); err == nil && u != dest && strings.EqualFold(linkedNote(from, u), rel) {
				return true
			}
		}
	}
	return false
}

// linkedNote returns the path of the note that dest, a link in the note
// from, names: "" for a web or mail link and one within the page.
func linkedNote(from, dest string) string {
	if strings.Contains(dest, "://") || strings.HasPrefix(dest, "mailto:") {
		return ""
	}
	if i := strings.IndexAny(dest, "#?"); i >= 0 {
		dest = dest[:i]
	}
	if dest == "" {
		return ""
	}
	if !strings.HasPrefix(dest, "/") {
		dest = path.Join(path.Dir(from), dest)
	}
	rel := strings.TrimPrefix(path.Clean(dest), "/")
	if !IsNote(rel) {
		rel += ".md"
	}
	return rel
}

// Remove drops a note.
func (x *Index) Remove(rel string) {
	x.mu.Lock()
	delete(x.docs, rel)
	delete(x.links, rel)
	x.mu.Unlock()
	x.fts.Remove(rel)
}

// Has reports whether a note is indexed.
func (x *Index) Has(rel string) bool { return x.fts.Has(rel) }

// Len returns the number of notes indexed.
func (x *Index) Len() int { return x.fts.Len() }

// Search returns the notes matching q, best first, at most limit (0 is
// all). Notes whose title matches come first.
func (x *Index) Search(q string, limit int) []Hit {
	query := fts.ParseQuery(q).PrefixLast(q)
	found := x.fts.Search(query, &fts.SearchOptions{Limit: limit, Weights: map[string]float64{"title": titleWeight}})
	if len(found) == 0 {
		return nil
	}
	// BM25 says little in a small folder (a word in half the notes
	// scores almost nothing), so notes whose title matches come first,
	// each group in BM25 order.
	var titled, rest []Hit
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, f := range found {
		text, title := x.docs[f.ID], Title(f.ID)
		sn, _ := fts.Snippet(text, x.fts.Highlight(query, "body", text), 100)
		h := Hit{Path: f.ID, Title: title, Snippet: sn, Score: f.Score}
		if len(x.fts.Highlight(query, "title", title)) > 0 {
			titled = append(titled, h)
		} else {
			rest = append(rest, h)
		}
	}
	return append(titled, rest...)
}
