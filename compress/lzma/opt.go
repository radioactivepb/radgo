package lzma

import "math"

// Optimal parsing (levels 5 to 9), after the LZMA SDK's GetOptimum: for a
// stretch of input, find the cheapest sequence of literals, short reps,
// rep matches and matches under the current probabilities, then encode
// it. Prices are in 1/16 bit.

const (
	priceShift = 4
	optNum     = 1 << 11
	infPrice   = 1 << 30
)

var probPrice [probInit * 2 >> 4]uint32

func init() {
	for i := range probPrice {
		p := (float64(i<<4) + 8) / float64(probInit*2)
		probPrice[i] = uint32(math.Round(-math.Log2(p) * (1 << priceShift)))
	}
}

func price0(p uint16) uint32 { return probPrice[p>>4] }
func price1(p uint16) uint32 { return probPrice[(probInit*2-p)>>4] }
func priceBit(p uint16, b uint32) uint32 {
	if b == 0 {
		return price0(p)
	}
	return price1(p)
}

func treePrice(probs []uint16, n uint, sym uint32) uint32 {
	var pr uint32
	m := uint32(1)
	for i := n; i > 0; i-- {
		b := sym >> (i - 1) & 1
		pr += priceBit(probs[m], b)
		m = m<<1 | b
	}
	return pr
}

func reverseTreePrice(probs []uint16, n uint, sym uint32) uint32 {
	var pr uint32
	m := uint32(1)
	for i := uint(0); i < n; i++ {
		b := sym & 1
		sym >>= 1
		pr += priceBit(probs[m], b)
		m = m<<1 | b
	}
	return pr
}

type opKind uint8

const (
	opLit opKind = iota
	opShortRep
	opRep
	opMatch
)

// op is a planned symbol; dist is 0-based.
type op struct {
	kind opKind
	dist uint32
	len  int32
}

type lzNode struct {
	price uint32
	state uint32
	reps  [4]uint32
	prev  int32
	kind  opKind
	dist  uint32
	len   int32
}

type optState struct {
	nodes   []lzNode
	plan    []op
	planPos int

	lenPrices    [posStatesMax][matchMaxLen + 1]uint32
	repLenPrices [posStatesMax][matchMaxLen + 1]uint32
	slotPrices   [numLenToPosStates][64]uint32
	distPrices   [numLenToPosStates][numFullDistances]uint32
	alignPrices  [1 << numAlignBits]uint32
	sinceRefresh int
	pairs        []int
}

func lenPrice(l *lenCoder, length, ps uint32) uint32 {
	switch {
	case length < 8:
		return price0(l.choice) + treePrice(l.low[ps][:], 3, length)
	case length < 16:
		return price1(l.choice) + price0(l.choice2) + treePrice(l.mid[ps][:], 3, length-8)
	default:
		return price1(l.choice) + price1(l.choice2) + treePrice(l.high[:], 8, length-16)
	}
}

func (e *encoder) refreshPrices() {
	o := e.opt
	nps := uint32(1) << e.props.PB
	for ps := uint32(0); ps < nps; ps++ {
		for l := matchMinLen; l <= matchMaxLen; l++ {
			o.lenPrices[ps][l] = lenPrice(&e.p.lenCoder, uint32(l-matchMinLen), ps)
			o.repLenPrices[ps][l] = lenPrice(&e.p.repLen, uint32(l-matchMinLen), ps)
		}
	}
	for ls := 0; ls < numLenToPosStates; ls++ {
		for slot := uint32(0); slot < 64; slot++ {
			pr := treePrice(e.p.posSlot[ls][:], 6, slot)
			if slot >= endPosModelIndex {
				pr += (slot>>1 - 1 - numAlignBits) << priceShift
			}
			o.slotPrices[ls][slot] = pr
		}
		for d := uint32(0); d < numFullDistances; d++ {
			slot := posSlot(d)
			pr := o.slotPrices[ls][slot]
			if slot >= startPosModelIndex {
				nd := uint(slot>>1) - 1
				base := (2 | slot&1) << nd
				pr += reverseTreePrice(e.p.posSpecial[base-slot:], nd, d-base)
			}
			o.distPrices[ls][d] = pr
		}
	}
	for i := range o.alignPrices {
		o.alignPrices[i] = reverseTreePrice(e.p.align[:], numAlignBits, uint32(i))
	}
	o.sinceRefresh = 0
}

func (e *encoder) distPrice(dist uint32, length int) uint32 {
	ls := min(uint32(length-matchMinLen), numLenToPosStates-1)
	o := e.opt
	if dist < numFullDistances {
		return o.distPrices[ls][dist]
	}
	return o.slotPrices[ls][posSlot(dist)] + o.alignPrices[dist&(1<<numAlignBits-1)]
}

func (e *encoder) litPrice(i int, state uint32, rep0 uint32) uint32 {
	pos := uint32(i - e.start)
	prev := uint32(0)
	if i > e.start {
		prev = uint32(e.buf[i-1])
	}
	lc := uint(e.props.LC)
	base := 0x300 * (((pos & (1<<e.props.LP - 1)) << lc) + prev>>(8-lc))
	probs := e.p.literal[base : base+0x300]
	sym := uint32(e.buf[i]) | 0x100
	var pr uint32
	if state >= 7 && i-int(rep0)-1 >= e.start {
		mb := uint32(e.buf[i-int(rep0)-1])
		offs := uint32(0x100)
		for sym < 0x10000 {
			mb <<= 1
			mbit := mb & offs
			b := sym >> 7 & 1
			pr += priceBit(probs[offs+mbit+sym>>8], b)
			sym <<= 1
			offs &= ^(mb ^ sym)
		}
		return pr
	}
	for sym < 0x10000 {
		pr += priceBit(probs[sym>>8], sym>>7&1)
		sym <<= 1
	}
	return pr
}

func (e *encoder) repPrice(idx int, state, ps uint32) uint32 {
	p := &e.p
	pr := price1(p.isMatch[state][ps]) + price1(p.isRep[state])
	switch idx {
	case 0:
		pr += price0(p.isRepG0[state]) + price1(p.isRep0Long[state][ps])
	case 1:
		pr += price1(p.isRepG0[state]) + price0(p.isRepG1[state])
	default:
		pr += price1(p.isRepG0[state]) + price1(p.isRepG1[state]) + priceBit(p.isRepG2[state], uint32(idx-2))
	}
	return pr
}

func stateLit(s uint32) uint32 {
	switch {
	case s < 4:
		return 0
	case s < 10:
		return s - 3
	default:
		return s - 6
	}
}

func stateMatch(s uint32) uint32 {
	if s < 7 {
		return 7
	}
	return 10
}

func stateRep(s uint32) uint32 {
	if s < 7 {
		return 8
	}
	return 11
}

func stateShortRep(s uint32) uint32 {
	if s < 7 {
		return 9
	}
	return 11
}

// optStep encodes the next planned symbol, planning a new stretch first
// if needed.
func (e *encoder) optStep() {
	o := e.opt
	if o.planPos >= len(o.plan) {
		e.planOptimal()
	}
	p := o.plan[o.planPos]
	o.planPos++
	i := e.pos
	switch p.kind {
	case opLit:
		e.literal(i)
		e.pos++
		e.insert(e.pos)
	case opShortRep:
		if e.reps[0] == p.dist && i > e.start {
			e.shortRep(i)
		} else {
			e.literal(i)
		}
		e.pos++
		e.insert(e.pos)
	case opRep, opMatch:
		for k := 0; k < 4; k++ {
			if e.reps[k] == p.dist {
				e.rep(i, k, int(p.len))
				e.skip(i, int(p.len))
				o.sinceRefresh++
				return
			}
		}
		e.match(i, p.dist, int(p.len))
		e.skip(i, int(p.len))
		o.sinceRefresh++
	}
}

// matchesAt collects (length, 1-based distance) pairs at i, inserting i.
func (e *encoder) matchesAt(i int) []int {
	if e.end-i < 4 {
		e.insert(i + 1)
		return nil
	}
	e.insert(i)
	if e.inserted != i {
		return nil
	}
	e.btStep(i, true)
	e.inserted = i + 1
	p := e.pairs
	if n := len(p); n > 0 && p[n-2] == e.nice {
		// the tree stops at nice; extend the longest
		avail := min(e.end-i, matchMaxLen)
		d := p[n-1]
		p[n-2] += e.matchLen(i-d+e.nice, i+e.nice, avail-e.nice)
	}
	return p
}

func (e *encoder) planOptimal() {
	o := e.opt
	o.plan = o.plan[:0]
	o.planPos = 0
	if o.sinceRefresh >= 64 || o.sinceRefresh < 0 {
		e.refreshPrices()
	}
	i0 := e.pos
	if i0 == e.start || e.end-i0 < 2 {
		if e.end-i0 >= 4 {
			e.matchesAt(i0)
			e.inserted = max(e.inserted, i0+1)
		}
		o.plan = append(o.plan, op{kind: opLit})
		return
	}
	if o.nodes == nil {
		o.nodes = make([]lzNode, optNum+matchMaxLen+2)
	}
	nodes := o.nodes
	nodes[0] = lzNode{state: e.state, reps: e.reps}
	last := 0
	for cur := 0; ; cur++ {
		if cur > 0 && cur >= last {
			break
		}
		i := i0 + cur
		n := nodes[cur]
		if cur > 0 && n.price >= infPrice {
			continue
		}
		avail := min(e.end-i, matchMaxLen)
		if avail < 2 {
			break
		}
		if cur >= optNum {
			e.backtrack(cur)
			return
		}
		pairs := e.matchesAt(i)
		ps := uint32(i-e.start) & (1<<e.props.PB - 1)
		maxD := e.maxDist(i)
		// repeat matches
		var repLens [4]int
		bestRep := 0
		for k := 0; k < 4; k++ {
			d := int(n.reps[k]) + 1
			if d > maxD || e.buf[i] != e.buf[i-d] || e.buf[i+1] != e.buf[i+1-d] {
				continue
			}
			repLens[k] = e.matchLen(i-d, i, avail)
			if repLens[k] > repLens[bestRep] {
				bestRep = k
			}
		}
		mainLen := 0
		if len(pairs) > 0 {
			mainLen = pairs[len(pairs)-2]
		}
		// a long match ends the stretch
		if repLens[bestRep] >= e.nice || mainLen >= e.nice {
			var tail op
			if repLens[bestRep] >= mainLen {
				tail = op{kind: opRep, dist: n.reps[bestRep], len: int32(repLens[bestRep])}
			} else {
				tail = op{kind: opMatch, dist: uint32(pairs[len(pairs)-1] - 1), len: int32(mainLen)}
			}
			e.backtrack(cur)
			o.plan = append(o.plan, tail)
			return
		}
		extend := func(to int) {
			for last < to {
				last++
				nodes[last].price = infPrice
			}
		}
		// literal and short rep
		extend(cur + 1)
		lp := n.price + price0(e.p.isMatch[n.state][ps]) + e.litPrice(i, n.state, n.reps[0])
		if lp < nodes[cur+1].price {
			nodes[cur+1] = lzNode{price: lp, state: stateLit(n.state), reps: n.reps, prev: int32(cur), kind: opLit}
		}
		if d := int(n.reps[0]) + 1; d <= maxD && e.buf[i] == e.buf[i-d] {
			p := &e.p
			sp := n.price + price1(p.isMatch[n.state][ps]) + price1(p.isRep[n.state]) + price0(p.isRepG0[n.state]) + price0(p.isRep0Long[n.state][ps])
			if sp < nodes[cur+1].price {
				nodes[cur+1] = lzNode{price: sp, state: stateShortRep(n.state), reps: n.reps, prev: int32(cur), kind: opShortRep, dist: n.reps[0]}
			}
		}
		for k := 0; k < 4; k++ {
			rl := repLens[k]
			if rl < 2 {
				continue
			}
			extend(cur + rl)
			base := n.price + e.repPrice(k, n.state, ps)
			reps := n.reps
			if k > 0 {
				d := reps[k]
				copy(reps[1:k+1], reps[:k])
				reps[0] = d
			}
			for l := 2; l <= rl; l++ {
				pr := base + o.repLenPrices[ps][l]
				if pr < nodes[cur+l].price {
					nodes[cur+l] = lzNode{price: pr, state: stateRep(n.state), reps: reps, prev: int32(cur), kind: opRep, dist: n.reps[k], len: int32(l)}
				}
			}
		}
		if len(pairs) > 0 {
			extend(cur + mainLen)
			base := n.price + price1(e.p.isMatch[n.state][ps]) + price0(e.p.isRep[n.state])
			l := 2
			for j := 0; j < len(pairs); j += 2 {
				pl, d := pairs[j], uint32(pairs[j+1]-1)
				reps := [4]uint32{d, n.reps[0], n.reps[1], n.reps[2]}
				for ; l <= pl; l++ {
					if l == 2 && d >= 128 {
						continue // a 2-byte match that far away never pays
					}
					pr := base + o.lenPrices[ps][l] + e.distPrice(d, l)
					if pr < nodes[cur+l].price {
						nodes[cur+l] = lzNode{price: pr, state: stateMatch(n.state), reps: reps, prev: int32(cur), kind: opMatch, dist: d, len: int32(l)}
					}
				}
			}
		}
	}
	e.backtrack(last)
	if len(o.plan) == 0 {
		o.plan = append(o.plan, op{kind: opLit})
	}
}

// backtrack appends the path ending at node end to the plan.
func (e *encoder) backtrack(end int) {
	o := e.opt
	nodes := o.nodes
	start := len(o.plan)
	for c := end; c > 0; c = int(nodes[c].prev) {
		n := &nodes[c]
		o.plan = append(o.plan, op{kind: n.kind, dist: n.dist, len: n.len})
	}
	for a, b := start, len(o.plan)-1; a < b; a, b = a+1, b-1 {
		o.plan[a], o.plan[b] = o.plan[b], o.plan[a]
	}
}
