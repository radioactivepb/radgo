package pdf

import (
	"bytes"
	"fmt"
)

// scanFile walks the whole file once, recording the offset of every
// "N G obj" header (the last one wins, as in an incremental update) and
// the dictionaries that follow "trailer" keywords.
func (r *Reader) scanFile() (trailers []Dict) {
	r.didScan = true
	r.scanned = map[uint32]int64{}
	const chunk = 1 << 20
	const overlap = 64
	buf := make([]byte, chunk+overlap)
	for pos := int64(0); pos < r.size; pos += chunk {
		n, _ := r.r.ReadAt(buf, pos)
		b := buf[:n]
		limit := min(n, chunk) // matches starting in the overlap belong to the next chunk
		// The next "obj" and "trailer" at or after i, as absolute offsets
		// in b, searched again only once i has passed them: a keyword
		// that never occurs must cost one pass over the chunk, not one
		// per object.
		nextObj, nextTrl := -2, -2
		find := func(next *int, pat string, i int) int {
			if *next == -2 || (*next >= 0 && *next < i) {
				if x := bytes.Index(b[i:], []byte(pat)); x >= 0 {
					*next = i + x
				} else {
					*next = -1
				}
			}
			if *next < 0 {
				return -1
			}
			return *next - i
		}
		for i := 0; i < limit; {
			j := find(&nextObj, "obj", i)
			k := find(&nextTrl, "trailer", i)
			if j < 0 && k < 0 {
				break
			}
			if k >= 0 && (j < 0 || k < j) {
				at := i + k
				if at >= limit {
					break
				}
				l := newFileLexer(r.r, r.size, pos+int64(at)+7)
				if d, ok := mustObject(l).(Dict); ok {
					trailers = append(trailers, d)
				}
				i = at + 7
				continue
			}
			at := i + j
			if at >= limit {
				break
			}
			i = at + 3
			if at+3 < len(b) && isRegular(b[at+3]) {
				continue // "object", "objStm"...
			}
			// Walk back over "num gen ".
			p := at - 1
			if p < 0 || !isSpace(b[p]) && !(b[p] >= '0' && b[p] <= '9') {
				continue
			}
			for p >= 0 && isSpace(b[p]) {
				p--
			}
			ge := p
			for p >= 0 && b[p] >= '0' && b[p] <= '9' {
				p--
			}
			if p == ge || p < 0 || !isSpace(b[p]) {
				continue
			}
			for p >= 0 && isSpace(b[p]) {
				p--
			}
			ne := p
			for p >= 0 && b[p] >= '0' && b[p] <= '9' && ne-p < 10 {
				p--
			}
			if p == ne || (p >= 0 && b[p] >= '0' && b[p] <= '9') {
				continue
			}
			if p >= 0 && isRegular(b[p]) && b[p] != '/' {
				// "endobj" glued to the number is common: "endobj12 0 obj".
				if !(p >= 5 && string(b[p-5:p+1]) == "endobj") {
					continue
				}
			}
			var num int64
			for _, c := range b[p+1 : ne+1] {
				num = num*10 + int64(c-'0')
			}
			if num > 0 && num < 1<<31 {
				r.scanned[uint32(num)] = pos + int64(p+1)
			}
		}
		if n < len(buf) {
			break
		}
	}
	return trailers
}

func mustObject(l *lexer) Object {
	o, _ := l.object(0)
	return o
}

func (r *Reader) scanFor(num uint32) (int64, bool) {
	if !r.didScan {
		r.scanFile()
	}
	off, ok := r.scanned[num]
	return off, ok
}

// repair rebuilds the object table from a scan of the file.
func (r *Reader) repair() error {
	r.repaired = true
	trailers := r.scanFile()
	r.xref = map[uint32]xrefEntry{}
	clear(r.cache)
	r.dropObjStreams()
	for num, off := range r.scanned {
		r.xref[num] = xrefEntry{kind: 1, off: off}
	}
	trailer := Dict{}
	for _, t := range trailers {
		for k, v := range t {
			trailer[k] = v
		}
	}
	// Objects inside object streams, and cross-reference stream
	// dictionaries that carry trailer keys.
	var streams []uint32
	for num := range r.scanned {
		streams = append(streams, num)
	}
	var catalog Object
	for _, num := range streams {
		o := r.object(Ref{Num: num})
		var d Dict
		switch v := o.(type) {
		case *Stream:
			d = v.Dict
			switch d.Type() {
			case "ObjStm":
				r.indexObjStream(num)
			case "XRef":
				for _, k := range []Name{"Root", "Info", "ID", "Encrypt"} {
					if _, ok := trailer[k]; !ok && d[k] != nil {
						trailer[k] = d[k]
					}
				}
			}
		case Dict:
			d = v
		}
		if d.Type() == "Catalog" && catalog == nil {
			catalog = Ref{Num: num}
		}
	}
	clear(r.cache)
	if root, ok := r.resolve(trailer["Root"]).(Dict); !ok || root["Pages"] == nil {
		if catalog == nil {
			// Last resort: any object holding a /Type /Catalog.
			for num := range r.xref {
				if d, ok := r.object(Ref{Num: num}).(Dict); ok && d.Type() == "Catalog" {
					catalog = Ref{Num: num}
					break
				}
			}
		}
		if catalog == nil {
			return fmt.Errorf("%w: no document catalog", ErrMalformed)
		}
		trailer["Root"] = catalog
	}
	delete(trailer, "Prev")
	delete(trailer, "XRefStm")
	r.trailer = trailer
	clear(r.cache)
	return nil
}

// indexObjStream adds the objects of an object stream found by a scan to
// the table, unless a direct object with the same number exists.
func (r *Reader) indexObjStream(num uint32) {
	before := r.refused
	os := r.loadObjStream(num, nil)
	if r.refused == before {
		r.keepObjStream(num, os)
	}
	for i, n := range os.nums {
		if _, ok := r.xref[n]; !ok {
			r.xref[n] = xrefEntry{kind: 2, off: int64(num), idx: uint32(i)}
		}
	}
}

// reindexAfterDecrypt redoes the object stream scan of a repaired,
// encrypted file once the key is known.
func (r *Reader) reindexAfterDecrypt() {
	clear(r.cache)
	r.dropObjStreams()
	for num := range r.scanned {
		if s, ok := r.object(Ref{Num: num}).(*Stream); ok && s.Dict.Type() == "ObjStm" {
			r.indexObjStream(num)
		}
	}
	clear(r.cache)
}
