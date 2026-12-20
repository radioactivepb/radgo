package zstd

import (
	"encoding/binary"
	"math"
	"math/bits"
)

// seq is one sequence: litLen literals, then a match of matchLen bytes.
// offBase is the coded offset: 1..3 name repeat offsets, larger values
// are the offset plus 3.
type seq struct {
	litLen, matchLen, offBase uint32
}

var llCodeTable [64]uint8
var mlCodeTable [128]uint8
var predefLLc, predefMLc, predefOFc fseCTable

func init() {
	for v := range llCodeTable {
		c := 0
		for c+1 < len(llBase) && llBase[c+1] <= uint32(v) {
			c++
		}
		llCodeTable[v] = uint8(c)
	}
	for v := range mlCodeTable {
		c := 0
		for c+1 < len(mlBase) && mlBase[c+1]-3 <= uint32(v) {
			c++
		}
		mlCodeTable[v] = uint8(c)
	}
	predefLLc.build(llDefault, 6)
	predefMLc.build(mlDefault, 6)
	predefOFc.build(ofDefault, 5)
}

func llCode(ll uint32) uint8 {
	if ll < 64 {
		return llCodeTable[ll]
	}
	return uint8(bits.Len32(ll) - 1 + 19)
}

func mlCode(mlb uint32) uint8 {
	if mlb < 128 {
		return mlCodeTable[mlb]
	}
	return uint8(bits.Len32(mlb) - 1 + 36)
}

// blockState is the entropy and repeat-offset state carried from block to
// block within a frame. The "next" tables are filled while coding a block
// and committed only if the block is sent compressed.
type blockState struct {
	rep [3]uint32

	huff                      huffCTable
	huffValid                 bool
	ll, of, ml                fseCTable
	llValid, ofValid, mlValid bool

	nextHuff               huffCTable
	nextHuffUsed           bool
	nextLL, nextOF, nextML fseCTable

	lits []byte
	seqs []seq

	llCodes, ofCodes, mlCodes []uint8
}

// reset prepares for a new frame, from a dictionary if given.
func (b *blockState) reset(d *Dict) {
	b.rep = [3]uint32{1, 4, 8}
	b.huffValid, b.llValid, b.ofValid, b.mlValid = false, false, false, false
	if d == nil {
		return
	}
	for i := range b.rep {
		b.rep[i] = uint32(d.rep[i])
	}
	if d.entropy {
		b.huff = *d.huffEnc
		b.huffValid = true
		b.ll.build(d.llNorm, d.llLog)
		b.of.build(d.ofNorm, d.ofLog)
		b.ml.build(d.mlNorm, d.mlLog)
		b.llValid, b.ofValid, b.mlValid = true, true, true
	}
}

// addSeq records literals lit followed by a match at distance off of
// length ml, choosing the repeat-offset code and updating the repeat
// offsets exactly as the decoder will.
func (b *blockState) addSeq(lit []byte, off, ml uint32) {
	b.lits = append(b.lits, lit...)
	ll := uint32(len(lit))
	r := &b.rep
	var ob uint32
	if ll > 0 {
		switch off {
		case r[0]:
			ob = 1
		case r[1]:
			ob = 2
		case r[2]:
			ob = 3
		default:
			ob = off + 3
		}
	} else {
		switch off {
		case r[1]:
			ob = 1
		case r[2]:
			ob = 2
		case r[0] - 1:
			ob = 3
		default:
			ob = off + 3
		}
	}
	b.seqs = append(b.seqs, seq{litLen: ll, matchLen: ml, offBase: ob})
	b.updateRep(ob, ll)
}

func (b *blockState) updateRep(ob, ll uint32) {
	r := &b.rep
	if ob > 3 {
		r[2], r[1], r[0] = r[1], r[0], ob-3
		return
	}
	idx := ob - 1
	if ll == 0 {
		idx++
	}
	if idx == 0 {
		return
	}
	var off uint32
	if idx == 3 {
		off = r[0] - 1
	} else {
		off = r[idx]
	}
	if idx != 1 {
		r[2] = r[1]
	}
	r[1] = r[0]
	r[0] = off
}

// compressBlock codes the block's literals and sequences and returns the
// block body, or nil if a raw or RLE block would not be larger.
func (b *blockState) compressBlock(dst []byte, srcLen int) []byte {
	start := len(dst)
	dst = b.literalsSection(dst)
	dst = b.sequencesSection(dst)
	if len(dst)-start >= srcLen || len(dst)-start > maxBlockSize {
		return nil
	}
	return dst
}

// commit makes the tables used by the last compressBlock the previous
// tables for the next block.
func (b *blockState) commit() {
	if b.nextHuffUsed {
		b.huff = b.nextHuff
		b.huffValid = true
	}
	if len(b.seqs) > 0 {
		b.ll, b.nextLL = b.nextLL, b.ll
		b.of, b.nextOF = b.nextOF, b.of
		b.ml, b.nextML = b.nextML, b.ml
		b.llValid, b.ofValid, b.mlValid = true, true, true
	}
}

func rawLitHeader(dst []byte, typ byte, n int) []byte {
	switch {
	case n < 32:
		return append(dst, typ|byte(n)<<3)
	case n < 4096:
		return append(dst, typ|1<<2|byte(n)<<4, byte(n>>4))
	default:
		return append(dst, typ|3<<2|byte(n)<<4, byte(n>>4), byte(n>>12))
	}
}

func (b *blockState) literalsSection(dst []byte) []byte {
	b.nextHuffUsed = false
	lits := b.lits
	n := len(lits)
	if n == 0 {
		return rawLitHeader(dst, 0, 0)
	}
	var count [256]uint32
	for _, c := range lits {
		count[c]++
	}
	distinct := 0
	for _, c := range count {
		if c != 0 {
			distinct++
		}
	}
	if distinct == 1 {
		dst = rawLitHeader(dst, 1, n)
		return append(dst, lits[0])
	}
	raw := func() []byte {
		dst = rawLitHeader(dst, 0, n)
		return append(dst, lits...)
	}
	if n < 16 {
		return raw()
	}
	// candidate: a new table, or the previous one (treeless)
	b.nextHuff.build(&count)
	table := b.nextHuff.writeTable(nil)
	newCost := len(table)*8 + b.nextHuff.cost(&count)
	useRepeat := false
	if b.huffValid && b.huff.covers(&count) && b.huff.cost(&count) <= newCost {
		useRepeat = true
	}
	if table == nil && !useRepeat {
		return raw()
	}
	t := &b.nextHuff
	typ := byte(2)
	if useRepeat {
		t = &b.huff
		typ = 3
		table = nil
	}
	// encode streams after a placeholder header
	hdrAt := len(dst)
	dst = append(dst, 0, 0, 0, 0, 0)
	body := len(dst)
	dst = append(dst, table...)
	streams := 4
	if n < 256 {
		streams = 1
		dst = t.encodeStream(dst, lits)
	} else {
		seg := (n + 3) / 4
		jt := len(dst)
		dst = append(dst, 0, 0, 0, 0, 0, 0)
		for i := 0; i < 4; i++ {
			s0 := len(dst)
			dst = t.encodeStream(dst, lits[min(i*seg, n):min((i+1)*seg, n)])
			if i < 3 {
				sz := len(dst) - s0
				if sz > 0xFFFF {
					dst = dst[:hdrAt]
					return raw()
				}
				binary.LittleEndian.PutUint16(dst[jt+2*i:], uint16(sz))
			}
		}
	}
	comp := len(dst) - body
	var hl int
	var hdr uint64
	switch {
	case streams == 1 && n <= 1023 && comp <= 1023:
		hl, hdr = 3, uint64(n)|uint64(comp)<<10
		hdr = hdr<<4 | 0<<2
	case n <= 1023 && comp <= 1023:
		hl, hdr = 3, (uint64(n)|uint64(comp)<<10)<<4|1<<2
	case n <= 16383 && comp <= 16383:
		hl, hdr = 4, (uint64(n)|uint64(comp)<<14)<<4|2<<2
	case n <= 262143 && comp <= 262143:
		hl, hdr = 5, (uint64(n)|uint64(comp)<<18)<<4|3<<2
	default:
		dst = dst[:hdrAt]
		return raw()
	}
	if streams == 1 && hl != 3 {
		dst = dst[:hdrAt]
		return raw()
	}
	total := hl + comp
	rawSize := n + 1
	if n >= 32 {
		rawSize++
	}
	if n >= 4096 {
		rawSize++
	}
	if total >= rawSize-(rawSize>>6)-1 {
		dst = dst[:hdrAt]
		return raw()
	}
	hdr |= uint64(typ)
	// move the body up against the real header length
	copy(dst[hdrAt+hl:], dst[body:])
	dst = dst[:hdrAt+hl+comp]
	for i := 0; i < hl; i++ {
		dst[hdrAt+i] = byte(hdr >> (8 * i))
	}
	if !useRepeat {
		b.nextHuffUsed = true
	}
	return dst
}

func chooseTable(count []uint32, n int, maxSym int, maxLog uint, prev *fseCTable, prevValid bool, predef *fseCTable, next *fseCTable, dst []byte) (byte, []byte) {
	last := 0
	distinct := 0
	for s, c := range count {
		if c != 0 {
			last = s
			distinct++
		}
	}
	if distinct == 1 && n > 2 {
		next.setRLE(uint8(last))
		return 1, append(dst, uint8(last))
	}
	best := math.Inf(1)
	mode := byte(0)
	if predef.covers(count) {
		best = predef.cost(count)
	}
	if prevValid && prev.covers(count) {
		if c := prev.cost(count); c < best {
			best, mode = c, 3
		}
	}
	var hdr []byte
	var norm []int16
	var log uint
	if n > 2 || distinct > 1 {
		log = optimalLog(maxLog, n, last)
		norm = normalize(count[:last+1], n, log, false)
		hdr = writeNCount(nil, norm, log)
		var tmp fseCTable
		tmp.norm, tmp.log = norm, log
		if c := float64(len(hdr)*8) + tmp.cost(count[:last+1]); c < best {
			best, mode = c, 2
		}
	}
	if distinct == 1 && 8 < best {
		next.setRLE(uint8(last))
		return 1, append(dst, uint8(last))
	}
	switch mode {
	case 0:
		next.build(predef.norm, predef.log)
	case 2:
		next.build(norm, log)
		dst = append(dst, hdr...)
	case 3:
		next.rle, next.rleS, next.log = prev.rle, prev.rleS, prev.log
		if prev.rle {
			next.norm = next.norm[:0]
		} else {
			next.build(prev.norm, prev.log)
		}
	}
	return mode, dst
}

func (b *blockState) sequencesSection(dst []byte) []byte {
	ns := len(b.seqs)
	switch {
	case ns < 128:
		dst = append(dst, byte(ns))
	case ns < 0x7F00:
		dst = append(dst, byte(ns>>8)+128, byte(ns))
	default:
		dst = append(dst, 0xFF, byte(ns-0x7F00), byte((ns-0x7F00)>>8))
	}
	if ns == 0 {
		return dst
	}
	b.llCodes = b.llCodes[:0]
	b.ofCodes = b.ofCodes[:0]
	b.mlCodes = b.mlCodes[:0]
	var llCount [36]uint32
	var ofCount [32]uint32
	var mlCount [53]uint32
	for _, s := range b.seqs {
		l := llCode(s.litLen)
		o := uint8(bits.Len32(s.offBase) - 1)
		m := mlCode(s.matchLen - 3)
		b.llCodes = append(b.llCodes, l)
		b.ofCodes = append(b.ofCodes, o)
		b.mlCodes = append(b.mlCodes, m)
		llCount[l]++
		ofCount[o]++
		mlCount[m]++
	}
	modeAt := len(dst)
	dst = append(dst, 0)
	llMode, dst := chooseTable(llCount[:], ns, 35, 9, &b.ll, b.llValid, &predefLLc, &b.nextLL, dst)
	ofMode, dst := chooseTable(ofCount[:], ns, 31, 8, &b.of, b.ofValid, &predefOFc, &b.nextOF, dst)
	mlMode, dst := chooseTable(mlCount[:], ns, 52, 9, &b.ml, b.mlValid, &predefMLc, &b.nextML, dst)
	dst[modeAt] = llMode<<6 | ofMode<<4 | mlMode<<2

	bw := bitWriter{out: dst}
	var stLL, stOF, stML fseState
	n := ns - 1
	stML.init(&b.nextML, b.mlCodes[n])
	stOF.init(&b.nextOF, b.ofCodes[n])
	stLL.init(&b.nextLL, b.llCodes[n])
	b.seqExtra(&bw, n)
	for n--; n >= 0; n-- {
		stOF.encode(&bw, b.ofCodes[n])
		stML.encode(&bw, b.mlCodes[n])
		stLL.encode(&bw, b.llCodes[n])
		b.seqExtra(&bw, n)
	}
	stML.flush(&bw)
	stOF.flush(&bw)
	stLL.flush(&bw)
	return bw.close()
}

func (b *blockState) seqExtra(bw *bitWriter, n int) {
	s := b.seqs[n]
	lc, mc, oc := b.llCodes[n], b.mlCodes[n], b.ofCodes[n]
	bw.add(uint64(s.litLen-llBase[lc]), uint(llBits[lc]))
	bw.add(uint64(s.matchLen-mlBase[mc]), uint(mlBits[mc]))
	bw.add(uint64(s.offBase), uint(oc))
}
