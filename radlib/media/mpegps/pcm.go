package mpegps

import "git.radon.win/radon/radgo/radlib/media"

// The PCM sound of DVDs: a header of 7 bytes before the samples in every
// packet, with the substream, the number of frames, where the first one
// begins, and the form of the samples.
type pcmForm struct {
	bits, rate, channels int
}

func pcmFormat(h []byte) (f pcmForm, ok bool) {
	f.bits = 16 + 4*int(h[5]>>6)
	f.rate = [...]int{48000, 96000, 44100, 32000}[h[5]>>4&3]
	f.channels = int(h[5]&7) + 1
	return f, f.bits <= 24
}

// output is the width of the samples that packets have.
func (f pcmForm) output() int {
	if f.bits == 16 {
		return 16
	}
	return 24
}

// run is how many samples are stored together: those of 20 and 24 bits come
// in fours, whatever the channels, and for one channel in twos. The high 16
// bits of all of them come first, then what is left of each.
func (f pcmForm) run() int {
	if f.channels == 1 {
		return 2
	}
	return 4
}

// group returns the bytes of the smallest part of the sound that can be read
// by itself, and the samples of each channel in it.
func (f pcmForm) group() (size, frames int) {
	if f.bits == 16 {
		return 2 * f.channels, 1
	}
	for frames = 1; frames*f.channels%f.run() != 0; frames++ {
	}
	return f.bits * f.channels * frames / 8, frames
}

// unpack appends the big endian samples of one group.
func (f pcmForm) unpack(out, g []byte) []byte {
	if f.bits == 16 {
		return append(out, g...)
	}
	n := f.run()
	for size := f.bits * n / 8; len(g) >= size; g = g[size:] {
		high, low := g[:2*n], g[2*n:size]
		for i := range n {
			var rest byte
			if f.bits == 24 {
				rest = low[i]
			} else if i%2 == 0 {
				rest = low[i/2] & 0xf0
			} else {
				rest = low[i/2] << 4
			}
			out = append(out, high[2*i], high[2*i+1], rest)
		}
	}
	return out
}

func (rd *Reader) pcm(s *stream, header, data []byte, pos, pts int64, timed bool) {
	f, ok := pcmFormat(header)
	t := &rd.tracks[s.idx]
	if !ok || f.rate != t.SampleRate || f.channels != t.Channels || f.output() != t.PCM.BitsPerSample {
		return
	}
	size, per := f.group()
	rate := int64(f.rate)
	if timed {
		// The time is that of the frame that begins where the header
		// says, counted from 1 at the byte after that field. The
		// samples are counted from it on, and again only where the
		// times jump: not every program that writes these files says
		// truly which byte a time is for.
		before := len(s.rest) + max(int(header[2])<<8|int(header[3])-4, 0)
		n := int64(before / size * per)
		start := pts - n*clock/rate
		now := s.since + s.samples*clock/rate
		if !s.synced || start-now > clock/20 || now-start > clock/20 {
			s.synced, s.since, s.samples = true, start, 0
		}
	}
	buf := data
	if len(s.rest) > 0 {
		buf = append(s.rest, data...)
	}
	groups := len(buf) / size
	if groups > 0 {
		out := make([]byte, 0, groups*per*f.channels*t.PCM.BitsPerSample/8)
		for i := range groups {
			out = f.unpack(out, buf[i*size:(i+1)*size])
		}
		at := func(samples int64) int64 { return s.since + (samples*clock+rate/2)/rate }
		start := at(s.samples)
		s.samples += int64(groups * per)
		rd.queue = append(rd.queue, media.Packet{
			Track: s.id, PTS: start, DTS: start, Duration: at(s.samples) - start, Key: true, Pos: pos, Data: out,
		})
	}
	s.rest = append(s.rest[:0:0], buf[groups*size:]...)
}
