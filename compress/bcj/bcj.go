// Package bcj implements the branch/call/jump (BCJ) filters of xz and 7z,
// which make machine code compress better by turning relative branch
// targets into absolute ones, and the Delta filter for sampled data.
//
// The converters follow liblzma's simple filters exactly, so data filtered
// here round-trips through xz and 7-Zip.
//
// # Quick start
//
//	w, err := bcj.NewWriter(f, bcj.X86, 0)
//	if err != nil {
//		log.Fatal(err)
//	}
//	io.Copy(w, code)
//	err = w.Close()
//
// # Status
//
// Stable: inside the v1 compatibility promise (API.md, "Stability and
// experimental packages").
package bcj

import (
	"encoding/binary"
	"errors"
	"io"
)

// Kind selects a branch converter.
type Kind int

// The branch converters, with their xz filter IDs as values.
const (
	X86      Kind = 0x04
	PowerPC  Kind = 0x05
	IA64     Kind = 0x06
	ARM      Kind = 0x07
	ARMThumb Kind = 0x08
	SPARC    Kind = 0x09
	ARM64    Kind = 0x0A
	RISCV    Kind = 0x0B
)

// ErrKind reports an unknown converter.
var ErrKind = errors.New("bcj: unsupported filter")

// alignment returns the instruction alignment a start offset must have.
func (k Kind) alignment() uint32 {
	switch k {
	case X86:
		return 1
	case ARMThumb, RISCV:
		return 2
	case IA64:
		return 16
	}
	return 4
}

// Converter is a stateful branch converter over a stream.
type Converter struct {
	kind     Kind
	pos      uint32
	encode   bool
	prevMask uint32
	prevPos  uint32
}

// New returns a converter for kind whose first byte is at stream offset
// start (usually 0). encode selects the direction.
func New(kind Kind, start uint32, encode bool) (*Converter, error) {
	switch kind {
	case X86, PowerPC, IA64, ARM, ARMThumb, SPARC, ARM64, RISCV:
	default:
		return nil, ErrKind
	}
	if start%kind.alignment() != 0 {
		return nil, errors.New("bcj: start offset is not aligned")
	}
	return &Converter{kind: kind, pos: start, encode: encode, prevPos: start - 5}, nil
}

// Convert filters buf in place and returns how many bytes at its start are
// final. The caller must present the rest again, followed by more data;
// at the end of the stream, the unconverted tail is passed through as is.
func (c *Converter) Convert(buf []byte) int {
	var n int
	switch c.kind {
	case X86:
		n = c.x86(buf)
	case PowerPC:
		n = c.ppc(buf)
	case IA64:
		n = c.ia64(buf)
	case ARM:
		n = c.arm(buf)
	case ARMThumb:
		n = c.armt(buf)
	case SPARC:
		n = c.sparc(buf)
	case ARM64:
		n = c.arm64(buf)
	case RISCV:
		if c.encode {
			n = c.riscvEncode(buf)
		} else {
			n = c.riscvDecode(buf)
		}
	}
	c.pos += uint32(n)
	return n
}

func test86(b byte) bool { return b == 0 || b == 0xFF }

var x86Allowed = [8]bool{true, true, true, false, true, false, false, false}
var x86Bit = [8]uint32{0, 1, 2, 2, 3, 3, 3, 3}

func (c *Converter) x86(buf []byte) int {
	if len(buf) < 5 {
		return 0
	}
	now := c.pos
	prevMask, prevPos := c.prevMask, c.prevPos
	if now-prevPos > 5 {
		prevPos = now - 5
	}
	limit := len(buf) - 5
	i := 0
	for i <= limit {
		b := buf[i]
		if b != 0xE8 && b != 0xE9 {
			i++
			continue
		}
		off := now + uint32(i) - prevPos
		prevPos = now + uint32(i)
		if off > 5 {
			prevMask = 0
		} else {
			for k := uint32(0); k < off; k++ {
				prevMask &= 0x77
				prevMask <<= 1
			}
		}
		b = buf[i+4]
		if test86(b) && x86Allowed[prevMask>>1&7] && prevMask>>1 < 0x10 {
			src := uint32(b)<<24 | uint32(buf[i+3])<<16 | uint32(buf[i+2])<<8 | uint32(buf[i+1])
			var dest uint32
			for {
				if c.encode {
					dest = src + (now + uint32(i) + 5)
				} else {
					dest = src - (now + uint32(i) + 5)
				}
				if prevMask == 0 {
					break
				}
				k := x86Bit[prevMask>>1]
				b = byte(dest >> (24 - k*8))
				if !test86(b) {
					break
				}
				src = dest ^ (1<<(32-k*8) - 1)
			}
			buf[i+4] = ^byte((dest >> 24 & 1) - 1)
			buf[i+3] = byte(dest >> 16)
			buf[i+2] = byte(dest >> 8)
			buf[i+1] = byte(dest)
			i += 5
			prevMask = 0
		} else {
			i++
			prevMask |= 1
			if test86(b) {
				prevMask |= 0x10
			}
		}
	}
	c.prevMask, c.prevPos = prevMask, prevPos
	return i
}

func (c *Converter) arm(buf []byte) int {
	i := 0
	for ; i+4 <= len(buf); i += 4 {
		if buf[i+3] != 0xEB {
			continue
		}
		src := (uint32(buf[i+2])<<16 | uint32(buf[i+1])<<8 | uint32(buf[i])) << 2
		var dest uint32
		if c.encode {
			dest = c.pos + uint32(i) + 8 + src
		} else {
			dest = src - (c.pos + uint32(i) + 8)
		}
		dest >>= 2
		buf[i+2], buf[i+1], buf[i] = byte(dest>>16), byte(dest>>8), byte(dest)
	}
	return i
}

func (c *Converter) armt(buf []byte) int {
	i := 0
	for ; i+4 <= len(buf); i += 2 {
		if buf[i+1]&0xF8 != 0xF0 || buf[i+3]&0xF8 != 0xF8 {
			continue
		}
		src := (uint32(buf[i+1])&7<<19 | uint32(buf[i])<<11 | uint32(buf[i+3])&7<<8 | uint32(buf[i+2])) << 1
		var dest uint32
		if c.encode {
			dest = c.pos + uint32(i) + 4 + src
		} else {
			dest = src - (c.pos + uint32(i) + 4)
		}
		dest >>= 1
		buf[i+1] = 0xF0 | byte(dest>>19&7)
		buf[i] = byte(dest >> 11)
		buf[i+3] = 0xF8 | byte(dest>>8&7)
		buf[i+2] = byte(dest)
		i += 2
	}
	return i
}

func (c *Converter) ppc(buf []byte) int {
	i := 0
	for ; i+4 <= len(buf); i += 4 {
		if buf[i]>>2 != 0x12 || buf[i+3]&3 != 1 {
			continue
		}
		src := uint32(buf[i])&3<<24 | uint32(buf[i+1])<<16 | uint32(buf[i+2])<<8 | uint32(buf[i+3])&^3
		var dest uint32
		if c.encode {
			dest = c.pos + uint32(i) + src
		} else {
			dest = src - (c.pos + uint32(i))
		}
		buf[i] = 0x48 | byte(dest>>24&3)
		buf[i+1] = byte(dest >> 16)
		buf[i+2] = byte(dest >> 8)
		buf[i+3] = buf[i+3]&3 | byte(dest)
	}
	return i
}

func (c *Converter) sparc(buf []byte) int {
	i := 0
	for ; i+4 <= len(buf); i += 4 {
		if !(buf[i] == 0x40 && buf[i+1]&0xC0 == 0 || buf[i] == 0x7F && buf[i+1]&0xC0 == 0xC0) {
			continue
		}
		src := binary.BigEndian.Uint32(buf[i:]) << 2
		var dest uint32
		if c.encode {
			dest = c.pos + uint32(i) + src
		} else {
			dest = src - (c.pos + uint32(i))
		}
		dest >>= 2
		dest = (0-(dest>>22&1))<<22&0x3FFFFFFF | dest&0x3FFFFF | 0x40000000
		binary.BigEndian.PutUint32(buf[i:], dest)
	}
	return i
}

var ia64Branch = [32]uint32{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	4, 4, 6, 6, 0, 0, 7, 7, 4, 4, 0, 0, 4, 4, 0, 0}

func (c *Converter) ia64(buf []byte) int {
	i := 0
	for ; i+16 <= len(buf); i += 16 {
		mask := ia64Branch[buf[i]&0x1F]
		bitPos := uint32(5)
		for slot := 0; slot < 3; slot, bitPos = slot+1, bitPos+41 {
			if mask>>slot&1 == 0 {
				continue
			}
			bytePos := int(bitPos >> 3)
			bitRes := bitPos & 7
			var inst uint64
			for j := 0; j < 6; j++ {
				inst |= uint64(buf[i+j+bytePos]) << (8 * j)
			}
			norm := inst >> bitRes
			if norm>>37&0xF != 0x5 || norm>>9&7 != 0 {
				continue
			}
			src := uint32(norm>>13&0xFFFFF) | uint32(norm>>36&1)<<20
			src <<= 4
			var dest uint32
			if c.encode {
				dest = c.pos + uint32(i) + src
			} else {
				dest = src - (c.pos + uint32(i))
			}
			dest >>= 4
			norm &^= uint64(0x8FFFFF) << 13
			norm |= uint64(dest&0xFFFFF) << 13
			norm |= uint64(dest&0x100000) << (36 - 20)
			inst &= 1<<bitRes - 1
			inst |= norm << bitRes
			for j := 0; j < 6; j++ {
				buf[i+j+bytePos] = byte(inst >> (8 * j))
			}
		}
	}
	return i
}

func (c *Converter) arm64(buf []byte) int {
	i := 0
	for ; i+4 <= len(buf); i += 4 {
		pc := c.pos + uint32(i)
		instr := binary.LittleEndian.Uint32(buf[i:])
		if instr>>26 == 0x25 {
			src := instr
			pc >>= 2
			if !c.encode {
				pc = 0 - pc
			}
			binary.LittleEndian.PutUint32(buf[i:], 0x94000000|(src+pc)&0x03FFFFFF)
		} else if instr&0x9F000000 == 0x90000000 {
			src := instr>>29&3 | instr>>3&0x001FFFFC
			if (src+0x00020000)&0x001C0000 != 0 {
				continue
			}
			instr &= 0x9000001F
			pc >>= 12
			if !c.encode {
				pc = 0 - pc
			}
			dest := src + pc
			instr |= (dest & 3) << 29
			instr |= (dest & 0x0003FFFC) << 3
			instr |= (0 - (dest & 0x00020000)) & 0x00E00000
			binary.LittleEndian.PutUint32(buf[i:], instr)
		}
	}
	return i
}

// The RISC-V converter (xz 5.6 and 7-Zip 24) rewrites JAL and
// AUIPC+JALR/load pairs. Its encoded form is not a plain function of the
// instruction, so encoding and decoding are written out separately, as in
// liblzma.

func (c *Converter) riscvEncode(buf []byte) int {
	if len(buf) < 8 {
		return 0
	}
	last := len(buf) - 8
	i := 0
	for ; i <= last; i += 2 {
		inst := uint32(buf[i])
		if inst == 0xEF { // JAL
			b1 := uint32(buf[i+1])
			if b1&0x0D != 0 {
				continue
			}
			b2, b3 := uint32(buf[i+2]), uint32(buf[i+3])
			addr := (b1&0xF0)<<8 | (b2&0x0F)<<16 | (b2&0x10)<<7 | (b2&0xE0)>>4 | (b3&0x7F)<<4 | (b3&0x80)<<13
			addr += c.pos + uint32(i)
			buf[i+1] = byte(b1&0x0F | addr>>13&0xF0)
			buf[i+2] = byte(addr >> 9)
			buf[i+3] = byte(addr >> 1)
			i += 4 - 2
			continue
		}
		if inst&0x7F != 0x17 { // AUIPC
			continue
		}
		inst = binary.LittleEndian.Uint32(buf[i:])
		if inst&0xE80 != 0 {
			// rd is not x0 or x2: convert if the next instruction uses
			// rd as its base register.
			inst2 := binary.LittleEndian.Uint32(buf[i+4:])
			if (inst<<8^(inst2-3))&0xF8003 != 0 {
				i += 6 - 2
				continue
			}
			addr := inst&0xFFFFF000 + (inst2>>20 - inst2>>19&0x1000)
			addr += c.pos + uint32(i)
			binary.LittleEndian.PutUint32(buf[i:], 0x17|2<<7|inst2<<12)
			binary.BigEndian.PutUint32(buf[i+4:], addr)
		} else {
			// rd is x0 or x2: this may be an encoded pair; swap it into
			// the form the decoder will swap back.
			fakeRS1 := inst >> 27
			if (inst-0x3117)<<18 >= fakeRS1&0x1D {
				i += 4 - 2
				continue
			}
			fakeAddr := binary.LittleEndian.Uint32(buf[i+4:])
			binary.LittleEndian.PutUint32(buf[i:], 0x17|fakeRS1<<7|fakeAddr&0xFFFFF000)
			binary.LittleEndian.PutUint32(buf[i+4:], inst>>12|fakeAddr<<20)
		}
		i += 8 - 2
	}
	return i
}

func (c *Converter) riscvDecode(buf []byte) int {
	if len(buf) < 8 {
		return 0
	}
	last := len(buf) - 8
	i := 0
	for ; i <= last; i += 2 {
		inst := uint32(buf[i])
		if inst == 0xEF {
			b1 := uint32(buf[i+1])
			if b1&0x0D != 0 {
				continue
			}
			b2, b3 := uint32(buf[i+2]), uint32(buf[i+3])
			addr := (b1&0xF0)<<13 | b2<<9 | b3<<1
			addr -= c.pos + uint32(i)
			buf[i+1] = byte(b1&0x0F | addr>>8&0xF0)
			buf[i+2] = byte(addr>>16&0x0F | addr>>7&0x10 | addr<<4&0xE0)
			buf[i+3] = byte(addr>>4&0x7F | addr>>13&0x80)
			i += 4 - 2
			continue
		}
		if inst&0x7F != 0x17 {
			continue
		}
		inst = binary.LittleEndian.Uint32(buf[i:])
		var inst2 uint32
		if inst&0xE80 != 0 {
			inst2 = binary.LittleEndian.Uint32(buf[i+4:])
			if (inst<<8^(inst2-3))&0xF8003 != 0 {
				i += 6 - 2
				continue
			}
			addr := inst&0xFFFFF000 + inst2>>20
			inst = 0x17 | 2<<7 | inst2<<12
			inst2 = addr
		} else {
			rs1 := inst >> 27
			if (inst-0x3117)<<18 >= rs1&0x1D {
				i += 4 - 2
				continue
			}
			addr := binary.BigEndian.Uint32(buf[i+4:])
			addr -= c.pos + uint32(i)
			inst2 = inst>>12 | addr<<20
			inst = 0x17 | rs1<<7 | (addr+0x800)&0xFFFFF000
		}
		binary.LittleEndian.PutUint32(buf[i:], inst)
		binary.LittleEndian.PutUint32(buf[i+4:], inst2)
		i += 8 - 2
	}
	return i
}

// reader applies a decoding converter to a stream.
type reader struct {
	r    io.Reader
	c    *Converter
	buf  []byte
	conv int // buf[:conv] is converted and ready
	rd   int
	err  error
}

// NewReader returns a reader that undoes kind's filter on the data from r.
func NewReader(r io.Reader, kind Kind, start uint32) (io.Reader, error) {
	c, err := New(kind, start, false)
	if err != nil {
		return nil, err
	}
	return &reader{r: r, c: c, buf: make([]byte, 0, 64<<10)}, nil
}

func (z *reader) Read(p []byte) (int, error) {
	for z.rd == z.conv {
		if z.err != nil {
			if len(z.buf) > z.conv {
				z.conv = len(z.buf) // unconvertible tail at the end
				break
			}
			return 0, z.err
		}
		// Move the unconverted tail to the front and read more.
		n := copy(z.buf[:cap(z.buf)], z.buf[z.conv:])
		z.buf = z.buf[:n]
		z.rd, z.conv = 0, 0
		m, err := z.r.Read(z.buf[n:cap(z.buf)])
		z.buf = z.buf[:n+m]
		z.err = err
		z.conv = z.c.Convert(z.buf)
	}
	n := copy(p, z.buf[z.rd:z.conv])
	z.rd += n
	return n, nil
}

// writer applies an encoding converter to a stream.
type writer struct {
	w   io.Writer
	c   *Converter
	buf []byte
	err error
}

// NewWriter returns a writer that applies kind's filter before writing to
// w. Close flushes the last few bytes; it does not close w.
func NewWriter(w io.Writer, kind Kind, start uint32) (io.WriteCloser, error) {
	c, err := New(kind, start, true)
	if err != nil {
		return nil, err
	}
	return &writer{w: w, c: c}, nil
}

func (z *writer) Write(p []byte) (int, error) {
	if z.err != nil {
		return 0, z.err
	}
	z.buf = append(z.buf, p...)
	if len(z.buf) >= 32<<10 {
		n := z.c.Convert(z.buf)
		if _, z.err = z.w.Write(z.buf[:n]); z.err != nil {
			return 0, z.err
		}
		z.buf = z.buf[:copy(z.buf, z.buf[n:])]
	}
	return len(p), nil
}

var errClosed = errors.New("bcj: writer is closed")

func (z *writer) Close() error {
	if z.err == errClosed {
		return nil
	}
	if z.err != nil {
		return z.err
	}
	z.c.Convert(z.buf) // bytes after what it converts are written as they are
	if _, z.err = z.w.Write(z.buf); z.err != nil {
		return z.err
	}
	z.err = errClosed
	return nil
}

// Delta is the xz/7z delta filter state.
type Delta struct {
	dist int
	hist [256]byte
	pos  byte
}

// NewDelta returns a delta filter for a byte distance of 1 to 256.
func NewDelta(dist int) (*Delta, error) {
	if dist < 1 || dist > 256 {
		return nil, errors.New("bcj: delta distance must be 1 to 256")
	}
	return &Delta{dist: dist}, nil
}

// Decode undoes the filter in place.
func (d *Delta) Decode(buf []byte) {
	for i := range buf {
		buf[i] += d.hist[byte(d.dist+int(d.pos))]
		d.hist[d.pos] = buf[i]
		d.pos--
	}
}

// Encode applies the filter in place.
func (d *Delta) Encode(buf []byte) {
	for i, b := range buf {
		t := d.hist[byte(d.dist+int(d.pos))]
		d.hist[d.pos] = b
		d.pos--
		buf[i] = b - t
	}
}

type deltaReader struct {
	r io.Reader
	d *Delta
}

// NewDeltaReader returns a reader that undoes the delta filter.
func NewDeltaReader(r io.Reader, dist int) (io.Reader, error) {
	d, err := NewDelta(dist)
	if err != nil {
		return nil, err
	}
	return &deltaReader{r, d}, nil
}

func (z *deltaReader) Read(p []byte) (int, error) {
	n, err := z.r.Read(p)
	z.d.Decode(p[:n])
	return n, err
}
