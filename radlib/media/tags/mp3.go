package tags

import (
	"encoding/binary"

	"git.radon.win/radon/radgo/radlib/media"
)

// mp3Frame is a parsed MPEG audio frame header.
type mp3Frame struct {
	version    int // 1, 2 or 25 (MPEG 2.5)
	layer      int
	bitrate    int // bits per second
	sampleRate int
	mono       bool
	frameLen   int // bytes
	samples    int // per frame
}

var mp3Bitrates = [2][3][16]int{
	{ // MPEG 1, layers I, II, III
		{0, 32, 64, 96, 128, 160, 192, 224, 256, 288, 320, 352, 384, 416, 448, -1},
		{0, 32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384, -1},
		{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, -1},
	},
	{ // MPEG 2 and 2.5
		{0, 32, 48, 56, 64, 80, 96, 112, 128, 144, 160, 176, 192, 224, 256, -1},
		{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, -1},
		{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, -1},
	},
}

// mp3Header parses the 4-byte frame header at the start of b. Free
// format (bit rate index 0) is not accepted.
func mp3Header(b []byte) (mp3Frame, bool) {
	var f mp3Frame
	if len(b) < 4 || b[0] != 0xFF || b[1]&0xE0 != 0xE0 {
		return f, false
	}
	switch (b[1] >> 3) & 3 {
	case 0:
		f.version = 25
	case 2:
		f.version = 2
	case 3:
		f.version = 1
	default:
		return f, false
	}
	f.layer = 4 - int((b[1]>>1)&3)
	if f.layer == 4 {
		return f, false
	}
	bi, si := b[2]>>4, (b[2]>>2)&3
	if bi == 0 || bi == 15 || si == 3 {
		return f, false
	}
	vi := 0
	if f.version != 1 {
		vi = 1
	}
	f.bitrate = mp3Bitrates[vi][f.layer-1][bi] * 1000
	f.sampleRate = [3]int{44100, 48000, 32000}[si]
	switch f.version {
	case 2:
		f.sampleRate /= 2
	case 25:
		f.sampleRate /= 4
	}
	pad := int(b[2]>>1) & 1
	f.mono = b[3]>>6 == 3
	switch {
	case f.layer == 1:
		f.samples = 384
		f.frameLen = (12*f.bitrate/f.sampleRate + pad) * 4
	case f.layer == 3 && f.version != 1:
		f.samples = 576
		f.frameLen = 72*f.bitrate/f.sampleRate + pad
	default:
		f.samples = 1152
		f.frameLen = 144*f.bitrate/f.sampleRate + pad
	}
	if f.frameLen < 4 {
		return f, false
	}
	return f, true
}

// mp3Duration sets the duration of the MP3 stream in [start, end) from
// its first frame: the frame count of a Xing, Info or VBRI header (less
// the LAME encoder delay and padding), or else the bit rate.
func (s *state) mp3Duration(start, end int64) {
	if end <= start {
		return
	}
	b, err := s.readFree(start, min(end-start, 4096))
	if err != nil {
		return
	}
	f, ok := mp3Header(b)
	if !ok {
		return
	}
	side := 32
	switch {
	case f.version == 1 && f.mono:
		side = 17
	case f.version != 1 && !f.mono:
		side = 17
	case f.version != 1:
		side = 9
	}
	if x := 4 + side; f.layer == 3 && x+8 <= len(b) && (string(b[x:x+4]) == "Xing" || string(b[x:x+4]) == "Info") {
		flags := binary.BigEndian.Uint32(b[x+4:])
		if flags&1 != 0 && x+12 <= len(b) {
			frames := int64(binary.BigEndian.Uint32(b[x+8:]))
			samples := frames * int64(f.samples)
			// Skip the optional fields to reach the LAME header.
			o := x + 8
			for _, bit := range []struct {
				flag uint32
				n    int
			}{{1, 4}, {2, 4}, {4, 100}, {8, 4}} {
				if flags&bit.flag != 0 {
					o += bit.n
				}
			}
			if o+24 <= len(b) && isLAME(b[o:o+4]) {
				d := b[o+21:]
				delay := int64(d[0])<<4 | int64(d[1]>>4)
				padding := int64(d[1]&0xF)<<8 | int64(d[2])
				if delay+padding < samples {
					samples -= delay + padding
				}
			}
			s.duration = media.ToDuration(samples, int64(f.sampleRate))
			return
		}
	}
	if x := 36; x+18 <= len(b) && string(b[x:x+4]) == "VBRI" {
		frames := int64(binary.BigEndian.Uint32(b[x+14:]))
		s.duration = media.ToDuration(frames*int64(f.samples), int64(f.sampleRate))
		return
	}
	// Constant bit rate: bytes * 8 / bit rate.
	s.duration = media.ToDuration(end-start, int64(f.bitrate/8))
}

// isLAME reports whether an encoder string starts a LAME header. FFmpeg
// writes the same layout under its own name.
func isLAME(b []byte) bool {
	switch string(b) {
	case "LAME", "Lavf", "Lavc", "L3.9":
		return true
	}
	return false
}
