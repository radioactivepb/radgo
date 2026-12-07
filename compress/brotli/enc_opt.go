package brotli

import (
	"math"
	"math/bits"
)

// Quality 10 and 11 parse each meta-block with a shortest-path search
// over a cost model, as the reference encoder's Zopfli mode does. Matches
// for every position come from a binary tree and are stored, so quality
// 11 can run the search twice, the second time with costs taken from the
// first result.

type btMatcher struct {
	head  []int32
	son   []int32
	hlog  uint
	clog  uint
	depth int
	nice  int
	next  int
}

func newBT(lgwin uint, depth, nice int) *btMatcher {
	m := &btMatcher{hlog: 17, clog: lgwin, depth: depth, nice: nice}
	m.head = make([]int32, 1<<m.hlog)
	m.son = make([]int32, 2<<m.clog)
	return m
}

func (m *btMatcher) reset() {
	clear(m.head)
	clear(m.son)
	m.next = 0
}

func (m *btMatcher) rebase(delta int) {
	rebaseTable(m.head, delta)
	rebaseTable(m.son, delta)
	m.next = max(0, m.next-delta)
	k := 2 * (delta & (1<<m.clog - 1))
	if k != 0 {
		tmp := append([]int32(nil), m.son[:k]...)
		copy(m.son, m.son[k:])
		copy(m.son[len(m.son)-k:], tmp)
	}
}

func (m *btMatcher) hash(h []byte, p int) uint32 {
	v := uint32(h[p]) | uint32(h[p+1])<<8 | uint32(h[p+2])<<16 | uint32(h[p+3])<<24
	return (v * 0x1E35A7BD) >> (32 - m.hlog)
}

type optMatch struct{ l, d int32 }

// step inserts ip and, if out is not nil, appends matches of increasing
// length (at most maxD away) to it.
func (m *btMatcher) step(h []byte, ip, end, maxD int, out *[]optMatch) {
	hv := m.hash(h, ip)
	cur := int(m.head[hv]) - 1
	m.head[hv] = int32(ip + 1)
	mask := 1<<m.clog - 1
	csize := 1 << m.clog
	son := m.son
	ptr0, ptr1 := 2*(ip&mask)+1, 2*(ip&mask)
	len0, len1 := 0, 0
	lenLimit := min(m.nice, end-ip)
	best := 3
	for cut := m.depth; ; cut-- {
		if cur < 0 || cur >= ip || cut == 0 || ip-cur >= csize {
			son[ptr0], son[ptr1] = 0, 0
			break
		}
		d := ip - cur
		pair := 2 * (cur & mask)
		l := min(len0, len1)
		if l < lenLimit && h[cur+l] == h[ip+l] {
			l++
			l += matchLen(h, cur+l, ip+l, ip+lenLimit)
			if out != nil && l > best && d <= maxD {
				best = l
				ext := l
				if l == lenLimit && ip+l < end {
					ext += matchLen(h, cur+l, ip+l, end)
				}
				*out = append(*out, optMatch{int32(ext), int32(d)})
			}
		}
		if l >= lenLimit {
			son[ptr1] = son[pair]
			son[ptr0] = son[pair+1]
			break
		}
		if h[cur+l] < h[ip+l] {
			son[ptr1] = int32(cur + 1)
			ptr1 = pair + 1
			cur = int(son[ptr1]) - 1
			len1 = l
		} else {
			son[ptr0] = int32(cur + 1)
			ptr0 = pair
			cur = int(son[ptr0]) - 1
			len0 = l
		}
	}
}

type costModel struct {
	cmd  [704]float32
	dist [64]float32
	lit  []float32 // per position of the block
}

func log2f(x float64) float32 { return float32(math.Log2(x)) }

// literalCosts estimates each literal's cost from per-context histograms
// of the whole block.
func (e *encoder) literalCosts(cm *costModel, start, end int) {
	h := e.hist
	mode := modeUTF8
	if !mostlyUTF8(h[start:end]) {
		mode = modeSigned
	}
	var hist [64][256]uint32
	var tot [64]uint32
	for p := start; p < end; p++ {
		c := litContext(h, p, mode)
		hist[c][h[p]]++
		tot[c]++
	}
	n := end - start
	if cap(cm.lit) < n {
		cm.lit = make([]float32, n)
	}
	cm.lit = cm.lit[:n]
	for p := start; p < end; p++ {
		c := litContext(h, p, mode)
		// a little smoothing keeps rare symbols from looking free
		cm.lit[p-start] = log2f(float64(tot[c])+8) - log2f(float64(hist[c][h[p]])+0.5)
	}
}

func (cm *costModel) initHeuristic() {
	for i := range cm.cmd {
		cm.cmd[i] = log2f(float64(11 + i))
	}
	for i := range cm.dist {
		cm.dist[i] = log2f(float64(20 + i))
	}
}

func (cm *costModel) fromCommands(cmds []command, ring [4]int) {
	var cc [704]uint32
	var dc [64]uint32
	var ct, dt uint32
	for _, c := range cmds {
		ic := insCode(c.insert)
		cpLen := c.copy
		if cpLen == 0 {
			cpLen = 2
		}
		cp := copyCode(cpLen)
		implicit := false
		if c.copy > 0 {
			code, _, _ := distSymbol(c.dist, &ring, !c.dict)
			if code == 0 {
				implicit = true
			} else {
				dc[code]++
				dt++
			}
			cmd := cmdCode(ic, cp, implicit)
			if cmd >= 128 && code == 0 {
				dc[0]++
				dt++
			}
			cc[cmd]++
			ct++
			if !c.dict && code != 0 {
				ring = [4]int{c.dist, ring[0], ring[1], ring[2]}
			}
		}
	}
	for i := range cm.cmd {
		cm.cmd[i] = log2f(float64(ct)+11) - log2f(float64(cc[i])+0.3)
	}
	for i := range cm.dist {
		cm.dist[i] = log2f(float64(dt)+20) - log2f(float64(dc[i])+0.3)
	}
}

type zNode struct {
	cost   float32
	litlen int32
	copyL  int32 // 0: literal step
	out    int32 // bytes the copy produces
	dist   int32
	dict   bool
	ring   [4]int32
}

// parseOpt fills e.cmds for hist[start:end] by shortest path.
func (e *encoder) parseOpt(start, end int) {
	h := e.hist
	bt := e.bt
	n := end - start
	// collect matches for every position
	e.mOff = e.mOff[:0]
	e.mAll = e.mAll[:0]
	ilimit := end - 8
	for p := start; p < end; p++ {
		e.mOff = append(e.mOff, int32(len(e.mAll)))
		if p >= ilimit || p+4 > len(h) {
			continue
		}
		bt.insertTo(h, p, end)
		bt.step(h, p, end, e.maxDist(p), &e.mAll)
		bt.next = p + 1
		if k := len(e.mAll); k > int(e.mOff[len(e.mOff)-1]) {
			if l := int(e.mAll[k-1].l); l >= bt.nice {
				// inside a long match only its continuation matters
				for q := p + 1; q < min(p+l, end); q++ {
					e.mOff = append(e.mOff, int32(len(e.mAll)))
				}
				bt.insertTo(h, min(p+l, ilimit), end)
				p += l - 1
			}
		}
	}
	e.mOff = append(e.mOff, int32(len(e.mAll)))

	var cm costModel
	e.literalCosts(&cm, start, end)
	cm.initHeuristic()
	passes := 1
	if e.q >= 11 {
		passes = 2
	}
	for pass := 0; pass < passes; pass++ {
		if pass > 0 {
			cm.fromCommands(e.cmds, e.dist)
		}
		e.cmds = e.cmds[:0]
		e.zopfli(&cm, start, end, n)
	}
}

func (bt *btMatcher) insertTo(h []byte, upto, end int) {
	upto = min(upto, len(h)-8)
	for ; bt.next < upto; bt.next++ {
		bt.step(h, bt.next, min(end, len(h)), 0, nil)
	}
}

func (e *encoder) zopfli(cm *costModel, start, end, n int) {
	h := e.hist
	if cap(e.nodes) < n+1 {
		e.nodes = make([]zNode, n+1)
	}
	nodes := e.nodes[:n+1]
	inf := float32(math.Inf(1))
	for i := range nodes {
		nodes[i].cost = inf
	}
	r := e.dist
	nodes[0] = zNode{ring: [4]int32{int32(r[0]), int32(r[1]), int32(r[2]), int32(r[3])}}
	insExtraCost := func(l int) float32 { return float32(insLenExtra[insCode(l)]) }
	skipTo := 0 // positions inside a long match are not expanded
	for i := 0; i < n; i++ {
		nd := nodes[i]
		if nd.cost == inf || i < skipTo {
			continue
		}
		// literal step
		lc := nd.cost + cm.lit[i] + insExtraCost(int(nd.litlen)+1) - insExtraCost(int(nd.litlen))
		if lc < nodes[i+1].cost {
			nodes[i+1] = zNode{cost: lc, litlen: nd.litlen + 1, ring: nd.ring}
		}
		p := start + i
		if p+4 > end {
			continue
		}
		maxD := e.maxDist(p)
		ic := insCode(int(nd.litlen))
		base := nd.cost
		ring := [4]int{int(nd.ring[0]), int(nd.ring[1]), int(nd.ring[2]), int(nd.ring[3])}
		relax := func(l, d int, short int) {
			cp := copyCode(l)
			c := base + float32(copyLenExtra[cp])
			if short == 0 {
				implicit := cmdCode(ic, cp, true)
				if implicit < 128 {
					c += cm.cmd[implicit]
				} else {
					c += cm.cmd[implicit] + cm.dist[0]
				}
			} else if short > 0 {
				c += cm.cmd[cmdCode(ic, cp, false)] + cm.dist[short]
			} else {
				code, _, nb := distSymbol(d, &ring, false)
				c += cm.cmd[cmdCode(ic, cp, false)] + cm.dist[code] + float32(nb)
			}
			t := &nodes[i+l]
			if c < t.cost {
				nr := nd.ring
				if short != 0 {
					nr = [4]int32{int32(d), nd.ring[0], nd.ring[1], nd.ring[2]}
				}
				*t = zNode{cost: c, copyL: int32(l), out: int32(l), dist: int32(d), ring: nr}
			}
		}
		// static dictionary word
		if dm := findDict(h, p, end); dm.out > 0 {
			d := maxD + 1 + dm.wordID
			cp := copyCode(dm.l)
			code, _, nb := distSymbol(d, &ring, false)
			c := base + float32(copyLenExtra[cp]) + cm.cmd[cmdCode(ic, cp, false)] + cm.dist[code] + float32(nb)
			if t := &nodes[i+dm.out]; c < t.cost {
				*t = zNode{cost: c, copyL: int32(dm.l), out: int32(dm.out), dist: int32(d), dict: true, ring: nd.ring}
			}
		}
		// distances from the cache (short codes 0..3)
		bestRep := 0
		for k, d := range ring {
			if d > maxD || d > p {
				continue
			}
			l := matchLen(h, p-d, p, min(end, p+e.bt.nice))
			if l < 2 || (k > 0 && l < 3) {
				continue
			}
			if l >= e.bt.nice {
				l += matchLen(h, p-d+l, p+l, end)
				relax(l, d, k)
				skipTo = max(skipTo, i+l)
			} else {
				for ll := 2; ll <= l; ll++ {
					relax(ll, d, k)
				}
			}
			bestRep = max(bestRep, l)
		}
		// stored matches
		ms := e.mAll[e.mOff[i]:e.mOff[i+1]]
		prev := 3
		for _, m := range ms {
			l, d := int(m.l), int(m.d)
			if l >= e.bt.nice {
				relax(l, d, -1)
				skipTo = max(skipTo, i+l)
				break
			}
			for ll := prev + 1; ll <= l; ll++ {
				relax(ll, d, -1)
			}
			prev = l
		}
	}
	// walk back
	type step struct {
		at, l, out, d int
		dict          bool
	}
	var steps []step
	for i := n; i > 0; {
		nd := &nodes[i]
		if nd.copyL > 0 {
			steps = append(steps, step{i - int(nd.out), int(nd.copyL), int(nd.out), int(nd.dist), nd.dict})
			i -= int(nd.out)
		} else {
			i--
		}
	}
	anchor := 0
	for k := len(steps) - 1; k >= 0; k-- {
		s := steps[k]
		e.cmds = append(e.cmds, command{insert: s.at - anchor, copy: s.l, dist: s.d, out: s.out, dict: s.dict})
		anchor = s.at + s.out
	}
	if anchor < n {
		e.cmds = append(e.cmds, command{insert: n - anchor})
	}
	_ = bits.Len
}
