package kv

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
)

type pgid uint64

const (
	hdrSize = 16

	ptLeaf     = 1
	ptBranch   = 2
	ptOverflow = 3
	ptFreelist = 4

	maxDepth = 48
)

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

// val is a leaf value: inline, or the start of an overflow chain.
type val struct {
	data []byte
	ovf  pgid
	n    uint64 // length of an overflow value
}

func (v val) length() uint64 {
	if v.ovf != 0 {
		return v.n
	}
	return uint64(len(v.data))
}

// node is a decoded B+tree page. Clean nodes share memory with the page
// they were decoded from and are never modified; modified nodes are copies.
type node struct {
	id   pgid
	leaf bool
	keys [][]byte
	vals []val  // leaf
	kids []pgid // branch: kids[i] holds keys >= keys[i] (kids[0] also the smaller ones)
}

func uvl(n int) int {
	l := 1
	for u := uint64(n); u >= 0x80; u >>= 7 {
		l++
	}
	return l
}

func (n *node) cellSize(i int) int {
	k := len(n.keys[i])
	if !n.leaf {
		return 2 + 8 + uvl(k) + k
	}
	v := n.vals[i]
	if v.ovf != 0 {
		return 2 + 1 + uvl(k) + k + uvl(int(v.n)) + 8
	}
	return 2 + 1 + uvl(k) + k + uvl(len(v.data)) + len(v.data)
}

func (n *node) size() int {
	s := hdrSize
	for i := range n.keys {
		s += n.cellSize(i)
	}
	return s
}

func (n *node) encode(ps int) ([]byte, bool) {
	buf := make([]byte, ps)
	if n.leaf {
		buf[4] = ptLeaf
	} else {
		buf[4] = ptBranch
	}
	binary.LittleEndian.PutUint16(buf[6:], uint16(len(n.keys)))
	off := hdrSize + 2*len(n.keys)
	for i, k := range n.keys {
		if off+n.cellSize(i)-2 > ps {
			return nil, false
		}
		binary.LittleEndian.PutUint16(buf[hdrSize+2*i:], uint16(off))
		if n.leaf {
			v := n.vals[i]
			if v.ovf != 0 {
				buf[off] = 1
			}
			off++
			off += binary.PutUvarint(buf[off:], uint64(len(k)))
			off += copy(buf[off:], k)
			if v.ovf != 0 {
				off += binary.PutUvarint(buf[off:], v.n)
				binary.LittleEndian.PutUint64(buf[off:], uint64(v.ovf))
				off += 8
			} else {
				off += binary.PutUvarint(buf[off:], uint64(len(v.data)))
				off += copy(buf[off:], v.data)
			}
		} else {
			binary.LittleEndian.PutUint64(buf[off:], uint64(n.kids[i]))
			off += 8
			off += binary.PutUvarint(buf[off:], uint64(len(k)))
			off += copy(buf[off:], k)
		}
	}
	seal(buf)
	return buf, true
}

func seal(buf []byte) {
	binary.LittleEndian.PutUint32(buf, crc32.Checksum(buf[4:], castagnoli))
}

func sealed(buf []byte) bool {
	return len(buf) > 4 && binary.LittleEndian.Uint32(buf) == crc32.Checksum(buf[4:], castagnoli)
}

// decodeNode parses a verified page.
func decodeNode(id pgid, raw []byte) (*node, error) {
	if len(raw) < hdrSize || (raw[4] != ptLeaf && raw[4] != ptBranch) {
		return nil, corruptf("page %d is not a tree page (type %d)", id, raw[4])
	}
	n := &node{id: id, leaf: raw[4] == ptLeaf}
	cnt := int(binary.LittleEndian.Uint16(raw[6:]))
	if hdrSize+2*cnt > len(raw) {
		return nil, corruptf("page %d: cell table overflows the page", id)
	}
	n.keys = make([][]byte, cnt)
	if n.leaf {
		n.vals = make([]val, cnt)
	} else {
		n.kids = make([]pgid, cnt)
	}
	for i := 0; i < cnt; i++ {
		o := int(binary.LittleEndian.Uint16(raw[hdrSize+2*i:]))
		if o < hdrSize+2*cnt || o >= len(raw) {
			return nil, corruptf("page %d: cell %d starts at %d", id, i, o)
		}
		var key []byte
		var err error
		if n.leaf {
			flag := raw[o]
			o++
			if key, o, err = takeBytes(raw, o); err != nil {
				return nil, corruptf("page %d: %v", id, err)
			}
			if flag == 1 {
				l, k := binary.Uvarint(raw[o:])
				if k <= 0 || o+k+8 > len(raw) {
					return nil, corruptf("page %d: truncated overflow cell", id)
				}
				p := pgid(binary.LittleEndian.Uint64(raw[o+k:]))
				if p < 2 || l == 0 {
					return nil, corruptf("page %d: bad overflow reference", id)
				}
				n.vals[i] = val{ovf: p, n: l}
			} else if flag == 0 {
				var d []byte
				if d, _, err = takeBytes(raw, o); err != nil {
					return nil, corruptf("page %d: %v", id, err)
				}
				n.vals[i] = val{data: d}
			} else {
				return nil, corruptf("page %d: bad cell flag %d", id, flag)
			}
		} else {
			if o+8 > len(raw) {
				return nil, corruptf("page %d: truncated branch cell", id)
			}
			n.kids[i] = pgid(binary.LittleEndian.Uint64(raw[o:]))
			if n.kids[i] < 2 {
				return nil, corruptf("page %d: bad child %d", id, n.kids[i])
			}
			if key, _, err = takeBytes(raw, o+8); err != nil {
				return nil, corruptf("page %d: %v", id, err)
			}
		}
		n.keys[i] = key
		if i > 0 && bytes.Compare(n.keys[i-1], key) >= 0 {
			return nil, corruptf("page %d: keys out of order", id)
		}
	}
	return n, nil
}

func takeBytes(raw []byte, o int) ([]byte, int, error) {
	l, k := binary.Uvarint(raw[o:])
	if k <= 0 || l > uint64(len(raw)-o-k) {
		return nil, 0, errTruncated
	}
	e := o + k + int(l)
	return raw[o+k : e : e], e, nil
}
