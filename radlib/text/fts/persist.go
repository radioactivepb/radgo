package fts

import (
	"bufio"
	"encoding/binary"
	"errors"
	"hash"
	"hash/crc32"
	"io"
)

// The saved form: "RFTS" 1, then uvarints and length-prefixed strings:
// field names; documents (ID, length); terms in order (term, postings
// bytes); and a CRC-32 (IEEE) of everything before it, little-endian.
const magic = "RFTS\x01"

// ErrFormat is returned by ReadFrom for data that is not a saved index.
var ErrFormat = errors.New("fts: not a saved index or corrupt")

// WriteTo saves the index to w; ReadFrom loads it back. Deleted documents
// are dropped first. The tokenizer is not saved: load with the one the
// index was built with.
func (ix *Index) WriteTo(w io.Writer) (int64, error) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.compact()
	cw := &countWriter{w: bufio.NewWriter(w), crc: crc32.NewIEEE()}
	cw.write([]byte(magic))
	cw.uvarint(uint64(len(ix.fields)))
	for _, f := range ix.fields {
		cw.str(f)
	}
	cw.uvarint(uint64(len(ix.docs)))
	for _, d := range ix.docs {
		cw.str(d.id)
		cw.uvarint(uint64(d.length))
	}
	terms := ix.sortedTerms()
	cw.uvarint(uint64(len(terms)))
	for _, t := range terms {
		cw.str(t)
		cw.str(string(ix.terms[t].data))
	}
	var sum [4]byte
	binary.LittleEndian.PutUint32(sum[:], cw.crc.Sum32())
	cw.crc = nil
	cw.write(sum[:])
	if cw.err == nil {
		cw.err = cw.w.(*bufio.Writer).Flush()
	}
	return cw.n, cw.err
}

type countWriter struct {
	w   io.Writer
	crc hash.Hash32
	n   int64
	err error
	buf [binary.MaxVarintLen64]byte
}

func (c *countWriter) write(b []byte) {
	if c.err != nil {
		return
	}
	if c.crc != nil {
		c.crc.Write(b)
	}
	n, err := c.w.Write(b)
	c.n += int64(n)
	c.err = err
}

func (c *countWriter) uvarint(v uint64) {
	c.write(c.buf[:binary.PutUvarint(c.buf[:], v)])
}

func (c *countWriter) str(s string) {
	c.uvarint(uint64(len(s)))
	c.write([]byte(s))
}

// ReadFrom replaces the index's contents with an index saved by WriteTo.
// On error the index is left unchanged.
func (ix *Index) ReadFrom(r io.Reader) (int64, error) {
	data, err := io.ReadAll(r)
	n := int64(len(data))
	if err != nil {
		return n, err
	}
	nix, err := decodeIndex(data)
	if err != nil {
		return n, err
	}
	ix.mu.Lock()
	ix.fields, ix.fieldN, ix.docs, ix.ids = nix.fields, nix.fieldN, nix.docs, nix.ids
	ix.live, ix.total, ix.terms = nix.live, nix.total, nix.terms
	// Drop the sorted-term cache before releasing mu: a Search that ran
	// in between would pair the old term list with the new terms map.
	ix.invalidateSorted()
	ix.mu.Unlock()
	return n, nil
}

func decodeIndex(data []byte) (*Index, error) {
	if len(data) < len(magic)+4 || string(data[:len(magic)]) != magic {
		return nil, ErrFormat
	}
	body := data[:len(data)-4]
	if crc32.ChecksumIEEE(body) != binary.LittleEndian.Uint32(data[len(data)-4:]) {
		return nil, ErrFormat
	}
	d := body[len(magic):]
	bad := false
	uv := func() uint64 {
		v, n := binary.Uvarint(d)
		if n <= 0 {
			bad = true
			return 0
		}
		d = d[n:]
		return v
	}
	str := func() string {
		l := uv()
		if bad || l > uint64(len(d)) {
			bad = true
			return ""
		}
		s := string(d[:l])
		d = d[l:]
		return s
	}
	ix := New(nil)
	nf := uv()
	if nf > MaxFields {
		return nil, ErrFormat
	}
	for i := range nf {
		f := str()
		if _, dup := ix.fieldN[f]; dup || bad {
			return nil, ErrFormat
		}
		ix.fieldN[f] = uint8(i)
		ix.fields = append(ix.fields, f)
	}
	nd := uv()
	if bad || nd > uint64(len(d)) {
		return nil, ErrFormat
	}
	ix.docs = make([]docInfo, 0, nd)
	for range nd {
		id := str()
		l := uv()
		if bad || l > 1<<32-1 {
			return nil, ErrFormat
		}
		if _, dup := ix.ids[id]; dup {
			return nil, ErrFormat
		}
		ix.ids[id] = uint32(len(ix.docs))
		ix.docs = append(ix.docs, docInfo{id: id, length: uint32(l)})
		ix.total += l
	}
	ix.live = len(ix.docs)
	nt := uv()
	if bad || nt > uint64(len(d)) {
		return nil, ErrFormat
	}
	prev := ""
	for i := range nt {
		t := str()
		p := &postings{data: []byte(str())}
		if bad || (i > 0 && t <= prev) || len(p.data) == 0 {
			return nil, ErrFormat
		}
		prev = t
		last, ok := validPostings(p.data, uint32(len(ix.docs)), uint8(len(ix.fields)))
		if !ok {
			return nil, ErrFormat
		}
		p.last = last
		ix.terms[t] = p
	}
	if len(d) != 0 {
		return nil, ErrFormat
	}
	return ix, nil
}

// validPostings checks that postings decode completely with documents
// and fields in range and in order, and positions increasing; it returns
// the last document plus one.
func validPostings(data []byte, ndocs uint32, nfields uint8) (uint32, bool) {
	base := uint64(0)
	lastField := -1
	d := data
	for len(d) > 0 {
		delta, n := binary.Uvarint(d)
		if n <= 0 || len(d) < n+1 {
			return 0, false
		}
		d = d[n:]
		if delta == 0 {
			if base == 0 {
				return 0, false
			}
		} else {
			base += delta
			lastField = -1
			if base > uint64(ndocs) {
				return 0, false
			}
		}
		f := int(d[0])
		d = d[1:]
		if f >= int(nfields) || f <= lastField {
			return 0, false
		}
		lastField = f
		cnt, n := binary.Uvarint(d)
		if n <= 0 || cnt == 0 || cnt > uint64(len(d)) {
			return 0, false
		}
		d = d[n:]
		pos := uint64(0)
		for k := range cnt {
			v, n := binary.Uvarint(d)
			if n <= 0 || (k > 0 && v == 0) {
				return 0, false
			}
			d = d[n:]
			pos += v
			if pos > 1<<32-1 {
				return 0, false
			}
		}
	}
	return uint32(base), true
}
