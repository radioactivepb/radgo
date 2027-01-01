// Package frames finds the frames of the sound that transport streams and AVI
// files carry as a stream of bytes: AAC in ADTS, MPEG audio, AC-3 and
// E-AC-3.
package frames

import "encoding/binary"

// Frame describes the frame that a stream of bytes starts with.
type Frame struct {
	Size    int // bytes, the header included
	Header  int // bytes of the header that a packet leaves out (ADTS)
	Samples int // of each channel
	Rate    int
	// Channels is 0 when the header does not say.
	Channels int
	// Config is the AudioSpecificConfig of an ADTS frame.
	Config [2]byte
	// Layer is the MPEG audio layer: 1, 2 or 3.
	Layer int
	// Dependent marks an E-AC-3 frame that adds to the one before it.
	Dependent bool
}

// Parser reads the header at the start of b. It returns ok false when b does
// not start with a frame, and more true when b is too short to tell.
type Parser func(b []byte) (f Frame, more, ok bool)

var adtsRates = [...]int{96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350}

// ADTS reads the header of an AAC frame. The configuration says AAC of the
// header's profile at the core's rate; a decoder finds SBR in the frames.
// A header that frames more than one raw block is taken as one frame.
func ADTS(b []byte) (f Frame, more, ok bool) {
	if len(b) < 7 {
		return f, len(b) < 1 || b[0] == 0xff, false
	}
	if b[0] != 0xff || b[1]&0xf6 != 0xf0 {
		return f, false, false
	}
	profile, rate, ch := b[2]>>6, int(b[2]>>2&15), (b[2]&1)<<2|b[3]>>6
	f.Size = int(b[3]&3)<<11 | int(b[4])<<3 | int(b[5]>>5)
	f.Header = 7
	if b[1]&1 == 0 {
		f.Header = 9
	}
	if rate >= len(adtsRates) || f.Size <= f.Header {
		return f, false, false
	}
	f.Rate, f.Samples = adtsRates[rate], 1024*(int(b[6]&3)+1)
	if f.Channels = int(ch); ch == 7 {
		f.Channels = 8
	}
	object := profile + 1
	f.Config = [2]byte{object<<3 | byte(rate>>1), byte(rate&1)<<7 | ch<<3}
	return f, false, true
}

var mpegRates = [...]int{44100, 48000, 32000}

// bit rates in kbit/s: MPEG-1 layers 1 to 3, then MPEG-2 layer 1 and 2+3.
var mpegBitrates = [5][15]int{
	{0, 32, 64, 96, 128, 160, 192, 224, 256, 288, 320, 352, 384, 416, 448},
	{0, 32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384},
	{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320},
	{0, 32, 48, 56, 64, 80, 96, 112, 128, 144, 160, 176, 192, 224, 256},
	{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160},
}

// MPEG reads the header of an MPEG audio frame, of any layer. Frames of a
// free bit rate are not found.
func MPEG(b []byte) (f Frame, more, ok bool) {
	if len(b) < 4 {
		return f, len(b) < 1 || b[0] == 0xff, false
	}
	h := binary.BigEndian.Uint32(b)
	version, layer := h>>19&3, 4-int(h>>17&3)
	br, sr := int(h>>12&15), int(h>>10&3)
	if h>>21 != 0x7ff || version == 1 || layer == 4 || br == 0 || br == 15 || sr == 3 {
		return f, false, false
	}
	rate, row, samples := mpegRates[sr], layer-1, 1152
	if version != 3 {
		rate /= 2
		row = 4
		if layer == 1 {
			row = 3
		}
		if version == 0 {
			rate /= 2
		}
		if layer == 3 {
			samples = 576
		}
	}
	bits, pad := mpegBitrates[row][br]*1000, int(h>>9&1)
	if layer == 1 {
		samples, f.Size = 384, (12*bits/rate+pad)*4
	} else {
		f.Size = samples/8*bits/rate + pad
	}
	f.Rate, f.Samples, f.Layer = rate, samples, layer
	f.Channels = 2
	if h>>6&3 == 3 {
		f.Channels = 1
	}
	return f, false, f.Size > 4
}

var ac3Rates = [...]int{48000, 44100, 32000}

var ac3Bitrates = [...]int{32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384, 448, 512, 576, 640}

var ac3Channels = [...]int{2, 1, 2, 3, 3, 4, 4, 5}

// AC3 reads the header of an AC-3 or E-AC-3 sync frame; bsid tells which.
func AC3(b []byte) (f Frame, more, ok bool) {
	if len(b) < 7 {
		return f, len(b) < 2 || b[0] == 0x0b && b[1] == 0x77, false
	}
	if b[0] != 0x0b || b[1] != 0x77 {
		return f, false, false
	}
	if bsid := b[5] >> 3; bsid > 10 { // E-AC-3
		if bsid > 16 {
			return f, false, false
		}
		f.Dependent = b[2]>>6 == 1
		f.Size = (int(b[2]&7)<<8 | int(b[3]) + 1) * 2
		code, blocks := b[4]>>6, 6
		if code == 3 {
			half := b[4] >> 4 & 3
			if half == 3 {
				return f, false, false
			}
			f.Rate = ac3Rates[half] / 2
		} else {
			f.Rate = ac3Rates[code]
			blocks = [...]int{1, 2, 3, 6}[b[4]>>4&3]
		}
		f.Samples = 256 * blocks
		f.Channels = ac3Channels[b[4]>>1&7] + int(b[4]&1)
		return f, false, f.Size > 6
	}
	code, size := int(b[4]>>6), int(b[4]&63)
	if code == 3 || size >= 2*len(ac3Bitrates) {
		return f, false, false
	}
	kbps := ac3Bitrates[size/2]
	switch code {
	case 0:
		f.Size = kbps * 4
	case 1:
		f.Size = (kbps*320/147 + size&1) * 2
	case 2:
		f.Size = kbps * 6
	}
	shift := max(0, int(b[5]>>3)-8)
	f.Rate, f.Samples = ac3Rates[code]>>shift, 1536
	// acmod is followed by mix levels before lfeon, two bits for each.
	acmod := b[6] >> 5
	at := 3
	if acmod&1 != 0 && acmod != 1 {
		at += 2
	}
	if acmod&4 != 0 {
		at += 2
	}
	if acmod == 2 {
		at += 2
	}
	f.Channels = ac3Channels[acmod] + int(b[6]>>(7-at)&1)
	return f, false, true
}

var dtsRates = [...]int{0, 8000, 16000, 32000, 0, 0, 11025, 22050, 44100, 0, 0, 12000, 24000, 48000}

var dtsChannels = [...]int{1, 2, 2, 2, 2, 3, 3, 4, 4, 5, 6, 6, 6, 7, 8, 8}

// DTS reads the header of a DTS core frame with 16 bits in each word, the
// form that DVDs have.
func DTS(b []byte) (f Frame, more, ok bool) {
	if len(b) < 11 {
		return f, len(b) < 1 || b[0] == 0x7f, false
	}
	if binary.BigEndian.Uint32(b) != 0x7ffe8001 {
		return f, false, false
	}
	blocks := int(b[4]&1)<<6 | int(b[5]>>2) + 1
	f.Size = int(b[5]&3)<<12 | int(b[6])<<4 | int(b[7]>>4) + 1
	mode := int(b[7]&15)<<2 | int(b[8]>>6)
	rate := int(b[8] >> 2 & 15)
	if rate >= len(dtsRates) || dtsRates[rate] == 0 || f.Size < 96 || blocks < 6 {
		return f, false, false
	}
	f.Rate, f.Samples = dtsRates[rate], blocks*32
	if mode < len(dtsChannels) {
		f.Channels = dtsChannels[mode]
		if b[10]>>1&3 != 0 { // a low frequency channel
			f.Channels++
		}
	}
	return f, false, true
}
