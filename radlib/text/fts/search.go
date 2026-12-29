package fts

import (
	"cmp"
	"math"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// SearchOptions control Search.
type SearchOptions struct {
	// Limit is the most hits returned; zero means all.
	Limit int
	// Offset skips that many of the best hits, for paging.
	Offset int
	// Weights multiply how much a match in a field counts, by field
	// name: {"title": 3} ranks title matches above body matches. Fields
	// not listed weigh 1; a weight of 0 still matches but adds nothing
	// to the score.
	Weights map[string]float64
}

// A Hit is a document that matched a search.
type Hit struct {
	ID    string
	Score float64 // higher is better; only comparable within one search
}

// BM25 parameters, as SQLite's FTS5 uses.
const (
	bm25K1 = 1.2
	bm25B  = 0.75
)

// Search returns the documents that match q, best first. Ranking is
// Okapi BM25 computed as SQLite FTS5's bm25() does: every word or phrase
// of the query adds its inverse document frequency times a saturating
// function of how often it occurs in the document (weighted by field),
// normalized by document length. Ties keep the order documents were
// added in.
func (ix *Index) Search(q *Query, opt *SearchOptions) []Hit {
	var o SearchOptions
	if opt != nil {
		o = *opt
	}
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	e := ix.newEval(o.Weights)
	docs, ok := e.node(q.root)
	if !ok || len(docs) == 0 {
		return nil
	}
	// Score with the leaves that are not excluded.
	type scored struct {
		leaf *leafRes
		idf  float64
	}
	var leaves []scored
	n := float64(ix.live)
	var walk func(q *qnode, neg bool)
	walk = func(q *qnode, neg bool) {
		neg = neg != q.neg
		if q.op == opLeaf {
			if r := e.leaves[q]; r != nil && !neg {
				hit := float64(len(r.docs))
				idf := math.Log((n - hit + 0.5) / (hit + 0.5))
				if idf <= 0 {
					idf = 1e-6
				}
				leaves = append(leaves, scored{r, idf})
			}
			return
		}
		for _, k := range q.kids {
			walk(k, neg)
		}
	}
	walk(q.root, false)
	avgdl := float64(ix.total) / n
	if avgdl == 0 {
		avgdl = 1
	}
	offset := max(0, o.Offset)
	if offset >= len(docs) {
		return nil
	}
	// Short result windows are common in search boxes. Keep a bounded
	// sorted prefix for them. Subtract before adding to avoid overflow.
	nkeep := len(docs)
	if o.Limit > 0 && o.Limit <= 64-offset && o.Limit < len(docs)-offset {
		nkeep = offset + o.Limit
	}
	hits := make([]Hit, 0, nkeep)
	for _, d := range docs {
		dl := float64(ix.docs[d].length)
		score := 0.0
		for _, l := range leaves {
			j, found := slices.BinarySearch(l.leaf.docs, d)
			if !found {
				continue
			}
			f := l.leaf.freq[j]
			score += l.idf * (f * (bm25K1 + 1)) / (f + bm25K1*(1-bm25B+bm25B*dl/avgdl))
		}
		hit := Hit{ID: ix.docs[d].id, Score: score}
		if nkeep == len(docs) {
			hits = append(hits, hit)
			continue
		}
		// Insert after equal scores so the earlier document wins ties.
		if len(hits) == nkeep && cmp.Compare(score, hits[nkeep-1].Score) <= 0 {
			continue
		}
		i := sort.Search(len(hits), func(i int) bool { return cmp.Compare(hits[i].Score, score) < 0 })
		if len(hits) < nkeep {
			hits = append(hits, Hit{})
		}
		copy(hits[i+1:], hits[i:])
		hits[i] = hit
	}
	if nkeep == len(docs) {
		slices.SortStableFunc(hits, func(a, b Hit) int { return cmp.Compare(b.Score, a.Score) })
	}
	hits = hits[offset:]
	if o.Limit > 0 && len(hits) > o.Limit {
		hits = hits[:o.Limit]
	}
	return hits
}

// Count returns how many documents match q.
func (ix *Index) Count(q *Query) int {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	docs, _ := ix.newEval(nil).node(q.root)
	return len(docs)
}

// leafRes is the documents a leaf matches, in order, and the weighted
// number of matches in each.
type leafRes struct {
	docs []uint32
	freq []float64
}

type evaluator struct {
	ix      *Index
	weights []float64 // by field number
	leaves  map[*qnode]*leafRes
	cache   map[leafKey]*leafRes // equal leaves share one evaluation
}

// leafKey is what decides a leaf's matches.
type leafKey struct {
	text, field, whole string
	prefix             bool
	fuzzy              int
}

func (ix *Index) newEval(w map[string]float64) *evaluator {
	e := &evaluator{ix: ix, weights: make([]float64, len(ix.fields)), leaves: map[*qnode]*leafRes{}, cache: map[leafKey]*leafRes{}}
	for i, name := range ix.fields {
		e.weights[i] = 1
		if v, ok := w[name]; ok {
			e.weights[i] = max(v, 0)
		}
	}
	return e
}

// node evaluates a query node to the sorted documents it matches. ok is
// false when the node has no words at all, so its parent ignores it.
// The node's own neg flag is left to the parent, except at the root.
func (e *evaluator) node(n *qnode) (docs []uint32, ok bool) {
	docs, ok = e.eval(n)
	if ok && n.neg {
		docs = difference(e.all(), docs)
	}
	return docs, ok
}

func (e *evaluator) eval(n *qnode) ([]uint32, bool) {
	switch n.op {
	case opLeaf:
		r, ok := e.leaf(n)
		if !ok {
			return nil, false
		}
		e.leaves[n] = r
		return r.docs, true
	case opOr:
		var out []uint32
		any := false
		for _, k := range n.kids {
			d, ok := e.node(k)
			if ok {
				out = union(out, d)
				any = true
			}
		}
		return out, any
	default: // opAnd
		var pos, neg []uint32
		havePos, haveNeg := false, false
		for _, k := range n.kids {
			d, ok := e.eval(k)
			if !ok {
				continue
			}
			if k.neg {
				neg = union(neg, d)
				haveNeg = true
			} else if !havePos {
				pos, havePos = d, true
			} else {
				pos = intersect(pos, d)
			}
		}
		if !havePos {
			if !haveNeg {
				return nil, false
			}
			pos = e.all()
		}
		if haveNeg {
			pos = difference(pos, neg)
		}
		return pos, true
	}
}

func (e *evaluator) all() []uint32 {
	out := make([]uint32, 0, e.ix.live)
	for i, d := range e.ix.docs {
		if !d.deleted {
			out = append(out, uint32(i))
		}
	}
	return out
}

// resolve returns a leaf's text and field number (-1 for all fields).
// A field the index does not have makes the whole "field:text" ordinary
// text.
func (ix *Index) resolve(n *qnode) (string, int) {
	if n.field == "" {
		return n.text, -1
	}
	if f, ok := ix.fieldN[n.field]; ok {
		return n.text, int(f)
	}
	return n.whole, -1
}

func (ix *Index) leafTerms(text string) []string {
	var terms []string
	ix.tok(text, func(t Token) { terms = append(terms, t.Term) })
	return terms
}

// maxExpansions bounds the terms one prefix or fuzzy word expands to.
const maxExpansions = 10000

// expand returns the postings that token i of a leaf matches.
func (ix *Index) expand(n *qnode, terms []string, i int) []*postings {
	t := terms[i]
	switch {
	case n.fuzzy > 0 && len(terms) == 1:
		var out []*postings
		rt := []rune(t) // once, not per indexed term
		for _, s := range ix.sortedTerms() {
			if d := len(s) - len(t); d > 4*(len(rt)+n.fuzzy) || -d > 4*(len(s)+n.fuzzy) {
				continue // byte lengths too far apart for any rune counts to be close
			}
			if withinEditsRunes(rt, s, n.fuzzy) {
				out = append(out, ix.terms[s])
				if len(out) == maxExpansions {
					break
				}
			}
		}
		return out
	case n.prefix && i == len(terms)-1:
		all := ix.sortedTerms()
		var out []*postings
		for j, _ := slices.BinarySearch(all, t); j < len(all) && strings.HasPrefix(all[j], t); j++ {
			out = append(out, ix.terms[all[j]])
			if len(out) == maxExpansions {
				break
			}
		}
		return out
	default:
		if p := ix.terms[t]; p != nil {
			return []*postings{p}
		}
		return nil
	}
}

// leaf evaluates a word or phrase.
func (e *evaluator) leaf(n *qnode) (*leafRes, bool) {
	// A word repeated in a query is evaluated once; each occurrence still
	// scores separately, as in FTS5.
	key := leafKey{n.text, n.field, n.whole, n.prefix, n.fuzzy}
	if r, ok := e.cache[key]; ok {
		return r, r != nil
	}
	r, ok := e.leafEval(n)
	e.cache[key] = r
	return r, ok
}

func (e *evaluator) leafEval(n *qnode) (*leafRes, bool) {
	ix := e.ix
	text, field := ix.resolve(n)
	terms := ix.leafTerms(text)
	if len(terms) == 0 {
		return nil, false
	}
	freq := map[uint32]float64{}
	if len(terms) == 1 {
		for _, p := range ix.expand(n, terms, 0) {
			p.each(func(en *entry) bool {
				if (field < 0 || int(en.field) == field) && !ix.docs[en.doc].deleted {
					freq[en.doc] += e.weights[en.field] * float64(len(en.pos))
				}
				return true
			})
		}
	} else {
		// Phrase: start positions of matches so far, by document and field.
		cur := e.positions(ix.expand(n, terms, 0), field, nil)
		for k := 1; k < len(terms) && len(cur) > 0; k++ {
			next := e.positions(ix.expand(n, terms, k), field, cur)
			for key, starts := range cur {
				at := next[key]
				kept := starts[:0]
				j := 0
				for _, s := range starts {
					want := s + uint32(k)
					for j < len(at) && at[j] < want {
						j++
					}
					if j < len(at) && at[j] == want {
						kept = append(kept, s)
					}
				}
				if len(kept) == 0 {
					delete(cur, key)
				} else {
					cur[key] = kept
				}
			}
		}
		for key, starts := range cur {
			freq[uint32(key>>8)] += e.weights[uint8(key)] * float64(len(starts))
		}
	}
	r := &leafRes{docs: make([]uint32, 0, len(freq))}
	for d := range freq {
		r.docs = append(r.docs, d)
	}
	slices.Sort(r.docs)
	r.freq = make([]float64, len(r.docs))
	for i, d := range r.docs {
		r.freq[i] = freq[d]
	}
	return r, true
}

// positions gathers sorted positions by doc<<8|field from the postings,
// for live documents in the field (all if field < 0), keeping only keys
// in only when it is not nil.
func (e *evaluator) positions(ps []*postings, field int, only map[uint64][]uint32) map[uint64][]uint32 {
	out := map[uint64][]uint32{}
	for _, p := range ps {
		p.each(func(en *entry) bool {
			if (field >= 0 && int(en.field) != field) || e.ix.docs[en.doc].deleted {
				return true
			}
			key := uint64(en.doc)<<8 | uint64(en.field)
			if only != nil {
				if _, ok := only[key]; !ok {
					return true
				}
			}
			out[key] = append(out[key], en.pos...)
			return true
		})
	}
	if len(ps) > 1 {
		for k, v := range out {
			slices.Sort(v)
			out[k] = slices.Compact(v)
		}
	}
	return out
}

func intersect(a, b []uint32) []uint32 {
	var out []uint32
	for i, j := 0, 0; i < len(a) && j < len(b); {
		switch {
		case a[i] < b[j]:
			i++
		case a[i] > b[j]:
			j++
		default:
			out = append(out, a[i])
			i++
			j++
		}
	}
	return out
}

func union(a, b []uint32) []uint32 {
	out := make([]uint32, 0, len(a)+len(b))
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] < b[j]:
			out = append(out, a[i])
			i++
		case a[i] > b[j]:
			out = append(out, b[j])
			j++
		default:
			out = append(out, a[i])
			i++
			j++
		}
	}
	out = append(out, a[i:]...)
	return append(out, b[j:]...)
}

func difference(a, b []uint32) []uint32 {
	var out []uint32
	j := 0
	for _, x := range a {
		for j < len(b) && b[j] < x {
			j++
		}
		if j < len(b) && b[j] == x {
			continue
		}
		out = append(out, x)
	}
	return out
}

// withinEdits reports whether a and b are at most k edits apart, counting
// insertions, deletions, substitutions and swaps of adjacent runes.
func withinEdits(a, b string, k int) bool {
	return withinEditsRunes([]rune(a), b, k)
}

func withinEditsRunes(ra []rune, b string, k int) bool {
	if d := len(ra) - utf8.RuneCountInString(b); d > k || -d > k {
		return false
	}
	rb := []rune(b)
	if len(ra) == 0 {
		return len(rb) <= k
	}
	// Optimal string alignment distance, rows of length len(rb)+1, with
	// an early exit when a whole row exceeds k.
	prev2 := make([]int, len(rb)+1)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		rowMin := i
		for j := 1; j <= len(rb); j++ {
			c := 1
			if ra[i-1] == rb[j-1] {
				c = 0
			}
			v := min(prev[j]+1, cur[j-1]+1, prev[j-1]+c)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				v = min(v, prev2[j-2]+1)
			}
			cur[j] = v
			rowMin = min(rowMin, v)
		}
		if rowMin > k {
			return false
		}
		prev2, prev, cur = prev, cur, prev2
	}
	return prev[len(rb)] <= k
}
