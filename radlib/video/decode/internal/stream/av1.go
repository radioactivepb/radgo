package stream

import (
	"bytes"
	"fmt"
)

// AV1 is what a sequence header says (AV1 bitstream specification, 5.5).
type AV1 struct {
	Info
	Profile, Level, Tier int
	Mono                 bool
	SubX, SubY           int
	// OBU is the sequence header as it is in the stream, header and all.
	OBU []byte
}

// maxSequence is more than the longest sequence header takes.
const maxSequence = 1024

// AV1Sequence finds the sequence header in a packet. found is false if there
// is none.
func AV1Sequence(data []byte) (s AV1, found bool, err error) {
	bad := fmt.Errorf("%w: AV1 packet", ErrBad)
	for len(data) > 0 {
		h := data[0]
		if h&0x80 != 0 {
			return s, false, bad
		}
		at := 1
		if h&4 != 0 { // extension
			at++
		}
		size := -1
		if h&2 != 0 {
			v := uint64(0)
			for i := 0; ; i++ {
				if i == 8 || at >= len(data) {
					return s, false, bad
				}
				c := data[at]
				at++
				v |= uint64(c&127) << (7 * i)
				if c < 128 {
					break
				}
			}
			if at > len(data) || v > uint64(len(data)-at) {
				return s, false, bad
			}
			size = int(v)
		} else if size = len(data) - at; size < 0 {
			return s, false, bad
		}
		if h>>3&15 == 1 { // OBU_SEQUENCE_HEADER
			if size > maxSequence {
				return s, false, bad
			}
			s, err = av1SequenceHeader(data[at : at+size])
			s.OBU = bytes.Clone(data[:at+size])
			return s, err == nil, err
		}
		data = data[at+size:]
	}
	return s, false, nil
}

func av1SequenceHeader(b []byte) (s AV1, err error) {
	bad := fmt.Errorf("%w: AV1 sequence header", ErrBad)
	r := &bits{b: b}
	s.Profile = int(r.u(3))
	r.bit() // still_picture
	reduced := r.flag()
	if reduced {
		s.Level = int(r.u(5))
	} else {
		model, delayBits := false, 0
		if r.flag() { // timing_info_present_flag
			r.skip(64)
			if r.flag() { // equal_picture_interval
				zeros := 0 // uvlc
				for !r.flag() && !r.bad && zeros < 32 {
					zeros++
				}
				if zeros < 32 {
					r.skip(zeros)
				}
			}
			if model = r.flag(); model {
				delayBits = int(r.u(5)) + 1
				r.skip(42)
			}
		}
		display := r.flag()
		points := int(r.u(5)) + 1
		for i := range points {
			r.skip(12)
			level, tier := int(r.u(5)), 0
			if level > 7 {
				tier = int(r.bit())
			}
			if i == 0 {
				s.Level, s.Tier = level, tier
			}
			if model && r.flag() {
				r.skip(2*delayBits + 1)
			}
			if display && r.flag() {
				r.skip(4)
			}
		}
	}
	wb, hb := int(r.u(4))+1, int(r.u(4))+1
	s.Width, s.Height = int(r.u(wb))+1, int(r.u(hb))+1
	if !reduced && r.flag() { // frame_id_numbers_present_flag
		r.skip(7)
	}
	r.skip(3)
	if !reduced {
		r.skip(4)
		order := r.flag()
		if order {
			r.skip(2)
		}
		tools := uint32(2)
		if !r.flag() { // seq_choose_screen_content_tools
			tools = r.bit()
		}
		if tools > 0 && !r.flag() { // seq_choose_integer_mv
			r.bit()
		}
		if order {
			r.skip(3)
		}
	}
	r.skip(3)
	// color_config
	high := r.flag()
	s.BitDepth = 8
	if high {
		s.BitDepth = 10
		if s.Profile == 2 && r.flag() {
			s.BitDepth = 12
		}
	}
	if s.Profile != 1 {
		s.Mono = r.flag()
	}
	s.Primaries, s.Transfer, s.Matrix = 2, 2, 2
	if r.flag() {
		s.Primaries, s.Transfer, s.Matrix = int(r.u(8)), int(r.u(8)), int(r.u(8))
	}
	s.SubX, s.SubY = 1, 1
	switch {
	case s.Mono:
		s.FullRange = r.flag()
	case s.Primaries == 1 && s.Transfer == 13 && s.Matrix == 0: // sRGB
		s.FullRange, s.SubX, s.SubY = true, 0, 0
	default:
		s.FullRange = r.flag()
		switch {
		case s.Profile == 1:
			s.SubX, s.SubY = 0, 0
		case s.Profile == 2 && s.BitDepth == 12:
			if s.SubX, s.SubY = int(r.bit()), 0; s.SubX == 1 {
				s.SubY = int(r.bit())
			}
		case s.Profile == 2:
			s.SubY = 0
		}
		if s.SubX == 1 && s.SubY == 1 {
			// chroma_sample_position: unknown, vertical, colocated.
			s.ChromaSite = [4]int{0, 1, 3, 0}[r.u(2)]
		}
	}
	switch {
	case s.Mono:
		s.Chroma = 0
	case s.SubX == 0:
		s.Chroma = 3
	case s.SubY == 0:
		s.Chroma = 2
	default:
		s.Chroma = 1
	}
	if r.bad || s.Profile > 2 || s.Width > maxSide || s.Height > maxSide {
		return s, bad
	}
	return s, nil
}

// AV1Config reads an av1C record ("AV1 Codec ISO Media File Format Binding").
// found is false if it has no sequence header in it.
func AV1Config(record []byte) (s AV1, found bool, err error) {
	if len(record) < 4 || record[0] != 0x81 {
		return s, false, fmt.Errorf("%w: av1C of %d bytes", ErrBad, len(record))
	}
	return AV1Sequence(record[4:])
}

// AV1C returns an av1C record for a sequence header.
func AV1C(s AV1) []byte {
	b2 := byte(s.Tier << 7)
	if s.BitDepth > 8 {
		b2 |= 0x40
	}
	if s.BitDepth == 12 {
		b2 |= 0x20
	}
	if s.Mono {
		b2 |= 0x10
	}
	b2 |= byte(s.SubX<<3 | s.SubY<<2)
	switch s.ChromaSite {
	case 1:
		b2 |= 1
	case 3:
		b2 |= 2
	}
	return append([]byte{0x81, byte(s.Profile<<5 | s.Level), b2, 0}, s.OBU...)
}
