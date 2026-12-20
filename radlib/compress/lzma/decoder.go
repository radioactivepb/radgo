// Package lzma implements LZMA and LZMA2, the compression methods of the
// xz and 7z formats: raw streams, the legacy .lzma ("LZMA_Alone") file
// format, and LZMA2 chunk streams. compress/xz wraps LZMA2 in the .xz
// container.
//
// The decoder's dictionary grows with the output, up to the dictionary size
// the stream declares, so a header that claims a huge dictionary costs
// nothing until that much data has been produced. It is kept however fast
// the output is read, so the readers refuse a stream that needs more than
// DefaultMaxDictSize (128 MiB) with an error wrapping ErrDictTooLarge;
// ReaderOptions.MaxDictSize raises or lowers that limit:
//
//	r, err := lzma.NewReaderOptions(f, &lzma.ReaderOptions{MaxDictSize: 1 << 30})
//
// # Quick start
//
//	r, err := lzma.NewReader(f) // a .lzma file
//	if err != nil {
//		log.Fatal(err)
//	}
//	io.Copy(dst, r)
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package lzma

import (
	"errors"
	"io"

	"git.radon.win/radon/radgo/radlib/internal/lzmaopt"
)

// Errors returned by the decoders.
var (
	ErrCorrupt = errors.New("lzma: corrupt data")
	ErrProps   = lzmaopt.ErrProps // "lzma: invalid properties"
)

const (
	numStates          = 12
	posStatesMax       = 1 << 4
	probInit           = 1 << 10
	numLenToPosStates  = 4
	numAlignBits       = 4
	startPosModelIndex = 4
	endPosModelIndex   = 14
	numFullDistances   = 1 << (endPosModelIndex >> 1)
	matchMinLen        = 2
	topValue           = 1 << 24
)

// Props are the LZMA literal and position parameters and dictionary size.
type Props struct {
	LC, LP, PB int    // literal context bits (0-8), literal position bits (0-4), position bits (0-4)
	DictSize   uint32 // dictionary size in bytes
}

func (p Props) valid() bool {
	return p.LC >= 0 && p.LC <= 8 && p.LP >= 0 && p.LP <= 4 && p.PB >= 0 && p.PB <= 4
}

// byte encodes lc, lp and pb as the single properties byte.
func (p Props) byte() byte { return byte((p.PB*5+p.LP)*9 + p.LC) }

func propsFromByte(b byte) (Props, error) {
	if b >= 9*5*5 {
		return Props{}, ErrProps
	}
	d := int(b)
	return Props{LC: d % 9, LP: d / 9 % 5, PB: d / 45}, nil
}

// window is the decoder's output dictionary: a circular buffer that grows
// with the output until it reaches the dictionary size.
type window struct {
	buf   []byte
	size  int // dictionary size: the most history matches may use
	pos   int // write position
	read  int // unread output is buf[read:pos]
	full  bool
	total int64 // bytes written since the last dictionary reset
}

func (w *window) reset(size int) {
	if size < 4096 {
		size = 4096
	}
	w.size = size
	w.pos, w.read, w.full, w.total = 0, 0, false, 0
	if len(w.buf) > size {
		w.buf = w.buf[:size]
	}
}

// space returns how many bytes may be written before the reader must drain
// the window, growing the buffer if it is still below the dictionary size.
func (w *window) space() int {
	if w.pos == len(w.buf) {
		if len(w.buf) < w.size {
			n := len(w.buf) * 2
			if n < 64<<10 {
				n = 64 << 10
			}
			if n > w.size {
				n = w.size
			}
			if cap(w.buf) >= n {
				w.buf = w.buf[:n]
			} else {
				nb := make([]byte, n)
				copy(nb, w.buf)
				w.buf = nb
			}
		} else if w.read == w.pos {
			w.pos, w.read, w.full = 0, 0, true
		}
	}
	return len(w.buf) - w.pos
}

// getByte returns the byte dist+1 positions back (dist 0 is the last byte).
func (w *window) getByte(dist uint32) byte {
	i := w.pos - int(dist) - 1
	if i < 0 {
		i += len(w.buf)
	}
	return w.buf[i]
}

func (w *window) put(b byte) {
	w.buf[w.pos] = b
	w.pos++
	w.total++
}

// valid reports whether a match distance (0-based) reaches real history.
// The compares are in int64: int(dist) is negative on 32-bit platforms
// for a distance of 2^31 or more, which then passed as inside any
// dictionary (#431).
func (w *window) valid(dist uint32) bool {
	return int64(dist) < w.total && int64(dist) < int64(w.size)
}

// copyMatch copies up to n bytes from dist back and returns how many fit.
func (w *window) copyMatch(dist uint32, n int) int {
	if s := len(w.buf) - w.pos; n > s {
		n = s
	}
	src := w.pos - int(dist) - 1
	if src < 0 {
		src += len(w.buf)
	}
	w.total += int64(n)
	if src+n <= w.pos || (src > w.pos && src+n <= len(w.buf)) {
		copy(w.buf[w.pos:w.pos+n], w.buf[src:src+n])
		w.pos += n
		return n
	}
	for i := 0; i < n; i++ {
		w.buf[w.pos] = w.buf[src]
		w.pos++
		src++
		if src == len(w.buf) {
			src = 0
		}
	}
	return n
}

// rangeDecoder reads from a byte slice and, when that runs out, from br.
type rangeDecoder struct {
	rng, code uint32
	in        []byte
	pos       int
	br        io.ByteReader
	err       error
}

func (rc *rangeDecoder) next() byte {
	if rc.pos < len(rc.in) {
		b := rc.in[rc.pos]
		rc.pos++
		return b
	}
	if rc.br != nil {
		b, err := rc.br.ReadByte()
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			if rc.err == nil {
				rc.err = err
			}
		}
		return b
	}
	if rc.err == nil {
		rc.err = ErrCorrupt
	}
	return 0
}

func (rc *rangeDecoder) init() error {
	if rc.next() != 0 {
		if rc.err != nil {
			return rc.err
		}
		return ErrCorrupt
	}
	rc.code = uint32(rc.next())<<24 | uint32(rc.next())<<16 | uint32(rc.next())<<8 | uint32(rc.next())
	rc.rng = 0xFFFFFFFF
	if rc.err != nil {
		return rc.err
	}
	if rc.code == rc.rng {
		return ErrCorrupt
	}
	return nil
}

func (rc *rangeDecoder) bit(p *uint16) uint32 {
	bound := (rc.rng >> 11) * uint32(*p)
	var b uint32
	if rc.code < bound {
		rc.rng = bound
		*p += (1<<11 - *p) >> 5
	} else {
		rc.rng -= bound
		rc.code -= bound
		*p -= *p >> 5
		b = 1
	}
	if rc.rng < topValue {
		rc.rng <<= 8
		rc.code = rc.code<<8 | uint32(rc.next())
	}
	return b
}

func (rc *rangeDecoder) direct(n uint) uint32 {
	var res uint32
	for ; n > 0; n-- {
		rc.rng >>= 1
		rc.code -= rc.rng
		t := 0 - (rc.code >> 31)
		rc.code += rc.rng & t
		res = res<<1 + (t + 1)
		if rc.rng < topValue {
			rc.rng <<= 8
			rc.code = rc.code<<8 | uint32(rc.next())
		}
	}
	return res
}

func (rc *rangeDecoder) tree(probs []uint16, n uint) uint32 {
	m := uint32(1)
	for i := uint(0); i < n; i++ {
		m = m<<1 | rc.bit(&probs[m])
	}
	return m - 1<<n
}

func (rc *rangeDecoder) reverseTree(probs []uint16, n uint) uint32 {
	m, sym := uint32(1), uint32(0)
	for i := uint(0); i < n; i++ {
		b := rc.bit(&probs[m])
		m = m<<1 | b
		sym |= b << i
	}
	return sym
}

type lenCoder struct {
	choice, choice2 uint16
	low             [posStatesMax][8]uint16
	mid             [posStatesMax][8]uint16
	high            [256]uint16
}

func (l *lenCoder) reset() {
	l.choice, l.choice2 = probInit, probInit
	for i := range l.low {
		for j := range l.low[i] {
			l.low[i][j], l.mid[i][j] = probInit, probInit
		}
	}
	for i := range l.high {
		l.high[i] = probInit
	}
}

func (l *lenCoder) decode(rc *rangeDecoder, posState uint32) uint32 {
	if rc.bit(&l.choice) == 0 {
		return rc.tree(l.low[posState][:], 3)
	}
	if rc.bit(&l.choice2) == 0 {
		return 8 + rc.tree(l.mid[posState][:], 3)
	}
	return 16 + rc.tree(l.high[:], 8)
}

// probs holds every adaptive probability of an LZMA coder.
type probs struct {
	isMatch    [numStates][posStatesMax]uint16
	isRep      [numStates]uint16
	isRepG0    [numStates]uint16
	isRepG1    [numStates]uint16
	isRepG2    [numStates]uint16
	isRep0Long [numStates][posStatesMax]uint16
	posSlot    [numLenToPosStates][64]uint16
	posSpecial [1 + numFullDistances - endPosModelIndex]uint16 // index 0 unused
	align      [1 << numAlignBits]uint16
	lenCoder   lenCoder
	repLen     lenCoder
	literal    []uint16
}

func (p *probs) reset(lc, lp int) {
	fill := func(s []uint16) {
		for i := range s {
			s[i] = probInit
		}
	}
	for i := range p.isMatch {
		fill(p.isMatch[i][:])
		fill(p.isRep0Long[i][:])
	}
	fill(p.isRep[:])
	fill(p.isRepG0[:])
	fill(p.isRepG1[:])
	fill(p.isRepG2[:])
	for i := range p.posSlot {
		fill(p.posSlot[i][:])
	}
	fill(p.posSpecial[:])
	fill(p.align[:])
	p.lenCoder.reset()
	p.repLen.reset()
	n := 0x300 << (lc + lp)
	if cap(p.literal) < n {
		p.literal = make([]uint16, n)
	}
	p.literal = p.literal[:n]
	fill(p.literal)
}

// decoder is the LZMA symbol decoder.
type decoder struct {
	rc                     rangeDecoder
	p                      probs
	props                  Props
	state                  uint32
	rep0, rep1, rep2, rep3 uint32
	pendLen                int // bytes of the current match still to copy
	eos                    bool
}

func (d *decoder) resetState() {
	d.p.reset(d.props.LC, d.props.LP)
	d.state = 0
	d.rep0, d.rep1, d.rep2, d.rep3 = 0, 0, 0, 0
	d.pendLen = 0
}

// decode decodes into w until w needs draining, limit more bytes have been
// written (limit < 0: no limit), or an end marker is found.
func (d *decoder) decode(w *window, limit int64) error {
	rc := &d.rc
	p := &d.p
	lc := uint(d.props.LC)
	lpMask := uint32(1)<<d.props.LP - 1
	pbMask := uint32(1)<<d.props.PB - 1
	for limit != 0 {
		space := w.space()
		if space == 0 {
			return nil
		}
		if d.pendLen > 0 {
			n := d.pendLen
			if limit >= 0 && int64(n) > limit {
				n = int(limit)
			}
			n = w.copyMatch(d.rep0, n)
			d.pendLen -= n
			if limit > 0 {
				limit -= int64(n)
			}
			continue
		}
		if d.eos {
			return nil
		}
		pos := uint32(w.total)
		posState := pos & pbMask
		state := d.state
		if rc.bit(&p.isMatch[state][posState]) == 0 {
			prev := uint32(0)
			if w.total > 0 {
				prev = uint32(w.getByte(0))
			}
			base := 0x300 * (((pos & lpMask) << lc) + prev>>(8-lc))
			probs := p.literal[base : base+0x300]
			sym := uint32(1)
			if state >= 7 {
				mb := uint32(w.getByte(d.rep0))
				for sym < 0x100 {
					mbit := mb >> 7 & 1
					mb <<= 1
					b := rc.bit(&probs[0x100+mbit<<8+sym])
					sym = sym<<1 | b
					if mbit != b {
						break
					}
				}
			}
			for sym < 0x100 {
				sym = sym<<1 | rc.bit(&probs[sym])
			}
			if rc.err != nil {
				return rc.err
			}
			w.put(byte(sym))
			if limit > 0 {
				limit--
			}
			switch {
			case state < 4:
				d.state = 0
			case state < 10:
				d.state = state - 3
			default:
				d.state = state - 6
			}
			continue
		}
		var length uint32
		if rc.bit(&p.isRep[state]) == 0 {
			length = p.lenCoder.decode(rc, posState)
			if state < 7 {
				d.state = 7
			} else {
				d.state = 10
			}
			dist := d.distance(length)
			if rc.err != nil {
				return rc.err
			}
			if dist == 0xFFFFFFFF {
				d.eos = true
				return nil
			}
			d.rep3, d.rep2, d.rep1, d.rep0 = d.rep2, d.rep1, d.rep0, dist
		} else {
			if w.total == 0 {
				return ErrCorrupt
			}
			if rc.bit(&p.isRepG0[state]) == 0 {
				if rc.bit(&p.isRep0Long[state][posState]) == 0 {
					if state < 7 {
						d.state = 9
					} else {
						d.state = 11
					}
					if rc.err != nil {
						return rc.err
					}
					if !w.valid(d.rep0) {
						return ErrCorrupt
					}
					w.put(w.getByte(d.rep0))
					if limit > 0 {
						limit--
					}
					continue
				}
			} else {
				var dist uint32
				if rc.bit(&p.isRepG1[state]) == 0 {
					dist = d.rep1
				} else {
					if rc.bit(&p.isRepG2[state]) == 0 {
						dist = d.rep2
					} else {
						dist = d.rep3
						d.rep3 = d.rep2
					}
					d.rep2 = d.rep1
				}
				d.rep1 = d.rep0
				d.rep0 = dist
			}
			length = p.repLen.decode(rc, posState)
			if state < 7 {
				d.state = 8
			} else {
				d.state = 11
			}
		}
		if rc.err != nil {
			return rc.err
		}
		if !w.valid(d.rep0) {
			return ErrCorrupt
		}
		n := int(length) + matchMinLen
		if limit >= 0 && int64(n) > limit {
			return ErrCorrupt // match runs past the declared size
		}
		d.pendLen = n
	}
	return nil
}

func (d *decoder) distance(length uint32) uint32 {
	rc := &d.rc
	lenState := length
	if lenState > numLenToPosStates-1 {
		lenState = numLenToPosStates - 1
	}
	slot := rc.tree(d.p.posSlot[lenState][:], 6)
	if slot < startPosModelIndex {
		return slot
	}
	nd := uint(slot>>1) - 1
	dist := (2 | slot&1) << nd
	if slot < endPosModelIndex {
		base := dist - slot
		return dist + rc.reverseTree(d.p.posSpecial[base:], nd)
	}
	dist += rc.direct(nd-numAlignBits) << numAlignBits
	return dist + rc.reverseTree(d.p.align[:], numAlignBits)
}
