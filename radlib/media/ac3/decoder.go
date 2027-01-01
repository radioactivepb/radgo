package ac3

import (
	"math"

	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/internal/pktdec"
)

// maxPacket is how many samples of each channel a packet can hold, about five
// seconds. Frames of a few bytes would otherwise fill the memory.
const maxPacket = 1 << 18

// decoder decodes packets of one or more frames. It implements pktdec.Codec.
type decoder struct {
	fullRange bool // leaves out the dynamic range compression
	format    audio.Format
	speakers  audio.Layout // of the output, as in header

	streams []*stream // the independent one and those that add to it
	m       mantissas
	bank    *filterBank
	buf     []byte
	checked bool // a frame had the right checksum
	routes  []route
	made    routing      // what routes is for
	block   [256]float32 // samples
	pcm     []float32
}

// stream is a substream.
type stream struct {
	frame
	tail [maxCoded][128]float32
}

// route takes a channel of a stream to one of the output.
type route struct {
	stream, ch, out int
	gain            float32
}

// routing is what the routes depend on.
type routing struct {
	n                int
	speakers         [9][maxCoded]audio.Layout
	center, surround float32
}

func newDecoder(fullRange bool) *decoder {
	return &decoder{fullRange: fullRange, bank: newFilterBank()}
}

// program finds the frames at the start of b that belong together: one
// frame and those that add channels to it. rest is what follows, without
// frames of other programs. The slice is good until the next call.
func program(b []byte, hs []header) (_ []header, at []int, rest int, err error) {
	hs = hs[:0]
	pos := 0
	skip := false
	for pos < len(b) {
		h, err := parseHeader(b[pos:])
		if err != nil {
			if len(hs) == 0 {
				return nil, nil, 0, err
			}
			break // something else behind the frames
		}
		if h.kind != dependent {
			if h.id == 0 && len(hs) > 0 {
				break
			}
			skip = h.id != 0
		}
		if !skip && (len(hs) > 0 || h.kind != dependent) && len(hs) < 9 {
			if h.size > len(b)-pos {
				return nil, nil, 0, errCut
			}
			if len(hs) == 0 || h.blocks == hs[0].blocks && h.rate == hs[0].rate {
				hs, at = append(hs, h), append(at, pos)
			}
		}
		pos += h.size
	}
	return hs, at, min(pos, len(b)), nil
}

// probe sets the output by the first packet and returns its frames.
func (d *decoder) probe(p []byte) (frames int, err error) {
	for len(p) > 0 {
		hs, _, rest, err := program(p, nil)
		if err != nil {
			if frames > 0 {
				break
			}
			return 0, err
		}
		if len(hs) > 0 && frames == 0 {
			for i := range hs {
				for _, s := range hs[i].speakers {
					d.speakers |= s
				}
			}
			d.expect(hs[0].rate, d.speakers)
		}
		if len(hs) > 0 {
			frames += hs[0].blocks * blockSize
		}
		p = p[rest:]
	}
	if frames == 0 {
		return 0, errHeader
	}
	return frames, nil
}

// expect sets the output.
func (d *decoder) expect(rate int, s audio.Layout) {
	if s&(audio.BackLeft|audio.BackRight) != 0 && s&(sideL|sideR) == 0 {
		s ^= sideL | sideR | audio.BackLeft | audio.BackRight
	}
	d.speakers, d.made = s, routing{}
	d.format = audio.Format{SampleRate: rate, Channels: s.Channels(), Layout: layoutOf(s)}
}

// layoutOf names the surround channels: they are at the sides only when there
// are others at the back.
func layoutOf(s audio.Layout) audio.Layout {
	if s&(sideL|sideR) == sideL|sideR && s&(audio.BackLeft|audio.BackRight|back) == 0 {
		s ^= sideL | sideR | audio.BackLeft | audio.BackRight
	}
	return s
}

// Reset implements pktdec.Codec.
func (d *decoder) Reset(bool) {
	for _, s := range d.streams {
		s.tail = [maxCoded][128]float32{}
	}
}

// Decode implements pktdec.Codec.
func (d *decoder) Decode(p []byte) (int, error) {
	n, err := d.decode(p)
	if err != nil {
		d.Reset(false)
	}
	return n, err
}

func (d *decoder) decode(p []byte) (total int, err error) {
	if len(p) == 0 {
		return 0, errHeader
	}
	var list [9]header
	d.pcm = d.pcm[:0]
	for len(p) > 0 {
		hs, at, rest, err := program(p, list[:])
		if err != nil {
			if total > 0 && err == errHeader {
				break
			}
			return 0, err
		}
		if len(hs) > 0 {
			for i := range hs {
				if err := d.parse(i, p[at[i]:], &hs[i]); err != nil {
					return 0, err
				}
			}
			if total >= maxPacket {
				return 0, errPacket
			}
			d.synthesize(len(hs))
			total += hs[0].blocks * blockSize
		}
		p = p[rest:]
	}
	if pktdec.TooLoud(d.pcm) {
		return 0, errLoud
	}
	return total, nil
}

// parse reads the frame at the start of b into stream i.
func (d *decoder) parse(i int, b []byte, h *header) error {
	if h.rate != d.format.SampleRate {
		return errRate
	}
	b = b[:h.size]
	// Some encoders write wrong checksums, so they count only in a file
	// that has right ones.
	if checksum(b[2:]) == 0 {
		d.checked = true
	} else if d.checked {
		return errChecksum
	}
	d.buf = append(append(d.buf[:0], b...), make([]byte, padding)...)
	if i == len(d.streams) {
		d.streams = append(d.streams, &stream{frame: frame{m: &d.m}})
	}
	// The noise depends on the frame only, so that it is the same after a
	// seek.
	d.m.random = uint32(len(b))
	for _, v := range b[len(b)-min(16, len(b)):] {
		d.m.random = d.m.random*31 + uint32(v)
	}
	return d.streams[i].parse(d.buf, h)
}

// synthesize appends the samples of the first n streams to pcm.
func (d *decoder) synthesize(n int) {
	d.route(n)
	ch := d.format.Channels
	blocks := d.streams[0].blocks
	from := len(d.pcm)
	size := blocks * blockSize * ch
	if cap(d.pcm) < from+size {
		d.pcm = append(make([]float32, 0, max(from+size, maxBlocks*blockSize*ch)), d.pcm...)
	}
	d.pcm = d.pcm[:from+size]
	clear(d.pcm[from:])
	// The last stream has the dynamic range for all.
	gains := &d.streams[n-1].gain
	for i := 0; i < len(d.routes); {
		first := d.routes[i]
		last := i + 1
		for last < len(d.routes) && d.routes[last].stream == first.stream && d.routes[last].ch == first.ch {
			last++
		}
		s := d.streams[first.stream]
		for b := range blocks {
			gain := float32(1)
			if !d.fullRange {
				gain = gains[b][0]
				if s.mode == 0 && first.ch == 1 {
					gain = gains[b][1]
				}
			}
			d.bank.block(&d.block, &s.coef[first.ch][b], &s.tail[first.ch], first.ch < s.full && s.short[b][first.ch], gain)
			for _, r := range d.routes[i:last] {
				out := d.pcm[from+b*blockSize*ch+r.out:]
				if r.gain == 1 {
					for k, v := range d.block {
						out[k*ch] += v
					}
				} else {
					for k, v := range d.block {
						out[k*ch] += v * r.gain
					}
				}
			}
		}
		i = last
	}
}

// route finds where the channels of the first n streams go.
func (d *decoder) route(n int) {
	want := routing{n: n, center: d.streams[0].center, surround: d.streams[0].surround}
	for i, s := range d.streams[:n] {
		want.speakers[i] = s.speakers
	}
	if want == d.made {
		return
	}
	d.made = want
	d.routes = d.routes[:0]
	all := audio.Layout(0)
	for i := range n {
		for _, s := range want.speakers[i] {
			all |= s
		}
	}
	for i := range n {
	channels:
		for ch, s := range want.speakers[i] {
			if s == 0 {
				continue
			}
			for j := i + 1; j < n; j++ {
				for _, other := range want.speakers[j] {
					if s == other {
						continue channels // a later stream replaces it
					}
				}
			}
			to := func(speaker audio.Layout, gain float32) {
				if gain > 0 && d.speakers&speaker != 0 {
					out := (d.speakers & (speaker - 1)).Channels()
					d.routes = append(d.routes, route{i, ch, out, gain})
				}
			}
			if d.speakers&s != 0 {
				to(s, 1)
				continue
			}
			mix(s, d.speakers, all, want.center, want.surround, to)
		}
	}
}

// mix says where the sound of a speaker goes that the output does not have,
// clause 6.8. That happens when the channels change within a track.
func mix(s, out, in audio.Layout, center, surround float32, to func(audio.Layout, float32)) {
	const half = math.Sqrt2 / 2
	const (
		lefts  = left | audio.BackLeft | sideL | audio.FrontLeftOfCenter | audio.TopFrontLeft | audio.TopBackLeft
		rights = right | audio.BackRight | sideR | audio.FrontRightOfCenter | audio.TopFrontRight | audio.TopBackRight
		behind = back | audio.BackLeft | audio.BackRight | sideL | sideR | audio.TopBackLeft | audio.TopBackRight
	)
	stereo := out&(left|right) == left|right
	switch {
	case s == lfe:
	case s == audio.FrontCenter:
		if in&(left|right) == 0 {
			center = half // mono
		}
		to(left, center)
		to(right, center)
	case s&(left|right) != 0:
		to(audio.FrontCenter, half)
	case s&behind != 0 && s&(lefts|rights) != 0 && out&(sideL|sideR) != 0 && s&(sideL|sideR) == 0:
		if s&lefts != 0 {
			to(sideL, 1)
		} else {
			to(sideR, 1)
		}
	case s == back && out&(sideL|sideR) != 0:
		to(sideL, half)
		to(sideR, half)
	case s&behind != 0 && out&back != 0:
		to(back, half)
	default:
		g := surround
		if s&behind == 0 {
			g = half
		}
		switch {
		case !stereo:
			to(audio.FrontCenter, g*half)
		case s&lefts != 0:
			to(left, g)
		case s&rights != 0:
			to(right, g)
		default:
			to(left, g*half)
			to(right, g*half)
		}
	}
}
