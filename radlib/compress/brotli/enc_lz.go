package brotli

import (
	"encoding/binary"
	"math/bits"
)

// hashChain is the LZ77 match finder: a hash of 4 bytes and chains of
// earlier positions with the same hash.
type hashChain struct {
	head  []int32 // position + 1
	chain []int32
	hlog  uint
	clog  uint
	depth int
	nice  int
	lazy  bool
	next  int // positions below next are inserted
}

func newHashChain(q int, lgwin uint) *hashChain {
	depths := [12]int{0, 1, 4, 8, 16, 16, 32, 64, 128, 256, 512, 1024}
	nices := [12]int{0, 32, 32, 48, 64, 64, 96, 128, 192, 258, 258, 258}
	m := &hashChain{hlog: 15, depth: depths[q], nice: nices[q], lazy: q >= 4}
	if q >= 4 {
		m.hlog = 17
	}
	m.clog = lgwin
	if q <= 2 {
		m.clog = min(lgwin, 16)
	}
	m.head = make([]int32, 1<<m.hlog)
	m.chain = make([]int32, 1<<m.clog)
	return m
}

func (m *hashChain) reset() {
	clear(m.head)
	clear(m.chain)
	m.next = 0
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

func (m *hashChain) rebase(delta int) {
	rebaseTable(m.head, delta)
	rebaseTable(m.chain, delta)
	m.next = max(0, m.next-delta)
	k := delta & (1<<m.clog - 1)
	if k != 0 {
		tmp := append([]int32(nil), m.chain[:k]...)
		copy(m.chain, m.chain[k:])
		copy(m.chain[len(m.chain)-k:], tmp)
	}
}

func (m *hashChain) hash(h []byte, p int) uint32 {
	return (binary.LittleEndian.Uint32(h[p:]) * 0x1E35A7BD) >> (32 - m.hlog)
}

func (m *hashChain) insertTo(h []byte, upto int) {
	upto = min(upto, len(h)-4)
	mask := 1<<m.clog - 1
	for p := m.next; p < upto; p++ {
		hv := m.hash(h, p)
		m.chain[p&mask] = m.head[hv]
		m.head[hv] = int32(p + 1)
	}
	m.next = max(m.next, upto)
}

func matchLen(h []byte, a, b, end int) int {
	n := 0
	for b+n+8 <= end {
		x := binary.LittleEndian.Uint64(h[a+n:]) ^ binary.LittleEndian.Uint64(h[b+n:])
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

// find returns the best match at ip by score, not over maxD away.
func (m *hashChain) find(h []byte, ip, end, maxD int) (int, int) {
	m.insertTo(h, ip+1)
	mask := 1<<m.clog - 1
	best, bestD, bestScore := 0, 0, 0
	cand := int(m.chain[ip&mask]) - 1
	csize := 1 << m.clog
	for i := 0; i < m.depth && cand >= 0 && cand < ip; i++ {
		d := ip - cand
		if d > maxD || d >= csize {
			break
		}
		if ip+best < end && h[cand+best] == h[ip+best] {
			if l := matchLen(h, cand, ip, end); l >= 4 {
				if s := score(l, d); s > bestScore {
					best, bestD, bestScore = l, d, s
					if l >= m.nice {
						break
					}
				}
			}
		}
		nc := int(m.chain[cand&mask]) - 1
		if nc >= cand {
			break
		}
		cand = nc
	}
	return best, bestD
}

// score is the reference encoder's BackwardReferenceScore.
func score(l, d int) int {
	return 1920 + 135*l - 30*(bits.Len(uint(d))-1)
}

func scoreLast(l int) int { return 1920 + 135*l + 15 }

// parse turns hist[start:end] into commands.
func (e *encoder) parse(start, end int) {
	h := e.hist
	m := e.m
	ring := e.dist
	ip, anchor := start, start
	ilimit := end - 8
	emit := func(at, l, d int, dict bool, out int) {
		e.cmds = append(e.cmds, command{insert: at - anchor, copy: l, dist: d, dict: dict, out: out})
		if !dict && d != ring[0] {
			ring = [4]int{d, ring[0], ring[1], ring[2]}
		}
	}
	// best candidate at p: repeat distances first, then the chain
	type cand struct {
		l, d, s int
		out     int
		dict    bool
	}
	useDict := e.q >= 5
	search := func(p int) cand {
		maxD := e.maxDist(p)
		var c cand
		for k, d := range ring {
			if d > maxD || d > p {
				continue
			}
			if l := matchLen(h, p-d, p, end); l >= 4 || (k == 0 && l >= 3) {
				s := scoreLast(l)
				if k > 0 {
					s -= 39 + 2*k // short codes 1..3 cost a little more
				}
				if s > c.s {
					c = cand{l: l, d: d, s: s, out: l}
				}
			}
		}
		if l, d := m.find(h, p, end, maxD); l > 0 {
			if s := score(l, d); s > c.s {
				c = cand{l: l, d: d, s: s, out: l}
			}
		}
		if useDict && c.out < 24 {
			if dm := findDict(h, p, end); dm.out > c.out {
				d := maxD + 1 + dm.wordID
				if s := score(dm.out, d) - 30; s > c.s {
					c = cand{l: dm.l, d: d, s: s, out: dm.out, dict: true}
				}
			}
		}
		return c
	}
	for ip < ilimit {
		c := search(ip)
		if c.out == 0 {
			ip += 1 + (ip-anchor)>>6*boolInt(e.q < 4)
			continue
		}
		if m.lazy {
			for ip+1 < ilimit && c.out < m.nice {
				n := search(ip + 1)
				if n.s < c.s+175 {
					break
				}
				ip++
				c = n
			}
		}
		emit(ip, c.l, c.d, c.dict, c.out)
		m.insertTo(h, ip+c.out)
		ip += c.out
		anchor = ip
	}
	if anchor < end {
		e.cmds = append(e.cmds, command{insert: end - anchor})
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
