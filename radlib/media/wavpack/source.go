package wavpack

import (
	"bufio"
	"io"
	"slices"
)

const (
	maxSkip  = 1 << 20 // bytes searched for the next block
	maxIndex = 1 << 12 // places remembered for seeking
)

// blockSource gives the blocks of a stream one after the other.
type blockSource interface {
	// next returns the next block, which is good until the next call. The
	// end is io.EOF.
	next() (header, []byte, error)
	// unread makes the next call of next return the last block again.
	unread()
}

// place is where a set of blocks begins.
type place struct {
	index int64 // of its first frame
	off   int64 // from the start of the file
}

// source reads the blocks of a file.
type source struct {
	r    io.Reader
	rs   io.ReadSeeker // nil when r cannot seek
	base int64         // where the file begins in rs
	br   *bufio.Reader
	off  int64 // of the next byte, from the start of the file

	h     header
	block []byte
	held  bool

	// skip is the index of a frame: blocks that end before it are passed
	// over without reading them.
	skip   int64
	places []place
	stride int64 // frames between the places
}

func newSource(r io.Reader) (*source, error) {
	s := &source{r: r}
	if rs, ok := r.(io.ReadSeeker); ok {
		// A pipe has a Seek method that fails.
		if base, err := rs.Seek(0, io.SeekCurrent); err == nil {
			s.rs, s.base = rs, base
		}
	}
	s.br = bufio.NewReaderSize(r, 32<<10)
	return s, nil
}

func (s *source) unread() { s.held = true }

// seek goes to an offset from the start of the file.
func (s *source) seek(off int64) error {
	s.held = false
	if _, err := s.rs.Seek(s.base+off, io.SeekStart); err != nil {
		return err
	}
	s.br.Reset(s.rs)
	s.off = off
	return nil
}

func (s *source) discard(n int) error {
	if s.rs != nil && n > s.br.Buffered() {
		return s.seek(s.off + int64(n))
	}
	m, err := s.br.Discard(n)
	s.off += int64(m)
	return err
}

// find moves to the next header and returns it without consuming it. Bytes
// between blocks, such as tags, are searched through.
func (s *source) find() (header, error) {
	for skipped := 0; skipped <= maxSkip; {
		b, err := s.br.Peek(headerSize)
		if len(b) < headerSize {
			if err == nil || err == io.ErrUnexpectedEOF {
				err = io.EOF
			}
			return header{}, err
		}
		if h, ok := parseHeader(b); ok {
			return h, nil
		}
		// Go on to the next byte that a header can begin with.
		b, _ = s.br.Peek(s.br.Buffered())
		n := 1
		for n < len(b) && b[n] != 'w' {
			n++
		}
		if err := s.discard(n); err != nil {
			return header{}, err
		}
		skipped += n
	}
	return header{}, io.EOF
}

// remember keeps where a set begins, when it lies behind the ones kept.
func (s *source) remember(index, off int64) {
	if s.rs == nil {
		return
	}
	if n := len(s.places); n > 0 && index < s.places[n-1].index+max(s.stride, 1) {
		return
	}
	if len(s.places) >= maxIndex {
		// A stride of 1 would keep every place of a file with blocks of
		// one frame.
		s.stride = max((s.places[len(s.places)-1].index-s.places[0].index)/(maxIndex/2), 2)
		kept := s.places[:1]
		for _, p := range s.places[1:] {
			if p.index >= kept[len(kept)-1].index+s.stride {
				kept = append(kept, p)
			}
		}
		s.places = kept
	}
	s.places = append(s.places, place{index, off})
}

// seekIndex moves to a set that begins at or before a frame, and passes over
// what ends before it.
func (s *source) seekIndex(index int64) error {
	i, found := slices.BinarySearchFunc(s.places, index, func(p place, at int64) int {
		return int(min(max(p.index-at, -1), 1))
	})
	if !found {
		i--
	}
	off := int64(0)
	if i >= 0 {
		off = s.places[i].off
	}
	s.skip = index
	return s.seek(off)
}

func (s *source) next() (header, []byte, error) {
	if s.held {
		s.held = false
		return s.h, s.block, nil
	}
	for {
		h, err := s.find()
		if err != nil {
			return header{}, nil, err
		}
		if h.frames > 0 && h.flags&initialBlock != 0 {
			s.remember(h.index, s.off)
		}
		if h.frames > 0 && h.index+int64(h.frames) <= s.skip {
			if err := s.discard(h.size); err != nil {
				return header{}, nil, err
			}
			continue
		}
		// Grow as the bytes come: a header may claim more than there is.
		s.block = s.block[:0]
		for len(s.block) < h.size {
			n := min(h.size-len(s.block), 64<<10)
			s.block = slices.Grow(s.block, n)
			m, err := io.ReadFull(s.br, s.block[len(s.block):len(s.block)+n])
			s.block = s.block[:len(s.block)+m]
			s.off += int64(m)
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				return header{}, nil, io.EOF // the file was cut off
			}
			if err != nil {
				return header{}, nil, err
			}
		}
		s.h = h
		return h, s.block, nil
	}
}

// end returns the index behind the last frame of the file, by looking at
// every header from here on. The position is left where it was.
func (s *source) end() (int64, error) {
	at, held := s.off, s.held
	var end int64
	if held {
		end = s.h.index + int64(s.h.frames)
	}
	if n := len(s.places); n > 0 && s.places[n-1].off > at {
		if err := s.seek(s.places[n-1].off); err != nil {
			return 0, err
		}
	}
	s.held = false
	for {
		next, err := s.find()
		if err == nil {
			if next.frames > 0 {
				end = max(end, next.index+int64(next.frames))
				if next.flags&initialBlock != 0 {
					s.remember(next.index, s.off)
				}
			}
			err = s.discard(next.size)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, err
		}
	}
	err := s.seek(at)
	s.held = held
	return end, err
}
