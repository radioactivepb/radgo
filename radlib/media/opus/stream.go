package opus

// stream decodes one Opus stream, with one or two channels (RFC 6716,
// section 4). It always gives out the number of channels it was made for.
type stream struct {
	channels int
	silk     silkDecoder
	celt     celtDecoder
	rate     int // of the resamplers, 0 if they are empty
	resample [2]resampler

	mode      int  // of the last frame, 0 at the start
	redundant bool // it ended with a redundant CELT frame
	made      int  // samples made up since the last frame with sound
	bandwidth int
	stereo    bool
	final     uint32 // the state of the range decoder at the end of a frame

	out []float32 // where emit writes
	add [2][2 * 240]float32

	// The range decoders of a frame and of its redundant frame. They are
	// kept here because the CELT layer holds on to the one it reads from,
	// which would put a new one on the heap for every frame.
	main, extra rangeDecoder
}

func newStream(channels int) *stream {
	s := &stream{channels: channels}
	s.celt.channels = channels
	s.reset()
	return s
}

func (s *stream) reset() {
	s.silk.reset()
	s.celt.reset()
	s.rate = 0
	s.mode = 0
	s.redundant = false
	s.made = 0
}

// faded is how much is made up for what is lost before it is left silent: 2 s.
// By then the continuation of the sound has faded by some 150 dB, and a
// packet of a few bytes can ask for 22 s.
const faded = 2 * SampleRate

// emit adds sound of the SILK layer to s.out.
func (s *stream) emit(left, right []int16) {
	if s.rate != s.silk.khz {
		s.rate = s.silk.khz
		s.resample[0].start(s.rate)
		s.resample[1].start(s.rate)
	}
	n := len(left) * 48 / s.rate * s.channels
	s.resample[0].run(s.out[:n], left, s.channels)
	if s.channels == 2 {
		if right == nil {
			right = left
		}
		s.resample[1].run(s.out[1:n], right, 2)
	}
	s.out = s.out[n:]
}

// decode decodes a frame of the packet p to out, whose length is the size of
// the frame for all channels. It reports whether the frame was good.
func (s *stream) decode(p *packet, data []byte, out []float32) bool {
	clear(out)
	if len(data) <= 1 {
		s.conceal(p.size, out) // a pause, or a lost frame
		return true
	}
	s.made = 0
	d := &s.main
	d.init(data)
	const (
		quarter = 120 // 2.5 ms
		half    = 240 // 5 ms
	)
	ch := s.channels

	// Without redundant frames, a change to or from CELT alone goes over
	// from made up sound.
	bridge := s.add[0][:half*ch]
	change := s.mode != 0 && (p.mode == modeCELT) != (s.mode == modeCELT) && !(p.mode == modeCELT && s.redundant)
	if change && p.mode == modeCELT {
		clear(bridge)
		s.concealPart(min(half, p.size), bridge)
	}
	if p.mode != modeCELT {
		if s.mode == modeCELT {
			s.silk.reset()
			s.rate = 0
		}
		s.out = out
		s.silk.decode(d, p.bandwidth, p.size, p.stereo, ch == 2, s.emit)
	}
	s.bandwidth, s.stereo = p.bandwidth, p.stereo

	// A redundant CELT frame of 5 ms can follow the SILK part, for the
	// start or the end of this frame (section 4.5.1).
	good := true
	var extra []byte
	first := false
	need := 17
	if p.mode == modeHybrid {
		need = 37
	}
	if p.mode != modeCELT && d.tell()+need <= 8*len(data) && (p.mode == modeSILK || d.bit(12)) {
		first = d.bit(1)
		size := len(data) - (d.tell()+7)/8
		if p.mode == modeHybrid {
			size = int(d.uint(256)) + 2
		}
		if left := len(data) - size; left < 0 || 8*left < d.tell() {
			good = false
			d.buf = nil
		} else {
			extra = data[left:]
			d.buf = data[:left]
		}
	}
	end := endBand[p.bandwidth]
	if extra != nil {
		change = false
	}
	if change && p.mode != modeCELT {
		clear(bridge)
		s.concealPart(min(half, p.size), bridge)
	}
	spare := s.add[1][:half*ch]
	s.final = 0
	if extra != nil && first {
		s.decodeExtra(extra, end, p.stereo, spare)
	}

	if p.mode != modeSILK {
		if p.mode != s.mode && s.mode != 0 && !s.redundant {
			s.celt.reset()
		}
		start, lm := 0, 0
		if p.mode == modeHybrid {
			start = 17
		}
		for 120<<lm < p.size {
			lm++
		}
		if len(d.buf) > 1 {
			s.celt.decode(d, lm, start, end, p.stereo, out)
			if d.tell() > 8*len(d.buf) || d.wrong {
				good = false
			}
		} else {
			s.celt.conceal(lm, start, end, out)
		}
	} else if s.mode == modeHybrid && !(extra != nil && first && s.redundant) {
		// Let the end of the CELT layer fade out.
		var quiet rangeDecoder
		quiet.init([]byte{0xff, 0xff})
		s.celt.decode(&quiet, 0, 0, end, p.stereo, out[:quarter*ch])
	}

	switch {
	case extra != nil && first:
		copy(out[:quarter*ch], spare)
		fade(out[quarter*ch:], spare[quarter*ch:], out[quarter*ch:], ch)
	case extra != nil:
		s.celt.reset()
		s.decodeExtra(extra, end, p.stereo, spare)
		tail := out[len(out)-quarter*ch:]
		fade(tail, tail, spare[quarter*ch:], ch)
	case change && p.size >= half:
		copy(out[:quarter*ch], bridge)
		fade(out[quarter*ch:], bridge[quarter*ch:], out[quarter*ch:], ch)
	case change:
		fade(out, bridge, out, ch)
	}
	s.final ^= d.rng
	s.mode = p.mode
	s.redundant = extra != nil && !first
	return good
}

// decodeExtra decodes a redundant frame.
func (s *stream) decodeExtra(data []byte, end int, stereo bool, out []float32) {
	clear(out)
	d := &s.extra
	d.init(data)
	s.celt.decode(d, 1, 0, end, stereo, out)
	s.final = d.rng
}

// fade goes over from a to b in 2.5 ms.
func fade(dst, a, b []float32, channels int) {
	for i, f := range window()[1] {
		for ch := range channels {
			k := i*channels + ch
			dst[k] = (1-f)*a[k] + f*b[k]
		}
	}
}

// conceal fills in for size lost samples.
func (s *stream) conceal(size int, out []float32) {
	clear(out)
	for size > 0 && s.made < faded {
		n := min(size, 960)
		s.concealPart(n, out[:n*s.channels])
		out = out[n*s.channels:]
		size -= n
		s.made += n
	}
	s.redundant = false
	s.final = 0
}

// concealPart fills in for at most 20 ms, by adding to out.
func (s *stream) concealPart(size int, out []float32) {
	if s.mode == 0 {
		return
	}
	if s.mode != modeCELT {
		s.out = out
		s.silk.conceal(size*s.silk.khz/48, s.channels == 2, s.emit)
	}
	if s.mode != modeSILK {
		start := 0
		if s.mode == modeHybrid {
			start = 17
		}
		for size > 0 {
			lm := 3
			for 120<<lm > size {
				lm--
			}
			n := 120 << lm
			s.celt.conceal(lm, start, endBand[s.bandwidth], out[:n*s.channels])
			out = out[n*s.channels:]
			size -= n
		}
	}
}
