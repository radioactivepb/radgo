package toml

import "slices"

// Key is a key that a document defines, with where it is defined.
type Key struct {
	// Line and Column give the start of the key, or of the header for a
	// table: 1-based, Column in bytes, as in ParseError.
	Line, Column int

	p *pnode
}

// Path returns the key's parts from the document root, such as
// ["server", "port"] for "port" under "[server]". Array elements add no
// part: a key in every table of an array of tables has the same path each
// time.
func (k Key) Path() []string {
	if k.p == nil {
		return nil
	}
	return k.p.path()
}

// String returns the key as a dotted TOML key, quoting parts that are not
// bare keys.
func (k Key) String() string { return join(k.Path()) }

// Metadata describes the keys of a document that DecodeMetadata decoded.
type Metadata struct {
	keys      []Key
	undecoded []Key
	root      *pnode
}

// Keys returns every key the document defines, in document order: table
// and array-of-tables headers, each part of a dotted key the first time it
// appears, and the keys set in tables and inline tables (also those in
// arrays). A header appears once per header, so a table of an array of
// tables appears once per element, and so do the keys in it. Tables named
// only by a longer header ("a" in "[a.b]") are not listed.
func (m *Metadata) Keys() []Key {
	if m == nil {
		return nil
	}
	return slices.Clone(m.keys)
}

// Undecoded returns the keys of Keys that were not decoded, in document
// order: keys that matched no struct field, and every key inside them.
// The keys of a map, and everything decoded into an interface value or by
// an Unmarshaler, count as decoded. It is empty when every key was
// decoded.
func (m *Metadata) Undecoded() []Key {
	if m == nil {
		return nil
	}
	return slices.Clone(m.undecoded)
}

// IsDefined reports whether the document defines the key with these parts,
// or a key inside it. Like Key.Path, the parts have no array indices. With
// no parts it reports whether the document defines any key. A zero or nil
// Metadata defines no key.
func (m *Metadata) IsDefined(path ...string) bool {
	if m == nil || m.root == nil {
		return false
	}
	p := m.root
	for _, s := range path {
		if p = p.kids[s]; p == nil {
			return false
		}
	}
	return p.defined
}

// DecodeMetadata is Decode that also reports which keys the document
// defines and which of them were decoded. Unknown keys are not an error
// unless DisallowUnknownFields is set. Input is limited as for Decode
// (SetMaxBytes). On error the Metadata is nil.
func (d *Decoder) DecodeMetadata(v any) (*Metadata, error) {
	data, err := readLimited(d.r, d.maxBytes)
	if err != nil {
		return nil, err
	}
	m, rec, err := parseRec(data, d.version == V1_1, true)
	if err != nil {
		return nil, err
	}
	ds := &decodeState{strict: d.strict, rec: rec}
	if err := ds.root(m, v); err != nil {
		return nil, rec.locate(err)
	}
	return rec.metadata(), nil
}

const (
	markNode = 1 // the value was decoded
	markTree = 2 // it and everything inside it were decoded
)

// mark records that the value at path was decoded, as how says.
func (d *decodeState) mark(path []string, how uint8) {
	if d.rec == nil {
		return
	}
	if n := d.rec.lookup(path); n != nil {
		n.mark |= how
	}
}

// metadata builds the Metadata from the recorded keys and decode marks.
func (r *recorder) metadata() *Metadata {
	// Spread the marks down the tree, so each key is checked once.
	stack := []*node{r.root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, c := range n.kids {
			c.mark |= n.mark & markTree
			c.dec = c.mark != 0
			stack = append(stack, c)
		}
	}
	m := &Metadata{keys: make([]Key, len(r.keys)), root: r.root.plain}
	line, lineStart, off := 1, 0, 0 // keys come in increasing offset order
	for i, kr := range r.keys {
		for ; off < kr.at; off++ {
			if r.src[off] == '\n' {
				line, lineStart = line+1, off+1
			}
		}
		k := Key{Line: line, Column: kr.at - lineStart + 1, p: kr.n.plain}
		m.keys[i] = k
		if !kr.n.dec {
			m.undecoded = append(m.undecoded, k)
		}
	}
	return m
}
