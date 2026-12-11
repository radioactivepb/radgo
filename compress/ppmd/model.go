// Package ppmd implements PPMd variant H (PPMdH) with the range coder used
// by 7-Zip (method 030401), and PPMd variant I revision 1 (PPMdI) with the
// carry-less range coder used by ZIP method 98 (NewReaderI, NewWriterI),
// as encoders and decoders.
//
// The model is a port of 7-Zip's public-domain Ppmd7.c (Igor Pavlov,
// based on Dmitry Shkarin's PPMd var.H). It keeps the original memory
// layout in one byte arena, because the model's behaviour when the arena
// fills up depends on that layout, and the encoder and decoder must agree
// with 7-Zip's to the byte.
//
//	packed, props, err := ppmd.Encode(data, &ppmd.WriterOptions{Level: 9})
//	...
//	data, err = ppmd.Decode(packed, int(props[0]), binary.LittleEndian.Uint32(props[1:]), size)
//
// Writer options are passed by pointer; nil means level 5. The decoder's
// parameters (order, memory size, restore method and size) are format
// parameters that must match the encoder's. Readers allocate the model's
// whole memory size up front, up to MaxMemSize (about 4 GiB) for variant H,
// so callers decoding untrusted streams must check memSize against a limit
// of their own before calling NewReader, NewReaderProps or NewReaderI.
//
// # Status
//
// Stable: inside the v1 compatibility promise (API.md, "Stability and
// experimental packages").
package ppmd

import "encoding/binary"

const (
	// MinOrder and MaxOrder bound the model order.
	MinOrder = 2
	MaxOrder = 64
	// MinMemSize and MaxMemSize bound the model's memory size in bytes.
	MinMemSize = 1 << 11
	MaxMemSize = 0xFFFFFFFF - 12*3

	intBits    = 7
	periodBits = 7
	binScale   = 1 << (intBits + periodBits)
	numIndexes = 4 + 4 + 4 + (128+3-1*4-2*4-3*4)/4
	maxFreq    = 124
	unitSize   = 12
)

var (
	kExpEscape  = [16]byte{25, 14, 9, 7, 5, 5, 4, 4, 4, 3, 3, 3, 2, 2, 2, 2}
	kInitBinEsc = [8]uint16{0x3CDD, 0x1F3F, 0x59BF, 0x48F3, 0x64A1, 0x5ABC, 0x6632, 0x6051}
)

type see struct {
	summ  uint16
	shift uint8
	count uint8
}

func (s *see) update() {
	if s.shift < periodBits {
		s.count--
		if s.count == 0 {
			s.summ <<= 1
			s.count = uint8(3 << s.shift)
			s.shift++
		}
	}
}

// model is CPpmd7. All references are byte offsets into mem; 0 is nil.
//
// Context record (12 bytes): NumStats u16 @0, SummFreq u16 @2 (or the
// single state's Symbol, Freq), Stats u32 @4 (or the single state's
// successor), Suffix u32 @8. State (6 bytes): Symbol @0, Freq @1,
// Successor u32 @2.
type model struct {
	mem         []byte
	size        uint32
	alignOffset uint32

	minContext, maxContext uint32
	foundState             uint32
	orderFall, initEsc     uint32
	prevSuccess, maxOrder  uint32
	hiBitsFlag             uint32
	runLength, initRL      int32

	glueCount                        uint32
	text, unitsStart, loUnit, hiUnit uint32

	indx2Units [numIndexes + 2]byte
	units2Indx [128]byte
	freeList   [numIndexes]uint32
	ns2bsIndx  [256]byte
	ns2Indx    [256]byte
	dummySee   see
	see        [25][16]see
	binSumm    [128][64]uint16

	charMask [256]byte
}

func b2u(b bool) uint32 {
	if b {
		return 1
	}
	return 0
}

func newModel(memSize uint32, order int) *model {
	p := &model{}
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
	for ; i < 3; i++ {
		p.ns2Indx[i] = byte(i)
	}
	for m, k := i, 1; i < 256; i++ {
		p.ns2Indx[i] = byte(m)
		if k--; k == 0 {
			m++
			k = m - 2
		}
	}
	p.alignOffset = (4 - memSize) & 3
	p.size = memSize
	p.mem = make([]byte, uint64(p.alignOffset)+uint64(memSize))
	p.maxOrder = uint32(order)
	p.restartModel()
	return p
}

func (p *model) u16(o uint32) uint32      { return uint32(binary.LittleEndian.Uint16(p.mem[o:])) }
func (p *model) put16(o, v uint32)        { binary.LittleEndian.PutUint16(p.mem[o:], uint16(v)) }
func (p *model) u32(o uint32) uint32      { return binary.LittleEndian.Uint32(p.mem[o:]) }
func (p *model) put32(o, v uint32)        { binary.LittleEndian.PutUint32(p.mem[o:], v) }
func (p *model) numStats(c uint32) uint32 { return p.u16(c) }
func (p *model) summFreq(c uint32) uint32 { return p.u16(c + 2) }
func (p *model) stats(c uint32) uint32    { return p.u32(c + 4) }
func (p *model) suffix(c uint32) uint32   { return p.u32(c + 8) }
func (p *model) freq(s uint32) uint32     { return uint32(p.mem[s+1]) }
func (p *model) succ(s uint32) uint32     { return p.u32(s + 2) }

func (p *model) i2u(i uint32) uint32  { return uint32(p.indx2Units[i]) }
func (p *model) u2i(nu uint32) uint32 { return uint32(p.units2Indx[nu-1]) }

func (p *model) copyState(dst, src uint32) { copy(p.mem[dst:dst+6], p.mem[src:src+6]) }

func (p *model) swapStates(s uint32) {
	var t [6]byte
	copy(t[:], p.mem[s:s+6])
	copy(p.mem[s:s+6], p.mem[s-6:s])
	copy(p.mem[s-6:s], t[:])
}

// ---------- allocator ----------

func (p *model) insertNode(node, indx uint32) {
	p.put32(node, p.freeList[indx])
	p.freeList[indx] = node
}

func (p *model) removeNode(indx uint32) uint32 {
	node := p.freeList[indx]
	p.freeList[indx] = p.u32(node)
	return node
}

func (p *model) splitBlock(ptr, oldIndx, newIndx uint32) {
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

// Free-node layout during glueFreeBlocks: Stamp u16 @0 (0 = free),
// NU u16 @2, Next u32 @4.
func (p *model) glueFreeBlocks() {
	p.glueCount = 255
	if p.loUnit != p.hiUnit {
		p.put16(p.loUnit, 1)
	}
	var n uint32
	for i := uint32(0); i < numIndexes; i++ {
		nu := p.i2u(i)
		next := p.freeList[i]
		p.freeList[i] = 0
		for next != 0 {
			tmp := next
			next = p.u32(tmp)
			p.put16(tmp, 0)
			p.put16(tmp+2, nu)
			p.put32(tmp+4, n)
			n = tmp
		}
	}
	head := n
	prev := uint32(0) // offset of the Next field to patch; 0 means head
	for n != 0 {
		node := n
		nu := p.u16(node + 2)
		n = p.u32(node + 4)
		if nu == 0 {
			if prev == 0 {
				head = n
			} else {
				p.put32(prev, n)
			}
			continue
		}
		prev = node + 4
		for {
			node2 := node + nu*unitSize
			nu += p.u16(node2 + 2)
			if p.u16(node2) != 0 || nu >= 0x10000 {
				break
			}
			p.put16(node+2, nu)
			p.put16(node2+2, 0)
		}
	}
	for n = head; n != 0; {
		node := n
		nu := p.u16(node + 2)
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

func (p *model) allocUnitsRare(indx uint32) uint32 {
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

func (p *model) allocUnits(indx uint32) uint32 {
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

// ---------- model ----------

func (p *model) restartModel() {
	p.freeList = [numIndexes]uint32{}
	p.text = p.alignOffset
	p.hiUnit = p.text + p.size
	p.unitsStart = p.hiUnit - p.size/8/unitSize*7*unitSize
	p.loUnit = p.unitsStart
	p.glueCount = 0
	p.orderFall = p.maxOrder
	rl := p.maxOrder
	if rl > 12 {
		rl = 12
	}
	p.initRL = -int32(rl) - 1
	p.runLength = p.initRL
	p.prevSuccess = 0

	p.hiUnit -= unitSize
	mc := p.hiUnit
	s := p.loUnit
	p.loUnit += 256 / 2 * unitSize
	p.maxContext, p.minContext = mc, mc
	p.foundState = s
	p.put16(mc, 256)
	p.put16(mc+2, 256+1)
	p.put32(mc+4, s)
	p.put32(mc+8, 0)
	for i := uint32(0); i < 256; i++ {
		o := s + 6*i
		p.mem[o] = byte(i)
		p.mem[o+1] = 1
		p.put32(o+2, 0)
	}
	for i := range p.binSumm {
		for k := 0; k < 8; k++ {
			val := uint16(binScale - uint32(kInitBinEsc[k])/uint32(i+2))
			for m := 0; m < 64; m += 8 {
				p.binSumm[i][k+m] = val
			}
		}
	}
	for i := range p.see {
		summ := uint16((5*i + 10) << (periodBits - 4))
		for k := range p.see[i] {
			p.see[i][k] = see{summ: summ, shift: periodBits - 4, count: 4}
		}
	}
	p.dummySee = see{summ: 0, shift: periodBits, count: 64}
}

func (p *model) createSuccessors() uint32 {
	c := p.minContext
	upBranch := p.succ(p.foundState)
	var ps [MaxOrder]uint32
	numPs := 0
	if p.orderFall != 0 {
		ps[numPs] = p.foundState
		numPs++
	}
	for p.suffix(c) != 0 {
		c = p.suffix(c)
		var s uint32
		if p.numStats(c) != 1 {
			sym := p.mem[p.foundState]
			for s = p.stats(c); p.mem[s] != sym; s += 6 {
			}
		} else {
			s = c + 2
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
	newSym := p.mem[upBranch]
	upBranch++
	var newFreq byte
	if p.numStats(c) == 1 {
		newFreq = p.mem[c+3]
	} else {
		s := p.stats(c)
		for p.mem[s] != newSym {
			s += 6
		}
		cf := p.freq(s) - 1
		s0 := p.summFreq(c) - p.numStats(c) - cf
		var v uint32
		if 2*cf <= s0 {
			v = b2u(5*cf > s0)
		} else {
			v = (2*cf+s0-1)/(2*s0) + 1
		}
		newFreq = byte(1 + v)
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
		p.put16(c1, 1)
		p.mem[c1+2] = newSym
		p.mem[c1+3] = newFreq
		p.put32(c1+4, upBranch)
		p.put32(c1+8, c)
		numPs--
		p.put32(ps[numPs]+2, c1)
		c = c1
		if numPs == 0 {
			break
		}
	}
	return c
}

func (p *model) updateModel() {
	fs := p.foundState
	fsSym := p.mem[fs]
	if p.freq(fs) < maxFreq/4 && p.suffix(p.minContext) != 0 {
		c := p.suffix(p.minContext)
		if p.numStats(c) == 1 {
			if s := c + 2; p.mem[s+1] < 32 {
				p.mem[s+1]++
			}
		} else {
			s := p.stats(c)
			if p.mem[s] != fsSym {
				for {
					s += 6
					if p.mem[s] == fsSym {
						break
					}
				}
				if p.mem[s+1] >= p.mem[s-6+1] {
					p.swapStates(s)
					s -= 6
				}
			}
			if p.mem[s+1] < maxFreq-9 {
				p.mem[s+1] += 2
				p.put16(c+2, p.summFreq(c)+2)
			}
		}
	}

	if p.orderFall == 0 {
		mc := p.createSuccessors()
		p.minContext, p.maxContext = mc, mc
		if mc == 0 {
			p.restartModel()
			return
		}
		p.put32(p.foundState+2, mc)
		return
	}

	p.mem[p.text] = fsSym
	p.text++
	if p.text >= p.unitsStart {
		p.restartModel()
		return
	}
	maxSuccessor := p.text
	minSuccessor := p.succ(p.foundState)
	if minSuccessor != 0 {
		if minSuccessor <= maxSuccessor {
			cs := p.createSuccessors()
			if cs == 0 {
				p.restartModel()
				return
			}
			minSuccessor = cs
		}
		p.orderFall--
		if p.orderFall == 0 {
			maxSuccessor = minSuccessor
			if p.maxContext != p.minContext {
				p.text--
			}
		}
	} else {
		p.put32(p.foundState+2, maxSuccessor)
		minSuccessor = p.minContext
	}

	mc := p.minContext
	c := p.maxContext
	p.minContext, p.maxContext = minSuccessor, minSuccessor
	if c == mc {
		return
	}
	ns := p.numStats(mc)
	s0 := p.summFreq(mc) - ns - (p.freq(p.foundState) - 1)
	for {
		ns1 := p.numStats(c)
		var sum uint32
		if ns1 != 1 {
			if ns1&1 == 0 {
				oldNU := ns1 >> 1
				i := p.u2i(oldNU)
				if i != p.u2i(oldNU+1) {
					ptr := p.allocUnits(i + 1)
					if ptr == 0 {
						p.restartModel()
						return
					}
					oldPtr := p.stats(c)
					copy(p.mem[ptr:ptr+oldNU*unitSize], p.mem[oldPtr:oldPtr+oldNU*unitSize])
					p.insertNode(oldPtr, i)
					p.put32(c+4, ptr)
				}
			}
			sum = p.summFreq(c)
			sum += b2u(2*ns1 < ns) + 2*(b2u(4*ns1 <= ns)&b2u(sum <= 8*ns1))
		} else {
			s := p.allocUnits(0)
			if s == 0 {
				p.restartModel()
				return
			}
			freq := uint32(p.mem[c+3])
			p.mem[s] = p.mem[c+2]
			copy(p.mem[s+2:s+6], p.mem[c+4:c+8])
			p.put32(c+4, s)
			if freq < maxFreq/4-1 {
				freq <<= 1
			} else {
				freq = maxFreq - 4
			}
			p.mem[s+1] = byte(freq)
			sum = freq + p.initEsc + b2u(ns > 3)
		}
		s := p.stats(c) + ns1*6
		cf := 2 * (sum + 6) * p.freq(p.foundState)
		sf := s0 + sum
		p.mem[s] = fsSym
		p.put16(c, ns1+1)
		p.put32(s+2, maxSuccessor)
		if cf < 6*sf {
			cf = 1 + b2u(cf > sf) + b2u(cf >= 4*sf)
			sum += 3
		} else {
			cf = 4 + b2u(cf >= 9*sf) + b2u(cf >= 12*sf) + b2u(cf >= 15*sf)
			sum += cf
		}
		p.put16(c+2, sum)
		p.mem[s+1] = byte(cf)
		c = p.suffix(c)
		if c == mc {
			break
		}
	}
}

func (p *model) rescale() {
	mc := p.minContext
	stats := p.stats(mc)
	s := p.foundState
	if s != stats {
		var t [6]byte
		copy(t[:], p.mem[s:s+6])
		for {
			p.copyState(s, s-6)
			s -= 6
			if s == stats {
				break
			}
		}
		copy(p.mem[s:s+6], t[:])
	}
	sumFreq := p.freq(s)
	escFreq := p.summFreq(mc) - sumFreq
	adder := b2u(p.orderFall != 0)
	sumFreq = (sumFreq + 4 + adder) >> 1
	i := p.numStats(mc) - 1
	p.mem[s+1] = byte(sumFreq)
	for {
		s += 6
		freq := p.freq(s)
		escFreq -= freq
		freq = (freq + adder) >> 1
		sumFreq += freq
		p.mem[s+1] = byte(freq)
		if freq > p.freq(s-6) {
			var t [6]byte
			copy(t[:], p.mem[s:s+6])
			s1 := s
			for {
				p.copyState(s1, s1-6)
				s1 -= 6
				if s1 == stats || freq <= p.freq(s1-6) {
					break
				}
			}
			copy(p.mem[s1:s1+6], t[:])
		}
		i--
		if i == 0 {
			break
		}
	}
	if p.mem[s+1] == 0 {
		i = 0
		for {
			i++
			s -= 6
			if p.mem[s+1] != 0 {
				break
			}
		}
		escFreq += i
		numStats := p.numStats(mc)
		numStatsNew := numStats - i
		p.put16(mc, numStatsNew)
		n0 := (numStats + 1) >> 1
		if numStatsNew == 1 {
			freq := p.freq(stats)
			for {
				escFreq >>= 1
				freq = (freq + 1) >> 1
				if escFreq <= 1 {
					break
				}
			}
			s = mc + 2
			p.copyState(s, stats)
			p.mem[s+1] = byte(freq)
			p.foundState = s
			p.insertNode(stats, p.u2i(n0))
			return
		}
		n1 := (numStatsNew + 1) >> 1
		if n0 != n1 {
			i0, i1 := p.u2i(n0), p.u2i(n1)
			if i0 != i1 {
				if p.freeList[i1] != 0 {
					ptr := p.removeNode(i1)
					p.put32(mc+4, ptr)
					copy(p.mem[ptr:ptr+n1*unitSize], p.mem[stats:stats+n1*unitSize])
					p.insertNode(stats, i0)
				} else {
					p.splitBlock(stats, i0, i1)
				}
			}
		}
	}
	p.put16(mc+2, sumFreq+escFreq-(escFreq>>1))
	p.foundState = p.stats(mc)
}

func (p *model) makeEscFreq(numMasked uint32) (*see, uint32) {
	mc := p.minContext
	numStats := p.numStats(mc)
	if numStats == 256 {
		return &p.dummySee, 1
	}
	nonMasked := numStats - numMasked
	idx := b2u(nonMasked < p.numStats(p.suffix(mc))-numStats) +
		2*b2u(p.summFreq(mc) < 11*numStats) +
		4*b2u(numMasked > nonMasked) + p.hiBitsFlag
	sp := &p.see[p.ns2Indx[nonMasked-1]][idx]
	summ := uint32(sp.summ)
	r := summ >> sp.shift
	sp.summ = uint16(summ - r)
	return sp, r + b2u(r == 0)
}

func (p *model) nextContext() {
	c := p.succ(p.foundState)
	if p.orderFall == 0 && c > p.text {
		p.minContext, p.maxContext = c, c
	} else {
		p.updateModel()
	}
}

func (p *model) update1() {
	s := p.foundState
	freq := p.freq(s) + 4
	mc := p.minContext
	p.put16(mc+2, p.summFreq(mc)+4)
	p.mem[s+1] = byte(freq)
	if freq > p.freq(s-6) {
		p.swapStates(s)
		s -= 6
		p.foundState = s
		if freq > maxFreq {
			p.rescale()
		}
	}
	p.nextContext()
}

func (p *model) update1_0() {
	s := p.foundState
	mc := p.minContext
	freq := p.freq(s)
	summFreq := p.summFreq(mc)
	p.prevSuccess = b2u(2*freq > summFreq)
	p.runLength += int32(p.prevSuccess)
	p.put16(mc+2, summFreq+4)
	freq += 4
	p.mem[s+1] = byte(freq)
	if freq > maxFreq {
		p.rescale()
	}
	p.nextContext()
}

func (p *model) update2() {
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

// updateBin is the model update after a hit in a binary context.
func (p *model) updateBin(s uint32) {
	freq := p.freq(s)
	c := p.succ(s)
	p.foundState = s
	p.prevSuccess = 1
	p.runLength++
	if freq < 128 {
		p.mem[s+1] = byte(freq + 1)
	}
	if p.orderFall == 0 && c > p.text {
		p.minContext, p.maxContext = c, c
	} else {
		p.updateModel()
	}
}

func hiBitsFlag3(sym byte) uint32 { return ((uint32(sym) + 0xC0) >> (8 - 3)) & (1 << 3) }
func hiBitsFlag4(sym byte) uint32 { return ((uint32(sym) + 0xC0) >> (8 - 4)) & (1 << 4) }

func (p *model) binSummAt() *uint16 {
	mc := p.minContext
	p.hiBitsFlag = hiBitsFlag3(p.mem[p.foundState])
	idx := p.prevSuccess + uint32((p.runLength>>26)&0x20) +
		uint32(p.ns2bsIndx[p.numStats(p.suffix(mc))-1]) +
		hiBitsFlag4(p.mem[mc+2]) + p.hiBitsFlag
	return &p.binSumm[uint32(p.mem[mc+3])-1][idx]
}

func (p *model) resetMask() {
	for i := range p.charMask {
		p.charMask[i] = 0xFF
	}
}

// maskAll masks every symbol of context c.
func (p *model) maskAll(c uint32) {
	s := p.stats(c)
	for n := p.numStats(c); n > 0; n-- {
		p.charMask[p.mem[s]] = 0
		s += 6
	}
}

// maskedSum returns the summed frequencies of the unmasked symbols of c.
func (p *model) maskedSum(c uint32) uint32 {
	s := p.stats(c)
	var sum uint32
	for n := p.numStats(c); n > 0; n-- {
		sum += p.freq(s) & uint32(p.charMask[p.mem[s]])
		s += 6
	}
	return sum
}

func getMean(summ uint32) uint32 { return (summ + 1<<(periodBits-2)) >> periodBits }
