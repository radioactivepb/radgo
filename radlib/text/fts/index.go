package fts

import (
	"encoding/binary"
	"slices"
	"sync"
)

// MaxFields is the most distinct field names an Index holds.
const MaxFields = 255

// A Field is one named part of a document, such as its title or body.
// Phrases match within one field; field names are case-sensitive.
type Field struct {
	Name string
	Text string
}

// Options configure an Index.
type Options struct {
	// Tokenizer splits and normalizes text. Nil means DefaultTokenizer.
	Tokenizer Tokenizer
}

// Index is an in-memory full-text index of documents identified by
// string IDs. Its methods are safe for concurrent use: searches run in
// parallel, and Add and Remove wait for them.
//
// The index keeps terms and their positions, not the documents' text;
// Highlight and Snippet take the text from the caller.
type Index struct {
	tok Tokenizer

	mu     sync.RWMutex
	fields []string
	fieldN map[string]uint8
	docs   []docInfo
	ids    map[string]uint32
	live   int
	total  uint64 // tokens in live documents
	terms  map[string]*postings

	sortMu sync.Mutex
	sorted []string // terms in order, for prefix and fuzzy matching; nil when stale
}

type docInfo struct {
	id      string
	length  uint32 // tokens in all fields
	deleted bool
}

// postings lists one term's occurrences: for each document and field, in
// increasing document and field order, uvarint(doc delta) byte(field)
// uvarint(count) and count uvarint position deltas. The doc delta is
// doc+1 minus the previous entry's doc+1 (zero before the first entry),
// so zero means another field of the previous entry's document.
type postings struct {
	data []byte
	last uint32 // document of the last entry, plus one (0: none yet)
}

// New returns an empty index.
func New(opt *Options) *Index {
	ix := &Index{fieldN: map[string]uint8{}, ids: map[string]uint32{}, terms: map[string]*postings{}}
	if opt != nil {
		ix.tok = opt.Tokenizer
	}
	if ix.tok == nil {
		ix.tok = DefaultTokenizer
	}
	return ix
}

// Len returns the number of documents in the index.
func (ix *Index) Len() int {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return ix.live
}

// Has reports whether a document with the ID is in the index.
func (ix *Index) Has(id string) bool {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	_, ok := ix.ids[id]
	return ok
}

// Fields returns the field names seen so far, in order of first use.
func (ix *Index) Fields() []string {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return slices.Clone(ix.fields)
}

// Add indexes a document, replacing any document with the same ID. Fields
// with the same name are indexed as one field, in order. Add panics if
// the index would hold more than MaxFields field names.
func (ix *Index) Add(id string, fields ...Field) {
	// Tokenize before taking the lock, so searches keep running.
	type occ struct {
		field string
		pos   []uint32
	}
	byTerm := map[string][]occ{}
	var order []string
	var length uint32
	fieldPos := map[string]uint32{}
	for _, f := range fields {
		pos := fieldPos[f.Name]
		ix.tok(f.Text, func(t Token) {
			list := byTerm[t.Term]
			if len(list) == 0 {
				order = append(order, t.Term)
			}
			if len(list) == 0 || list[len(list)-1].field != f.Name {
				list = append(list, occ{field: f.Name})
			}
			list[len(list)-1].pos = append(list[len(list)-1].pos, pos)
			byTerm[t.Term] = list
			pos++
			length++
		})
		fieldPos[f.Name] = pos
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	for _, f := range fields {
		if _, ok := ix.fieldN[f.Name]; !ok {
			if len(ix.fields) >= MaxFields {
				panic("fts: too many field names")
			}
			ix.fieldN[f.Name] = uint8(len(ix.fields))
			ix.fields = append(ix.fields, f.Name)
		}
	}
	ix.removeLocked(id)
	doc := uint32(len(ix.docs))
	ix.docs = append(ix.docs, docInfo{id: id, length: length})
	ix.ids[id] = doc
	ix.live++
	ix.total += uint64(length)
	for _, term := range order {
		list := byTerm[term]
		// Entries must be in field order within a document.
		slices.SortStableFunc(list, func(a, b occ) int { return int(ix.fieldN[a.field]) - int(ix.fieldN[b.field]) })
		p := ix.terms[term]
		if p == nil {
			p = &postings{}
			ix.terms[term] = p
			ix.invalidateSorted()
		}
		for i := 0; i < len(list); i++ {
			o := list[i]
			// Merge repeated fields (a name given twice is one field).
			for i+1 < len(list) && list[i+1].field == o.field {
				i++
				o.pos = append(o.pos, list[i].pos...)
			}
			p.appendDoc(doc, ix.fieldN[o.field], o.pos)
		}
	}
	ix.maybeCompact()
}

func (p *postings) appendDoc(doc uint32, field uint8, pos []uint32) {
	delta := doc + 1 - p.last // 0: same document as the previous entry
	p.data = binary.AppendUvarint(p.data, uint64(delta))
	p.data = append(p.data, field)
	p.data = binary.AppendUvarint(p.data, uint64(len(pos)))
	prev := uint32(0)
	for _, x := range pos {
		p.data = binary.AppendUvarint(p.data, uint64(x-prev))
		prev = x
	}
	p.last = doc + 1
}

// entry is one decoded postings entry.
type entry struct {
	doc   uint32
	field uint8
	pos   []uint32
}

// each calls fn for every entry; pos is reused between calls. It stops
// early on malformed data, which ReadFrom has already rejected.
func (p *postings) each(fn func(e *entry) bool) {
	var e entry
	base := uint32(0) // last doc plus one
	d := p.data
	for len(d) > 0 {
		delta, n := binary.Uvarint(d)
		if n <= 0 || len(d) < n+1 {
			return
		}
		d = d[n:]
		if delta == 0 {
			if base == 0 {
				return
			}
			e.doc = base - 1
		} else {
			e.doc = base - 1 + uint32(delta)
			base = e.doc + 1
		}
		e.field = d[0]
		d = d[1:]
		cnt, n := binary.Uvarint(d)
		if n <= 0 || cnt > uint64(len(d)) {
			return
		}
		d = d[n:]
		e.pos = e.pos[:0]
		x := uint32(0)
		for range cnt {
			v, n := binary.Uvarint(d)
			if n <= 0 {
				return
			}
			d = d[n:]
			x += uint32(v)
			e.pos = append(e.pos, x)
		}
		if !fn(&e) {
			return
		}
	}
}

// Remove deletes a document and reports whether it was there.
func (ix *Index) Remove(id string) bool {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ok := ix.removeLocked(id)
	ix.maybeCompact()
	return ok
}

func (ix *Index) removeLocked(id string) bool {
	doc, ok := ix.ids[id]
	if !ok {
		return false
	}
	delete(ix.ids, id)
	d := &ix.docs[doc]
	d.deleted = true
	ix.live--
	ix.total -= uint64(d.length)
	return true
}

// maybeCompact rewrites the postings without deleted documents once they
// are more than half of all documents.
func (ix *Index) maybeCompact() {
	dead := len(ix.docs) - ix.live
	if dead < 64 || dead < ix.live {
		return
	}
	ix.compact()
}

func (ix *Index) compact() {
	if ix.live == len(ix.docs) {
		return
	}
	remap := make([]uint32, len(ix.docs))
	docs := make([]docInfo, 0, ix.live)
	for i, d := range ix.docs {
		if d.deleted {
			remap[i] = ^uint32(0)
			continue
		}
		remap[i] = uint32(len(docs))
		ix.ids[d.id] = uint32(len(docs))
		docs = append(docs, d)
	}
	ix.docs = docs
	for term, p := range ix.terms {
		np := &postings{}
		p.each(func(e *entry) bool {
			if nd := remap[e.doc]; nd != ^uint32(0) {
				np.appendDoc(nd, e.field, e.pos)
			}
			return true
		})
		if len(np.data) == 0 {
			delete(ix.terms, term)
			ix.invalidateSorted()
			continue
		}
		np.data = slices.Clip(np.data)
		ix.terms[term] = np
	}
}

func (ix *Index) invalidateSorted() {
	ix.sortMu.Lock()
	ix.sorted = nil
	ix.sortMu.Unlock()
}

// sortedTerms returns the terms in order. The caller holds mu for reading
// or writing.
func (ix *Index) sortedTerms() []string {
	ix.sortMu.Lock()
	defer ix.sortMu.Unlock()
	if ix.sorted == nil {
		s := make([]string, 0, len(ix.terms))
		for t := range ix.terms {
			s = append(s, t)
		}
		slices.Sort(s)
		ix.sorted = s
	}
	return ix.sorted
}
