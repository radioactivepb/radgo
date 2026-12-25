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
	coupled  int          // the first streams, which have two channels
	streams  []*stream    // nil until there is something to decode
	spare    [2][]*stream // of 1 and 2 channels, from a multi before
	packets  []packet
	out      []float32 // of one stream
}

// newMulti returns a decoder for h. It takes over the memory of last, which
// is not used any more and can be nil: a small file can have thousands of
// headers.
func newMulti(h *head, last *multi) *multi {
	m := &multi{
		channels: h.channels,
		mapping:  h.mapping,
		gain:     h.gain,
		coupled:  h.coupled,
		streams:  make([]*stream, h.streams),
	}
	if last != nil {
		m.out = last.out
		m.packets = last.packets
		m.spare = last.spare
		for _, s := range last.streams {
			if s != nil {
				m.spare[s.channels-1] = append(m.spare[s.channels-1], s)
			}
		}
	}
	if cap(m.packets) < h.streams {
		m.packets = make([]packet, h.streams)
	}
	m.packets = m.packets[:h.streams]
	return m
}

func (m *multi) reset() {
	for _, s := range m.streams {
		if s != nil {
			s.reset()
		}
	}
}

// stream returns the decoder of stream i, which has 1 or 2 channels.
func (m *multi) stream(i, channels int) *stream {
	if m.streams[i] == nil {
		spare := &m.spare[channels-1]
		if n := len(*spare); n > 0 {
			m.streams[i] = (*spare)[n-1]
			m.streams[i].reset()
			*spare = (*spare)[:n-1]
		} else {
			m.streams[i] = newStream(channels)
		}
	}
	return m.streams[i]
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
	m.each(dst, func(i, channels int, out []float32) bool {
		p := &m.packets[i]
		if m.streams[i] == nil && !p.sounds() {
			return false
		}
		s := m.stream(i, channels)
		n := p.size * channels
		for _, f := range p.frames[:p.n] {
			if !s.decode(p, f, out[:n]) {
				good = false
				clear(out[:n])
				s.reset()
			}
			out = out[n:]
		}
		return true
	})
	return good
}

// conceal fills dst with something like what was there before.
func (m *multi) conceal(dst []float32) {
	m.each(dst, func(i, channels int, out []float32) bool {
		if m.streams[i] == nil {
			return false
		}
		m.streams[i].conceal(len(out)/channels, out)
		return true
	})
}

// each lets f fill the output of each stream and puts it in the channels of
// dst. f returns false for silence. Streams that no channel uses are left
// out: a header can have 255 of them.
func (m *multi) each(dst []float32, f func(i, channels int, out []float32) bool) {
	clear(dst)
	size := len(dst) / m.channels
	var used [256]bool
	for _, v := range m.mapping {
		used[v] = true
	}
	first := 0 // the number of the stream's first channel
	for i := range m.streams {
		channels := 1
		if i < m.coupled {
			channels = 2
		}
		if from := first; used[from] || channels == 2 && used[from+1] {
			n := size * channels
			if cap(m.out) < n {
				m.out = make([]float32, n)
			}
			if out := m.out[:n]; f(i, channels, out) {
				m.put(dst, out, from, channels)
			}
		}
		first += channels
	}
}

// put copies the output of a stream with the channels from first on to dst.
func (m *multi) put(dst, out []float32, first, channels int) {
	for ch, v := range m.mapping {
		from := int(v) - first
		if v == silentChannel || from < 0 || from >= channels {
			continue
		}
		for k := range len(out) / channels {
			dst[k*m.channels+ch] = out[k*channels+from] * m.gain
		}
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
//
// Experimental: no program has received Opus over a network with it yet, and
// in-band FEC is missing.
type Decoder struct {
	m *multi
}

// DecoderOptions configures a Decoder. There are no settings yet; pass nil.
//
// Experimental: no program has received Opus over a network with it yet, and
// in-band FEC is missing.
type DecoderOptions struct{}

// NewDecoder returns a Decoder that gives 1 or 2 channels; for another
// number the error matches ErrUnsupported. The Decoder takes mono and
// stereo packets alike: a mono packet is given to both channels, and a
// stereo packet is mixed to one. opt may be nil.
//
// Experimental: no program has received Opus over a network with it yet, and
// in-band FEC is missing.
func NewDecoder(channels int, opt *DecoderOptions) (*Decoder, error) {
	if channels != 1 && channels != 2 {
		return nil, fmt.Errorf("%w: a Decoder for %d channels", ErrUnsupported, channels)
	}
	return &Decoder{m: newMulti(&head{
		channels: channels, gain: 1, streams: 1, coupled: channels - 1, mapping: orders[channels],
	}, nil)}, nil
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
