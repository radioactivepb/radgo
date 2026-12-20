package brotli

import (
	"encoding/binary"
	"sort"
	"sync"
)

// Static dictionary search for the encoder. Words are indexed in three
// casings (as is, first letter upper, all upper) by a hash of their first
// four bytes; transforms that add a prefix and a suffix are tried around
// a word that matches.

const dictHashBits = 15

type dictEntry struct {
	off int32 // into dictIndex.text
	l   uint8
	cs  uint8 // casing: 0 as is, 1 first upper, 2 all upper
	idx uint16
}

type affix struct {
	tid    int
	suffix string
}

type dictIndex struct {
	start    []int32
	entries  []dictEntry
	text     []byte
	prefixes []string
	// by prefix and casing: transforms, longest suffix first
	byPC map[string]*[3][]affix
}

var (
	dictOnce sync.Once
	dictIdx  dictIndex
)

func dictHash(b []byte) uint32 {
	return (binary.LittleEndian.Uint32(b) * 0x1E35A7BD) >> (32 - dictHashBits)
}

func dictWord(l, idx int) []byte {
	off := dictOffsets[l] + idx*l
	return dictionary[off : off+l]
}

func buildDictIndex() {
	x := &dictIdx
	x.byPC = map[string]*[3][]affix{}
	for t, tr := range transforms {
		cs := -1
		switch tr.typ {
		case 0:
			cs = 0
		case 10:
			cs = 1
		case 11:
			cs = 2
		}
		if cs < 0 {
			continue
		}
		pc := x.byPC[tr.prefix]
		if pc == nil {
			pc = &[3][]affix{}
			x.byPC[tr.prefix] = pc
			x.prefixes = append(x.prefixes, tr.prefix)
		}
		pc[cs] = append(pc[cs], affix{t, tr.suffix})
	}
	for _, pc := range x.byPC {
		for cs := range pc {
			sort.SliceStable(pc[cs], func(i, j int) bool { return len(pc[cs][i].suffix) > len(pc[cs][j].suffix) })
		}
	}
	type kv struct {
		h uint32
		e dictEntry
	}
	var all []kv
	counts := make([]int32, 1<<dictHashBits+1)
	seen := map[string]bool{}
	for l := 4; l <= 24; l++ {
		for idx := 0; idx < 1<<dictSizeBits[l]; idx++ {
			w := dictWord(l, idx)
			for cs, typ := range []uint8{0, 10, 11} {
				v := transformWord(w, transform{typ: typ})
				key := string([]byte{byte(cs)}) + string(v)
				if cs > 0 && (seen[key] || string(v) == string(w)) {
					continue // casing changed nothing
				}
				seen[key] = true
				h := dictHash(v)
				all = append(all, kv{h, dictEntry{off: int32(len(x.text)), l: uint8(l), cs: uint8(cs), idx: uint16(idx)}})
				x.text = append(x.text, v...)
				counts[h+1]++
			}
		}
	}
	for i := 1; i < len(counts); i++ {
		counts[i] += counts[i-1]
	}
	x.entries = make([]dictEntry, len(all))
	fill := append([]int32(nil), counts...)
	for _, a := range all {
		x.entries[fill[a.h]] = a.e
		fill[a.h]++
	}
	x.start = counts
}

type dictMatch struct {
	l      int // word length (the copy length code)
	out    int // bytes produced
	wordID int // transform << sizeBits | index
}

func hasAt(h []byte, p, end int, s string) bool {
	return p+len(s) <= end && string(h[p:p+len(s)]) == s
}

// findDict returns the longest dictionary match at h[p:end] (out == 0 if
// none).
func findDict(h []byte, p, end int) dictMatch {
	dictOnce.Do(buildDictIndex)
	x := &dictIdx
	var best dictMatch
	for _, pre := range x.prefixes {
		if !hasAt(h, p, end, pre) {
			continue
		}
		q := p + len(pre)
		if q+4 > end {
			continue
		}
		hv := dictHash(h[q:])
		pc := x.byPC[pre]
		for _, e := range x.entries[x.start[hv]:x.start[hv+1]] {
			l := int(e.l)
			if len(pc[e.cs]) == 0 || q+l > end || len(pre)+l+len(pc[e.cs][0].suffix) <= best.out {
				continue
			}
			if string(x.text[e.off:int(e.off)+l]) != string(h[q:q+l]) {
				continue
			}
			for _, a := range pc[e.cs] {
				out := len(pre) + l + len(a.suffix)
				if out <= best.out {
					break
				}
				if hasAt(h, q+l, end, a.suffix) {
					best = dictMatch{l: l, out: out, wordID: a.tid<<dictSizeBits[l] | int(e.idx)}
					break
				}
			}
		}
	}
	return best
}
