// Package annexb turns H.264 and H.265 streams with start codes, as
// transport streams and AVI files carry them, into the form of MP4 and
// Matroska: NAL units with their lengths before them, and the parameter sets
// in an avcC or hvcC record.
package annexb

import (
	"bytes"
	"encoding/binary"
)

var startCode = []byte{0, 0, 1}

// Units calls fn with each NAL unit of data, without its start code and
// without the zeros after it.
func Units(data []byte, fn func(nal []byte)) {
	i := bytes.Index(data, startCode)
	for i >= 0 {
		data = data[i+3:]
		i = bytes.Index(data, startCode)
		n := data
		if i >= 0 {
			n = data[:i]
		}
		for len(n) > 0 && n[len(n)-1] == 0 {
			n = n[:len(n)-1]
		}
		if len(n) > 0 {
			fn(n)
		}
	}
}

// Has reports whether data begins with a start code.
func Has(data []byte) bool {
	return len(data) >= 4 && data[0] == 0 && data[1] == 0 && (data[2] == 1 || data[2] == 0 && data[3] == 1)
}

// maxSet is the longest parameter set that is kept, and maxSets how many of
// one kind.
const (
	maxSet  = 4096
	maxSets = 32
)

// Stream follows one H.264 or H.265 stream.
type Stream struct {
	HEVC bool

	vps, sps, pps [][]byte
	record        []byte
	info          Info
	haveInfo      bool
}

// Convert returns the access unit data with lengths of 4 bytes in place of
// the start codes, and whether decoding can begin with it.
func (s *Stream) Convert(data []byte) (out []byte, key bool) {
	out = make([]byte, 0, len(data)+16)
	Units(data, func(n []byte) {
		if s.HEVC {
			t := n[0] >> 1 & 63
			switch {
			case t >= 16 && t <= 23:
				key = true
			case t == 32:
				s.keep(&s.vps, n)
			case t == 33:
				s.keep(&s.sps, n)
			case t == 34:
				s.keep(&s.pps, n)
			case t == 35: // the delimiter says nothing
				return
			}
		} else {
			switch n[0] & 31 {
			case 5:
				key = true
			case 6:
				// A recovery point: a place to begin in streams that
				// have no IDR pictures after the first.
				if len(n) > 1 && n[1] == 6 {
					key = true
				}
			case 7:
				s.keep(&s.sps, n)
			case 8:
				s.keep(&s.pps, n)
			case 9:
				return
			}
		}
		out = binary.BigEndian.AppendUint32(out, uint32(len(n)))
		out = append(out, n...)
	})
	return out, key
}

// keep adds a parameter set to those of the record, which is made of the
// first ones the stream has. Later ones stay in the packets.
func (s *Stream) keep(list *[][]byte, n []byte) {
	if s.record != nil || len(n) > maxSet || len(*list) >= maxSets {
		return
	}
	for _, have := range *list {
		if bytes.Equal(have, n) {
			return
		}
	}
	*list = append(*list, bytes.Clone(n))
}

// Record returns the avcC or hvcC record, and what the first SPS says. It is
// nil until the stream has had its parameter sets.
func (s *Stream) Record() ([]byte, Info) {
	if s.record != nil || len(s.sps) == 0 || len(s.pps) == 0 || s.HEVC && len(s.vps) == 0 {
		return s.record, s.info
	}
	if s.HEVC {
		s.record, s.info = s.hvcC()
	} else {
		s.record, s.info = s.avcC()
	}
	return s.record, s.info
}

func (s *Stream) avcC() ([]byte, Info) {
	sps := s.sps[0]
	if len(sps) < 4 {
		return nil, Info{}
	}
	in, _ := H264SPS(sps)
	b := []byte{1, sps[1], sps[2], sps[3], 0xff, 0xe0 | byte(min(len(s.sps), 31))}
	for _, n := range s.sps[:min(len(s.sps), 31)] {
		b = append(binary.BigEndian.AppendUint16(b, uint16(len(n))), n...)
	}
	b = append(b, byte(len(s.pps)))
	for _, n := range s.pps {
		b = append(binary.BigEndian.AppendUint16(b, uint16(len(n))), n...)
	}
	switch sps[1] {
	case 100, 110, 122, 144:
		b = append(b, 0xfc|byte(in.Chroma), 0xf8|byte(in.LumaBits-8)&7, 0xf8|byte(in.ChromaBits-8)&7, 0)
	}
	return b, in
}

func (s *Stream) hvcC() ([]byte, Info) {
	sps := s.sps[0]
	in, _ := H265SPS(sps)
	rbsp := unescape(sps)
	if len(rbsp) < 15 {
		return nil, Info{}
	}
	b := []byte{1}
	b = append(b, rbsp[3:15]...) // profile, compatibility, constraints, level
	b = append(b, 0xf0, 0, 0xfc, 0xfc|byte(in.Chroma), 0xf8|byte(in.LumaBits-8)&7, 0xf8|byte(in.ChromaBits-8)&7, 0, 0, 0x0f, 3)
	for _, a := range []struct {
		t    byte
		list [][]byte
	}{{32, s.vps}, {33, s.sps}, {34, s.pps}} {
		b = append(b, 0x80|a.t)
		b = binary.BigEndian.AppendUint16(b, uint16(len(a.list)))
		for _, n := range a.list {
			b = append(binary.BigEndian.AppendUint16(b, uint16(len(n))), n...)
		}
	}
	return b, in
}
