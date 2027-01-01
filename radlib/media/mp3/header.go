package mp3

import (
	"bytes"
	"encoding/binary"
)

const (
	headerSize = 4
	// maxFree is the largest frame of a free format stream, in bytes. The
	// standard asks decoders for 320 kbit/s; LAME writes up to 640, which
	// is 5760 bytes at 8 kHz.
	maxFree = 6 << 10
	// decoderDelay is how many samples a decoder is behind the encoder,
	// on top of the delay that a LAME header states.
	decoderDelay = 529
	// minFrame is the size of the smallest frame, 8 kbit/s at 24 kHz.
	minFrame = 24
)

// header is a parsed frame header.
type header struct {
	version    int // 1, 2, or 3 for MPEG-2.5
	layer      int
	free       bool // the header does not say how long the frame is
	size       int  // bytes, header and padding included; for a free format only the padding
	rate       int
	mono       bool
	ms, is     bool  // mid/side and intensity stereo
	bound      uint8 // Layers I and II: subbands from here on share samples
	kbit       uint16
	crc        bool // a checksum follows
	samples    int  // per channel
	bands      int  // the row in longBands and shortBands
	sideOffset int  // where the side information begins
	mainOffset int  // where the main data begins
}

// bitRates is in units of 1000 bits per second.
var bitRates = [2][3][15]int{
	{ // MPEG-1, layers I, II and III
		{0, 32, 64, 96, 128, 160, 192, 224, 256, 288, 320, 352, 384, 416, 448},
		{0, 32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384},
		{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320},
	},
	{ // MPEG-2 and 2.5
		{0, 32, 48, 56, 64, 80, 96, 112, 128, 144, 160, 176, 192, 224, 256},
		{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160},
		{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160},
	},
}

// parseHeader reads the frame header at the start of b.
func parseHeader(b []byte) (h header, ok bool) {
	if len(b) < headerSize || b[0] != 0xff || b[1]&0xe0 != 0xe0 {
		return h, false
	}
	layer, br, sr := b[1]>>1&3, b[2]>>4, int(b[2]>>2&3)
	if layer == 0 || br == 15 || sr == 3 {
		return h, false
	}
	switch b[1] >> 3 & 3 {
	case 0:
		h.version = 3
	case 2:
		h.version = 2
	case 3:
		h.version = 1
	default:
		return h, false
	}
	h.layer = 4 - int(layer)
	h.free = br == 0
	h.rate = [3]int{44100, 48000, 32000}[sr] >> (h.version - 1)
	h.crc = b[1]&1 == 0
	mode := b[3] >> 6
	h.mono = mode == 3
	h.is = mode == 1 && b[3]&0x10 != 0
	h.ms = mode == 1 && b[3]&0x20 != 0
	lsf := min(h.version-1, 1)
	kbit := bitRates[lsf][h.layer-1][br]
	pad := int(b[2] >> 1 & 1)
	h.kbit = uint16(kbit)
	h.bound = 32
	if mode == 1 {
		h.bound = (b[3]>>4&3 + 1) * 4
	}
	h.sideOffset = headerSize
	if h.crc {
		h.sideOffset += 2
	}
	switch h.layer {
	case 1:
		h.samples = 384
		h.size = (12000*kbit/h.rate + pad) * 4
		h.mainOffset = h.sideOffset
		return h, true
	case 2:
		h.samples = 1152
		h.size = 144000*kbit/h.rate + pad
		h.mainOffset = h.sideOffset
		return h, true
	}
	h.samples = 1152 >> lsf
	h.size = h.samples/8*1000*kbit/h.rate + pad
	h.mainOffset = h.sideOffset + [2][2]int{{32, 17}, {17, 9}}[lsf][b[3]>>6/3]
	switch h.version {
	case 1:
		h.bands = [3]int{bands44100, bands48000, bands32000}[sr]
	case 2:
		h.bands = [3]int{bands22050, bands24000, bands16000}[sr]
	case 3:
		h.bands = [3]int{bands11025, bands11025, bands8000}[sr]
	}
	return h, true
}

// matches reports whether a frame with header o can be in the same stream
// as one with header h. The standard lets the bit rate and the mode change
// from frame to frame.
func (h *header) matches(o *header) bool {
	return h.version == o.version && h.layer == o.layer && h.rate == o.rate && h.free == o.free
}

// counts returns how many channels and granules a frame has.
func (h *header) counts() (channels, granules int) {
	channels, granules = 2, h.samples/granule
	if h.mono {
		channels = 1
	}
	return channels, granules
}

// frameSize returns the length of the frame in bytes, 0 if it cannot be
// one. free is the length of the frames of a free format stream, without
// padding.
func (h *header) frameSize(free int) int {
	size := h.size
	if h.free {
		size += free
		if free == 0 {
			return 0
		}
	}
	if size <= h.mainOffset {
		return 0
	}
	return size
}

// crcOK checks the checksum of a frame that has one. It covers the second
// half of the header and the side information, or in Layers I and II the
// bit allocation and the selection of scale factors.
func (h *header) crcOK(frame []byte) bool {
	if h.layer != 3 {
		var b [layer12MaxHeader]byte
		copy(b[:len(b)-slack], frame)
		var s subbands
		_, ok := s.read(h, b[:])
		return ok && crcBits(frame, s.check)
	}
	crc := crc16(0xffff, frame[2:headerSize])
	crc = crc16(crc, frame[h.sideOffset:h.mainOffset])
	return crc == binary.BigEndian.Uint16(frame[headerSize:])
}

func crc16(crc uint16, b []byte) uint16 {
	for _, c := range b {
		crc ^= uint16(c) << 8
		for range 8 {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x8005
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

// info is what a Xing, Info or VBRI header says. Encoders put it in a
// frame of its own at the start, which holds no sound.
type info struct {
	frames     int64 // without this one, 0 if unknown
	bytes      int64 // of the stream with this frame, 0 if unknown
	gapless    bool  // delay and padding are known
	delay, pad int   // samples that the encoder added at the start and the end
}

// parseInfo reads the header in a frame. The layout of the Xing header is
// that of Xing's decoder sample code; LAME's additions are described at
// http://gabriel.mp3-tech.org/mp3infotag.html.
func parseInfo(h *header, frame []byte) (i info, ok bool) {
	if len(frame) >= 36+18 && string(frame[36:40]) == "VBRI" {
		i.bytes = int64(binary.BigEndian.Uint32(frame[46:]))
		i.frames = int64(binary.BigEndian.Uint32(frame[50:]))
		return i, true
	}
	// The tag is where the main data of a frame without checksum begins.
	// Some encoders set the bit for one all the same and write none.
	b := frame[h.mainOffset:]
	if !isXing(b) && h.crc {
		b = frame[h.mainOffset-2:]
	}
	if !isXing(b) {
		return i, false
	}
	if len(b) < 8 {
		return i, true
	}
	flags := binary.BigEndian.Uint32(b[4:])
	b = b[8:]
	for bit, size := range [4]int{4, 4, 100, 4} { // frames, bytes, seek table, quality
		if flags>>bit&1 == 0 {
			continue
		}
		if len(b) < size {
			return i, true
		}
		switch bit {
		case 0:
			i.frames = int64(binary.BigEndian.Uint32(b))
		case 1:
			i.bytes = int64(binary.BigEndian.Uint32(b))
		}
		b = b[size:]
	}
	// LAME, and others with the same layout, begin with their name.
	if len(b) < 24 {
		return i, true
	}
	for _, c := range b[:4] {
		if c < ' ' || c > '~' {
			return i, true
		}
	}
	i.delay = int(b[21])<<4 | int(b[22]>>4)
	i.pad = int(b[22]&15)<<8 | int(b[23])
	i.gapless = i.frames == 0 || int64(i.delay+i.pad) < i.frames*int64(h.samples)
	return i, true
}

func isXing(b []byte) bool {
	return bytes.HasPrefix(b, []byte("Xing")) || bytes.HasPrefix(b, []byte("Info"))
}

// isInfoFrame reports whether a frame holds such a header instead of
// sound. first says that it is the first of the stream; in a later one,
// where another file begins, the side information must be all zero too, so
// that sound is never taken for it.
func isInfoFrame(h *header, frame []byte, first bool) bool {
	if h.layer != 3 {
		return false
	}
	if _, ok := parseInfo(h, frame); !ok {
		return false
	}
	return first || len(bytes.TrimLeft(frame[h.sideOffset:h.mainOffset], "\x00")) == 0
}

// tagSize returns how many bytes the tag at the start of b takes, 0 when
// there is none. b must have 32 bytes unless the input ends before.
// It knows ID3v2, APE tags with a header, and ID3v1 with its extension. Of
// APE tags without a header it knows only the footer, see apeFooter.
func tagSize(b []byte) int64 {
	switch {
	case len(b) >= 10 && string(b[:3]) == "ID3" && b[3] != 0xff && b[4] != 0xff && (b[6]|b[7]|b[8]|b[9])&0x80 == 0:
		size := 10 + int64(b[6])<<21 + int64(b[7])<<14 + int64(b[8])<<7 + int64(b[9])
		if b[3] == 4 && b[5]&0x10 != 0 {
			size += 10 // the footer
		}
		return size
	case len(b) >= 32 && string(b[:8]) == "APETAGEX":
		if apeFooter(b) > 0 {
			return 32
		}
		return 32 + int64(binary.LittleEndian.Uint32(b[12:]))
	case len(b) >= 4 && string(b[:4]) == "TAG+":
		return 227
	case len(b) >= 3 && string(b[:3]) == "TAG":
		return 128
	}
	return 0
}

// apeFooter returns how long the APE tag is that ends with the 32 bytes of
// b, without its header, or 0 if b is not a footer. Version 1 of the tag
// has no header, and in version 2 it may be missing.
func apeFooter(b []byte) int64 {
	if len(b) < 32 || string(b[:8]) != "APETAGEX" {
		return 0
	}
	version, flags := binary.LittleEndian.Uint32(b[8:]), binary.LittleEndian.Uint32(b[20:])
	if version >= 2000 && flags>>29&1 == 1 {
		return 0 // the header
	}
	return max(int64(binary.LittleEndian.Uint32(b[12:])), 32)
}
