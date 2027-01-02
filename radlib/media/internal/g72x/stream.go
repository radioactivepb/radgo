package g72x

import "io"

const (
	// markEvery is how many groups of codes lie between two places where
	// the state of the decoder is kept, at first: 8,192 samples of G.726
	// and 2,048 of G.722. maxMarks bounds the places: when they are full,
	// every other one is dropped.
	markEvery = 1024
	maxMarks  = 2048
)

// state is the whole state of a decoder at a byte of the input.
type state struct {
	wide g722
	tel  g726
	acc  uint32 // bits of codes not decoded yet, the first one lowest
	n    uint8  // how many
}

// Packing says how codes of less than 8 bits share the bytes.
type Packing bool

const (
	// LowFirst fills a byte from its least significant bit on, as RTP and
	// WAVE files of Sun's making do.
	LowFirst Packing = false
	// HighFirst fills it from the most significant bit on, as FFmpeg
	// writes G.726 into WAVE files.
	HighFirst Packing = true
)

// Stream decodes G.722 or G.726 codes into samples of 16 bits, least
// significant byte first.
type Stream struct {
	r    io.Reader
	bits int // of a code of G.726, or 0 for G.722
	pack Packing

	state
	off  int64  // bytes of codes decoded
	left int64  // bytes of codes to come, or -1 when unknown
	skip int64  // samples to drop
	buf  []byte // decoded samples
	out  []byte // the part of buf that has not been read
	in   [4096]byte

	marks []state // before byte 0, step, 2*step and so on
	step  int64
}

// New returns a Stream of the left bytes of codes that r gives next, or of
// all of r when left is less than 0. bits is 2 to 5 for G.726, and 0 for
// G.722, which has no packing.
func New(r io.Reader, bits int, pack Packing, left int64) (*Stream, bool) {
	s := &Stream{r: r, bits: bits, pack: pack, left: left}
	switch {
	case bits == 0:
		s.wide = newG722()
	case bits >= 2 && bits <= 5:
		s.tel = newG726(bits)
	default:
		return nil, false
	}
	// A place is kept only where a code begins with a byte.
	s.step = markEvery * int64(max(bits, 1))
	s.marks = []state{s.state}
	return s, true
}

// Frames returns how many samples n bytes of codes hold, or -1 when n is
// too large to say.
func Frames(bits int, n int64) int64 {
	if n < 0 || n >= 1<<60 {
		return -1
	}
	if bits == 0 {
		return 2 * n
	}
	return n * 8 / int64(bits)
}

// Rewind makes the next Read begin at a sample, counted from 0 and at most
// Frames of the input. It returns the byte of the codes that the input has
// to be moved to, and sets how many bytes are left from there, of all left
// bytes that the input has.
func (s *Stream) Rewind(frame, left int64) (off int64) {
	if s.bits == 0 {
		off = frame / 2
	} else {
		off = frame * int64(s.bits) / 8
	}
	i := min(off/s.step, int64(len(s.marks))-1)
	off = i * s.step
	s.state, s.off = s.marks[i], off
	s.skip = frame - Frames(s.bits, off)
	s.left = max(left-off, 0)
	s.out = nil
	return off
}

// Read implements io.Reader. An error of the input loses nothing.
func (s *Stream) Read(p []byte) (int, error) {
	for {
		if len(s.out) > 0 {
			n := copy(p, s.out)
			s.out = s.out[n:]
			return n, nil
		}
		// Up to the next place that is kept.
		want := min(int64(len(s.in)), (s.off/s.step+1)*s.step-s.off)
		if s.left >= 0 {
			want = min(want, s.left)
		}
		if want == 0 {
			return 0, io.EOF
		}
		n, err := s.r.Read(s.in[:want])
		if n == 0 {
			return 0, err // Read's caller counts the empty reads
		}
		if s.left >= 0 {
			s.left -= int64(n)
		}
		s.decode(s.in[:n])
	}
}

// decode appends the samples of some codes to buf, and keeps the state when
// it has come to a place.
func (s *Stream) decode(codes []byte) {
	s.buf = s.buf[:0]
	if s.bits == 0 {
		for _, c := range codes {
			a, b := s.wide.decode(c)
			s.buf = append(s.buf, byte(a), byte(a>>8), byte(b), byte(b>>8))
		}
	} else {
		for _, c := range codes {
			if s.pack == HighFirst {
				s.acc = s.acc<<8 | uint32(c)
			} else {
				s.acc |= uint32(c) << s.n
			}
			for s.n += 8; int(s.n) >= s.bits; {
				s.n -= uint8(s.bits)
				var code uint32
				if s.pack == HighFirst {
					code = s.acc >> s.n
				} else {
					code, s.acc = s.acc, s.acc>>s.bits
				}
				v := int16(min(max(int(s.tel.decode(int(code)))*4, -32768), 32767))
				s.buf = append(s.buf, byte(v), byte(v>>8))
			}
		}
	}
	s.off += int64(len(codes))
	if s.off%s.step == 0 && s.off/s.step == int64(len(s.marks)) {
		if len(s.marks) == maxMarks {
			for i := range maxMarks / 2 {
				s.marks[i] = s.marks[2*i]
			}
			s.marks, s.step = s.marks[:maxMarks/2], 2*s.step
		}
		s.marks = append(s.marks, s.state)
	}
	drop := min(s.skip, int64(len(s.buf)/2))
	s.skip -= drop
	s.out = s.buf[2*drop:]
}
