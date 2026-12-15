package lzma

import (
	"math/bits"
)

const (
	matchMaxLen = 273
	lookahead   = matchMaxLen + 1
)

type rangeEncoder struct {
	low       uint64
	rng       uint32
	cache     byte
	cacheSize int64
	out       []byte
}

func (rc *rangeEncoder) reset() {
	rc.low, rc.rng, rc.cache, rc.cacheSize = 0, 0xFFFFFFFF, 0, 1
	rc.out = rc.out[:0]
}

func (rc *rangeEncoder) shiftLow() {
	if uint32(rc.low) < 0xFF000000 || rc.low>>32 != 0 {
		carry := byte(rc.low >> 32)
		temp := rc.cache
		for {
			rc.out = append(rc.out, temp+carry)
			temp = 0xFF
			rc.cacheSize--
			if rc.cacheSize == 0 {
				break
			}
		}
		rc.cache = byte(rc.low >> 24)
	}
	rc.cacheSize++
	rc.low = uint64(uint32(rc.low) << 8)
}

func (rc *rangeEncoder) bit(p *uint16, b uint32) {
	bound := (rc.rng >> 11) * uint32(*p)
	if b == 0 {
		rc.rng = bound
		*p += (1<<11 - *p) >> 5
	} else {
		rc.low += uint64(bound)
		rc.rng -= bound
		*p -= *p >> 5
	}
	for rc.rng < topValue {
		rc.rng <<= 8
		rc.shiftLow()
	}
}

func (rc *rangeEncoder) direct(v uint32, n uint) {
	for n > 0 {
		n--
		rc.rng >>= 1
		rc.low += uint64(rc.rng & (0 - (v >> n & 1)))
		for rc.rng < topValue {
			rc.rng <<= 8
			rc.shiftLow()
		}
	}
}

func (rc *rangeEncoder) tree(probs []uint16, n uint, sym uint32) {
	m := uint32(1)
	for i := n; i > 0; i-- {
		b := sym >> (i - 1) & 1
		rc.bit(&probs[m], b)
		m = m<<1 | b
	}
}

func (rc *rangeEncoder) reverseTree(probs []uint16, n uint, sym uint32) {
	m := uint32(1)
	for i := uint(0); i < n; i++ {
		b := sym & 1
		sym >>= 1
		rc.bit(&probs[m], b)
		m = m<<1 | b
	}
}

func (rc *rangeEncoder) flush() {
	for i := 0; i < 5; i++ {
		rc.shiftLow()
	}
}

// pending returns how many bytes the encoder's output will have after a
// flush, at most.
func (rc *rangeEncoder) pending() int { return len(rc.out) + int(rc.cacheSize) + 5 }

func (l *lenCoder) encode(rc *rangeEncoder, length, posState uint32) {
	switch {
	case length < 8:
		rc.bit(&l.choice, 0)
		rc.tree(l.low[posState][:], 3, length)
	case length < 16:
		rc.bit(&l.choice, 1)
		rc.bit(&l.choice2, 0)
		rc.tree(l.mid[posState][:], 3, length-8)
	default:
		rc.bit(&l.choice, 1)
		rc.bit(&l.choice2, 1)
		rc.tree(l.high[:], 8, length-16)
	}
}

func posSlot(dist uint32) uint32 {
	if dist < 4 {
		return dist
	}
	n := uint32(bits.Len32(dist))
	return (n-1)*2 + (dist >> (n - 2) & 1)
}

// levelParams maps a level to dictionary size, chain depth and nice length.
type levelParams struct {
	dict  uint32
	depth int
	nice  int
	bt    bool // binary-tree match finder (else hash chains)
	opt   bool // optimal parsing
}

var levels = [10]levelParams{
	{},
	{1 << 20, 16, 32, false, false},
	{2 << 20, 12, 32, true, false},
	{4 << 20, 16, 32, true, false},
	{4 << 20, 16, 32, true, true},
	{8 << 20, 32, 48, true, true},
	{8 << 20, 48, 64, true, true},
	{16 << 20, 64, 96, true, true},
	{32 << 20, 96, 128, true, true},
	{64 << 20, 128, 273, true, true},
}

// encoder is the LZMA symbol encoder with its match finder. The input
// window is buf[0:end]; buf[0] is absolute position base.
type encoder struct {
	rc    rangeEncoder
	p     probs
	props Props
	state uint32
	reps  [4]uint32

	buf      []byte
	base     uint32 // absolute position of buf[0] (mod 2^32)
	pos      int    // next position to encode
	end      int
	start    int // first position of history since the last dictionary reset
	dictSize int
	depth    int
	nice     int

	head4     []uint32 // absolute position + 1 of the latest 4-byte hash
	head3     []uint32
	chain     []uint32 // hash chains: previous position + 1, indexed by absolute position
	chainMask uint32
	inserted  int // positions below this have been inserted

	bt    bool
	son   []uint32 // binary trees: two children per position, cyclic
	cyc   int      // number of positions in son
	cyPos int      // cyclic index of position inserted
	pairs []int    // matches found by the tree search: length, distance, ...

	nextPos         int // cached match search result for nextPos
	nextLen, nextDi int

	opt *optState // optimal parsing (levels 5 and up)
}

const (
	hash3Bits = 16
)

func (e *encoder) init(p Props, lp levelParams, hash4Bits uint) {
	e.props = p
	e.dictSize = int(p.DictSize)
	e.depth, e.nice, e.bt = lp.depth, lp.nice, lp.bt
	e.opt = nil
	if lp.opt {
		e.opt = &optState{sinceRefresh: -1}
	}
	e.head4 = make([]uint32, 1<<hash4Bits)
	e.head3 = make([]uint32, 1<<hash3Bits)
	if e.bt {
		e.cyc = e.dictSize
		e.son = make([]uint32, 2*e.cyc)
	} else {
		n := uint32(1)
		for n < p.DictSize {
			n <<= 1
		}
		e.chain = make([]uint32, n)
		e.chainMask = n - 1
	}
	e.nextPos = -1
	e.resetState()
	e.rc.reset()
}

func (e *encoder) resetState() {
	e.p.reset(e.props.LC, e.props.LP)
	e.state = 0
	e.reps = [4]uint32{}
	if e.opt != nil {
		e.opt.sinceRefresh = -1
	}
}

// next encodes one symbol (or one planned symbol with optimal parsing).
func (e *encoder) next() {
	if e.opt != nil {
		e.optStep()
	} else {
		e.step()
	}
}

func (e *encoder) hash4(i int) uint32 {
	v := uint32(e.buf[i]) | uint32(e.buf[i+1])<<8 | uint32(e.buf[i+2])<<16 | uint32(e.buf[i+3])<<24
	return (v * 2654435761) >> (32 - uint(bits.Len(uint(len(e.head4)))-1))
}

func (e *encoder) hash3(i int) uint32 {
	v := uint32(e.buf[i]) | uint32(e.buf[i+1])<<8 | uint32(e.buf[i+2])<<16
	return (v * 506832829) >> (32 - hash3Bits)
}

// insert adds positions up to (not including) upto to the hash tables.
func (e *encoder) insert(upto int) {
	if upto > e.end-4 {
		upto = e.end - 4
	}
	for ; e.inserted < upto; e.inserted++ {
		i := e.inserted
		if e.bt {
			e.btStep(i, false)
			continue
		}
		abs := e.base + uint32(i)
		h := e.hash4(i)
		e.chain[abs&e.chainMask] = e.head4[h]
		e.head4[h] = abs + 1
		e.head3[e.hash3(i)] = abs + 1
	}
	if e.inserted < upto {
		e.inserted = upto
	}
}

func (e *encoder) matchLen(a, b, limit int) int {
	n := 0
	for n+8 <= limit {
		x := le64(e.buf[a+n:]) ^ le64(e.buf[b+n:])
		if x != 0 {
			return n + bits.TrailingZeros64(x)>>3
		}
		n += 8
	}
	for n < limit && e.buf[a+n] == e.buf[b+n] {
		n++
	}
	return n
}

func le64(b []byte) uint64 {
	_ = b[7]
	return uint64(b[0]) | uint64(b[1])<<8 | uint64(b[2])<<16 | uint64(b[3])<<24 |
		uint64(b[4])<<32 | uint64(b[5])<<40 | uint64(b[6])<<48 | uint64(b[7])<<56
}

// maxDist is the largest usable match distance (1-based) at position i.
func (e *encoder) maxDist(i int) int {
	return min(i-e.start, e.dictSize)
}

// findMatch returns the longest match at i (length 0 if under 3) and its
// 1-based distance. It inserts i.
func (e *encoder) findMatch(i int) (int, int) {
	if e.nextPos == i {
		e.nextPos = -1
		return e.nextLen, e.nextDi
	}
	avail := min(e.end-i, matchMaxLen)
	if avail < 4 {
		e.insert(i + 1)
		return 0, 0
	}
	e.insert(i)
	if e.bt && e.inserted == i {
		return e.btFind(i, avail)
	}
	maxD := e.maxDist(i)
	abs := e.base + uint32(i)
	best, bestD := 0, 0
	if c := e.head3[e.hash3(i)]; c != 0 {
		d := int(abs - (c - 1))
		if d >= 1 && d <= maxD {
			if l := e.matchLen(i-d, i, avail); l >= 3 {
				best, bestD = l, d
			}
		}
	}
	c := e.head4[e.hash4(i)]
	for k := 0; k < e.depth && c != 0 && best < avail; k++ {
		d := int(abs - (c - 1))
		if d < 1 || d > maxD {
			break
		}
		j := i - d
		if e.buf[j+best] == e.buf[i+best] {
			if l := e.matchLen(j, i, avail); l > best {
				best, bestD = l, d
				if l >= e.nice {
					break
				}
			}
		}
		nc := e.chain[(c-1)&e.chainMask]
		if nc == 0 || abs-(nc-1) <= abs-(c-1) {
			break // chain entry overwritten (wrapped)
		}
		c = nc
	}
	e.insert(i + 1)
	return best, bestD
}

func (e *encoder) repLen(i int, rep uint32) int {
	d := int(rep) + 1
	if d > e.maxDist(i) {
		return 0
	}
	avail := min(e.end-i, matchMaxLen)
	if avail < 2 || e.buf[i] != e.buf[i-d] || e.buf[i+1] != e.buf[i+1-d] {
		return 0
	}
	return e.matchLen(i-d, i, avail)
}

func (e *encoder) posState(i int) uint32 {
	return (uint32(i-e.start) + 0) & (1<<e.props.PB - 1)
}

func (e *encoder) literal(i int) {
	rc := &e.rc
	pos := uint32(i - e.start)
	ps := pos & (1<<e.props.PB - 1)
	rc.bit(&e.p.isMatch[e.state][ps], 0)
	prev := uint32(0)
	if i > e.start {
		prev = uint32(e.buf[i-1])
	}
	lc := uint(e.props.LC)
	base := 0x300 * (((pos & (1<<e.props.LP - 1)) << lc) + prev>>(8-lc))
	probs := e.p.literal[base : base+0x300]
	sym := uint32(e.buf[i]) | 0x100
	if e.state >= 7 {
		mb := uint32(e.buf[i-int(e.reps[0])-1])
		offs := uint32(0x100)
		for sym < 0x10000 {
			mb <<= 1
			mbit := mb & offs
			b := sym >> 7 & 1
			rc.bit(&probs[offs+mbit+sym>>8], b)
			sym <<= 1
			offs &= ^(mb ^ sym)
		}
	} else {
		for sym < 0x10000 {
			rc.bit(&probs[sym>>8], sym>>7&1)
			sym <<= 1
		}
	}
	switch {
	case e.state < 4:
		e.state = 0
	case e.state < 10:
		e.state -= 3
	default:
		e.state -= 6
	}
}

func (e *encoder) match(i int, dist uint32, length int) {
	rc := &e.rc
	ps := e.posState(i)
	rc.bit(&e.p.isMatch[e.state][ps], 1)
	rc.bit(&e.p.isRep[e.state], 0)
	l := uint32(length - matchMinLen)
	e.p.lenCoder.encode(rc, l, ps)
	lenState := min(l, numLenToPosStates-1)
	slot := posSlot(dist)
	rc.tree(e.p.posSlot[lenState][:], 6, slot)
	if slot >= startPosModelIndex {
		nd := uint(slot>>1) - 1
		base := (2 | slot&1) << nd
		rem := dist - base
		if slot < endPosModelIndex {
			rc.reverseTree(e.p.posSpecial[base-slot:], nd, rem)
		} else {
			rc.direct(rem>>numAlignBits, nd-numAlignBits)
			rc.reverseTree(e.p.align[:], numAlignBits, rem&(1<<numAlignBits-1))
		}
	}
	e.reps[3], e.reps[2], e.reps[1], e.reps[0] = e.reps[2], e.reps[1], e.reps[0], dist
	if e.state < 7 {
		e.state = 7
	} else {
		e.state = 10
	}
}

func (e *encoder) rep(i int, idx int, length int) {
	rc := &e.rc
	ps := e.posState(i)
	rc.bit(&e.p.isMatch[e.state][ps], 1)
	rc.bit(&e.p.isRep[e.state], 1)
	if idx == 0 {
		rc.bit(&e.p.isRepG0[e.state], 0)
		rc.bit(&e.p.isRep0Long[e.state][ps], 1)
	} else {
		rc.bit(&e.p.isRepG0[e.state], 1)
		dist := e.reps[idx]
		if idx == 1 {
			rc.bit(&e.p.isRepG1[e.state], 0)
		} else {
			rc.bit(&e.p.isRepG1[e.state], 1)
			rc.bit(&e.p.isRepG2[e.state], uint32(idx-2))
			if idx == 3 {
				e.reps[3] = e.reps[2]
			}
			e.reps[2] = e.reps[1]
		}
		e.reps[1] = e.reps[0]
		e.reps[0] = dist
	}
	e.p.repLen.encode(rc, uint32(length-matchMinLen), ps)
	if e.state < 7 {
		e.state = 8
	} else {
		e.state = 11
	}
}

func (e *encoder) shortRep(i int) {
	rc := &e.rc
	ps := e.posState(i)
	rc.bit(&e.p.isMatch[e.state][ps], 1)
	rc.bit(&e.p.isRep[e.state], 1)
	rc.bit(&e.p.isRepG0[e.state], 0)
	rc.bit(&e.p.isRep0Long[e.state][ps], 0)
	if e.state < 7 {
		e.state = 9
	} else {
		e.state = 11
	}
}

// endMarker encodes the end-of-stream marker at position i.
func (e *encoder) endMarker(i int) {
	rc := &e.rc
	ps := e.posState(i)
	rc.bit(&e.p.isMatch[e.state][ps], 1)
	rc.bit(&e.p.isRep[e.state], 0)
	e.p.lenCoder.encode(rc, 0, ps)
	rc.tree(e.p.posSlot[0][:], 6, 63)
	rc.direct(1<<26-1, 26)
	rc.reverseTree(e.p.align[:], numAlignBits, 1<<numAlignBits-1)
}

func changePair(small, big int) bool { return big>>7 > small }

// step encodes one symbol at e.pos (which must be < limit) and advances.
func (e *encoder) step() {
	i := e.pos
	avail := e.end - i
	if avail < 2 || i == e.start {
		if i < e.end-4 {
			e.findMatch(i)
		}
		e.literal(i)
		e.pos++
		return
	}
	bestRep, bestRepLen := 0, 0
	for k := 0; k < 4; k++ {
		if l := e.repLen(i, e.reps[k]); l > bestRepLen {
			bestRep, bestRepLen = k, l
		}
	}
	mainLen, mainDist := e.findMatch(i)
	if bestRepLen >= e.nice {
		e.emitRep(i, bestRep, bestRepLen)
		return
	}
	if mainLen >= e.nice {
		e.emitMatch(i, mainDist, mainLen)
		return
	}
	if mainLen == 3 && mainDist >= 1<<14 || mainLen < 3 {
		mainLen = 0
	}
	if bestRepLen >= 2 && (bestRepLen+1 >= mainLen ||
		bestRepLen+2 >= mainLen && mainDist >= 1<<9 ||
		bestRepLen+3 >= mainLen && mainDist >= 1<<15) {
		e.emitRep(i, bestRep, bestRepLen)
		return
	}
	if mainLen < 3 {
		if d := int(e.reps[0]) + 1; d <= e.maxDist(i) && e.buf[i] == e.buf[i-d] {
			e.shortRep(i)
		} else {
			e.literal(i)
		}
		e.pos++
		return
	}
	// Lazy matching: if the next position has a clearly better match,
	// emit a literal now.
	if i+1 < e.end-4 {
		nl, nd := e.findMatch(i + 1)
		e.nextPos, e.nextLen, e.nextDi = i+1, nl, nd
		if nl >= 3 && (nl >= mainLen && nd < mainDist ||
			nl == mainLen+1 && !changePair(mainDist, nd) ||
			nl > mainLen+1 ||
			nl+1 >= mainLen && mainLen >= 4 && changePair(nd, mainDist)) {
			e.literal(i)
			e.pos++
			return
		}
		for k := 0; k < 4; k++ {
			if l := e.repLen(i+1, e.reps[k]); l >= 2 && l+1 >= mainLen {
				e.literal(i)
				e.pos++
				return
			}
		}
	}
	e.emitMatch(i, mainDist, mainLen)
}

func (e *encoder) emitRep(i, idx, length int) {
	e.rep(i, idx, length)
	e.skip(i, length)
}

func (e *encoder) emitMatch(i, dist, length int) {
	e.match(i, uint32(dist-1), length)
	e.skip(i, length)
}

func (e *encoder) skip(i, length int) {
	e.pos = i + length
	if e.nextPos >= 0 && e.nextPos < e.pos {
		e.nextPos = -1
	}
	e.insert(e.pos)
}

// btStep inserts position i into the binary tree of its 4-byte hash and,
// if collect, records the matches it passes in e.pairs (increasing length).
func (e *encoder) btStep(i int, collect bool) {
	abs := e.base + uint32(i)
	cur := abs + 1
	h3 := e.hash3(i)
	c3 := e.head3[h3]
	e.head3[h3] = cur
	h := e.hash4(i)
	curMatch := e.head4[h]
	e.head4[h] = cur
	lenLimit := min(e.nice, e.end-i)
	maxLen := 0
	if collect {
		e.pairs = e.pairs[:0]
		if c3 != 0 {
			if d := int(cur - c3); d < e.cyc && d <= e.maxDist(i) {
				if l := e.matchLen(i-d, i, lenLimit); l >= 3 {
					maxLen = l
					e.pairs = append(e.pairs, l, d)
				}
			}
		}
	}
	son := e.son
	cp := e.cyPos
	ptr0, ptr1 := 2*cp+1, 2*cp
	len0, len1 := 0, 0
	for cut := e.depth; ; cut-- {
		if curMatch == 0 {
			son[ptr0], son[ptr1] = 0, 0
			break
		}
		delta := int(cur - curMatch)
		if cut == 0 || delta >= e.cyc || delta > i-e.start {
			son[ptr0], son[ptr1] = 0, 0
			break
		}
		pi := cp - delta
		if pi < 0 {
			pi += e.cyc
		}
		pair := 2 * pi
		pb := i - delta
		l := min(len0, len1)
		if e.buf[pb+l] == e.buf[i+l] {
			l++
			l += e.matchLen(pb+l, i+l, lenLimit-l)
			if collect && l > maxLen {
				maxLen = l
				e.pairs = append(e.pairs, l, delta)
			}
			if l >= lenLimit {
				if lenLimit < e.nice {
					// Compared only up to the buffered end: the strings
					// may differ after it, so grafting would put the tree
					// out of order once more input arrives. Drop the
					// rest (LZMA analogue of #299).
					son[ptr0], son[ptr1] = 0, 0
					break
				}
				son[ptr1] = son[pair]
				son[ptr0] = son[pair+1]
				break
			}
		}
		if e.buf[pb+l] < e.buf[i+l] {
			son[ptr1] = curMatch
			ptr1 = pair + 1
			curMatch = son[ptr1]
			len1 = l
		} else {
			son[ptr0] = curMatch
			ptr0 = pair
			curMatch = son[ptr0]
			len0 = l
		}
	}
	e.cyPos++
	if e.cyPos == e.cyc {
		e.cyPos = 0
	}
}

// btFind runs the tree search at i and returns the best match, preferring
// a shorter one when the longest is only one byte longer but much farther.
func (e *encoder) btFind(i, avail int) (int, int) {
	e.btStep(i, true)
	e.inserted = i + 1
	p := e.pairs
	if len(p) == 0 {
		return 0, 0
	}
	n := len(p)
	best, d := p[n-2], p[n-1]
	if best == e.nice && best < avail {
		best += e.matchLen(i-d+best, i+best, avail-best)
	}
	for n > 2 && best == p[n-4]+1 && changePair(p[n-3], d) {
		n -= 2
		best, d = p[n-2], p[n-1]
	}
	return best, d
}
