package ppmd

import (
	"bufio"
	"errors"
	"io"
	"math/bits"
)

// Variant I uses Dmitry Subbotin's carry-less range coder.

const kBotI = 1 << 15

type rangeDecoderI struct {
	low, rng, code uint32
	r              io.ByteReader
	extra          int
	err            error
}

func (rc *rangeDecoderI) byte() uint32 {
	b, err := rc.r.ReadByte()
	if err != nil {
		rc.extra++
		if err != io.EOF && rc.err == nil {
			rc.err = err
		}
		return 0
	}
	return uint32(b)
}

func (rc *rangeDecoderI) init() bool {
	rc.code, rc.rng, rc.low = 0, 0xFFFFFFFF, 0
	for i := 0; i < 4; i++ {
		rc.code = rc.code<<8 | rc.byte()
	}
	return rc.code < 0xFFFFFFFF
}

func (rc *rangeDecoderI) norm() {
	for {
		if rc.low^(rc.low+rc.rng) >= kTop {
			if rc.rng >= kBotI {
				return
			}
			rc.rng = -rc.low & (kBotI - 1)
		}
		rc.code = rc.code<<8 | rc.byte()
		rc.rng <<= 8
		rc.low <<= 8
	}
}

func (rc *rangeDecoderI) threshold(total uint32) uint32 {
	rc.rng /= total
	return rc.code / rc.rng
}

func (rc *rangeDecoderI) decode(start, size uint32) {
	start *= rc.rng
	rc.low += start
	rc.code -= start
	rc.rng *= size
}

func (p *model8) decodeSymbol(rc *rangeDecoderI) int {
	mask := &p.charMask
	mc := p.minContext
	if p.numStats(mc) != 0 {
		s := p.stats(mc)
		summFreq := min(p.summFreq(mc), rc.rng)
		count := rc.threshold(summFreq)
		hiCnt := count
		count -= p.freq(s)
		if int32(count) < 0 {
			rc.decode(0, p.freq(s))
			rc.norm()
			p.foundState = s
			sym := p.mem[s]
			p.update1_0()
			return int(sym)
		}
		p.prevSuccess = 0
		for i := p.numStats(mc); i > 0; i-- {
			s += 6
			count -= p.freq(s)
			if int32(count) < 0 {
				f := p.freq(s)
				rc.decode((hiCnt-count)-f, f)
				rc.norm()
				p.foundState = s
				sym := p.mem[s]
				p.update1()
				return int(sym)
			}
		}
		if hiCnt >= summFreq {
			return symError
		}
		hiCnt -= count
		rc.decode(hiCnt, summFreq-hiCnt)
		for i := range mask {
			mask[i] = 0xFF
		}
		mask[p.mem[s]] = 0
		for s2 := p.stats(mc); s2 < s; s2 += 12 {
			mask[p.mem[s2]] = 0
			mask[p.mem[s2+6]] = 0
		}
	} else {
		s := mc + 2
		prob := p.binSummAt()
		pr := uint32(*prob)
		size0 := (rc.rng >> 14) * pr
		pr -= getMean(pr)
		if rc.code < size0 {
			*prob = uint16(pr + 1<<intBits)
			rc.rng = size0
			rc.norm()
			p.foundState = s
			sym := p.mem[s]
			p.updateBin()
			return int(sym)
		}
		*prob = uint16(pr)
		p.initEsc = uint32(kExpEscape[pr>>10])
		rc.low += size0
		rc.code -= size0
		rc.rng = (rc.rng &^ (binScale - 1)) - size0
		for i := range mask {
			mask[i] = 0xFF
		}
		mask[p.mem[s]] = 0
		p.prevSuccess = 0
	}
	for {
		rc.norm()
		mc := p.minContext
		numMasked := p.numStats(mc)
		for {
			p.orderFall++
			if p.suffix(mc) == 0 {
				return symEnd
			}
			mc = p.suffix(mc)
			if p.numStats(mc) != numMasked {
				break
			}
		}
		p.minContext = mc
		s := p.stats(mc)
		end := s + (p.numStats(mc)+1)*6
		hiCnt := uint32(0)
		for t := s; t < end; t += 6 {
			hiCnt += p.freq(t) & uint32(mask[p.mem[t]])
		}
		sp, freqSum := p.makeEscFreq(numMasked)
		freqSum += hiCnt
		freqSum2 := min(freqSum, rc.rng)
		count := rc.threshold(freqSum2)
		if count < hiCnt {
			hiCnt = count
			t := s
			for {
				count -= p.freq(t) & uint32(mask[p.mem[t]])
				t += 6
				if int32(count) < 0 {
					break
				}
			}
			t -= 6
			f := p.freq(t)
			rc.decode((hiCnt-count)-f, f)
			rc.norm()
			sp.update()
			p.foundState = t
			sym := p.mem[t]
			p.update2()
			return int(sym)
		}
		if count >= freqSum2 {
			return symError
		}
		rc.decode(hiCnt, freqSum2-hiCnt)
		sp.summ += uint16(freqSum)
		for t := s; t < end; t += 6 {
			mask[p.mem[t]] = 0
		}
	}
}

type rangeEncoderI struct {
	low, rng uint32
	w        *bufio.Writer
}

func (rc *rangeEncoderI) init() { rc.low, rc.rng = 0, 0xFFFFFFFF }

func (rc *rangeEncoderI) norm() {
	for {
		if rc.low^(rc.low+rc.rng) >= kTop {
			if rc.rng >= kBotI {
				return
			}
			rc.rng = -rc.low & (kBotI - 1)
		}
		rc.w.WriteByte(byte(rc.low >> 24))
		rc.rng <<= 8
		rc.low <<= 8
	}
}

func (rc *rangeEncoderI) encode(start, size, total uint32) {
	rc.rng /= total
	rc.low += start * rc.rng
	rc.rng *= size
}

func (rc *rangeEncoderI) flush() {
	for i := 0; i < 4; i++ {
		rc.w.WriteByte(byte(rc.low >> 24))
		rc.low <<= 8
	}
}

func (p *model8) encodeSymbol(rc *rangeEncoderI, symbol int) {
	mask := &p.charMask
	mc := p.minContext
	if p.numStats(mc) != 0 {
		s := p.stats(mc)
		summFreq := min(p.summFreq(mc), rc.rng)
		if int(p.mem[s]) == symbol {
			rc.encode(0, p.freq(s), summFreq)
			rc.norm()
			p.foundState = s
			p.update1_0()
			return
		}
		p.prevSuccess = 0
		sum := p.freq(s)
		for i := p.numStats(mc); i > 0; i-- {
			s += 6
			if int(p.mem[s]) == symbol {
				rc.encode(sum, p.freq(s), summFreq)
				rc.norm()
				p.foundState = s
				p.update1()
				return
			}
			sum += p.freq(s)
		}
		rc.encode(sum, summFreq-sum, summFreq)
		for i := range mask {
			mask[i] = 0xFF
		}
		mask[p.mem[s]] = 0
		for s2 := p.stats(mc); s2 < s; s2 += 12 {
			mask[p.mem[s2]] = 0
			mask[p.mem[s2+6]] = 0
		}
	} else {
		prob := p.binSummAt()
		s := mc + 2
		pr := uint32(*prob)
		bound := (rc.rng >> 14) * pr
		pr -= getMean(pr)
		if int(p.mem[s]) == symbol {
			*prob = uint16(pr + 1<<intBits)
			rc.rng = bound
			rc.norm()
			p.foundState = s
			p.updateBin()
			return
		}
		*prob = uint16(pr)
		p.initEsc = uint32(kExpEscape[pr>>10])
		rc.low += bound
		rc.rng = (rc.rng &^ (binScale - 1)) - bound
		for i := range mask {
			mask[i] = 0xFF
		}
		mask[p.mem[s]] = 0
		p.prevSuccess = 0
	}
	for {
		rc.norm()
		mc := p.minContext
		numMasked := p.numStats(mc)
		for {
			p.orderFall++
			if p.suffix(mc) == 0 {
				return // end marker (symbol -1)
			}
			mc = p.suffix(mc)
			if p.numStats(mc) != numMasked {
				break
			}
		}
		p.minContext = mc
		sp, escFreq := p.makeEscFreq(numMasked)
		s := p.stats(mc)
		end := s + (p.numStats(mc)+1)*6
		sum := uint32(0)
		for t := s; t < end; t += 6 {
			if int(p.mem[t]) == symbol {
				low := sum
				freq := p.freq(t)
				sp.update()
				p.foundState = t
				total := sum + escFreq + freq
				for u := t + 6; u < end; u += 6 {
					total += p.freq(u) & uint32(mask[p.mem[u]])
				}
				total = min(total, rc.rng)
				rc.encode(low, freq, total)
				rc.norm()
				p.update2()
				return
			}
			sum += p.freq(t) & uint32(mask[p.mem[t]])
		}
		total := sum + escFreq
		sp.summ += uint16(total)
		total = min(total, rc.rng)
		rc.encode(sum, total-sum, total)
		for t := s; t < end; t += 6 {
			mask[p.mem[t]] = 0
		}
	}
}

// ---------- public API ----------

// MaxOrderI is the largest model order of variant I, and MinMemSizeI the
// smallest memory size. Below about 2 KiB the order-0 context alone fills
// three quarters of the memory and the cut-off restore never finishes.
const (
	MaxOrderI   = maxOrderI
	MinMemSizeI = 1 << 12
)

func checkPropsI(order int, memSize uint32, restore int) error {
	if order < minOrderI || order > maxOrderI || memSize < MinMemSizeI || memSize > MaxMemSize ||
		restore < RestoreRestart || restore > RestoreCutOff {
		return ErrProps
	}
	if bits.UintSize == 32 && memSize > 1<<30 {
		return ErrProps
	}
	return nil
}

// ReaderI decompresses a PPMd variant I (revision 1) stream, the format of
// ZIP method 98 after its two-byte header.
type ReaderI struct {
	m    *model8
	rc   rangeDecoderI
	left int64
	err  error
}

// NewReaderI returns a reader that decodes size bytes from r with the
// encoder's order (2-16), memory size (at least MinMemSizeI) and restore
// method. If size is
// negative the stream must end with an end marker, which 7-Zip and WinZip
// always write.
func NewReaderI(r io.Reader, order int, memSize uint32, restore int, size int64) (*ReaderI, error) {
	if err := checkPropsI(order, memSize, restore); err != nil {
		return nil, err
	}
	br, ok := r.(io.ByteReader)
	if !ok {
		br = bufio.NewReader(r)
	}
	z := &ReaderI{m: newModel8(memSize, order, restore), left: size}
	z.rc.r = br
	if !z.rc.init() {
		if z.rc.err != nil {
			return nil, z.rc.err
		}
		if z.rc.extra > 0 {
			return nil, io.ErrUnexpectedEOF
		}
		return nil, ErrCorrupt
	}
	if size == 0 {
		z.err = io.EOF
	}
	return z, nil
}

// Read implements io.Reader.
func (z *ReaderI) Read(b []byte) (int, error) {
	if z.err != nil {
		return 0, z.err
	}
	if z.left >= 0 && int64(len(b)) > z.left {
		b = b[:z.left]
	}
	n := 0
	for n < len(b) {
		sym := z.m.decodeSymbol(&z.rc)
		if z.rc.err != nil {
			z.err = z.rc.err
			return n, z.err
		}
		if z.rc.extra > 0 {
			z.err = io.ErrUnexpectedEOF
			return n, z.err
		}
		if sym < 0 {
			if sym == symEnd && z.left < 0 && z.rc.code == 0 {
				z.err = io.EOF
			} else {
				z.err = ErrCorrupt
			}
			break
		}
		b[n] = byte(sym)
		n++
	}
	if z.left >= 0 {
		z.left -= int64(n)
		if z.left == 0 && z.err == nil {
			z.err = io.EOF
		}
	}
	if n > 0 && z.err == io.EOF {
		return n, nil
	}
	return n, z.err
}

// DecodeI decodes a variant I stream; see NewReaderI.
func DecodeI(src []byte, order int, memSize uint32, restore int, size int64) ([]byte, error) {
	z, err := NewReaderI(&sliceReader{b: src}, order, memSize, restore, size)
	if err != nil {
		return nil, err
	}
	var out []byte
	if size > 0 && size < 1<<30 {
		out = make([]byte, 0, size)
	}
	buf := make([]byte, 32<<10)
	for {
		n, err := z.Read(buf)
		out = append(out, buf[:n]...)
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return out, err
		}
	}
}

// WriterIOptions configures a WriterI. A nil *WriterIOptions, or the zero
// value, means level 5.
type WriterIOptions struct {
	// Order is the model order, 2 to 16. 0 picks it from Level.
	Order int
	// MemSize is the model memory in bytes. 0 picks it from Level. The
	// decoder needs the same amount; ZIP stores it in whole MiB.
	MemSize uint32
	// Restore is RestoreRestart or RestoreCutOff. When Order and MemSize
	// both come from Level, so does Restore.
	Restore int
	// Level 1-9 sets 7-Zip's ZIP defaults: memory 1<<(Level-1) MiB, order
	// 3+Level, cut-off from level 7. 0 means 5 (order 8, 16 MiB, restart).
	Level int
}

func (o *WriterIOptions) resolve() (int, uint32, int, error) {
	if o == nil {
		o = &WriterIOptions{}
	}
	lvl := o.Level
	if lvl == 0 {
		lvl = 5
	}
	if lvl < 1 || lvl > 9 {
		return 0, 0, 0, errors.New("ppmd: level out of range")
	}
	order, mem, restore := o.Order, o.MemSize, o.Restore
	if order == 0 && mem == 0 && restore == 0 && lvl >= 7 {
		restore = RestoreCutOff
	}
	if order == 0 {
		order = 3 + lvl
	}
	if mem == 0 {
		mem = 1 << (lvl - 1) << 20
	}
	return order, mem, restore, checkPropsI(order, mem, restore)
}

// WriterI compresses to a PPMd variant I stream. Close writes the end
// marker and flushes the range coder.
type WriterI struct {
	m      *model8
	rc     rangeEncoderI
	closed bool

	order   int
	memSize uint32
	restore int
}

// NewWriterI returns a WriterI. opt may be nil (level 5).
func NewWriterI(w io.Writer, opt *WriterIOptions) (*WriterI, error) {
	order, mem, restore, err := opt.resolve()
	if err != nil {
		return nil, err
	}
	z := &WriterI{m: newModel8(mem, order, restore), order: order, memSize: mem, restore: restore}
	z.rc.w = bufio.NewWriterSize(w, 64<<10)
	z.rc.init()
	return z, nil
}

// Params returns the model order, memory size in bytes and restore method
// the writer uses, after defaults from Level are applied. A decoder needs
// all three (NewReaderI); ZIP stores them in the stream's two-byte header.
func (z *WriterI) Params() (order int, memSize uint32, restore int) {
	return z.order, z.memSize, z.restore
}

// Write implements io.Writer.
func (z *WriterI) Write(b []byte) (int, error) {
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

// Close writes the end marker and flushes. It does not close the
// underlying writer.
func (z *WriterI) Close() error {
	if z.closed {
		return nil
	}
	z.closed = true
	z.m.encodeSymbol(&z.rc, -1)
	z.rc.flush()
	return z.rc.w.Flush()
}

// EncodeI compresses src with an end marker. opt may be nil (level 5).
func EncodeI(src []byte, opt *WriterIOptions) ([]byte, error) {
	var buf sliceWriter
	z, err := NewWriterI(&buf, opt)
	if err != nil {
		return nil, err
	}
	z.Write(src)
	if err := z.Close(); err != nil {
		return nil, err
	}
	return buf.b, nil
}
