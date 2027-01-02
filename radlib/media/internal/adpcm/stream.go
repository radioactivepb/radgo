package adpcm

import "io"

// Stream reads the blocks of an input and gives their samples, as Append
// writes them. The Decoder must know the size of a block.
type Stream struct {
	r    io.Reader
	d    *Decoder
	left int64 // bytes of blocks not read yet, or -1 when unknown
	skip int   // bytes of samples to drop

	in  []byte
	n   int // bytes of in that are read
	buf []byte
	out []byte // the part of buf that has not been read
}

// NewStream returns a Stream of the left bytes of blocks that r gives next,
// or of all of r when left is less than 0.
func NewStream(r io.Reader, d *Decoder, left int64) *Stream {
	return &Stream{r: r, d: d, left: left, in: make([]byte, d.size)}
}

// Reset starts again at a block boundary of the input, with left bytes of
// blocks to come, of whose samples the first skip frames are dropped.
func (s *Stream) Reset(left int64, skip int) {
	s.left, s.skip = left, skip*s.d.channels*2
	s.n, s.out = 0, nil
}

// Read implements io.Reader. An error of the input loses nothing: a later
// Read goes on with the same block.
func (s *Stream) Read(p []byte) (int, error) {
	for {
		if len(s.out) > 0 {
			n := copy(p, s.out)
			s.out = s.out[n:]
			return n, nil
		}
		room := s.in[s.n:]
		if s.left >= 0 && int64(len(room)) > s.left {
			room = room[:s.left]
		}
		if len(room) > 0 {
			n, err := s.r.Read(room)
			s.n += n
			if s.left >= 0 {
				s.left -= int64(n)
			}
			switch {
			case err == io.EOF:
				s.left = 0
			case s.n == len(s.in):
			case err != nil:
				return 0, err
			case n == 0:
				return 0, nil // Read's caller counts these
			}
			if s.n < len(s.in) && s.left != 0 {
				continue
			}
		}
		if s.n == 0 {
			return 0, io.EOF
		}
		s.buf = s.d.Append(s.buf[:0], s.in[:s.n])
		s.n = 0
		drop := min(s.skip, len(s.buf))
		s.skip -= drop
		s.out = s.buf[drop:]
	}
}
