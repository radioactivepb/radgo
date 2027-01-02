package wavpack

import (
	"errors"
	"io"
	"math"
)

// set decodes the blocks that hold the same frames: one for mono and stereo,
// several for more channels.
type set struct {
	d    decoder
	main blockSource
	corr blockSource // of the correction stream, or nil

	// rebuilt says that the headers are not those of a file, so that the
	// checksums over them cannot be checked.
	rebuilt bool

	tmp    []int32
	scaled bool // float samples were scaled, which an MD5 sum does not know
}

var (
	errNoCorrection = errors.New("the correction of a block is missing")
	errDamagedBlock = errors.New("a block is damaged")
	errLayout       = errors.New("the blocks of a set do not make up the channels")
)

// correction returns the block of the correction stream that belongs to h.
func (s *set) correction(h header) (header, []byte) {
	// Where a block stands in its set: -1 first, 1 last, 0 between or both.
	place := func(flags uint32) (n int) {
		if flags&initialBlock != 0 {
			n--
		}
		if flags&finalBlock != 0 {
			n++
		}
		return n
	}
	for {
		c, block, err := s.corr.next()
		if err != nil {
			return c, nil
		}
		switch {
		case c.frames == 0 || c.index < h.index:
			continue
		case c.index > h.index:
		case c.frames != h.frames:
			continue
		case (c.flags^h.flags)&(initialBlock|finalBlock) == 0:
			return c, block
		case place(c.flags) < place(h.flags):
			continue
		}
		s.corr.unread()
		return c, nil
	}
}

// decode decodes the set that begins with the block h into dst, which has
// h.frames times channels values, all zero. Channels that are lost stay
// silent. The first result is nil or says what was lost; the second is an
// error of the input.
func (s *set) decode(dst []int32, channels int, h header, block []byte) (damage, err error) {
	first := h
	for ch := 0; ; {
		n := 2
		if h.flags&monoFlag != 0 {
			n = 1
		}
		if ch+n > channels {
			return errLayout, nil
		}
		var corr []byte
		checked := h
		if s.corr != nil && h.flags&hybrid != 0 {
			var c header
			if c, corr = s.correction(h); corr == nil {
				damage = errNoCorrection // the lossy sound is still good
			} else {
				checked.crc = c.crc
			}
		}
		if cap(s.tmp) < n*h.frames {
			s.tmp = make([]int32, n*h.frames)
		}
		tmp := s.tmp[:n*h.frames]
		if err := s.d.start(checked, block, corr, !s.rebuilt); err != nil || !s.d.decode(tmp, corr != nil) {
			damage = errDamagedBlock
		} else {
			if s.d.floatSeen && s.d.floatNorm != 127 && h.flags&floatData != 0 {
				scale(tmp, 127-int(s.d.floatNorm))
				s.scaled = true
			}
			if h.flags&floatData == 0 {
				// A made-up block must not leave the range of the format.
				hi := int32(math.MaxInt32) >> (24 - 8*(h.flags&bytesStored))
				for i, v := range tmp {
					tmp[i] = min(max(v, -hi-1), hi)
				}
			}
			for i := range h.frames {
				copy(dst[i*channels+ch:i*channels+ch+n], tmp[i*n:])
			}
		}
		ch += n
		if h.flags&finalBlock != 0 {
			if ch != channels {
				damage = errLayout
			}
			return damage, nil
		}
		h, block, err = s.main.next()
		if err == io.EOF {
			return errLayout, nil
		}
		if err != nil {
			return nil, err
		}
		if h.index != first.index || h.frames != first.frames || h.flags&initialBlock != 0 {
			s.main.unread()
			return errLayout, nil
		}
	}
}
