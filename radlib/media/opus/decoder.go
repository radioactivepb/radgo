package opus

import (
	"fmt"
	"io"
)

// multi decodes the packets of one or more streams to channels.
type multi struct {
	channels int
	mapping  []uint8
	gain     float32
	streams  []*stream
	packets  []packet
	out      []float32 // of one stream
}

func newMulti(h *head) *multi {
	m := &multi{
		channels: h.channels,
		mapping:  h.mapping,
		gain:     h.gain,
		packets:  make([]packet, h.streams),
	}
	for i := range h.streams {
		channels := 1
		if i < h.coupled {
			channels = 2
		}
		m.streams = append(m.streams, newStream(channels))
	}
	return m
}

func (m *multi) reset() {
	for _, s := range m.streams {
		s.reset()
	}
}

// parse takes a packet apart and returns the number of samples it has for
// each channel, or 0 if it is damaged.
func (m *multi) parse(b []byte) int {
	size := 0
	for i := range m.packets {
		p := &m.packets[i]
		rest, ok := p.parse(b, i < len(m.packets)-1)
		if !ok || i > 0 && p.n*p.size != size {
			return 0
		}
		size = p.n * p.size
		b = rest
	}
	return size
}

// decode decodes the packet that parse has read to dst, which has room for
// its samples. It reports whether all frames were good; those that are not
// are silent.
func (m *multi) decode(dst []float32) bool {
	good := true
	m.each(dst, func(i int, s *stream, out []float32) {
		p := &m.packets[i]
		n := p.size * s.channels
		for _, f := range p.frames[:p.n] {
			if !s.decode(p, f, out[:n]) {
				good = false
				clear(out[:n])
				s.reset()
			}
			out = out[n:]
		}
	})
	return good
}

// conceal fills dst with something like what was there before.
func (m *multi) conceal(dst []float32) {
	m.each(dst, func(_ int, s *stream, out []float32) {
		s.conceal(len(out)/s.channels, out)
	})
}

// each lets f fill the output of each stream and puts it in the channels of
// dst.
func (m *multi) each(dst []float32, f func(i int, s *stream, out []float32)) {
	clear(dst)
	size := len(dst) / m.channels
	first := 0 // the number of the stream's first channel
	for i, s := range m.streams {
		n := size * s.channels
		if cap(m.out) < n {
			m.out = make([]float32, n)
		}
		out := m.out[:n]
		f(i, s, out)
		for ch, v := range m.mapping {
			from := int(v) - first
			if v == silentChannel || from < 0 || from >= s.channels {
				continue
			}
			for k := range size {
				dst[k*m.channels+ch] = out[k*s.channels+from] * m.gain
			}
		}
		first += s.channels
	}
}

// SampleRate is the number of samples per second and channel that a Decoder
// and a Reader give, whatever the encoder was fed with.
const SampleRate = 48000

// MaxPacketSamples is the most samples per channel in a packet: 120 ms.
const MaxPacketSamples = maxPacket

// Decoder decodes single packets, as a program gets them that receives Opus
// over a network (RTP, WebRTC). For files, use Reader. Make one with
// NewDecoder; the zero value is not usable. Use it from one goroutine at a
// time.
type Decoder struct {
	m *multi
}

// NewDecoder returns a Decoder that gives 1 or 2 channels. It decodes mono
// and stereo packets alike: a mono packet is given to both channels, and a
// stereo packet is mixed to one.
func NewDecoder(channels int) (*Decoder, error) {
	if channels != 1 && channels != 2 {
		return nil, fmt.Errorf("%w: a Decoder for %d channels", ErrUnsupported, channels)
	}
	return &Decoder{m: newMulti(&head{
		channels: channels, gain: 1, streams: 1, coupled: channels - 1, mapping: orders[channels],
	})}, nil
}

// Decode decodes a packet to dst, with the channels interleaved, and returns
// how many samples it wrote, counted over all channels. With room for
// MaxPacketSamples of each channel, dst is always long enough; when it is not,
// the error is io.ErrShortBuffer and nothing is lost. A packet that cannot be
// decoded gives an error that matches audio.ErrDamaged, and counts as one
// that did not come: call Conceal for it.
//
// Keep the order of the packets. For one that did not come in time call
// Conceal before the next Decode.
func (d *Decoder) Decode(dst []float32, packet []byte) (n int, err error) {
	size := d.m.parse(packet)
	if size == 0 {
		return 0, errPacket
	}
	if n = size * d.m.channels; n > len(dst) {
		return 0, io.ErrShortBuffer
	}
	if !d.m.decode(dst[:n]) {
		return 0, errPacket
	}
	return n, nil
}

// Conceal fills dst with a continuation of the sound for packets that did not
// come, which fades out if it goes on. The length of dst says how much is
// missing: usually as much as the packets before had. It must be a multiple
// of 2.5 ms, 120 samples for each channel, or Conceal panics.
func (d *Decoder) Conceal(dst []float32) {
	if len(dst)%(120*d.m.channels) != 0 {
		panic("opus: Conceal needs a multiple of 120 samples for each channel")
	}
	d.m.conceal(dst)
}

// Reset forgets the packets so far, for the start of another stream.
func (d *Decoder) Reset() { d.m.reset() }
