package zstd

import (
	"encoding/binary"
	"math/bits"
)

// A matcher splits hist[start:end] into sequences, appending them and the
// literals (including trailing ones) to b. hist[:start] is history; bytes
// past end may be present and are read only by hashing. Offsets never
// exceed maxDist.
type matcher interface {
	parse(b *blockState, hist []byte, start, end, maxDist int)
	// insert adds positions below upto (history such as a dictionary).
	insert(hist []byte, upto int)
	// rebase shifts stored positions down by delta after the history
	// buffer moved.
	rebase(delta int)
	reset()
}

const (
	prime4 = 2654435761
	prime5 = 889523592379
	prime6 = 227718039650203
	prime7 = 58295818150454627
	prime8 = 0xCF1BBCDCB7A56463
)

func hashAt(h []byte, p int, mls int, log uint) uint32 {
	u := binary.LittleEndian.Uint64(h[p:])
	switch mls {
	case 4:
		return uint32(uint32(u)*prime4) >> (32 - log)
	case 5:
		return uint32((u << 24 * prime5) >> (64 - log))
	case 6:
		return uint32((u << 16 * prime6) >> (64 - log))
	case 7:
		return uint32((u << 8 * prime7) >> (64 - log))
	default:
		return uint32((u * prime8) >> (64 - log))
	}
}

func load32(h []byte, p int) uint32 { return binary.LittleEndian.Uint32(h[p:]) }
func load64(h []byte, p int) uint64 { return binary.LittleEndian.Uint64(h[p:]) }

// matchLen counts equal bytes of h[a:] and h[b:] (a < b) up to h[end].
func matchLen(h []byte, a, b, end int) int {
	n := 0
	for b+n+8 <= end {
		x := load64(h, a+n) ^ load64(h, b+n)
		if x != 0 {
			return n + bits.TrailingZeros64(x)>>3
		}
		n += 8
	}
	for b+n < end && h[a+n] == h[b+n] {
		n++
	}
	return n
}

func rebaseTable(t []int32, delta int) {
	d := int32(delta)
	for i, v := range t {
		if v > d {
			t[i] = v - d
		} else {
			t[i] = 0
		}
	}
}

// repAt returns the length of a match at p with offset r (0 if under 4).
func repAt(h []byte, p, r, end, maxDist int) int {
	if r <= 0 || r > p || r > maxDist || p+4 > end || load32(h, p-r) != load32(h, p) {
		return 0
	}
	return 4 + matchLen(h, p-r+4, p+4, end)
}

// ---- fast: one hash table, greedy ----

type fastMatcher struct {
	table []int32 // position + 1
	log   uint
	mls   int
}

func newFast(log uint, mls int) *fastMatcher {
	return &fastMatcher{table: make([]int32, 1<<log), log: log, mls: mls}
}

func (m *fastMatcher) reset()           { clear(m.table) }
func (m *fastMatcher) rebase(delta int) { rebaseTable(m.table, delta) }

// insert indexes all of h[:upto] (the dictionary, already cut to the
// window): a hash table keeps the newest position per slot, so an older
// position is lost only when a newer one collides with it.
func (m *fastMatcher) insert(h []byte, upto int) {
	for p := 0; p+8 <= len(h) && p < upto; p += 2 {
		m.table[hashAt(h, p, m.mls, m.log)] = int32(p + 1)
	}
}

func (m *fastMatcher) parse(b *blockState, h []byte, start, end, maxDist int) {
	ip, anchor := start, start
	ilimit := end - 8
	t := m.table
	for ip < ilimit {
		hv := hashAt(h, ip, m.mls, m.log)
		cand := int(t[hv]) - 1
		t[hv] = int32(ip + 1)
		var ml, off, mstart int
		if l := repAt(h, ip+1, int(b.rep[0]), end, maxDist); l > 0 {
			ml, off, mstart = l, int(b.rep[0]), ip+1
		} else if cand >= 0 && cand < ip && ip-cand <= maxDist && load32(h, cand) == load32(h, ip) {
			ml = 4 + matchLen(h, cand+4, ip+4, end)
			mstart, off = ip, ip-cand
			for mstart > anchor && cand > 0 && h[mstart-1] == h[cand-1] {
				mstart--
				cand--
				ml++
			}
		} else {
			ip += 1 + (ip-anchor)>>6
			continue
		}
		b.addSeq(h[anchor:mstart], uint32(off), uint32(ml))
		ip = mstart + ml
		anchor = ip
		if ip < ilimit {
			t[hashAt(h, ip-2, m.mls, m.log)] = int32(ip - 2 + 1)
		}
		for ip < ilimit {
			r1 := int(b.rep[1])
			l := repAt(h, ip, r1, end, maxDist)
			if l == 0 {
				break
			}
			t[hashAt(h, ip, m.mls, m.log)] = int32(ip + 1)
			b.addSeq(nil, uint32(r1), uint32(l))
			ip += l
			anchor = ip
		}
	}
	b.lits = append(b.lits, h[anchor:end]...)
}

// ---- dfast: long (8-byte) and short hash tables ----

type dfastMatcher struct {
	long, short []int32
	llog, slog  uint
	mls         int
}

func newDfast(llog, slog uint, mls int) *dfastMatcher {
	return &dfastMatcher{long: make([]int32, 1<<llog), short: make([]int32, 1<<slog), llog: llog, slog: slog, mls: mls}
}

func (m *dfastMatcher) reset() { clear(m.long); clear(m.short) }
func (m *dfastMatcher) rebase(delta int) {
	rebaseTable(m.long, delta)
	rebaseTable(m.short, delta)
}

func (m *dfastMatcher) put(h []byte, p int) {
	m.long[hashAt(h, p, 8, m.llog)] = int32(p + 1)
	m.short[hashAt(h, p, m.mls, m.slog)] = int32(p + 1)
}

// insert indexes all of h[:upto], as fastMatcher.insert does.
func (m *dfastMatcher) insert(h []byte, upto int) {
	for p := 0; p+8 <= len(h) && p < upto; p++ {
		m.put(h, p)
	}
}

func (m *dfastMatcher) parse(b *blockState, h []byte, start, end, maxDist int) {
	ip, anchor := start, start
	ilimit := end - 8
	valid := func(c, p int) bool { return c >= 0 && c < p && p-c <= maxDist }
	for ip < ilimit {
		hl := hashAt(h, ip, 8, m.llog)
		hs := hashAt(h, ip, m.mls, m.slog)
		cl := int(m.long[hl]) - 1
		cs := int(m.short[hs]) - 1
		m.long[hl] = int32(ip + 1)
		m.short[hs] = int32(ip + 1)
		var ml, off, mstart, cand int
		rep := false
		if l := repAt(h, ip+1, int(b.rep[0]), end, maxDist); l > 0 {
			ml, off, mstart = l, int(b.rep[0]), ip+1
			rep = true
		} else if valid(cl, ip) && load64(h, cl) == load64(h, ip) {
			ml = 8 + matchLen(h, cl+8, ip+8, end)
			mstart, cand = ip, cl
		} else if valid(cs, ip) && load32(h, cs) == load32(h, ip) {
			hl1 := hashAt(h, ip+1, 8, m.llog)
			cl1 := int(m.long[hl1]) - 1
			m.long[hl1] = int32(ip + 2)
			if valid(cl1, ip+1) && load64(h, cl1) == load64(h, ip+1) {
				ml = 8 + matchLen(h, cl1+8, ip+9, end)
				mstart, cand = ip+1, cl1
			} else {
				ml = 4 + matchLen(h, cs+4, ip+4, end)
				mstart, cand = ip, cs
			}
		} else {
			ip += 1 + (ip-anchor)>>6
			continue
		}
		if !rep {
			off = mstart - cand
			for mstart > anchor && cand > 0 && h[mstart-1] == h[cand-1] {
				mstart--
				cand--
				ml++
			}
		}
		b.addSeq(h[anchor:mstart], uint32(off), uint32(ml))
		ip = mstart + ml
		anchor = ip
		if ip < ilimit {
			m.put(h, mstart+2)
			m.put(h, ip-2)
			m.short[hashAt(h, ip-1, m.mls, m.slog)] = int32(ip)
		}
		for ip < ilimit {
			r1 := int(b.rep[1])
			l := repAt(h, ip, r1, end, maxDist)
			if l == 0 {
				break
			}
			m.put(h, ip)
			b.addSeq(nil, uint32(r1), uint32(l))
			ip += l
			anchor = ip
		}
	}
	b.lits = append(b.lits, h[anchor:end]...)
}

// ---- lazy: hash chains or binary trees, greedy/lazy/lazy2 ----

type lazyMatcher struct {
	head  []int32 // position + 1
	chain []int32 // hash chains (position + 1), or tree children pairs
	hlog  uint
	clog  uint
	mls   int
	depth int // match candidates to try
	lazy  int // 0 greedy, 1 lazy, 2 lazy2
	nice  int
	bt    bool
	next  int // positions below next are inserted
}

func newLazy(hlog, clog uint, mls, depth, lazy, nice int, bt bool) *lazyMatcher {
	m := &lazyMatcher{head: make([]int32, 1<<hlog), hlog: hlog, clog: clog, mls: mls, depth: depth, lazy: lazy, nice: nice, bt: bt}
	if bt {
		m.chain = make([]int32, 2<<clog)
	} else {
		m.chain = make([]int32, 1<<clog)
	}
	return m
}

func (m *lazyMatcher) reset() {
	clear(m.head)
	clear(m.chain)
	m.next = 0
}

func (m *lazyMatcher) rebase(delta int) {
	rebaseTable(m.head, delta)
	rebaseTable(m.chain, delta)
	m.next = max(0, m.next-delta)
	// chain and tree slots are indexed by position modulo their size:
	// rotate them so position p-delta finds what p had
	k := delta & (1<<m.clog - 1)
	if m.bt {
		k *= 2
	}
	if k != 0 {
		tmp := append([]int32(nil), m.chain[:k]...)
		copy(m.chain, m.chain[k:])
		copy(m.chain[len(m.chain)-k:], tmp)
	}
}

func (m *lazyMatcher) insert(h []byte, upto int) {
	m.next = max(m.next, upto-(1<<m.clog))
	m.insertTo(h, upto, len(h))
}

// insertTo inserts positions below upto; tree comparisons stop at end.
func (m *lazyMatcher) insertTo(h []byte, upto, end int) {
	upto = min(upto, len(h)-8)
	mask := 1<<m.clog - 1
	if m.bt {
		for ; m.next < upto; m.next++ {
			m.btStep(h, m.next, end, 1<<30, false)
		}
		return
	}
	for p := m.next; p < upto; p++ {
		hv := hashAt(h, p, m.mls, m.hlog)
		m.chain[p&mask] = m.head[hv]
		m.head[hv] = int32(p + 1)
	}
	m.next = max(m.next, upto)
}

// find returns the longest match at ip (0 if under 4) and its offset.
func (m *lazyMatcher) find(h []byte, ip, end, maxDist int) (int, int) {
	if ip+8 > len(h) {
		return 0, 0
	}
	if m.bt {
		m.insertTo(h, ip, end)
		if m.next == ip {
			m.next++
			return m.btStep(h, ip, end, maxDist, true)
		}
		return 0, 0
	}
	m.insertTo(h, ip+1, end)
	mask := 1<<m.clog - 1
	csize := 1 << m.clog
	best, off := 3, 0
	cand := int(m.chain[ip&mask]) - 1
	for i := 0; i < m.depth && cand >= 0 && cand < ip; i++ {
		d := ip - cand
		if d > maxDist || d >= csize {
			break
		}
		if ip+best < end && h[cand+best] == h[ip+best] && load32(h, cand) == load32(h, ip) {
			if l := 4 + matchLen(h, cand+4, ip+4, end); l > best {
				best, off = l, d
				if l >= m.nice || ip+l == end {
					break
				}
			}
		}
		nc := int(m.chain[cand&mask]) - 1
		if nc >= cand {
			break
		}
		cand = nc
	}
	if off == 0 {
		return 0, 0
	}
	return best, off
}

// btStep inserts ip into its binary tree and, if collect, returns the
// longest match it passes.
func (m *lazyMatcher) btStep(h []byte, ip, end, maxDist int, collect bool) (int, int) {
	hv := hashAt(h, ip, m.mls, m.hlog)
	curMatch := int(m.head[hv]) - 1
	m.head[hv] = int32(ip + 1)
	mask := 1<<m.clog - 1
	csize := 1 << m.clog
	son := m.chain
	ptr0, ptr1 := 2*(ip&mask)+1, 2*(ip&mask)
	len0, len1 := 0, 0
	lenLimit := min(m.nice, end-ip)
	best, off := 0, 0
	for cut := m.depth; ; cut-- {
		if curMatch < 0 || curMatch >= ip || cut == 0 {
			son[ptr0], son[ptr1] = 0, 0
			break
		}
		delta := ip - curMatch
		if delta >= csize {
			son[ptr0], son[ptr1] = 0, 0
			break
		}
		pair := 2 * (curMatch & mask)
		l := min(len0, len1)
		if l < lenLimit && h[curMatch+l] == h[ip+l] {
			l++
			l += matchLen(h, curMatch+l, ip+l, ip+lenLimit)
			if collect && l > best && delta <= maxDist {
				best, off = l, delta
			}
		}
		if l >= lenLimit {
			if lenLimit < m.nice {
				// Compared only up to the block end: the strings may
				// differ after it, so grafting would put the tree out
				// of order for a later block. Drop the rest (#299).
				son[ptr0], son[ptr1] = 0, 0
				break
			}
			son[ptr1] = son[pair]
			son[ptr0] = son[pair+1]
			break
		}
		if h[curMatch+l] < h[ip+l] {
			son[ptr1] = int32(curMatch + 1)
			ptr1 = pair + 1
			curMatch = int(son[ptr1]) - 1
			len1 = l
		} else {
			son[ptr0] = int32(curMatch + 1)
			ptr0 = pair
			curMatch = int(son[ptr0]) - 1
			len0 = l
		}
	}
	if best < 4 {
		return 0, 0
	}
	if best == lenLimit && ip+best < end && collect {
		best += matchLen(h, ip-off+best, ip+best, end)
	}
	return best, off
}

func offGain(off int, rep0 uint32) int {
	if uint32(off) == rep0 {
		return 0
	}
	return bits.Len32(uint32(off) + 3)
}

func (m *lazyMatcher) parse(b *blockState, h []byte, start, end, maxDist int) {
	ip, anchor := start, start
	ilimit := end - 8
	for ip < ilimit {
		ml, off, mstart := 0, 0, ip
		r0 := int(b.rep[0])
		if l := repAt(h, ip+1, r0, end, maxDist); l > 0 {
			ml, off, mstart = l, r0, ip+1
		}
		if ml == 0 || m.lazy > 0 {
			if l, o := m.find(h, ip, end, maxDist); l > ml {
				ml, off, mstart = l, o, ip
			}
		}
		if ml < 4 {
			ip += 1 + (ip-anchor)>>8
			continue
		}
		// lazy evaluation: look for a better match one or two bytes on
		for m.lazy > 0 {
			improved := false
			for k := 1; k <= m.lazy && !improved; k++ {
				p := mstart + k
				if p >= ilimit {
					break
				}
				bonus := 4
				if k == 2 {
					bonus = 7
				}
				if uint32(off) != b.rep[0] {
					if l := repAt(h, p, r0, end, maxDist); l >= 4 {
						if l*3 > ml*3-offGain(off, b.rep[0])+bonus-3 {
							ml, off, mstart = l, r0, p
							improved = true
							break
						}
					}
				}
				if l, o := m.find(h, p, end, maxDist); l >= 4 {
					if l*4-offGain(o, b.rep[0]) > ml*4-offGain(off, b.rep[0])+bonus {
						ml, off, mstart = l, o, p
						improved = true
					}
				}
			}
			if !improved {
				break
			}
		}
		if uint32(off) != b.rep[0] {
			for mstart > anchor && mstart-off > 0 && h[mstart-1] == h[mstart-1-off] {
				mstart--
				ml++
			}
		}
		b.addSeq(h[anchor:mstart], uint32(off), uint32(ml))
		ip = mstart + ml
		anchor = ip
		for ip < ilimit {
			r1 := int(b.rep[1])
			l := repAt(h, ip, r1, end, maxDist)
			if l == 0 {
				break
			}
			b.addSeq(nil, uint32(r1), uint32(l))
			ip += l
			anchor = ip
		}
	}
	b.lits = append(b.lits, h[anchor:end]...)
}
