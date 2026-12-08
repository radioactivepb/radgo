package brotli

import (
	"errors"
	"io"
	"math"
	"math/bits"
)

// WriterOptions configures a Writer. The zero value is quality 6 with a
// 4 MiB window.
type WriterOptions struct {
	// Quality is 1 (fastest) to 11 (smallest); 0 means 6.
	Quality int
	// LGWin is the window size log, 10 to 24; 0 means 22.
	LGWin int
}

// Writer compresses to a Brotli stream.
type Writer struct {
	w     io.Writer
	q     int
	lgwin uint

	e      encoder
	bw     bitWriter
	err    error
	closed bool
	header bool
}

// NewWriter returns a Writer compressing to w. Close it to end the stream.
func NewWriter(w io.Writer, opt *WriterOptions) (*Writer, error) {
	z := &Writer{}
	var o WriterOptions
	if opt != nil {
		o = *opt
	}
	if o.Quality == 0 {
		o.Quality = 6
	}
	if o.LGWin == 0 {
		o.LGWin = 22
	}
	if o.Quality < 1 || o.Quality > 11 {
		return nil, errors.New("brotli: quality out of range")
	}
	if o.LGWin < 10 || o.LGWin > 24 {
		return nil, errors.New("brotli: window out of range")
	}
	z.q, z.lgwin = o.Quality, uint(o.LGWin)
	z.e.init(z.q, z.lgwin)
	z.Reset(w)
	return z, nil
}

// Reset starts a new stream to w with the same options.
func (z *Writer) Reset(w io.Writer) {
	z.w = w
	z.err = nil
	z.closed = false
	z.header = false
	z.bw = bitWriter{out: z.bw.out[:0]}
	z.e.reset()
}

func (z *Writer) writeHeader() {
	z.header = true
	b := &z.bw
	switch {
	case z.lgwin == 16:
		b.write(0, 1)
	case z.lgwin == 17:
		b.write(1, 1)
		b.write(0, 3)
		b.write(0, 3)
	case z.lgwin > 17:
		b.write(1, 1)
		b.write(uint64(z.lgwin-17), 3)
	default:
		b.write(1, 1)
		b.write(0, 3)
		b.write(uint64(z.lgwin-8), 3)
	}
}

// Write compresses p.
func (z *Writer) Write(p []byte) (int, error) {
	if z.err != nil {
		return 0, z.err
	}
	if z.closed {
		return 0, errors.New("brotli: write after close")
	}
	n := len(p)
	for len(p) > 0 {
		k := z.e.add(p)
		p = p[k:]
		if z.e.pending() >= z.e.mbSize {
			if !z.header {
				z.writeHeader()
			}
			z.e.metaBlock(&z.bw, z.e.mbSize, false)
			if len(z.bw.out) >= 1<<16 {
				if err := z.flushOut(); err != nil {
					return n - len(p), err
				}
			}
		}
	}
	return n, nil
}

func (z *Writer) flushOut() error {
	if len(z.bw.out) == 0 {
		return nil
	}
	_, err := z.w.Write(z.bw.out)
	z.bw.out = z.bw.out[:0]
	if err != nil {
		z.err = err
	}
	return err
}

// Flush compresses pending data and writes it out on a byte boundary (an
// empty metadata block pads the stream), so a reader can decode
// everything written so far.
func (z *Writer) Flush() error {
	if z.err != nil || z.closed {
		return z.err
	}
	if !z.header {
		z.writeHeader()
	}
	for z.e.pending() > 0 {
		z.e.metaBlock(&z.bw, min(z.e.pending(), z.e.mbSize), false)
	}
	// empty metadata meta-block: ISLAST=0, MNIBBLES=3 (11), reserved 0,
	// MSKIPBYTES=0, then byte alignment
	z.bw.write(0, 1)
	z.bw.write(3, 2)
	z.bw.write(0, 1)
	z.bw.write(0, 2)
	z.bw.align()
	z.bw.flushBytes()
	return z.flushOut()
}

// Close ends the stream. It does not close the underlying writer.
func (z *Writer) Close() error {
	if z.err != nil || z.closed {
		return z.err
	}
	z.closed = true
	if !z.header {
		z.writeHeader()
	}
	for z.e.pending() > z.e.mbSize {
		z.e.metaBlock(&z.bw, z.e.mbSize, false)
	}
	if z.e.pending() > 0 {
		if !z.e.metaBlock(&z.bw, z.e.pending(), true) {
			z.bw.write(1, 1) // ISLAST
			z.bw.write(1, 1) // ISLASTEMPTY
		}
	} else {
		z.bw.write(1, 1)
		z.bw.write(1, 1)
	}
	z.bw.align()
	z.bw.flushBytes()
	return z.flushOut()
}

// Encode compresses src in one call.
func Encode(src []byte, opt *WriterOptions) ([]byte, error) {
	var o WriterOptions
	if opt != nil {
		o = *opt
	}
	if o.LGWin == 0 {
		// a window no larger than the input, as the reference encoder does
		o.LGWin = 22
		for o.LGWin > 10 && 1<<(o.LGWin-1)-16 >= len(src) {
			o.LGWin--
		}
	}
	aw := &appendWriter{}
	z, err := NewWriter(aw, &o)
	if err != nil {
		return nil, err
	}
	z.Write(src)
	if err := z.Close(); err != nil {
		return nil, err
	}
	return aw.b, nil
}

type appendWriter struct{ b []byte }

func (a *appendWriter) Write(p []byte) (int, error) {
	a.b = append(a.b, p...)
	return len(p), nil
}

// ---- encoder core ----

type command struct {
	insert int
	copy   int // copy length (dictionary word length); 0 for a final insert-only command
	dist   int // distance; for dictionary words the full distance code value
	dict   bool
	out    int // bytes the copy produces (differs from copy for dictionary words)
}

type encoder struct {
	q       int
	lgwin   uint
	maxBack int
	mbSize  int

	hist []byte
	base int64 // stream position of hist[0]
	pos  int   // hist[:pos] is coded
	dist [4]int

	m    *hashChain
	bt   *btMatcher // quality 10 and 11
	cmds []command

	mOff    []int32
	mAll    []optMatch
	nodes   []zNode
	dmCache []dictMatch

	// scratch for meta-block coding
	litCount  [][256]uint32
	cmdCount  [704]uint32
	distCount [64]uint32
	syms      []cmdSym
	lit       []prefixCode
	cmdCode   prefixCode
	distCode  prefixCode
}

type cmdSym struct {
	cmd                 uint16
	insExtra, copyExtra uint32
	insBits, copyBits   uint8
	dcode               uint8 // 0xff: none
	dExtra              uint32
	dBits               uint8
	dval                uint32 // distance code before prefix coding: 0-15 short codes, else distance+15
}

func (e *encoder) init(q int, lgwin uint) {
	e.q, e.lgwin = q, lgwin
	e.maxBack = 1<<lgwin - 16
	e.mbSize = 1 << 18
	if q <= 3 {
		e.mbSize = 1 << 16
	}
	if q >= 10 {
		e.bt = newBT(lgwin, 64<<(q-10), 325)
		e.mbSize = 1 << 20
	} else {
		e.m = newHashChain(q, lgwin)
	}
}

func (e *encoder) reset() {
	e.hist = e.hist[:0]
	e.base = 0
	e.pos = 0
	e.dist = [4]int{4, 11, 15, 16}
	if e.bt != nil {
		e.bt.reset()
	} else {
		e.m.reset()
	}
}

func (e *encoder) pending() int { return len(e.hist) - e.pos }

// add appends input, sliding the window first if needed, and returns how
// much it took.
func (e *encoder) add(p []byte) int {
	keep := 1 << e.lgwin
	if e.pos-keep >= max(keep, 4*e.mbSize) {
		delta := e.pos - keep
		copy(e.hist, e.hist[delta:])
		e.hist = e.hist[:len(e.hist)-delta]
		e.pos -= delta
		e.base += int64(delta)
		if e.bt != nil {
			e.bt.rebase(delta)
		} else {
			e.m.rebase(delta)
		}
	}
	k := min(len(p), e.mbSize)
	e.hist = append(e.hist, p[:k]...)
	return k
}

// maxDist is the largest copy distance at hist index i.
func (e *encoder) maxDist(i int) int {
	return int(min(int64(e.maxBack), e.base+int64(i)))
}

func insCode(n int) int {
	if n < 6 {
		return n
	}
	if n < 130 {
		nb := bits.Len(uint(n-2)) - 2
		return (nb << 1) + (n-2)>>nb + 2
	}
	if n < 2114 {
		return bits.Len(uint(n-66)) - 1 + 10
	}
	if n < 6210 {
		return 21
	}
	if n < 22594 {
		return 22
	}
	return 23
}

func copyCode(n int) int {
	if n < 10 {
		return n - 2
	}
	if n < 134 {
		nb := bits.Len(uint(n-6)) - 2
		return (nb << 1) + (n-6)>>nb + 4
	}
	if n < 2118 {
		return bits.Len(uint(n-70)) - 1 + 12
	}
	return 23
}

func cmdCode(ins, cp int, implicit bool) uint16 {
	low := uint16(ins&7)<<3 | uint16(cp&7)
	if implicit && ins < 8 && cp < 16 {
		if cp < 8 {
			return low
		}
		return 64 | low
	}
	var cell uint16
	switch {
	case ins < 8 && cp < 8:
		cell = 2
	case ins < 8 && cp < 16:
		cell = 3
	case ins < 16 && cp < 8:
		cell = 4
	case ins < 16 && cp < 16:
		cell = 5
	case ins < 8:
		cell = 6
	case cp < 8:
		cell = 7
	case ins < 16 && cp >= 16:
		cell = 8
	case cp < 16:
		cell = 9
	default:
		cell = 10
	}
	return cell<<6 | low
}

// distSymbol returns the distance code and extra bits for distance d
// (NPOSTFIX = NDIRECT = 0) given the last distances.
func distSymbol(d int, ring *[4]int, allowShort bool) (code int, extra uint32, nb uint8) {
	if allowShort {
		if d == ring[0] {
			return 0, 0, 0
		}
		for i := 1; i < 4; i++ {
			if d == ring[i] {
				return i, 0, 0
			}
		}
		for c := 4; c < 16; c++ {
			if int(shortDistance([4]int64{int64(ring[0]), int64(ring[1]), int64(ring[2]), int64(ring[3])}, c)) == d {
				return c, 0, 0
			}
		}
	}
	x := d + 3
	n := bits.Len(uint(x)) - 1 // >= 2
	nbits := n - 1
	prefix := (x >> nbits) & 1
	code = 16 + 2*(nbits-1) + prefix
	return code, uint32(x & (1<<nbits - 1)), uint8(nbits)
}

// metaBlock codes hist[pos:pos+n] as one meta-block and reports whether it
// was written as the last one (an uncompressed fallback never is).
func (e *encoder) metaBlock(b *bitWriter, n int, last bool) bool {
	start := e.pos
	end := start + n
	saveDist := e.dist
	e.cmds = e.cmds[:0]
	if e.bt != nil {
		e.parseOpt(start, end)
	} else {
		e.parse(start, end)
	}
	mk := b.mark()
	e.writeCompressed(b, start, end, last)
	if b.sinceBits(mk) <= 8*n+32 {
		e.pos = end
		return last
	}
	// stored is smaller
	b.rewind(mk)
	e.dist = saveDist
	b.write(0, 1) // ISLAST
	e.writeMLen(b, n)
	b.write(1, 1) // ISUNCOMPRESSED
	b.align()
	b.flushBytes()
	b.out = append(b.out, e.hist[start:end]...)
	e.pos = end
	return false
}

func (e *encoder) writeMLen(b *bitWriter, n int) {
	nib := 4
	for nib < 6 && (n-1)>>(4*nib) != 0 {
		nib++
	}
	b.write(uint64(nib-4), 2)
	b.write(uint64(n-1), uint(4*nib))
}

func writeVarNum(b *bitWriter, v int) {
	// v = count-1, 0..255
	if v == 0 {
		b.write(0, 1)
		return
	}
	nb := bits.Len(uint(v)) - 1
	b.write(1, 1)
	b.write(uint64(nb), 3)
	b.write(uint64(v-1<<nb), uint(nb))
}

const (
	modeLSB6 = iota
	modeMSB6
	modeUTF8
	modeSigned
)

// buildSyms turns e.cmds into coded symbols (NPOSTFIX = NDIRECT = 0) and
// counts commands and distances.
func (e *encoder) buildSyms() {
	ring := e.dist
	e.syms = e.syms[:0]
	clear(e.cmdCount[:])
	clear(e.distCount[:])
	for i := range e.cmds {
		c := &e.cmds[i]
		ic := insCode(c.insert)
		cpLen := c.copy
		if cpLen == 0 {
			cpLen = 2 // final insert-only command: the copy is never read
		}
		cc := copyCode(cpLen)
		s := cmdSym{
			insExtra: uint32(c.insert) - insLenOffset[ic], insBits: insLenExtra[ic],
			copyExtra: uint32(cpLen) - copyLenOffset[cc], copyBits: copyLenExtra[cc],
			dcode: 0xff,
		}
		implicit := false
		if c.copy > 0 {
			code, ex, nb := distSymbol(c.dist, &ring, !c.dict)
			s.dval = uint32(code)
			if code >= 16 {
				s.dval = uint32(c.dist + 15)
			}
			if code == 0 {
				implicit = true
			} else {
				s.dcode, s.dExtra, s.dBits = uint8(code), ex, nb
			}
			if !c.dict && code != 0 {
				ring = [4]int{c.dist, ring[0], ring[1], ring[2]}
			}
		} else {
			implicit = true
		}
		s.cmd = cmdCode(ic, cc, implicit)
		if s.cmd >= 128 && s.dcode == 0xff && c.copy > 0 {
			// explicit cell needed but distance is the last one: code 0
			s.dcode = 0
		}
		e.cmdCount[s.cmd]++
		if s.dcode != 0xff && c.copy > 0 {
			e.distCount[s.dcode]++
		}
		e.syms = append(e.syms, s)
	}
	e.dist = ring
}

func (e *encoder) writeCompressed(b *bitWriter, start, end int, last bool) {
	h := e.hist
	e.buildSyms()
	if e.q >= 10 {
		e.writeSplit(b, start, end, last)
		return
	}

	// literal contexts
	mode := modeUTF8
	ntrees := 1
	var cmap [64]uint8
	if e.q >= 5 {
		if !mostlyUTF8(h[start:end]) {
			mode = modeSigned
		}
		var ctxCount [64][256]uint32
		p := start
		for i, c := range e.cmds {
			_ = i
			for k := 0; k < c.insert; k++ {
				ctxCount[litContext(h, p, mode)][h[p]]++
				p++
			}
			p += c.out
		}
		ntrees = clusterContexts(&ctxCount, &cmap, e.q)
		if cap(e.litCount) < ntrees {
			e.litCount = make([][256]uint32, ntrees)
		}
		e.litCount = e.litCount[:ntrees]
		clear(e.litCount)
		for ctx := range ctxCount {
			t := cmap[ctx]
			for s, n := range ctxCount[ctx] {
				e.litCount[t][s] += n
			}
		}
	} else {
		if cap(e.litCount) < 1 {
			e.litCount = make([][256]uint32, 1)
		}
		e.litCount = e.litCount[:1]
		clear(e.litCount)
		p := start
		for _, c := range e.cmds {
			for k := 0; k < c.insert; k++ {
				e.litCount[0][h[p]]++
				p++
			}
			p += c.out
		}
	}
	if cap(e.lit) < ntrees {
		e.lit = make([]prefixCode, ntrees)
	}
	e.lit = e.lit[:ntrees]
	for t := range e.lit {
		e.lit[t].build(e.litCount[t][:])
	}
	e.cmdCode.build(e.cmdCount[:])
	e.distCode.build(e.distCount[:])

	// header
	b.write(boolBit(last), 1)
	if last {
		b.write(0, 1) // ISLASTEMPTY
	}
	e.writeMLen(b, end-start)
	if !last {
		b.write(0, 1) // ISUNCOMPRESSED
	}
	writeVarNum(b, 0) // NBLTYPESL
	writeVarNum(b, 0) // NBLTYPESI
	writeVarNum(b, 0) // NBLTYPESD
	b.write(0, 2)     // NPOSTFIX
	b.write(0, 4)     // NDIRECT
	b.write(uint64(mode), 2)
	writeVarNum(b, ntrees-1)
	if ntrees > 1 {
		writeContextMap(b, cmap[:], ntrees)
	}
	writeVarNum(b, 0) // NTREESD
	for t := range e.lit {
		e.lit[t].store(b, 256)
	}
	e.cmdCode.store(b, 704)
	e.distCode.store(b, 64)

	// commands
	p := start
	for i, c := range e.cmds {
		s := &e.syms[i]
		e.cmdCode.put(b, int(s.cmd))
		b.write(uint64(s.insExtra), uint(s.insBits))
		b.write(uint64(s.copyExtra), uint(s.copyBits))
		for k := 0; k < c.insert; k++ {
			t := 0
			if ntrees > 1 {
				t = int(cmap[litContext(h, p, mode)])
			}
			e.lit[t].put(b, int(h[p]))
			p++
		}
		if c.copy == 0 {
			break
		}
		if s.dcode != 0xff {
			e.distCode.put(b, int(s.dcode))
			b.write(uint64(s.dExtra), uint(s.dBits))
		}
		p += c.out
	}
}

func boolBit(v bool) uint64 {
	if v {
		return 1
	}
	return 0
}

func litContext(h []byte, p int, mode int) uint8 {
	var p1, p2 byte
	if p > 0 {
		p1 = h[p-1]
	}
	if p > 1 {
		p2 = h[p-2]
	}
	m := mode * 512
	return contextLUT[m+int(p1)] | contextLUT[m+256+int(p2)]
}

func mostlyUTF8(b []byte) bool {
	ok := 0
	for i := 0; i < len(b); {
		c := b[i]
		n := 1
		switch {
		case c < 0x80:
		case c&0xE0 == 0xC0 && i+1 < len(b) && b[i+1]&0xC0 == 0x80:
			n = 2
		case c&0xF0 == 0xE0 && i+2 < len(b) && b[i+1]&0xC0 == 0x80 && b[i+2]&0xC0 == 0x80:
			n = 3
		case c&0xF8 == 0xF0 && i+3 < len(b) && b[i+1]&0xC0 == 0x80 && b[i+2]&0xC0 == 0x80 && b[i+3]&0xC0 == 0x80:
			n = 4
		default:
			i++
			continue
		}
		ok += n
		i += n
	}
	return float64(ok) >= 0.75*float64(len(b))
}

// entropy estimates the bits to code a histogram with its own prefix code,
// plus an allowance for storing the code.
func entropy(h *[256]uint32) float64 {
	var total uint32
	used := 0
	for _, n := range h {
		total += n
		if n != 0 {
			used++
		}
	}
	if total == 0 {
		return 0
	}
	bitsSum := 0.0
	lt := math.Log2(float64(total))
	for _, n := range h {
		if n != 0 {
			bitsSum += float64(n) * (lt - math.Log2(float64(n)))
		}
	}
	return bitsSum + float64(used)*3 + 20
}

// clusterContexts merges the 64 literal context histograms into a few
// prefix codes, greedily joining the pair that saves the most bits.
func clusterContexts(ctx *[64][256]uint32, cmap *[64]uint8, q int) int {
	type cl struct {
		h    [256]uint32
		cost float64
		live bool
	}
	cls := make([]cl, 64)
	for i := range cls {
		cls[i].h = ctx[i]
		cls[i].cost = entropy(&cls[i].h)
		cls[i].live = true
		cmap[i] = uint8(i)
	}
	empty := func(i int) bool {
		for _, n := range cls[i].h {
			if n != 0 {
				return false
			}
		}
		return true
	}
	// empty contexts join cluster 0 for free
	owner := make([]int, 64)
	for i := range owner {
		owner[i] = i
	}
	first := -1
	for i := range cls {
		if empty(i) {
			cls[i].live = false
			owner[i] = -1
		} else if first < 0 {
			first = i
		}
	}
	if first < 0 {
		clear(cmap[:])
		return 1
	}
	maxTrees := 16
	if q >= 9 {
		maxTrees = 64
	}
	var tmp [256]uint32
	saving := func(a, b int) float64 {
		for s := range tmp {
			tmp[s] = cls[a].h[s] + cls[b].h[s]
		}
		return cls[a].cost + cls[b].cost - entropy(&tmp)
	}
	var save [64][64]float64
	for a := range cls {
		for bb := a + 1; bb < 64; bb++ {
			if cls[a].live && cls[bb].live {
				save[a][bb] = saving(a, bb)
			}
		}
	}
	live := 0
	for i := range cls {
		if cls[i].live {
			live++
		}
	}
	for live > 1 {
		ba, bb, best := -1, -1, math.Inf(-1)
		for a := range cls {
			if !cls[a].live {
				continue
			}
			for c := a + 1; c < 64; c++ {
				if cls[c].live && save[a][c] > best {
					ba, bb, best = a, c, save[a][c]
				}
			}
		}
		if best <= 0 && live <= maxTrees {
			break
		}
		for s := range cls[ba].h {
			cls[ba].h[s] += cls[bb].h[s]
		}
		cls[ba].cost = entropy(&cls[ba].h)
		cls[bb].live = false
		for i := range owner {
			if owner[i] == bb {
				owner[i] = ba
			}
		}
		live--
		for c := range cls {
			if c != ba && cls[c].live {
				x, y := min(c, ba), max(c, ba)
				save[x][y] = saving(x, y)
			}
		}
	}
	// number clusters in order of first use
	id := map[int]uint8{}
	for i := range owner {
		o := owner[i]
		if o < 0 {
			cmap[i] = 0
			continue
		}
		if _, ok := id[o]; !ok {
			id[o] = uint8(len(id))
		}
		cmap[i] = id[o]
	}
	return max(1, len(id))
}

func writeContextMap(b *bitWriter, cmap []uint8, ntrees int) {
	// move-to-front, then run-length code the zeros
	var mtf [256]uint8
	for i := range mtf {
		mtf[i] = uint8(i)
	}
	v := make([]int, len(cmap))
	for i, c := range cmap {
		j := 0
		for mtf[j] != c {
			j++
		}
		v[i] = j
		copy(mtf[1:j+1], mtf[:j])
		mtf[0] = c
	}
	maxRun := 0
	for i := 0; i < len(v); {
		if v[i] != 0 {
			i++
			continue
		}
		r := 0
		for i < len(v) && v[i] == 0 {
			r++
			i++
		}
		maxRun = max(maxRun, r)
	}
	rleMax := 0
	if maxRun >= 2 {
		rleMax = min(bits.Len(uint(maxRun))-1, 16)
	}
	type sym struct {
		s     int
		extra int
	}
	var syms []sym
	for i := 0; i < len(v); {
		if v[i] != 0 {
			syms = append(syms, sym{v[i] + rleMax, 0})
			i++
			continue
		}
		r := 0
		for i < len(v) && v[i] == 0 {
			r++
			i++
		}
		for r > 0 {
			if r == 1 || rleMax == 0 {
				syms = append(syms, sym{0, 0})
				r--
				continue
			}
			s := min(bits.Len(uint(r))-1, rleMax)
			take := min(r, 2<<s-1)
			syms = append(syms, sym{s, take - 1<<s})
			r -= take
		}
	}
	count := make([]uint32, ntrees+rleMax)
	for _, s := range syms {
		count[s.s]++
	}
	var pc prefixCode
	pc.build(count)
	if rleMax > 0 {
		b.write(1, 1)
		b.write(uint64(rleMax-1), 4)
	} else {
		b.write(0, 1)
	}
	pc.store(b, ntrees+rleMax)
	for _, s := range syms {
		pc.put(b, s.s)
		if s.s > 0 && s.s <= rleMax {
			b.write(uint64(s.extra), uint(s.s))
		}
	}
	b.write(1, 1) // IMTF
}
