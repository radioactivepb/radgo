package opus

// Modes of a frame.
const (
	modeSILK = iota + 1
	modeHybrid
	modeCELT
)

// Audio bandwidths.
const (
	narrowband = iota // 4 kHz
	mediumband        // 6 kHz
	wideband          // 8 kHz
	superwideband
	fullband
)

const (
	maxFrameBytes = 1275
	maxFrames     = 48
	maxPacket     = 5760 // samples at 48 kHz: 120 ms
)

// packet is what the first bytes of a packet say (RFC 6716, section 3).
type packet struct {
	mode      int
	bandwidth int
	size      int // samples in a frame at 48 kHz
	stereo    bool
	frames    [maxFrames][]byte
	n         int // frames
}

// parse reads the packet at the start of b. A self-delimited packet
// (appendix B) can be followed by others, which are returned as rest.
func (p *packet) parse(b []byte, delimited bool) (rest []byte, ok bool) {
	if len(b) == 0 {
		return nil, false
	}
	toc := b[0]
	b = b[1:]
	switch config := int(toc >> 3); {
	case config < 12:
		p.mode = modeSILK
		p.bandwidth = narrowband + config/4
		p.size = [4]int{480, 960, 1920, 2880}[config%4]
	case config < 16:
		p.mode = modeHybrid
		p.bandwidth = superwideband + (config-12)/2
		p.size = 480 << (config % 2)
	default:
		p.mode = modeCELT
		p.bandwidth = [4]int{narrowband, wideband, superwideband, fullband}[(config-16)/4]
		p.size = 120 << (config % 4)
	}
	p.stereo = toc&4 != 0

	var sizes [maxFrames]int
	pad := 0
	known := 0 // frames with a size of their own
	switch toc & 3 {
	case 0:
		p.n = 1
	case 1:
		p.n = 2
	case 2:
		p.n = 2
		known = 1
	case 3:
		if len(b) == 0 {
			return nil, false
		}
		count := b[0]
		b = b[1:]
		p.n = int(count & 63)
		if p.n == 0 || p.n*p.size > maxPacket {
			return nil, false
		}
		for more := count&64 != 0; more; {
			if len(b) == 0 {
				return nil, false
			}
			v := int(b[0])
			b = b[1:]
			if more = v == 255; more {
				v = 254
			}
			if pad += v; pad > len(b) {
				return nil, false
			}
		}
		if count&128 != 0 {
			known = p.n - 1
		}
	}
	same := toc&3 == 1 || toc&3 == 3 && known == 0
	total := 0
	for i := range known {
		if sizes[i], b, ok = frameSize(b); !ok {
			return nil, false
		}
		total += sizes[i]
	}
	last := 0
	if delimited {
		if last, b, ok = frameSize(b); !ok {
			return nil, false
		}
		if same {
			total = last * (p.n - 1)
		}
	} else {
		left := len(b) - pad - total
		if left < 0 {
			return nil, false
		}
		last = left
		if same {
			if left%p.n != 0 {
				return nil, false
			}
			last = left / p.n
			total = last * (p.n - 1)
		}
	}
	if last > maxFrameBytes || total+last+pad > len(b) {
		return nil, false
	}
	for i := range p.n {
		size := last
		if i < p.n-1 && !same {
			size = sizes[i]
		}
		p.frames[i] = b[:size:size]
		b = b[size:]
	}
	return b[pad:], true
}

// sounds reports whether any frame has more than a pause.
func (p *packet) sounds() bool {
	for _, f := range p.frames[:p.n] {
		if len(f) > 1 {
			return true
		}
	}
	return false
}

// frameSize reads the size of a frame.
func frameSize(b []byte) (size int, rest []byte, ok bool) {
	if len(b) == 0 {
		return 0, nil, false
	}
	size = int(b[0])
	if size < 252 {
		return size, b[1:], true
	}
	if len(b) < 2 {
		return 0, nil, false
	}
	return size + 4*int(b[1]), b[2:], true
}
