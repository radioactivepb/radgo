package ppmd

import (
	"bufio"
	"errors"
	"io"
)

type rangeEncoder struct {
	low       uint64
	rng       uint32
	cache     byte
	cacheSize uint64
	w         *bufio.Writer
}

func (rc *rangeEncoder) init() {
	rc.low = 0
	rc.rng = 0xFFFFFFFF
	rc.cache = 0
	rc.cacheSize = 1
}

func (rc *rangeEncoder) shiftLow() {
	if uint32(rc.low) < 0xFF000000 || rc.low>>32 != 0 {
		temp := rc.cache
		for {
			rc.w.WriteByte(temp + byte(rc.low>>32))
			temp = 0xFF
			rc.cacheSize--
			if rc.cacheSize == 0 {
				break
			}
		}
		rc.cache = byte(uint32(rc.low) >> 24)
	}
	rc.cacheSize++
	rc.low = uint64(uint32(rc.low) << 8)
}

func (rc *rangeEncoder) norm() {
	if rc.rng < kTop {
		rc.rng <<= 8
		rc.shiftLow()
		if rc.rng < kTop {
			rc.rng <<= 8
			rc.shiftLow()
		}
	}
}

func (rc *rangeEncoder) encode(start, size uint32) {
	rc.low += uint64(start * rc.rng)
	rc.rng *= size
}

func (rc *rangeEncoder) flush() {
	for i := 0; i < 5; i++ {
		rc.shiftLow()
	}
}

// encodeSymbol encodes sym, or the end marker if sym is -1.
func (p *model) encodeSymbol(rc *rangeEncoder, sym int) {
	mc := p.minContext
	if p.numStats(mc) != 1 {
		s := p.stats(mc)
		rc.rng /= p.summFreq(mc)
		if int(p.mem[s]) == sym {
			rc.encode(0, p.freq(s))
			rc.norm()
			p.foundState = s
			p.update1_0()
			return
		}
		p.prevSuccess = 0
		sum := p.freq(s)
		for i := p.numStats(mc) - 1; i > 0; i-- {
			s += 6
			if int(p.mem[s]) == sym {
				rc.encode(sum, p.freq(s))
				rc.norm()
				p.foundState = s
				p.update1()
				return
			}
			sum += p.freq(s)
		}
		rc.encode(sum, p.summFreq(mc)-sum)
		p.hiBitsFlag = hiBitsFlag3(p.mem[p.foundState])
		p.resetMask()
		p.maskAll(mc)
	} else {
		prob := p.binSummAt()
		s := mc + 2
		pr := uint32(*prob)
		bound := (rc.rng >> 14) * pr
		pr -= getMean(pr)
		if int(p.mem[s]) == sym {
			*prob = uint16(pr + 1<<intBits)
			rc.rng = bound
			if rc.rng < kTop {
				rc.rng <<= 8
				rc.shiftLow()
			}
			p.updateBin(s)
			return
		}
		*prob = uint16(pr)
		p.initEsc = uint32(kExpEscape[pr>>10])
		rc.low += uint64(bound)
		rc.rng -= bound
		p.resetMask()
		p.charMask[p.mem[s]] = 0
		p.prevSuccess = 0
	}
	for {
		rc.norm()
		mc := p.minContext
		numMasked := p.numStats(mc)
		for {
			p.orderFall++
			if p.suffix(mc) == 0 {
				return // end marker
			}
			mc = p.suffix(mc)
			if p.numStats(mc) != numMasked {
				break
			}
		}
		p.minContext = mc
		sp, escFreq := p.makeEscFreq(numMasked)
		s := p.stats(mc)
		var low uint32
		found := uint32(0)
		for n := p.numStats(mc); n > 0; n-- {
			if int(p.mem[s]) == sym {
				found = s
				break
			}
			low += p.freq(s) & uint32(p.charMask[p.mem[s]])
			s += 6
		}
		if found != 0 {
			total := low + escFreq
			for t, n := found, (p.stats(mc)+p.numStats(mc)*6-found)/6; n > 0; n-- {
				total += p.freq(t) & uint32(p.charMask[p.mem[t]])
				t += 6
			}
			sp.update()
			p.foundState = found
			rc.rng /= total
			rc.encode(low, p.freq(found))
			rc.norm()
			p.update2()
			return
		}
		total := low + escFreq
		sp.summ = uint16(uint32(sp.summ) + total)
		rc.rng /= total
		rc.encode(low, escFreq)
		p.maskAll(mc)
	}
}

// WriterOptions configures a Writer. A nil *WriterOptions, or the zero
// value, means level 5.
type WriterOptions struct {
	// Order is the model order, MinOrder to MaxOrder. 0 picks it from Level.
	Order int
	// MemSize is the model memory in bytes, MinMemSize to MaxMemSize.
	// 0 picks it from Level. The decoder needs the same amount.
	MemSize uint32
	// Level 1-9 sets the defaults 7-Zip uses: memory 1<<(19+Level) bytes
	// and orders 4, 4, 5, 5, 6, 8, 16, 24, 32. 0 means 5 (order 6, 16 MiB).
	Level int
	// EndMarker writes an end marker on Close, for readers that do not
	// know the size. 7-Zip archives normally do not use one.
	EndMarker bool
}

var levelOrders = [10]int{3, 4, 4, 5, 5, 6, 8, 16, 24, 32}

func (o *WriterOptions) resolve() (int, uint32, error) {
	if o == nil {
		o = &WriterOptions{}
	}
	lvl := o.Level
	if lvl == 0 {
		lvl = 5
	}
	if lvl < 1 || lvl > 9 {
		return 0, 0, errors.New("ppmd: level out of range")
	}
	order, mem := o.Order, o.MemSize
	if order == 0 {
		order = levelOrders[lvl]
	}
	if mem == 0 {
		mem = 1 << (19 + lvl)
	}
	return order, mem, checkProps(order, mem)
}

// Writer compresses to a PPMdH stream in 7-Zip's format.
type Writer struct {
	m      *model
	rc     rangeEncoder
	end    bool
	order  int
	mem    uint32
	closed bool
}

// NewWriter returns a Writer. opt may be nil (level 5). Call Close to
// flush the range coder.
func NewWriter(w io.Writer, opt *WriterOptions) (*Writer, error) {
	order, mem, err := opt.resolve()
	if err != nil {
		return nil, err
	}
	z := &Writer{m: newModel(mem, order), end: opt != nil && opt.EndMarker, order: order, mem: mem}
	z.rc.w = bufio.NewWriterSize(w, 64<<10)
	z.rc.init()
	return z, nil
}

// Props returns 7-Zip's 5-byte coder properties for this writer.
func (z *Writer) Props() []byte {
	return []byte{byte(z.order), byte(z.mem), byte(z.mem >> 8), byte(z.mem >> 16), byte(z.mem >> 24)}
}

// Write implements io.Writer.
func (z *Writer) Write(b []byte) (int, error) {
	if z.closed {
		return 0, errors.New("ppmd: write after close")
	}
	for i, c := range b {
		z.m.encodeSymbol(&z.rc, int(c))
		if i&0xFFFF == 0xFFFF {
			if _, err := z.rc.w.Write(nil); err != nil {
				return i + 1, err
			}
		}
	}
	if _, err := z.rc.w.Write(nil); err != nil {
		return len(b), err
	}
	return len(b), nil
}

// Close writes the end marker if requested and flushes the stream. It does
// not close the underlying writer.
func (z *Writer) Close() error {
	if z.closed {
		return nil
	}
	z.closed = true
	if z.end {
		z.m.encodeSymbol(&z.rc, -1)
	}
	z.rc.flush()
	return z.rc.w.Flush()
}

// Encode compresses src and returns the stream and its 5-byte properties.
// opt may be nil (level 5).
func Encode(src []byte, opt *WriterOptions) (out, props []byte, err error) {
	var buf sliceWriter
	z, err := NewWriter(&buf, opt)
	if err != nil {
		return nil, nil, err
	}
	z.Write(src)
	if err := z.Close(); err != nil {
		return nil, nil, err
	}
	return buf.b, z.Props(), nil
}

type sliceWriter struct{ b []byte }

func (s *sliceWriter) Write(p []byte) (int, error) {
	s.b = append(s.b, p...)
	return len(p), nil
}
