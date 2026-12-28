package caf

import (
	"encoding/binary"
	"math/bits"
)

// The setup data of a codec, the "kuki" chunk, is that of QuickTime: often
// bare, sometimes in the atoms that a .mov file has around it.

// atom returns the body of the atom of a type among those of b, looking
// into "wave" atoms, or nil.
func atom(b []byte, typ string, depth int) []byte {
	for len(b) >= 8 {
		size := int64(binary.BigEndian.Uint32(b))
		if size < 8 || size > int64(len(b)) {
			return nil
		}
		switch string(b[4:8]) {
		case typ:
			return b[8:size]
		case "wave":
			if depth < 2 {
				if a := atom(b[8:size], typ, depth+1); a != nil {
					return a
				}
			}
		}
		b = b[size:]
	}
	return nil
}

// atoms reports whether b begins with an atom of one of these types.
func atoms(b []byte) bool {
	if len(b) < 8 {
		return false
	}
	switch string(b[4:8]) {
	case "frma", "wave", "esds", "alac", "dfLa":
		return true
	}
	return false
}

// descriptor reads the tag and the length of an MPEG-4 descriptor and
// returns its body and what follows it. A length past the end is cut.
func descriptor(b []byte) (tag byte, body, rest []byte) {
	if len(b) < 2 {
		return 0, nil, nil
	}
	tag, b = b[0], b[1:]
	n := 0
	for i := 0; i < 4 && len(b) > 0; i++ {
		c := b[0]
		b = b[1:]
		n = n<<7 | int(c&0x7f)
		if c&0x80 == 0 {
			break
		}
	}
	n = min(n, len(b))
	return tag, b[:n], b[n:]
}

// aacConfig returns the AudioSpecificConfig of the cookie of an AAC stream,
// which is an ES_Descriptor (ISO 14496-1) as an esds box holds it, or nil.
func aacConfig(cookie []byte) []byte {
	if atoms(cookie) {
		esds := atom(cookie, "esds", 0)
		if len(esds) < 4 {
			return nil
		}
		cookie = esds[4:] // behind version and flags
	}
	tag, es, _ := descriptor(cookie)
	if tag != 3 || len(es) < 3 {
		return nil
	}
	flags := es[2]
	es = es[3:]
	if flags&0x80 != 0 { // depends on another stream
		es = es[min(2, len(es)):]
	}
	if flags&0x40 != 0 && len(es) > 0 { // a URL
		es = es[min(1+int(es[0]), len(es)):]
	}
	if flags&0x20 != 0 { // a clock reference
		es = es[min(2, len(es)):]
	}
	tag, config, _ := descriptor(es)
	if tag != 4 || len(config) < 13 {
		return nil
	}
	tag, specific, _ := descriptor(config[13:])
	if tag != 5 || len(specific) == 0 {
		return nil
	}
	return append([]byte(nil), specific...)
}

// alacSize is the size of an ALACSpecificConfig.
const alacSize = 24

// alacConfig returns the ALACSpecificConfig of the cookie of an Apple
// Lossless stream, without the channel layout that may follow it, or nil.
func alacConfig(cookie []byte) []byte {
	if atoms(cookie) {
		a := atom(cookie, "alac", 0)
		if len(a) < 4+alacSize {
			return nil
		}
		cookie = a[4:] // behind version and flags
	}
	if len(cookie) < alacSize {
		return nil
	}
	return append([]byte(nil), cookie[:alacSize]...)
}

// flacHeader returns the start of a FLAC stream, "fLaC" and STREAMINFO, from
// the cookie, or nil.
func flacHeader(cookie []byte) []byte {
	if len(cookie) >= 4+4+34 && string(cookie[:4]) == "fLaC" {
		return append([]byte(nil), cookie...)
	}
	if atoms(cookie) {
		if d := atom(cookie, "dfLa", 0); len(d) >= 4+4+34 {
			return append([]byte("fLaC"), d[4:]...)
		}
	}
	return nil
}

// flacFromFrame makes the header of a FLAC stream from its first frame, for
// files without a cookie, such as those of FFmpeg. It returns nil if the
// frame does not say all that is needed. rate and channels are those of the
// file, frames the frames per packet and total the length, 0 if unknown.
func flacFromFrame(frame []byte, rate, channels, frames int, total int64) []byte {
	if len(frame) < 5 || frame[0] != 0xff || frame[1]&0xfe != 0xf8 {
		return nil
	}
	depth := [8]int{0, 8, 12, 0, 16, 20, 24, 32}[frame[3]>>1&7]
	if depth == 0 || channels > 8 || rate >= 1<<20 || frames < 0 || frames > 0xffff {
		return nil
	}
	least, most := frames, frames
	if frames < 16 { // the blocks differ, or there is one short one
		least, most = 16, 0xffff
	}
	if total < 0 || total >= 1<<36 {
		total = 0
	}
	b := []byte{'f', 'L', 'a', 'C', 0x80, 0, 0, 34}
	b = binary.BigEndian.AppendUint16(b, uint16(least)) // block sizes
	b = binary.BigEndian.AppendUint16(b, uint16(most))
	b = append(b, 0, 0, 0, 0, 0, 0) // frame sizes, not known
	b = binary.BigEndian.AppendUint64(b, uint64(rate)<<44|uint64(channels-1)<<41|uint64(depth-1)<<36|uint64(total))
	return append(b, make([]byte, 16)...) // no MD5
}

// blockSize returns the number of frames that a FLAC frame says it holds,
// or 0.
func blockSize(frame []byte) int64 {
	if len(frame) < 6 || frame[0] != 0xff || frame[1]&0xfe != 0xf8 {
		return 0
	}
	switch code := int(frame[2] >> 4); {
	case code == 1:
		return 192
	case code >= 2 && code <= 5:
		return 576 << (code - 2)
	case code >= 8:
		return 256 << (code - 8)
	case code == 0:
		return 0
	default:
		// The size is behind the number of the frame, which is coded like
		// a character of UTF-8.
		n := 4 + max(bits.LeadingZeros8(^frame[4]), 1)
		if code == 6 && n < len(frame) {
			return int64(frame[n]) + 1
		}
		if code == 7 && n+1 < len(frame) {
			return int64(binary.BigEndian.Uint16(frame[n:])) + 1
		}
		return 0
	}
}

// opusHead makes the OpusHead packet (RFC 7845) of a stream of one or two
// channels that has no cookie with one.
func opusHead(channels, preSkip int) []byte {
	h := []byte("OpusHead")
	h = append(h, 1, byte(channels))
	h = binary.LittleEndian.AppendUint16(h, uint16(preSkip))
	h = binary.LittleEndian.AppendUint32(h, 48000)
	return append(h, 0, 0, 0)
}
