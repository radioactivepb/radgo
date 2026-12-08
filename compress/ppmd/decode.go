package ppmd

import (
	"bufio"
	"errors"
	"io"
	"math/bits"
)

var (
	// ErrCorrupt reports invalid compressed data.
	ErrCorrupt = errors.New("ppmd: corrupt data")
	// ErrProps reports an order or memory size outside the allowed range.
	ErrProps = errors.New("ppmd: invalid order or memory size")
)

const (
	symEnd   = -1
	symError = -2
	kTop     = 1 << 24
)

type rangeDecoder struct {
	rng, code uint32
	r         io.ByteReader
	extra     int
	err       error
}

func (rc *rangeDecoder) byte() uint32 {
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

func (rc *rangeDecoder) init() bool {
	rc.code = 0
	rc.rng = 0xFFFFFFFF
	if rc.byte() != 0 {
		return false
	}
	for i := 0; i < 4; i++ {
		rc.code = rc.code<<8 | rc.byte()
	}
	return rc.code < 0xFFFFFFFF
}

func (rc *rangeDecoder) norm() {
	if rc.rng < kTop {
		rc.code = rc.code<<8 | rc.byte()
		rc.rng <<= 8
		if rc.rng < kTop {
			rc.code = rc.code<<8 | rc.byte()
			rc.rng <<= 8
		}
	}
}

func (rc *rangeDecoder) threshold(total uint32) uint32 {
	rc.rng /= total
	return rc.code / rc.rng
}

func (rc *rangeDecoder) decode(start, size uint32) {
	rc.code -= start * rc.rng
	rc.rng *= size
}

func (p *model) decodeSymbol(rc *rangeDecoder) int {
	mc := p.minContext
	if p.numStats(mc) != 1 {
		s := p.stats(mc)
		summFreq := p.summFreq(mc)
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
		for i := p.numStats(mc) - 1; i > 0; i-- {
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
		p.hiBitsFlag = hiBitsFlag3(p.mem[p.foundState])
		p.resetMask()
		p.maskAll(mc)
	} else {
		s := mc + 2
		prob := p.binSummAt()
		pr := uint32(*prob)
		size0 := (rc.rng >> 14) * pr
		pr -= getMean(pr)
		if rc.code < size0 {
			*prob = uint16(pr + 1<<intBits)
			rc.rng = size0
			if rc.rng < kTop {
				rc.code = rc.code<<8 | rc.byte()
				rc.rng <<= 8
			}
			sym := p.mem[s]
			p.updateBin(s)
			return int(sym)
		}
		*prob = uint16(pr)
		p.initEsc = uint32(kExpEscape[pr>>10])
		rc.code -= size0
		rc.rng -= size0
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
				return symEnd
			}
			mc = p.suffix(mc)
			if p.numStats(mc) != numMasked {
				break
			}
		}
		p.minContext = mc
		hiCnt := p.maskedSum(mc)
		sp, freqSum := p.makeEscFreq(numMasked)
		freqSum += hiCnt
		count := rc.threshold(freqSum)
		if count < hiCnt {
			s := p.stats(mc)
			hiCnt = count
			for {
				count -= p.freq(s) & uint32(p.charMask[p.mem[s]])
				s += 6
				if int32(count) < 0 {
					break
				}
			}
			s -= 6
			f := p.freq(s)
			rc.decode((hiCnt-count)-f, f)
			rc.norm()
			sp.update()
			p.foundState = s
			sym := p.mem[s]
			p.update2()
			return int(sym)
		}
		if count >= freqSum {
			return symError
		}
		rc.decode(hiCnt, freqSum-hiCnt)
		sp.summ = uint16(uint32(sp.summ) + freqSum)
		p.maskAll(mc)
	}
}

func checkProps(order int, memSize uint32) error {
	if order < MinOrder || order > MaxOrder || memSize < MinMemSize || memSize > MaxMemSize {
		return ErrProps
	}
	if bits.UintSize == 32 && memSize > 1<<30 {
		return ErrProps
	}
	return nil
}

// Reader decompresses a PPMdH stream in 7-Zip's format.
type Reader struct {
	m    *model
	rc   rangeDecoder
	left int64 // bytes still to produce; -1 means until the end marker
	err  error
}

// NewReader returns a reader that decodes size bytes from r with the given
// model order and memory size, which must match the encoder's. If size is
// negative, the stream must end with an end marker. The model memory is
// allocated up front.
func NewReader(r io.Reader, order int, memSize uint32, size int64) (*Reader, error) {
	if err := checkProps(order, memSize); err != nil {
		return nil, err
	}
	br, ok := r.(io.ByteReader)
	if !ok {
		br = bufio.NewReader(r)
	}
	z := &Reader{m: newModel(memSize, order), left: size}
	z.rc.r = br
	if size == 0 {
		z.err = io.EOF
		return z, nil
	}
	if !z.rc.init() {
		if z.rc.err != nil {
			return nil, z.rc.err
		}
		if z.rc.extra > 0 {
			return nil, io.ErrUnexpectedEOF
		}
		return nil, ErrCorrupt
	}
	return z, nil
}

// NewReaderProps is NewReader with 7-Zip's 5-byte coder properties: the
// order, then the memory size as a little-endian uint32.
func NewReaderProps(r io.Reader, props []byte, size int64) (*Reader, error) {
	if len(props) != 5 {
		return nil, ErrProps
	}
	mem := uint32(props[1]) | uint32(props[2])<<8 | uint32(props[3])<<16 | uint32(props[4])<<24
	return NewReader(r, int(props[0]), mem, size)
}

// Read implements io.Reader.
func (z *Reader) Read(b []byte) (int, error) {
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
			// 7-Zip treats reading past the end of the stream as an error.
			z.err = io.ErrUnexpectedEOF
			return n, z.err
		}
		if sym < 0 {
			if sym == symEnd && z.left < 0 {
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

// Decode decodes size bytes (or up to the end marker, if size is negative)
// from src.
func Decode(src []byte, order int, memSize uint32, size int64) ([]byte, error) {
	z, err := NewReader(&sliceReader{b: src}, order, memSize, size)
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

type sliceReader struct{ b []byte }

func (s *sliceReader) Read(p []byte) (int, error) {
	if len(s.b) == 0 {
		return 0, io.EOF
	}
	n := copy(p, s.b)
	s.b = s.b[n:]
	return n, nil
}

func (s *sliceReader) ReadByte() (byte, error) {
	if len(s.b) == 0 {
		return 0, io.EOF
	}
	c := s.b[0]
	s.b = s.b[1:]
	return c, nil
}
