package alac

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// The setup data of a track, ALACSpecificConfig.
type config struct {
	frames   int    // in a full packet
	depth    int    // bits of a sample
	factor   uint32 // of the adaptive code, called pb
	mean     uint32 // at the start of a packet, called mb
	maxParam uint8  // of the code, called kb
	channels int
	rate     int
}

const (
	configSize = 24
	// maxFrames is the most frames of a packet that are accepted. Apple's
	// encoder writes 4,096, and other values are rare.
	maxFrames   = 1 << 16
	maxChannels = 8
)

func parseConfig(b []byte) (c config, err error) {
	if len(b) < configSize {
		return c, fmt.Errorf("%w: no setup data", ErrFormat)
	}
	be := binary.BigEndian
	c = config{
		frames:   int(min(be.Uint32(b), math.MaxInt32)),
		depth:    int(b[5]),
		factor:   uint32(b[6]),
		mean:     uint32(b[7]),
		maxParam: b[8],
		channels: int(b[9]),
		rate:     int(min(be.Uint32(b[20:]), math.MaxInt32)),
	}
	switch {
	case b[4] != 0:
		return c, fmt.Errorf("%w: version %d", ErrUnsupported, b[4])
	case c.depth != 16 && c.depth != 20 && c.depth != 24 && c.depth != 32:
		return c, fmt.Errorf("%w: samples of %d bits", ErrUnsupported, c.depth)
	case c.frames < 1 || c.channels < 1 || c.rate < 1 || c.maxParam < 1 || c.maxParam > 24:
		return c, fmt.Errorf("%w: wrong setup data", ErrFormat)
	case c.frames > maxFrames:
		return c, fmt.Errorf("%w: packets of %d frames", ErrTooLarge, c.frames)
	case c.channels > maxChannels:
		return c, fmt.Errorf("%w: %d channels", ErrUnsupported, c.channels)
	}
	return c, nil
}

// layouts are the speakers of a stream by the number of channels, and order
// the places in a frame that the channels of a packet, in turn, go to. A
// packet begins with the centre.
var (
	layouts = [maxChannels + 1]audio.Layout{
		1: audio.Mono,
		2: audio.Stereo,
		3: audio.Stereo | audio.FrontCenter,
		4: audio.Stereo | audio.FrontCenter | audio.BackCenter,
		5: audio.Surround50,
		6: audio.Surround51,
		7: audio.Surround51 | audio.BackCenter,
		8: audio.Surround51 | audio.FrontLeftOfCenter | audio.FrontRightOfCenter,
	}
	order = [maxChannels + 1][]uint8{
		1: {0},
		2: {0, 1},
		3: {2, 0, 1},                // C L R
		4: {2, 0, 1, 3},             // C L R Cs
		5: {2, 0, 1, 3, 4},          // C L R Ls Rs
		6: {2, 0, 1, 4, 5, 3},       // C L R Ls Rs LFE
		7: {2, 0, 1, 4, 5, 6, 3},    // C L R Ls Rs Cs LFE
		8: {2, 6, 7, 0, 1, 4, 5, 3}, // C Lc Rc L R Ls Rs LFE
	}
)

// decoder decodes packets. They do not depend on each other.
type decoder struct {
	config
	buf  []byte     // the packet, with padding
	ch   [2][]int32 // the channels of an element
	low  [2][]int32 // the bits that were cut off the samples
	pcm  []int32    // interleaved
	coef [2][32]int16
}

func newDecoder(c config) *decoder {
	d := &decoder{config: c, pcm: make([]int32, c.frames*c.channels)}
	for i := range min(c.channels, 2) {
		d.ch[i] = make([]int32, c.frames)
	}
	return d
}

// Reset implements pktdec.Codec.
func (d *decoder) Reset(bool) {}

var (
	errCut     = errors.New("the packet ends early")
	errElement = errors.New("wrong data in the packet")
)

// The parts of a packet, by their tags.
const (
	tagMono = iota
	tagPair
	tagCoupling
	tagLFE
	tagData
	tagProgram
	tagFill
	tagEnd
)

// Decode implements pktdec.Codec: it puts the samples of a packet in pcm.
func (d *decoder) Decode(p []byte) (int, error) {
	d.buf = append(append(d.buf[:0], p...), make([]byte, padding)...)
	r := &bitReader{b: d.buf, end: 8 * len(p)}
	frames, next := 0, 0 // of the packet; the next channel
	for {
		tag := r.read(3)
		if r.over() {
			// FFmpeg and others leave the end mark out at times.
			if next == d.channels {
				return frames, nil
			}
			return 0, errCut
		}
		switch tag {
		case tagMono, tagLFE, tagPair:
			n := 1
			if tag == tagPair {
				n = 2
			}
			if next+n > d.channels {
				return 0, errElement
			}
			got, err := d.element(r, n, next)
			if err != nil {
				return 0, err
			}
			if next > 0 && got != frames {
				return 0, errElement
			}
			frames = got
			if next += n; next == d.channels {
				return frames, nil // only filling can follow
			}
		case tagData:
			r.read(4)
			align := r.read(1) != 0
			n := int(r.read(8))
			if n == 255 {
				n += int(r.read(8))
			}
			if align {
				r.pos = (r.pos + 7) &^ 7
			}
			r.pos += 8 * n
		case tagFill:
			n := int(r.read(4))
			if n == 15 {
				n += int(r.read(8)) - 1
			}
			r.pos += 8 * n
		default: // the end, or what no encoder writes
			return 0, errElement
		}
	}
}

// predictor is how a channel was predicted.
type predictor struct {
	mode, shift int
	factor      uint32
	coef        []int16
}

// element decodes one channel or a pair and puts them in pcm, from the
// channel first on. It returns the number of frames.
func (d *decoder) element(r *bitReader, n, first int) (int, error) {
	r.read(4) // the number of the element
	if r.read(12) != 0 {
		return 0, errElement
	}
	partial := r.read(1) != 0
	cut := int(r.read(2)) * 8 // the lowest bits, stored as they are
	plain := r.read(1) != 0
	frames := d.frames
	if partial {
		c := r.read(32)
		if c > uint32(d.frames) || c == 0 {
			return 0, errElement
		}
		frames = int(c)
	}
	if cut >= d.depth || cut == 24 {
		return 0, errElement
	}
	var ch [2][]int32
	for i := range n {
		ch[i] = d.ch[i][:frames]
	}
	if plain {
		if r.end-r.pos < frames*n*d.depth {
			return 0, errCut
		}
		for i := range frames {
			for c := range n {
				ch[c][i] = r.signed(d.depth)
			}
		}
		d.store(ch[:n], first, 0)
		return frames, nil
	}

	size := d.depth - cut + n - 1 // the side has a bit more
	if size > 32 {
		return 0, errElement
	}
	mixShift := r.read(8)
	mix := r.signed(8)
	var ps [2]predictor
	for c := range n {
		p := &ps[c]
		p.mode = int(r.read(4))
		p.shift = int(r.read(4))
		p.factor = r.read(3)
		p.coef = d.coef[c][:r.read(5)]
		for i := range p.coef {
			p.coef[i] = int16(r.read(16))
		}
	}
	if cut > 0 {
		if r.end-r.pos < frames*n*cut {
			return 0, errCut
		}
		for c := range n {
			if d.low[c] == nil {
				d.low[c] = make([]int32, d.frames)
			}
		}
		for i := range frames {
			for c := range n {
				d.low[c][i] = int32(r.read(cut))
			}
		}
	}
	for c := range n {
		p := &ps[c]
		if !r.residuals(ch[c], size, d.factor*p.factor/4, &d.config) {
			return 0, errCut
		}
		if p.mode != 0 {
			// The residuals were coded as differences once more.
			sums(ch[c], size)
		}
		predict(ch[c], p.coef, size, p.shift)
	}
	if n == 2 && mix != 0 {
		if mixShift > 31 {
			return 0, errElement
		}
		u, v := ch[0], ch[1][:len(ch[0])]
		for i := range u {
			l := u[i] + v[i] - mix*v[i]>>mixShift
			u[i], v[i] = l, l-v[i]
		}
	}
	d.store(ch[:n], first, cut)
	return frames, nil
}

// store puts the channels of an element in pcm, with their lowest bits.
func (d *decoder) store(ch [][]int32, first, cut int) {
	if cut > 0 {
		for c, s := range ch {
			low := d.low[c][:len(s)]
			for i := range s {
				s[i] = s[i]<<cut | low[i]
			}
		}
	}
	// Damaged data can give values of more bits.
	up := uint(32-d.depth) & 31
	if d.channels == 2 && len(ch) == 2 {
		l, r := ch[0], ch[1][:len(ch[0])]
		pcm := d.pcm[:2*len(l)]
		for i := range l {
			pcm[2*i], pcm[2*i+1] = l[i]<<up>>up, r[i]<<up>>up
		}
		return
	}
	for c, s := range ch {
		pcm := d.pcm[order[d.channels][first+c]:]
		for i, v := range s {
			pcm[i*d.channels] = v << up >> up
		}
	}
}
