package ppmd

import "encoding/binary"

// PPMd variant I revision 1 (Ppmd8), the model behind ZIP compression
// method 98. Port of 7-Zip's public-domain Ppmd8.c (Igor Pavlov, based on
// Dmitry Shkarin's PPMd var.I). Like the var.H model it keeps the original
// byte arena, because the allocator's behaviour decides when the model is
// restarted or cut down and the encoder and decoder must agree with
// 7-Zip's exactly. 7-Zip does not support the "freeze" restore method by
// default and neither does this package.

// Restore methods for variant I: what the model does when its memory is
// full.
const (
	RestoreRestart = 0 // start over with an empty model
	RestoreCutOff  = 1 // drop the least useful contexts
)

const (
	maxOrderI      = 16
	emptyNode      = 0xFFFFFFFF
	flagRescaled   = 1 << 2
	flagPrevHigh   = 1 << 4
	minOrderI      = 2
	numSeeI        = 24
	ns2IndxSize    = 260
	glueCountReset = 1 << 13
)

// model8 is CPpmd8. Offsets into mem; 0 is nil.
//
// Context (12 bytes): NumStats u8 @0, Flags u8 @1, SummFreq u16 @2 (or the
// single state's Symbol, Freq), Stats u32 @4 (or the single state's
// successor), Suffix u32 @8. State (6 bytes): Symbol @0, Freq @1,
// Successor u32 @2. Free node: Stamp u32 @0, Next u32 @4, NU u32 @8.
type model8 struct {
	mem         []byte
	size        uint32
	alignOffset uint32

	minContext, maxContext uint32
	foundState             uint32
	orderFall, initEsc     uint32
	prevSuccess, maxOrder  uint32
	restoreMethod          uint32
	runLength, initRL      int32

	glueCount                        uint32
	text, unitsStart, loUnit, hiUnit uint32

	indx2Units [numIndexes + 2]byte
	units2Indx [128]byte
	freeList   [numIndexes]uint32
	stamps     [numIndexes]uint32
	ns2bsIndx  [256]byte
	ns2Indx    [ns2IndxSize]byte
	dummySee   see
	see        [numSeeI][32]see
	binSumm    [25][64]uint16

	charMask [256]byte
}

func newModel8(memSize uint32, order, restore int) *model8 {
	p := &model8{}
	k := 0
	for i := 0; i < numIndexes; i++ {
		step := 4
		if i < 12 {
			step = i>>2 + 1
		}
		for ; step > 0; step-- {
			p.units2Indx[k] = byte(i)
			k++
		}
		p.indx2Units[i] = byte(k)
	}
	p.ns2bsIndx[0] = 0 << 1
	p.ns2bsIndx[1] = 1 << 1
	for i := 2; i < 11; i++ {
		p.ns2bsIndx[i] = 2 << 1
	}
	for i := 11; i < 256; i++ {
		p.ns2bsIndx[i] = 3 << 1
	}
	i := 0
	for ; i < 5; i++ {
		p.ns2Indx[i] = byte(i)
	}
	for m, k := i, 1; i < ns2IndxSize; i++ {
		p.ns2Indx[i] = byte(m)
		if k--; k == 0 {
			m++
			k = m - 4
		}
	}
	p.alignOffset = (4 - memSize) & 3
	p.size = memSize
	p.mem = make([]byte, uint64(p.alignOffset)+uint64(memSize))
	p.maxOrder = uint32(order)
	p.restoreMethod = uint32(restore)
	p.restartModel()
	return p
}

func (p *model8) u16(o uint32) uint32      { return uint32(binary.LittleEndian.Uint16(p.mem[o:])) }
func (p *model8) put16(o, v uint32)        { binary.LittleEndian.PutUint16(p.mem[o:], uint16(v)) }
func (p *model8) u32(o uint32) uint32      { return binary.LittleEndian.Uint32(p.mem[o:]) }
func (p *model8) put32(o, v uint32)        { binary.LittleEndian.PutUint32(p.mem[o:], v) }
func (p *model8) numStats(c uint32) uint32 { return uint32(p.mem[c]) }
func (p *model8) summFreq(c uint32) uint32 { return p.u16(c + 2) }
func (p *model8) stats(c uint32) uint32    { return p.u32(c + 4) }
func (p *model8) suffix(c uint32) uint32   { return p.u32(c + 8) }
func (p *model8) freq(s uint32) uint32     { return uint32(p.mem[s+1]) }
func (p *model8) succ(s uint32) uint32     { return p.u32(s + 2) }
func (p *model8) setSucc(s, v uint32)      { p.put32(s+2, v) }

func (p *model8) i2u(i uint32) uint32  { return uint32(p.indx2Units[i]) }
func (p *model8) u2i(nu uint32) uint32 { return uint32(p.units2Indx[nu-1]) }

func (p *model8) copyState(dst, src uint32) { copy(p.mem[dst:dst+6], p.mem[src:src+6]) }

func (p *model8) swapStates(a, b uint32) {
	var t [6]byte
	copy(t[:], p.mem[a:a+6])
	copy(p.mem[a:a+6], p.mem[b:b+6])
	copy(p.mem[b:b+6], t[:])
}

func (p *model8) copyUnits(dst, src, nu uint32) {
	copy(p.mem[dst:dst+nu*unitSize], p.mem[src:src+nu*unitSize])
}

func hiBits3(sym uint32) uint32 { return ((sym + 0xC0) >> 5) & (1 << 3) }
func hiBits4(sym uint32) uint32 { return ((sym + 0xC0) >> 4) & (1 << 4) }

// ---------- allocator ----------

func (p *model8) insertNode(node, indx uint32) {
	p.put32(node, emptyNode)
	p.put32(node+4, p.freeList[indx])
	p.put32(node+8, p.i2u(indx))
	p.freeList[indx] = node
	p.stamps[indx]++
}

func (p *model8) removeNode(indx uint32) uint32 {
	node := p.freeList[indx]
	p.freeList[indx] = p.u32(node + 4)
	p.stamps[indx]--
	return node
}

func (p *model8) splitBlock(ptr, oldIndx, newIndx uint32) {
	nu := p.i2u(oldIndx) - p.i2u(newIndx)
	ptr += p.i2u(newIndx) * unitSize
	i := p.u2i(nu)
	if p.i2u(i) != nu {
		i--
		k := p.i2u(i)
		p.insertNode(ptr+k*unitSize, nu-k-1)
	}
	p.insertNode(ptr, i)
}

func (p *model8) glueFreeBlocks() {
	p.glueCount = glueCountReset
	p.stamps = [numIndexes]uint32{}
	if p.loUnit != p.hiUnit {
		p.put32(p.loUnit, 0) // guard
	}
	// prev is the offset of the Next field to set; 0 means head
	var head uint32
	prev := uint32(0)
	setPrev := func(v uint32) {
		if prev == 0 {
			head = v
		} else {
			p.put32(prev, v)
		}
	}
	for i := uint32(0); i < numIndexes; i++ {
		next := p.freeList[i]
		p.freeList[i] = 0
		for next != 0 {
			node := next
			nu := p.u32(node + 8)
			setPrev(next)
			next = p.u32(node + 4)
			if nu != 0 {
				prev = node + 4
				for {
					node2 := node + nu*unitSize
					if p.u32(node2) != emptyNode {
						break
					}
					nu += p.u32(node2 + 8)
					p.put32(node2+8, 0)
					p.put32(node+8, nu)
				}
			}
		}
	}
	setPrev(0)
	for n := head; n != 0; {
		node := n
		nu := p.u32(node + 8)
		n = p.u32(node + 4)
		if nu == 0 {
			continue
		}
		for ; nu > 128; nu, node = nu-128, node+128*unitSize {
			p.insertNode(node, numIndexes-1)
		}
		i := p.u2i(nu)
		if p.i2u(i) != nu {
			i--
			k := p.i2u(i)
			p.insertNode(node+k*unitSize, nu-k-1)
		}
		p.insertNode(node, i)
	}
}

func (p *model8) allocUnitsRare(indx uint32) uint32 {
	if p.glueCount == 0 {
		p.glueFreeBlocks()
		if p.freeList[indx] != 0 {
			return p.removeNode(indx)
		}
	}
	i := indx
	for {
		i++
		if i == numIndexes {
			numBytes := p.i2u(indx) * unitSize
			us := p.unitsStart
			p.glueCount--
			if us-p.text > numBytes {
				p.unitsStart = us - numBytes
				return p.unitsStart
			}
			return 0
		}
		if p.freeList[i] != 0 {
			break
		}
	}
	block := p.removeNode(i)
	p.splitBlock(block, i, indx)
	return block
}

func (p *model8) allocUnits(indx uint32) uint32 {
	if p.freeList[indx] != 0 {
		return p.removeNode(indx)
	}
	numBytes := p.i2u(indx) * unitSize
	lo := p.loUnit
	if p.hiUnit-lo >= numBytes {
		p.loUnit = lo + numBytes
		return lo
	}
	return p.allocUnitsRare(indx)
}

func (p *model8) shrinkUnits(old, oldNU, newNU uint32) uint32 {
	i0 := p.u2i(oldNU)
	i1 := p.u2i(newNU)
	if i0 == i1 {
		return old
	}
	if p.freeList[i1] != 0 {
		ptr := p.removeNode(i1)
		p.copyUnits(ptr, old, newNU)
		p.insertNode(old, i0)
		return ptr
	}
	p.splitBlock(old, i0, i1)
	return old
}

func (p *model8) freeUnits(ptr, nu uint32) { p.insertNode(ptr, p.u2i(nu)) }

func (p *model8) specialFreeUnit(ptr uint32) {
	if ptr != p.unitsStart {
		p.insertNode(ptr, 0)
	} else {
		p.unitsStart += unitSize
	}
}

func (p *model8) expandTextArea() {
	var count [numIndexes]uint32
	if p.loUnit != p.hiUnit {
		p.put32(p.loUnit, 0)
	}
	node := p.unitsStart
	for p.u32(node) == emptyNode {
		nu := p.u32(node + 8)
		p.put32(node, 0)
		count[p.u2i(nu)]++
		node += nu * unitSize
	}
	p.unitsStart = node
	for i := uint32(0); i < numIndexes; i++ {
		cnt := count[i]
		if cnt == 0 {
			continue
		}
		prev := uint32(0) // 0: freeList[i]
		n := p.freeList[i]
		p.stamps[i] -= cnt
		for {
			node := n
			n = p.u32(node + 4)
			if p.u32(node) != 0 {
				prev = node + 4
				continue
			}
			if prev == 0 {
				p.freeList[i] = n
			} else {
				p.put32(prev, n)
			}
			if cnt--; cnt == 0 {
				break
			}
		}
	}
}

// ---------- model ----------

func (p *model8) restartModel() {
	p.freeList = [numIndexes]uint32{}
	p.stamps = [numIndexes]uint32{}
	p.text = p.alignOffset
	p.hiUnit = p.text + p.size
	p.unitsStart = p.hiUnit - p.size/8/unitSize*7*unitSize
	p.loUnit = p.unitsStart
	p.glueCount = 0
	p.orderFall = p.maxOrder
	rl := min(p.maxOrder, 12)
	p.initRL = -int32(rl) - 1
	p.runLength = p.initRL
	p.prevSuccess = 0

	p.hiUnit -= unitSize
	mc := p.hiUnit
	s := p.loUnit
	p.loUnit += 256 / 2 * unitSize
	p.maxContext, p.minContext = mc, mc
	p.foundState = s
	p.mem[mc+1] = 0
	p.mem[mc] = 255
	p.put16(mc+2, 256+1)
	p.put32(mc+4, s)
	p.put32(mc+8, 0)
	for i := uint32(0); i < 256; i++ {
		o := s + 6*i
		p.mem[o] = byte(i)
		p.mem[o+1] = 1
		p.put32(o+2, 0)
	}
	i := 0
	for m := 0; m < 25; m++ {
		for int(p.ns2Indx[i]) == m {
			i++
		}
		for k := 0; k < 8; k++ {
			val := uint16(binScale - uint32(kInitBinEsc[k])/uint32(i+1))
			for r := 0; r < 64; r += 8 {
				p.binSumm[m][k+r] = val
			}
		}
	}
	i = 0
	for m := 0; m < numSeeI; m++ {
		for int(p.ns2Indx[i+3]) == m+3 {
			i++
		}
		summ := uint16((2*i + 5) << (periodBits - 4))
		for k := range p.see[m] {
			p.see[m][k] = see{summ: summ, shift: periodBits - 4, count: 7}
		}
	}
	p.dummySee = see{summ: 0, shift: periodBits, count: 64}
}

// refresh shrinks ctx's stats to fit and scales its frequencies.
func (p *model8) refresh(ctx, oldNU, scale uint32) {
	i := p.numStats(ctx)
	s := p.shrinkUnits(p.stats(ctx), oldNU, (i+2)>>1)
	p.put32(ctx+4, s)
	scale |= b2u(p.summFreq(ctx) >= 1<<15)
	flags := uint32(p.mem[s]) + 0xC0
	freq := p.freq(s)
	escFreq := p.summFreq(ctx) - freq
	freq = (freq + scale) >> scale
	sumFreq := freq
	p.mem[s+1] = byte(freq)
	for {
		s += 6
		freq := p.freq(s)
		escFreq -= freq
		freq = (freq + scale) >> scale
		sumFreq += freq
		p.mem[s+1] = byte(freq)
		flags |= uint32(p.mem[s]) + 0xC0
		if i--; i == 0 {
			break
		}
	}
	p.put16(ctx+2, sumFreq+((escFreq+scale)>>scale))
	p.mem[ctx+1] = byte((uint32(p.mem[ctx+1]) & (flagPrevHigh + flagRescaled*scale)) + (flags>>5)&(1<<3))
}

// cutOff removes contexts and successors that point into the text area.
func (p *model8) cutOff(ctx, order uint32) uint32 {
	ns := int(p.mem[ctx])
	if ns == 0 {
		s := ctx + 2
		successor := p.succ(s)
		if successor >= p.unitsStart {
			if order < p.maxOrder {
				successor = p.cutOff(successor, order+1)
			} else {
				successor = 0
			}
			p.setSucc(s, successor)
			if successor != 0 || order <= 9 {
				return ctx
			}
		}
		p.specialFreeUnit(ctx)
		return 0
	}
	nu := uint32(ns+2) >> 1
	indx := p.u2i(nu)
	stats := p.stats(ctx)
	if stats-p.unitsStart <= 1<<14 && stats <= p.freeList[indx] {
		ptr := p.removeNode(indx)
		p.put32(ctx+4, ptr)
		p.copyUnits(ptr, stats, nu)
		if stats != p.unitsStart {
			p.insertNode(stats, indx)
		} else {
			p.unitsStart += p.i2u(indx) * unitSize
		}
		stats = ptr
	}
	for s := stats + uint32(ns)*6; ; s -= 6 {
		successor := p.succ(s)
		if successor < p.unitsStart {
			s2 := stats + uint32(ns)*6
			ns--
			if order != 0 {
				if s != s2 {
					p.copyState(s, s2)
				}
			} else {
				p.swapStates(s, s2)
				p.setSucc(s2, 0)
			}
		} else if order < p.maxOrder {
			p.setSucc(s, p.cutOff(successor, order+1))
		} else {
			p.setSucc(s, 0)
		}
		if s == stats {
			break
		}
	}
	if ns != int(p.mem[ctx]) && order != 0 {
		if ns < 0 {
			p.freeUnits(stats, nu)
			p.specialFreeUnit(ctx)
			return 0
		}
		p.mem[ctx] = byte(ns)
		if ns == 0 {
			sym := uint32(p.mem[stats])
			p.mem[ctx+1] = byte((uint32(p.mem[ctx+1]) & flagPrevHigh) + hiBits3(sym))
			p.mem[ctx+2] = byte(sym)
			p.mem[ctx+3] = byte((p.freq(stats) + 11) >> 3)
			copy(p.mem[ctx+4:ctx+8], p.mem[stats+2:stats+6])
			p.freeUnits(stats, nu)
		} else {
			p.refresh(ctx, nu, b2u(p.summFreq(ctx) > 16*uint32(ns)))
		}
	}
	return ctx
}

func (p *model8) usedMemory() uint32 {
	v := uint32(0)
	for i := uint32(0); i < numIndexes; i++ {
		v += p.stamps[i] * p.i2u(i)
	}
	return p.size - (p.hiUnit - p.loUnit) - (p.unitsStart - p.text) - v*unitSize
}

func (p *model8) restoreModel(ctxError uint32) {
	p.text = p.alignOffset
	c := p.maxContext
	for ; c != ctxError; c = p.suffix(c) {
		p.mem[c]--
		if p.mem[c] == 0 {
			s := p.stats(c)
			p.mem[c+1] = byte((uint32(p.mem[c+1]) & flagPrevHigh) + hiBits3(uint32(p.mem[s])))
			p.mem[c+2] = p.mem[s]
			p.mem[c+3] = byte((p.freq(s) + 11) >> 3)
			copy(p.mem[c+4:c+8], p.mem[s+2:s+6])
			p.specialFreeUnit(s)
		} else {
			p.refresh(c, (p.numStats(c)+3)>>1, 0)
		}
	}
	for ; c != p.minContext; c = p.suffix(c) {
		if p.mem[c] == 0 {
			p.mem[c+3] = byte((uint32(p.mem[c+3]) + 1) >> 1)
		} else {
			sf := (p.summFreq(c) + 4) & 0xFFFF
			p.put16(c+2, sf)
			if sf > 128+4*p.numStats(c) {
				p.refresh(c, (p.numStats(c)+2)>>1, 1)
			}
		}
	}
	if p.restoreMethod == RestoreRestart || p.usedMemory() < p.size>>1 {
		p.restartModel()
	} else {
		for p.suffix(p.maxContext) != 0 {
			p.maxContext = p.suffix(p.maxContext)
		}
		for {
			p.cutOff(p.maxContext, 0)
			p.expandTextArea()
			if p.usedMemory() <= 3*(p.size>>2) {
				break
			}
		}
		p.glueCount = 0
		p.orderFall = p.maxOrder
	}
	p.minContext = p.maxContext
}

func (p *model8) createSuccessors(skip bool, s1, c uint32) uint32 {
	upBranch := p.succ(p.foundState)
	var ps [maxOrderI + 1]uint32
	numPs := 0
	if !skip {
		ps[numPs] = p.foundState
		numPs++
	}
	for p.suffix(c) != 0 {
		c = p.suffix(c)
		var s uint32
		if s1 != 0 {
			s, s1 = s1, 0
		} else if p.mem[c] != 0 {
			sym := p.mem[p.foundState]
			for s = p.stats(c); p.mem[s] != sym; s += 6 {
			}
			if p.freq(s) < maxFreq-9 {
				p.mem[s+1]++
				p.put16(c+2, p.summFreq(c)+1)
			}
		} else {
			s = c + 2
			if p.mem[p.suffix(c)] == 0 && p.freq(s) < 24 {
				p.mem[s+1]++
			}
		}
		successor := p.succ(s)
		if successor != upBranch {
			c = successor
			if numPs == 0 {
				return c
			}
			break
		}
		ps[numPs] = s
		numPs++
	}
	newSym := uint32(p.mem[upBranch])
	upBranch++
	flags := hiBits4(uint32(p.mem[p.foundState])) + hiBits3(newSym)
	var newFreq uint32
	if p.mem[c] == 0 {
		newFreq = uint32(p.mem[c+3])
	} else {
		s := p.stats(c)
		for uint32(p.mem[s]) != newSym {
			s += 6
		}
		cf := p.freq(s) - 1
		s0 := p.summFreq(c) - p.numStats(c) - cf
		var v uint32
		if 2*cf <= s0 {
			v = b2u(5*cf > s0)
		} else {
			v = (cf + 2*s0 - 3) / s0
		}
		newFreq = 1 + v
	}
	for {
		var c1 uint32
		if p.hiUnit != p.loUnit {
			p.hiUnit -= unitSize
			c1 = p.hiUnit
		} else if p.freeList[0] != 0 {
			c1 = p.removeNode(0)
		} else {
			c1 = p.allocUnitsRare(0)
			if c1 == 0 {
				return 0
			}
		}
		p.mem[c1+1] = byte(flags)
		p.mem[c1] = 0
		p.mem[c1+2] = byte(newSym)
		p.mem[c1+3] = byte(newFreq)
		p.setSucc(c1+2, upBranch)
		p.put32(c1+8, c)
		numPs--
		p.setSucc(ps[numPs], c1)
		c = c1
		if numPs == 0 {
			break
		}
	}
	return c
}

func (p *model8) reduceOrder(s1, c uint32) uint32 {
	var s uint32
	c1 := c
	upBranch := p.text
	p.setSucc(p.foundState, upBranch)
	p.orderFall++
	for {
		if s1 != 0 {
			c = p.suffix(c)
			s, s1 = s1, 0
		} else {
			if p.suffix(c) == 0 {
				return c
			}
			c = p.suffix(c)
			if p.mem[c] != 0 {
				sym := p.mem[p.foundState]
				for s = p.stats(c); p.mem[s] != sym; s += 6 {
				}
				if p.freq(s) < maxFreq-9 {
					p.mem[s+1] += 2
					p.put16(c+2, p.summFreq(c)+2)
				}
			} else {
				s = c + 2
				if p.freq(s) < 32 {
					p.mem[s+1]++
				}
			}
		}
		if p.succ(s) != 0 {
			break
		}
		p.setSucc(s, upBranch)
		p.orderFall++
	}
	if p.succ(s) <= upBranch {
		s2 := p.foundState
		p.foundState = s
		p.setSucc(s, p.createSuccessors(false, 0, c))
		p.foundState = s2
	}
	successor := p.succ(s)
	if p.orderFall == 1 && c1 == p.maxContext {
		p.setSucc(p.foundState, successor)
		p.text--
	}
	return successor
}

func (p *model8) updateModel() {
	fs := p.foundState
	minSuccessor := p.succ(fs)
	fFreq := p.freq(fs)
	fSymbol := uint32(p.mem[fs])
	var s uint32
	if fFreq < maxFreq/4 && p.suffix(p.minContext) != 0 {
		c := p.suffix(p.minContext)
		if p.mem[c] == 0 {
			s = c + 2
			if p.freq(s) < 32 {
				p.mem[s+1]++
			}
		} else {
			s = p.stats(c)
			if uint32(p.mem[s]) != fSymbol {
				for {
					s += 6
					if uint32(p.mem[s]) == fSymbol {
						break
					}
				}
				if p.freq(s) >= p.freq(s-6) {
					p.swapStates(s, s-6)
					s -= 6
				}
			}
			if p.freq(s) < maxFreq-9 {
				p.mem[s+1] += 2
				p.put16(c+2, p.summFreq(c)+2)
			}
		}
	}
	c := p.maxContext
	if p.orderFall == 0 && minSuccessor != 0 {
		cs := p.createSuccessors(true, s, p.minContext)
		if cs == 0 {
			p.setSucc(fs, 0)
			p.restoreModel(c)
			return
		}
		p.setSucc(fs, cs)
		p.minContext, p.maxContext = cs, cs
		return
	}
	p.mem[p.text] = p.mem[fs]
	p.text++
	if p.text >= p.unitsStart {
		p.restoreModel(c)
		return
	}
	maxSuccessor := p.text
	if minSuccessor == 0 {
		cs := p.reduceOrder(s, p.minContext)
		if cs == 0 {
			p.restoreModel(c)
			return
		}
		minSuccessor = cs
	} else if minSuccessor < p.unitsStart {
		cs := p.createSuccessors(false, s, p.minContext)
		if cs == 0 {
			p.restoreModel(c)
			return
		}
		minSuccessor = cs
	}
	p.orderFall--
	if p.orderFall == 0 {
		maxSuccessor = minSuccessor
		p.text -= b2u(p.maxContext != p.minContext)
	}
	flag := hiBits3(fSymbol)
	ns := p.numStats(p.minContext)
	s0 := p.summFreq(p.minContext) - ns - fFreq
	for ; c != p.minContext; c = p.suffix(c) {
		ns1 := p.numStats(c)
		var sum uint32
		if ns1 != 0 {
			if ns1&1 != 0 {
				oldNU := (ns1 + 1) >> 1
				i := p.u2i(oldNU)
				if i != p.u2i(oldNU+1) {
					ptr := p.allocUnits(i + 1)
					if ptr == 0 {
						p.restoreModel(c)
						return
					}
					old := p.stats(c)
					p.copyUnits(ptr, old, oldNU)
					p.insertNode(old, i)
					p.put32(c+4, ptr)
				}
			}
			sum = p.summFreq(c)
			sum += b2u(3*ns1+1 < ns)
		} else {
			st := p.allocUnits(0)
			if st == 0 {
				p.restoreModel(c)
				return
			}
			freq := uint32(p.mem[c+3])
			p.mem[st] = p.mem[c+2]
			copy(p.mem[st+2:st+6], p.mem[c+4:c+8])
			p.put32(c+4, st)
			if freq < maxFreq/4-1 {
				freq <<= 1
			} else {
				freq = maxFreq - 4
			}
			p.mem[st+1] = byte(freq)
			sum = freq + p.initEsc + b2u(ns > 2)
		}
		st := p.stats(c) + (ns1+1)*6
		cf := 2 * (sum + 6) * fFreq
		sf := s0 + sum
		p.mem[st] = byte(fSymbol)
		p.mem[c] = byte(ns1 + 1)
		p.setSucc(st, maxSuccessor)
		p.mem[c+1] |= byte(flag)
		if cf < 6*sf {
			cf = 1 + b2u(cf > sf) + b2u(cf >= 4*sf)
			sum += 4
		} else {
			cf = 4 + b2u(cf > 9*sf) + b2u(cf > 12*sf) + b2u(cf > 15*sf)
			sum += cf
		}
		p.put16(c+2, sum)
		p.mem[st+1] = byte(cf)
	}
	p.minContext, p.maxContext = minSuccessor, minSuccessor
}

func (p *model8) rescale() {
	mc := p.minContext
	stats := p.stats(mc)
	s := p.foundState
	if s != stats {
		var tmp [6]byte
		copy(tmp[:], p.mem[s:s+6])
		for ; s != stats; s -= 6 {
			p.copyState(s, s-6)
		}
		copy(p.mem[s:s+6], tmp[:])
	}
	sumFreq := p.freq(s)
	escFreq := p.summFreq(mc) - sumFreq
	adder := b2u(p.orderFall != 0)
	sumFreq = (sumFreq + 4 + adder) >> 1
	i := p.numStats(mc)
	p.mem[s+1] = byte(sumFreq)
	for {
		s += 6
		freq := p.freq(s)
		escFreq -= freq
		freq = (freq + adder) >> 1
		sumFreq += freq
		p.mem[s+1] = byte(freq)
		if freq > p.freq(s-6) {
			var tmp [6]byte
			copy(tmp[:], p.mem[s:s+6])
			s1 := s
			for {
				p.copyState(s1, s1-6)
				s1 -= 6
				if s1 == stats || freq <= p.freq(s1-6) {
					break
				}
			}
			copy(p.mem[s1:s1+6], tmp[:])
		}
		if i--; i == 0 {
			break
		}
	}
	if p.freq(s) == 0 {
		i := uint32(0)
		for {
			i++
			s -= 6
			if p.freq(s) != 0 {
				break
			}
		}
		escFreq += i
		numStats := p.numStats(mc)
		numStatsNew := numStats - i
		p.mem[mc] = byte(numStatsNew)
		n0 := (numStats + 2) >> 1
		if numStatsNew == 0 {
			freq := (2*p.freq(stats) + escFreq - 1) / escFreq
			if freq > maxFreq/3 {
				freq = maxFreq / 3
			}
			p.mem[mc+1] = byte((uint32(p.mem[mc+1]) & flagPrevHigh) + hiBits3(uint32(p.mem[stats])))
			s = mc + 2
			p.copyState(s, stats)
			p.mem[s+1] = byte(freq)
			p.foundState = s
			p.insertNode(stats, p.u2i(n0))
			return
		}
		n1 := (numStatsNew + 2) >> 1
		if n0 != n1 {
			p.put32(mc+4, p.shrinkUnits(stats, n0, n1))
		}
	}
	p.put16(mc+2, sumFreq+escFreq-(escFreq>>1))
	p.mem[mc+1] |= flagRescaled
	p.foundState = p.stats(mc)
}

func (p *model8) makeEscFreq(numMasked1 uint32) (*see, uint32) {
	mc := p.minContext
	numStats := p.numStats(mc)
	if numStats == 0xFF {
		return &p.dummySee, 1
	}
	idx := b2u(p.summFreq(mc) > 11*(numStats+1)) +
		2*b2u(2*numStats < p.numStats(p.suffix(mc))+numMasked1) +
		uint32(p.mem[mc+1])
	sp := &p.see[int(p.ns2Indx[numStats+2])-3][idx]
	summ := uint32(sp.summ)
	r := summ >> sp.shift
	sp.summ = uint16(summ - r)
	return sp, r + b2u(r == 0)
}

func (p *model8) nextContext() {
	c := p.succ(p.foundState)
	if p.orderFall == 0 && c >= p.unitsStart {
		p.minContext, p.maxContext = c, c
	} else {
		p.updateModel()
	}
}

func (p *model8) update1() {
	s := p.foundState
	freq := p.freq(s) + 4
	mc := p.minContext
	p.put16(mc+2, p.summFreq(mc)+4)
	p.mem[s+1] = byte(freq)
	if freq > p.freq(s-6) {
		p.swapStates(s, s-6)
		s -= 6
		p.foundState = s
		if freq > maxFreq {
			p.rescale()
		}
	}
	p.nextContext()
}

func (p *model8) update1_0() {
	s := p.foundState
	mc := p.minContext
	freq := p.freq(s)
	summFreq := p.summFreq(mc)
	p.prevSuccess = b2u(2*freq >= summFreq)
	p.runLength += int32(p.prevSuccess)
	p.put16(mc+2, summFreq+4)
	freq += 4
	p.mem[s+1] = byte(freq)
	if freq > maxFreq {
		p.rescale()
	}
	p.nextContext()
}

func (p *model8) update2() {
	s := p.foundState
	freq := p.freq(s) + 4
	p.runLength = p.initRL
	mc := p.minContext
	p.put16(mc+2, p.summFreq(mc)+4)
	p.mem[s+1] = byte(freq)
	if freq > maxFreq {
		p.rescale()
	}
	p.updateModel()
}

// updateBin is the success path of a binary context.
func (p *model8) updateBin() {
	s := p.foundState
	freq := p.freq(s)
	p.prevSuccess = 1
	p.runLength++
	p.mem[s+1] = byte(freq + b2u(freq < 196))
	p.nextContext()
}

func (p *model8) binSummAt() *uint16 {
	mc := p.minContext
	f := p.freq(mc + 2)
	col := p.prevSuccess + uint32((p.runLength>>26)&0x20) +
		uint32(p.ns2bsIndx[p.numStats(p.suffix(mc))]) + uint32(p.mem[mc+1])
	return &p.binSumm[p.ns2Indx[f-1]][col]
}
