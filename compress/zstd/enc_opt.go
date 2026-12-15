package zstd

import "math/bits"

// optMatcher is a price-based optimal parser over binary-tree matches,
// in the manner of libzstd's btopt/btultra strategies. Prices are in
// 1/256 bit units and come from symbol statistics that adapt as the
// parse goes.
type optMatcher struct {
	lazyMatcher // binary tree, used for match collection and insertion

	minML int
	nodes []optNode
	cand  []optMatch

	// statistics
	litFreq                     [256]uint32
	llFreq                      [36]uint32
	mlFreq                      [53]uint32
	ofFreq                      [32]uint32
	litSum, llSum, mlSum, ofSum uint32
	// prices from the statistics, refreshed per series
	litP [256]int32
	llP  [36]int32
	mlP  [53]int32
	ofP  [32]int32

	started bool
	dict    *Dict
}

type optNode struct {
	price  int32
	off    int32 // 0 for a literal step
	mlen   int32
	litlen int32
	rep    [3]uint32
}

type optMatch struct {
	len, off int
}

const optNum = 1 << 12

func newOpt(hlog, clog uint, mls, depth, nice, minML int) *optMatcher {
	m := &optMatcher{minML: minML}
	m.lazyMatcher = *newLazy(hlog, clog, mls, depth, 0, nice, true)
	m.nodes = make([]optNode, optNum+1024+8)
	return m
}

func (m *optMatcher) reset() {
	m.lazyMatcher.reset()
	m.started = false
}

// weight is about 256*log2(x+1)+256, as ZSTD_fracWeight.
func weight(x uint32) int32 {
	s := x + 1
	hb := uint32(bits.Len32(s) - 1)
	return int32(hb*256 + (s<<8)>>hb)
}

func price(freq, sum uint32) int32 { return weight(sum) - weight(freq) }

var baseLLFreq = [36]uint32{4, 2, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1}
var baseOFFreq = [32]uint32{6, 2, 1, 1, 2, 3, 4, 4, 4, 3, 2, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1}

func downscale(f []uint32, shift uint) uint32 {
	var sum uint32
	for i := range f {
		f[i] = 1 + f[i]>>shift
		sum += f[i]
	}
	return sum
}

func sumOf(f []uint32) uint32 {
	var s uint32
	for _, v := range f {
		s += v
	}
	return s
}

// scaleTo halves the counts until their sum is at most 1<<log.
func scaleTo(f []uint32, log uint) uint32 {
	s := sumOf(f)
	shift := uint(0)
	for s>>shift > 1<<log {
		shift++
	}
	if shift == 0 {
		return s
	}
	return downscale(f, shift)
}

// initStats sets up statistics at the start of a block.
func (m *optMatcher) initStats(src []byte) {
	if m.started {
		m.litSum = scaleTo(m.litFreq[:], 12)
		m.llSum = scaleTo(m.llFreq[:], 11)
		m.mlSum = scaleTo(m.mlFreq[:], 11)
		m.ofSum = scaleTo(m.ofFreq[:], 11)
		return
	}
	m.started = true
	if d := m.dict; d != nil && d.entropy {
		for s := range m.litFreq {
			m.litFreq[s] = 1
			if nb := d.huffEnc.nb[s]; nb != 0 {
				m.litFreq[s] = 1 << (d.huffEnc.maxBits - uint(nb) + 1)
			}
		}
		fromNorm := func(f []uint32, norm []int16) {
			for i := range f {
				f[i] = 1
				if i < len(norm) && norm[i] > 0 {
					f[i] = uint32(norm[i]) * 2
				}
			}
		}
		fromNorm(m.llFreq[:], d.llNorm)
		fromNorm(m.mlFreq[:], d.mlNorm)
		fromNorm(m.ofFreq[:], d.ofNorm)
	} else {
		m.litFreq = [256]uint32{}
		for _, c := range src {
			m.litFreq[c]++
		}
		downscale(m.litFreq[:], 8)
		m.llFreq = baseLLFreq
		for i := range m.mlFreq {
			m.mlFreq[i] = 1
		}
		m.ofFreq = baseOFFreq
	}
	m.litSum = sumOf(m.litFreq[:])
	m.llSum = sumOf(m.llFreq[:])
	m.mlSum = sumOf(m.mlFreq[:])
	m.ofSum = sumOf(m.ofFreq[:])
}

func (m *optMatcher) refreshPrices() {
	ws := weight(m.litSum)
	for i, f := range m.litFreq {
		m.litP[i] = ws - weight(f)
	}
	ws = weight(m.llSum)
	for i, f := range m.llFreq {
		m.llP[i] = int32(llBits[i])*256 + ws - weight(f)
	}
	ws = weight(m.mlSum)
	for i, f := range m.mlFreq {
		m.mlP[i] = int32(mlBits[i])*256 + ws - weight(f)
	}
	ws = weight(m.ofSum)
	for i, f := range m.ofFreq {
		// a small per-sequence cost favors fewer sequences
		m.ofP[i] = int32(i)*256 + ws - weight(f) + 51
	}
}

func (m *optMatcher) llPrice(ll int) int32 { return m.llP[llCode(uint32(ll))] }

func (m *optMatcher) litPrice(c byte) int32 { return m.litP[c] }

func (m *optMatcher) offPrice(offBase uint32) int32 { return m.ofP[bits.Len32(offBase)-1] }

func (m *optMatcher) mlPrice(ml int) int32 { return m.mlP[mlCode(uint32(ml-3))] }

func (m *optMatcher) update(lits []byte, ll int, offBase uint32, ml int) {
	for _, c := range lits {
		m.litFreq[c] += 2
	}
	m.litSum += 2 * uint32(len(lits))
	m.llFreq[llCode(uint32(ll))]++
	m.llSum++
	m.mlFreq[mlCode(uint32(ml-3))]++
	m.mlSum++
	m.ofFreq[bits.Len32(offBase)-1]++
	m.ofSum++
}

// offBaseFor codes offset off after a path whose repeat offsets are rep
// and whose current literal run is ll long (same rules as addSeq).
func offBaseFor(rep *[3]uint32, ll int32, off uint32) uint32 {
	if ll > 0 {
		switch off {
		case rep[0]:
			return 1
		case rep[1]:
			return 2
		case rep[2]:
			return 3
		}
	} else {
		switch off {
		case rep[1]:
			return 1
		case rep[2]:
			return 2
		case rep[0] - 1:
			return 3
		}
	}
	return off + 3
}

func repAfter(rep [3]uint32, ll int32, ob uint32) [3]uint32 {
	var b blockState
	b.rep = rep
	b.updateRep(ob, uint32(ll))
	return b.rep
}

// collect gathers matches at ip: repeat offsets first, then the tree's
// matches of increasing length. It inserts ip into the tree.
func (m *optMatcher) collect(h []byte, ip, end, maxDist int, rep *[3]uint32, ll int32) []optMatch {
	m.cand = m.cand[:0]
	best := m.minML - 1
	var reps [3]uint32
	if ll > 0 {
		reps = *rep
	} else {
		reps = [3]uint32{rep[1], rep[2], rep[0] - 1}
	}
	for _, r := range reps {
		ri := int(r)
		if ri <= 0 || ri > ip || ri > maxDist {
			continue
		}
		l := 0
		if ip+m.minML <= end && h[ip-ri] == h[ip] && h[ip+1-ri] == h[ip+1] && h[ip+2-ri] == h[ip+2] {
			l = matchLen(h, ip-ri, ip, end)
		}
		if l > best {
			best = l
			m.cand = append(m.cand, optMatch{l, ri})
		}
	}
	if ip+8 > len(h) {
		return m.cand
	}
	m.insertTo(h, ip, end)
	if m.next != ip {
		return m.cand
	}
	m.next++
	m.btCollect(h, ip, end, maxDist, &best)
	return m.cand
}

// btCollect is btStep that records every match longer than *best.
func (m *optMatcher) btCollect(h []byte, ip, end, maxDist int, best *int) {
	hv := hashAt(h, ip, m.mls, m.hlog)
	curMatch := int(m.head[hv]) - 1
	m.head[hv] = int32(ip + 1)
	mask := 1<<m.clog - 1
	csize := 1 << m.clog
	son := m.chain
	ptr0, ptr1 := 2*(ip&mask)+1, 2*(ip&mask)
	len0, len1 := 0, 0
	lenLimit := min(m.nice, end-ip)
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
			if l > *best && delta <= maxDist {
				*best = l
				ext := l
				if l == lenLimit && ip+l < end {
					ext += matchLen(h, curMatch+l, ip+l, end)
				}
				m.cand = append(m.cand, optMatch{ext, delta})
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
}

func (m *optMatcher) parse(b *blockState, h []byte, start, end, maxDist int) {
	m.initStats(h[start:end])
	ip, anchor := start, start
	ilimit := end - 8
	nodes := m.nodes
	const inf = 1 << 30
	for ip < ilimit {
		m.refreshPrices()
		ll0 := int32(ip - anchor)
		cands := m.collect(h, ip, end, maxDist, &b.rep, ll0)
		if len(cands) == 0 {
			ip++
			continue
		}
		nodes[0] = optNode{price: m.llPrice(int(ll0)), litlen: ll0, rep: b.rep}
		last := 0
		// a very long match is taken as it is, ending the series
		var tail optMatch
		if lc := cands[len(cands)-1]; lc.len >= m.nice {
			tail = lc
		} else {
			last = m.relaxFrom(0, cands, last)
			for cur := 1; cur <= last; cur++ {
				// literal step
				prev := &nodes[cur-1]
				lp := prev.price + m.litPrice(h[ip+cur-1]) + m.llPrice(int(prev.litlen)+1) - m.llPrice(int(prev.litlen))
				if lp < nodes[cur].price {
					nodes[cur] = optNode{price: lp, litlen: prev.litlen + 1, rep: prev.rep}
				}
				if cur == last || ip+cur >= ilimit {
					break
				}
				if cur >= optNum {
					last = cur // horizon reached: end the series here
					break
				}
				n := &nodes[cur]
				cs := m.collect(h, ip+cur, end, maxDist, &n.rep, n.litlen)
				if len(cs) == 0 {
					continue
				}
				if lc := cs[len(cs)-1]; lc.len >= m.nice {
					last = cur
					tail = lc
					break
				}
				last = m.relaxFrom(cur, cs, last)
			}
		}
		// walk back from the end of the series
		type step struct{ pos, off, mlen int }
		var path [64]step
		steps := path[:0]
		if tail.len > 0 {
			steps = append(steps, step{last, tail.off, tail.len})
		}
		p := last
		for p > 0 {
			n := &nodes[p]
			if n.off != 0 {
				steps = append(steps, step{p - int(n.mlen), int(n.off), int(n.mlen)})
				p -= int(n.mlen)
			} else {
				p--
			}
		}
		for i := len(steps) - 1; i >= 0; i-- {
			s := steps[i]
			mp := ip + s.pos
			lits := h[anchor:mp]
			b.addSeq(lits, uint32(s.off), uint32(s.mlen))
			sq := b.seqs[len(b.seqs)-1]
			m.update(lits, len(lits), sq.offBase, s.mlen)
			anchor = mp + s.mlen
		}
		last += tail.len
		ip += last
		if len(steps) == 0 {
			ip = max(ip, anchor+1)
		}
		// repeat-offset matches right after the series
		for ip == anchor && ip < ilimit {
			r1 := int(b.rep[1])
			l := repAt(h, ip, r1, end, maxDist)
			if l == 0 {
				break
			}
			b.addSeq(nil, uint32(r1), uint32(l))
			m.update(nil, 0, b.seqs[len(b.seqs)-1].offBase, l)
			ip += l
			anchor = ip
		}
	}
	b.lits = append(b.lits, h[anchor:end]...)
}

// relaxFrom prices the matches cs found at series position cur and
// returns the new end of the series.
func (m *optMatcher) relaxFrom(cur int, cs []optMatch, last int) int {
	nodes := m.nodes
	n := nodes[cur]
	const inf = 1 << 30
	base := n.price + m.llPrice(0)
	minLen := m.minML
	for _, c := range cs {
		ob := offBaseFor(&n.rep, n.litlen, uint32(c.off))
		end := min(cur+c.len, len(nodes)-1)
		for k := last + 1; k <= end; k++ {
			nodes[k].price = inf
		}
		last = max(last, end)
		var rep [3]uint32
		repDone := false
		bo := base + m.offPrice(ob)
		for l := minLen; l <= c.len && cur+l <= end; l++ {
			pr := bo + m.mlPrice(l)
			t := &nodes[cur+l]
			if pr < t.price {
				if !repDone {
					rep = repAfter(n.rep, n.litlen, ob)
					repDone = true
				}
				*t = optNode{price: pr, off: int32(c.off), mlen: int32(l), rep: rep}
			}
		}
		minLen = c.len + 1
	}
	return last
}
