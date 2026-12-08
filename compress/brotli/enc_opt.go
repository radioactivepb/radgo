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
func (m *btMatcher) step(h []byte, ip, end, maxD, best int, out *[]optMatch) {
	hv := m.hash(h, ip)
	cur := int(m.head[hv]) - 1
	m.head[hv] = int32(ip + 1)
	mask := 1<<m.clog - 1
	csize := 1 << m.clog
	son := m.son
	ptr0, ptr1 := 2*(ip&mask)+1, 2*(ip&mask)
	len0, len1 := 0, 0
	lenLimit := min(m.nice, end-ip)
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

	// per insert code and copy code: command cost plus copy extra bits,
	// with an explicit distance (exp) or the implicit last distance (imp,
	// including the cost of distance code 0 where it must be coded)
	exp, imp [24][24]float32
}

func (cm *costModel) buildRows() {
	for ic := 0; ic < 24; ic++ {
		for cp := 0; cp < 24; cp++ {
			x := float32(copyLenExtra[cp])
			cm.exp[ic][cp] = cm.cmd[cmdCode(ic, cp, false)] + x
			if c := cmdCode(ic, cp, true); c < 128 {
				cm.imp[ic][cp] = cm.cmd[c] + x
			} else {
				cm.imp[ic][cp] = cm.cmd[c] + cm.dist[0] + x
			}
		}
	}
}

var copyCodeTab = func() (t [2118]uint8) {
	for l := 2; l < len(t); l++ {
		t[l] = uint8(copyCode(l))
	}
	return
}()

func copyCodeOf(l int) int {
	if l < len(copyCodeTab) {
		return int(copyCodeTab[l])
	}
	return 23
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

// literalCostsFromCmds re-estimates literal costs from the literals the
// previous parse left, per context.
func (e *encoder) literalCostsFromCmds(cm *costModel, start, end int) {
	h := e.hist
	mode := modeUTF8
	if !mostlyUTF8(h[start:end]) {
		mode = modeSigned
	}
	var hist [64][256]uint32
	var tot [64]uint32
	var all [256]uint32
	var allTot uint32
	p := start
	for _, c := range e.cmds {
		for k := 0; k < c.insert; k++ {
			ctx := litContext(h, p, mode)
			hist[ctx][h[p]]++
			tot[ctx]++
			all[h[p]]++
			allTot++
			p++
		}
		p += c.out
	}
	for p := start; p < end; p++ {
		ctx := litContext(h, p, mode)
		b := h[p]
		// blend the context's statistics with the global ones
		const w = 4
		num := float64(hist[ctx][b]) + w*(float64(all[b])+0.5)/(float64(allTot)+128)
		den := float64(tot[ctx]) + w
		cm.lit[p-start] = max(1, log2f(den)-log2f(num))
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
	shortBack := 16
	if e.q >= 11 {
		shortBack = 64
	}
	for p := start; p < end; p++ {
		e.mOff = append(e.mOff, int32(len(e.mAll)))
		if p >= ilimit || p+4 > len(h) {
			continue
		}
		bt.insertTo(h, p, end)
		// short matches close by, which the 4-byte hash cannot find
		maxD := e.maxDist(p)
		best := 1
		lim := min(end, p+bt.nice)
		for q := p - 1; q >= max(0, p-shortBack) && best <= 2 && p-q <= maxD; q-- {
			if h[q] != h[p] || h[q+1] != h[p+1] {
				continue
			}
			if l := 2 + matchLen(h, q+2, p+2, lim); l > best {
				best = l
				e.mAll = append(e.mAll, optMatch{int32(l), int32(p - q)})
			}
		}
		bt.step(h, p, end, maxD, best, &e.mAll)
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
	passes := 2
	if e.q >= 11 {
		passes = 3
	}
	for pass := 0; pass < passes; pass++ {
		if pass > 0 {
			cm.fromCommands(e.cmds, e.dist)
			e.literalCostsFromCmds(&cm, start, end)
		}
		e.cmds = e.cmds[:0]
		e.zopfli(&cm, start, end, n, pass)
	}
}

func (bt *btMatcher) insertTo(h []byte, upto, end int) {
	upto = min(upto, len(h)-8)
	for ; bt.next < upto; bt.next++ {
		bt.step(h, bt.next, min(end, len(h)), 0, 0, nil)
	}
}

func (e *encoder) zopfli(cm *costModel, start, end, n, pass int) {
	h := e.hist
	if pass == 0 {
		if cap(e.dmCache) < n {
			e.dmCache = make([]dictMatch, n)
		}
		e.dmCache = e.dmCache[:n]
		clear(e.dmCache)
	}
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
	nice := e.bt.nice
	cm.buildRows()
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
		exp, imp := &cm.exp[ic], &cm.imp[ic]
		// relax tries copies of lengths lo..hi at distance d; dc is the
		// distance cost (ignored for short code 0) and push says whether
		// the distance enters the ring.
		relax := func(lo, hi, d int, dc float32, short int) {
			row := exp
			if short == 0 {
				row, dc = imp, 0
			}
			nr := nd.ring
			if short != 0 {
				nr = [4]int32{int32(d), nd.ring[0], nd.ring[1], nd.ring[2]}
			}
			for l := lo; l <= hi; l++ {
				c := base + row[copyCodeOf(l)] + dc
				if t := &nodes[i+l]; c < t.cost {
					*t = zNode{cost: c, copyL: int32(l), out: int32(l), dist: int32(d), ring: nr}
				}
			}
		}
		// static dictionary word
		if pass == 0 {
			e.dmCache[i] = findDict(h, p, end)
		}
		if dm := e.dmCache[i]; dm.out > 0 {
			d := maxD + 1 + dm.wordID
			code, _, nb := distSymbol(d, &ring, false)
			c := base + exp[copyCodeOf(dm.l)] + cm.dist[code] + float32(nb)
			if t := &nodes[i+dm.out]; c < t.cost {
				*t = zNode{cost: c, copyL: int32(dm.l), out: int32(dm.out), dist: int32(d), dict: true, ring: nd.ring}
			}
		}
		// distances from the cache (the 16 short codes)
		r64 := [4]int64{int64(ring[0]), int64(ring[1]), int64(ring[2]), int64(ring[3])}
		for k := 0; k < 16; k++ {
			d := int(shortDistance(r64, k))
			if d <= 0 || d > maxD || d > p {
				continue
			}
			l := matchLen(h, p-d, p, min(end, p+nice))
			if l < 2 {
				continue
			}
			if l >= nice {
				l += matchLen(h, p-d+l, p+l, end)
				relax(l, l, d, cm.dist[k], k)
				skipTo = max(skipTo, i+l)
			} else {
				relax(2, l, d, cm.dist[k], k)
			}
		}
		// stored matches
		ms := e.mAll[e.mOff[i]:e.mOff[i+1]]
		prev := 1
		for _, m := range ms {
			l, d := int(m.l), int(m.d)
			code, _, nb := distSymbol(d, &ring, false)
			dc := cm.dist[code] + float32(nb)
			if l >= nice {
				relax(l, l, d, dc, -1)
				skipTo = max(skipTo, i+l)
				break
			}
			relax(prev+1, l, d, dc, -1)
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
