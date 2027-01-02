// Package adpcm decodes the three common kinds of 4-bit ADPCM: IMA as WAVE
// and AVI files have it, IMA as QuickTime has it ("ima4"), and Microsoft's.
// All three are cut into blocks that begin with the state of the decoder, so
// a block decodes alone.
//
// The IMA algorithm is that of the IMA Digital Audio Focus and Technical
// Working Group's "Recommended Practices for Enhancing Digital Audio
// Compatibility in Multimedia Systems" (1992); Microsoft's is the one of the
// Multimedia Programming Interface's data standards. No decoder's source was
// read for this; FFmpeg was run to compare the output.
package adpcm

import (
	"encoding/binary"
	"errors"
)

// Kind is the layout of a block.
type Kind uint8

// The kinds.
const (
	IMA Kind = iota // WAVE format 0x11
	QT              // QuickTime's "ima4"
	MS              // WAVE format 2
)

// MaxChannels is the most channels that are decoded.
const MaxChannels = 32

// maxCoefs bounds Microsoft's table of predictors, whose index is a byte.
const maxCoefs = 256

// qtBlock is the size of one channel's block of "ima4", which holds 64
// samples.
const (
	qtBlock  = 34
	qtFrames = 64
)

// ErrSetup is returned for channels or setup data that cannot be.
var ErrSetup = errors.New("adpcm: bad setup")

var steps = [89]int32{
	7, 8, 9, 10, 11, 12, 13, 14, 16, 17,
	19, 21, 23, 25, 28, 31, 34, 37, 41, 45,
	50, 55, 60, 66, 73, 80, 88, 97, 107, 118,
	130, 143, 157, 173, 190, 209, 230, 253, 279, 307,
	337, 371, 408, 449, 494, 544, 598, 658, 724, 796,
	876, 963, 1060, 1166, 1282, 1411, 1552, 1707, 1878, 2066,
	2272, 2499, 2749, 3024, 3327, 3660, 4026, 4428, 4871, 5358,
	5894, 6484, 7132, 7845, 8630, 9493, 10442, 11487, 12635, 13899,
	15289, 16818, 18500, 20350, 22385, 24623, 27086, 29794, 32767,
}

var indexSteps = [16]int32{-1, -1, -1, -1, 2, 4, 6, 8, -1, -1, -1, -1, 2, 4, 6, 8}

// A code stands for a difference of about (magnitude+1/2)/4 steps. The
// recommendation adds the shifted step for each bit, which qtDiff does, as
// libsndfile and SoX do for both layouts. FFmpeg multiplies for the WAVE
// layout, which rounds differently by a few units; imaDiff does the same, so
// that a WAVE file sounds bit for bit as in the players built on FFmpeg.
func qtDiff(step int32, code byte) int32 {
	diff := step >> 3
	if code&4 != 0 {
		diff += step
	}
	if code&2 != 0 {
		diff += step >> 1
	}
	if code&1 != 0 {
		diff += step >> 2
	}
	return diff
}

func imaDiff(step int32, code byte) int32 { return (2*int32(code&7) + 1) * step >> 3 }

// adapt scales Microsoft's step after a code.
var adapt = [16]int32{230, 230, 230, 230, 307, 409, 512, 614, 768, 614, 512, 409, 307, 230, 230, 230}

// standardCoefs are the predictors every Microsoft file has.
var standardCoefs = [][2]int32{{256, 0}, {512, -256}, {0, 0}, {192, 64}, {240, 0}, {460, -208}, {392, -232}}

// Decoder decodes blocks of one stream. It has no state between blocks.
type Decoder struct {
	kind     Kind
	channels int
	size     int // bytes of a block, or 0 when a packet is one
	limit    int // frames of a block by the setup data, or 0
	coefs    [][2]int32
}

// New returns a Decoder. extra is what a WAVE format chunk has behind its
// 18 bytes (samples per block, and for MS the predictors); it may be nil.
// size is the block size of the file, or 0 when the caller gives Decode one
// block at a time; for QT it is not used.
func New(kind Kind, channels, size int, extra []byte) (*Decoder, error) {
	if channels < 1 || channels > MaxChannels || kind > MS || size < 0 {
		return nil, ErrSetup
	}
	d := &Decoder{kind: kind, channels: channels, size: size}
	if kind == QT {
		d.size = qtBlock * channels
		return d, nil
	}
	if d.size != 0 && d.size < d.header() {
		return nil, ErrSetup
	}
	le := binary.LittleEndian
	if len(extra) >= 2 {
		d.limit = int(le.Uint16(extra))
	}
	if kind == MS {
		d.coefs = standardCoefs
		if len(extra) >= 4 {
			if n := int(le.Uint16(extra[2:])); n > 0 && n <= maxCoefs && len(extra) >= 4+4*n {
				d.coefs = make([][2]int32, n)
				for i := range d.coefs {
					p := extra[4+4*i:]
					d.coefs[i] = [2]int32{int32(int16(le.Uint16(p))), int32(int16(le.Uint16(p[2:])))}
				}
			}
		}
	}
	return d, nil
}

// header is the size of what a block begins with.
func (d *Decoder) header() int {
	switch d.kind {
	case IMA:
		return 4 * d.channels
	case MS:
		return 7 * d.channels
	}
	return qtBlock * d.channels
}

// Channels returns the channels of the stream.
func (d *Decoder) Channels() int { return d.channels }

// Size returns the bytes of a block, or 0 if New was not told.
func (d *Decoder) Size() int { return d.size }

// Frames returns how many frames a block of n bytes holds; a block that was
// cut off holds those that are whole.
func (d *Decoder) Frames(n int) int {
	var f int
	switch d.kind {
	case IMA:
		if n < d.header() {
			return 0
		}
		// Codes come in groups of 4 bytes, 8 samples, for each channel.
		f = 1 + (n-d.header())/(4*d.channels)*8
	case MS:
		if n < d.header() {
			return 0
		}
		f = 2 + (n-d.header())*2/d.channels
	case QT:
		return n / (qtBlock * d.channels) * qtFrames
	}
	if d.limit > 0 {
		f = min(f, d.limit)
	}
	return f
}

// Append decodes a packet and appends its samples to dst, 16 bits,
// little-endian, interleaved. A packet holds whole blocks of the size New
// was told, the last of which may be cut off, or is one block.
func (d *Decoder) Append(dst, p []byte) []byte {
	for len(p) > 0 {
		n := len(p)
		if d.size > 0 {
			n = min(n, d.size)
		}
		dst = d.block(dst, p[:n])
		p = p[n:]
	}
	return dst
}

func (d *Decoder) block(dst, p []byte) []byte {
	frames := d.Frames(len(p))
	if frames == 0 {
		return dst
	}
	at := len(dst)
	dst = append(dst, make([]byte, frames*d.channels*2)...)
	out := dst[at:]
	switch d.kind {
	case IMA:
		d.ima(out, p, frames)
	case QT:
		d.qt(out, p, frames)
	case MS:
		d.ms(out, p, frames)
	}
	return dst
}

func put(out []byte, i int, v int32) { binary.LittleEndian.PutUint16(out[2*i:], uint16(v)) }

func clamp16(v int32) int32 { return min(max(v, -32768), 32767) }

// channel is the state of one IMA channel.
type channel struct{ value, index int32 }

// add applies the difference that a code stands for and adapts the step.
func (c *channel) add(code byte, diff int32) int32 {
	if code&8 != 0 {
		diff = -diff
	}
	c.value = clamp16(c.value + diff)
	c.index = min(max(c.index+indexSteps[code&15], 0), 88)
	return c.value
}

func (d *Decoder) ima(out, p []byte, frames int) {
	n := d.channels
	data := p[4*n:]
	for ch := range n {
		h := p[4*ch:]
		c := channel{int32(int16(binary.LittleEndian.Uint16(h))), min(int32(h[2]), 88)}
		put(out, ch, c.value)
		for i := 1; i < frames; i++ {
			k := i - 1
			b := data[(k/8*n+ch)*4+k%8/2]
			code := b >> (4 * (k & 1))
			put(out, i*n+ch, c.add(code, imaDiff(steps[c.index], code)))
		}
	}
}

func (d *Decoder) qt(out, p []byte, frames int) {
	n := d.channels
	for ch := range n {
		for b := range frames / qtFrames {
			h := p[(b*n+ch)*qtBlock:][:qtBlock]
			// The predictor's top 9 bits and the step index share 16.
			v := binary.BigEndian.Uint16(h)
			c := channel{int32(int16(v & 0xff80)), min(int32(v&0x7f), 88)}
			for i := range qtFrames {
				code := h[2+i/2] >> (4 * (i & 1))
				put(out, (b*qtFrames+i)*n+ch, c.add(code, qtDiff(steps[c.index], code)))
			}
		}
	}
}

func (d *Decoder) ms(out, p []byte, frames int) {
	n := d.channels
	var coef [MaxChannels][2]int32
	var delta, s1, s2 [MaxChannels]int32
	le := binary.LittleEndian
	for ch := range n {
		i := int(p[ch])
		if i >= len(d.coefs) {
			i = 0
		}
		coef[ch] = d.coefs[i]
		delta[ch] = int32(int16(le.Uint16(p[n+2*ch:])))
		s1[ch] = int32(int16(le.Uint16(p[3*n+2*ch:])))
		s2[ch] = int32(int16(le.Uint16(p[5*n+2*ch:])))
		put(out, ch, s2[ch])
		if frames > 1 {
			put(out, n+ch, s1[ch])
		}
	}
	data := p[7*n:]
	for i := range max(frames-2, 0) * n {
		ch := i % n
		code := data[i/2]
		if i&1 == 0 {
			code >>= 4
		}
		code &= 15
		signed := int32(code)
		if code >= 8 {
			signed -= 16
		}
		guess := int32((int64(s1[ch])*int64(coef[ch][0]) + int64(s2[ch])*int64(coef[ch][1])) / 256)
		v := clamp16(guess + signed*delta[ch])
		put(out, 2*n+i, v)
		s2[ch], s1[ch] = s1[ch], v
		// A damaged block must not grow the step without end.
		delta[ch] = int32(min(max(int64(adapt[code])*int64(delta[ch])>>8, 16), 1<<22))
	}
}
