package flv

import (
	"encoding/binary"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/internal/annexb"
	"git.radon.win/radon/radgo/radlib/media/internal/frames"
)

// What a message of enhanced RTMP can be, in the low bits of its first byte.
const (
	sequenceStart = 0
	codedFrames   = 1
	framesNoCTS   = 3 // video
	multitrack    = 5 // sound; video has 6
	modEx         = 7
)

// enhanced reads the rest of the header of a message of enhanced RTMP: any
// additions to it, then the codec.
func enhanced(data []byte) (packetType byte, fourCC string, body []byte, ok bool) {
	packetType, data = data[0]&0x0f, data[1:]
	for packetType == modEx {
		if len(data) < 1 {
			return 0, "", nil, false
		}
		n := int(data[0]) + 1
		data = data[1:]
		if n == 256 {
			if len(data) < 2 {
				return 0, "", nil, false
			}
			n = int(binary.BigEndian.Uint16(data)) + 1
			data = data[2:]
		}
		if len(data) < n+1 {
			return 0, "", nil, false
		}
		packetType, data = data[n]&0x0f, data[n+1:]
	}
	if len(data) < 4 {
		return 0, "", nil, false
	}
	return packetType, string(data[:4]), data[4:], true
}

func s24(b []byte) int64 {
	return int64(int32(uint32(b[0])<<24|uint32(b[1])<<16|uint32(b[2])<<8) >> 8)
}

func (rd *Reader) videoTag(t tag, data []byte) {
	if len(data) < 1 {
		return
	}
	if data[0]&0x80 != 0 {
		rd.exVideo(t, data)
		return
	}
	frame, id := data[0]>>4, data[0]&0x0f
	if frame == 5 { // a command to the player, no picture
		return
	}
	key := frame == 1 || frame == 4
	codec := ""
	switch id {
	case 2:
		codec = "flv1"
	case 3:
		codec = "flashsv"
	case 4:
		codec = "vp6"
	case 5:
		codec = "vp6a"
	case 6:
		codec = "flashsv2"
	case 7:
		codec = media.CodecH264
	case 12: // not in the standard, but widely written
		codec = media.CodecH265
	default:
		return
	}
	v := rd.track(true, codec)
	if v == nil {
		return
	}
	if id != 7 && id != 12 {
		rd.packet(t, v.ID, data[1:], 0, key)
		return
	}
	if len(data) < 5 {
		return
	}
	switch data[1] {
	case 0:
		setup(v, data[5:])
	case 1:
		rd.packet(t, v.ID, data[5:], s24(data[2:]), key)
	}
}

func (rd *Reader) exVideo(t tag, data []byte) {
	frame := data[0] >> 4 & 7
	packetType, fourCC, body, ok := enhanced(data)
	// Frame type 5 is a command; packet types 6 and over are several tracks.
	if !ok || frame == 5 || data[0]&0x0f == 6 {
		return
	}
	codec := map[string]string{
		"avc1": media.CodecH264, "hvc1": media.CodecH265, "av01": media.CodecAV1,
		"vp09": media.CodecVP9, "vp08": media.CodecVP8,
	}[fourCC]
	if codec == "" {
		return
	}
	v := rd.track(true, codec)
	if v == nil {
		return
	}
	switch packetType {
	case sequenceStart:
		setup(v, body)
	case codedFrames:
		cts := int64(0)
		if codec == media.CodecH264 || codec == media.CodecH265 {
			if len(body) < 3 {
				return
			}
			cts, body = s24(body), body[3:]
		}
		rd.packet(t, v.ID, body, cts, frame == 1)
	case framesNoCTS:
		rd.packet(t, v.ID, body, 0, frame == 1)
	}
}

// setup takes a codec's record into the track, the first time.
func setup(v *media.Track, record []byte) {
	if v.CodecPrivate != nil || len(record) == 0 {
		return
	}
	v.CodecPrivate = record
	var in annexb.Info
	var ok bool
	switch v.Codec {
	case media.CodecH264:
		if len(record) > 8 && record[5]&31 > 0 {
			if n := int(binary.BigEndian.Uint16(record[6:])); n <= len(record)-8 {
				in, ok = annexb.H264SPS(record[8 : 8+n])
			}
		}
	case media.CodecH265:
		if sps := hevcSPS(record); sps != nil {
			in, ok = annexb.H265SPS(sps)
		}
	}
	if !ok {
		return
	}
	v.Width, v.Height = in.Width, in.Height
	if in.SARWidth > 0 && in.SARHeight > 0 && in.SARWidth != in.SARHeight && in.Width > 0 {
		v.DisplayWidth = int(min(max(int64(in.Width)*int64(in.SARWidth)/int64(in.SARHeight), 1), 1<<20))
		v.DisplayHeight = in.Height
	}
	v.Color = media.ColorInfo{Primaries: in.Primaries, Transfer: in.Transfer, Matrix: in.Matrix, FullRange: in.FullRange, BitDepth: in.LumaBits}
}

// hevcSPS returns the first sequence parameter set of an hvcC record.
func hevcSPS(r []byte) []byte {
	if len(r) < 23 {
		return nil
	}
	arrays, r := int(r[22]), r[23:]
	for range arrays {
		if len(r) < 3 {
			return nil
		}
		kind, count := r[0]&63, int(binary.BigEndian.Uint16(r[1:]))
		r = r[3:]
		for range count {
			if len(r) < 2 || int(binary.BigEndian.Uint16(r)) > len(r)-2 {
				return nil
			}
			n := int(binary.BigEndian.Uint16(r))
			if kind == 33 {
				return r[2 : 2+n]
			}
			r = r[2+n:]
		}
	}
	return nil
}

var soundRates = [...]int{5500, 11025, 22050, 44100}

func (rd *Reader) audioTag(t tag, data []byte) {
	if len(data) < 1 {
		return
	}
	format := data[0] >> 4
	if format == 9 {
		rd.exAudio(t, data)
		return
	}
	rate, bits, channels := soundRates[data[0]>>2&3], 8+8*int(data[0]>>1&1), 1+int(data[0]&1)
	body := data[1:]
	codec := ""
	switch format {
	case 0, 3: // 0 is "the machine's byte order", which was always little endian
		codec = media.CodecPCM
	case 1:
		codec = "adpcm_swf"
	case 2, 14:
		codec = media.CodecMP3
		if format == 14 {
			rate = 8000
		}
	case 4, 5, 6:
		codec = "nellymoser"
		if format != 6 {
			rate, channels = [2]int{16000, 8000}[format-4], 1
		}
	case 7:
		codec, rate = "alaw", 8000
	case 8:
		codec, rate = "ulaw", 8000 // as MOV, CAF and AVI name it
	case 10:
		codec = media.CodecAAC
	case 11:
		codec, rate, channels = media.CodecSpeex, 16000, 1
	default:
		return
	}
	a := rd.track(false, codec)
	if a == nil {
		return
	}
	if codec == media.CodecAAC {
		// The first byte always says 44 kHz stereo: the truth is in the
		// configuration.
		if len(body) < 1 {
			return
		}
		if body[0] == 0 {
			aacSetup(a, body[1:])
			return
		}
		rd.packet(t, a.ID, body[1:], 0, true)
		return
	}
	if a.SampleRate == 0 {
		a.SampleRate, a.Channels = rate, channels
		if codec == media.CodecPCM {
			a.PCM.BitsPerSample = bits
		}
	}
	rd.packet(t, a.ID, body, 0, true)
}

func (rd *Reader) exAudio(t tag, data []byte) {
	packetType, fourCC, body, ok := enhanced(data)
	if !ok || data[0]&0x0f == multitrack {
		return
	}
	codec := map[string]string{
		"mp4a": media.CodecAAC, ".mp3": media.CodecMP3, "Opus": media.CodecOpus,
		"fLaC": media.CodecFLAC, "ac-3": media.CodecAC3, "ec-3": media.CodecEAC3,
	}[fourCC]
	if codec == "" {
		return
	}
	a := rd.track(false, codec)
	if a == nil {
		return
	}
	switch packetType {
	case sequenceStart:
		switch {
		case codec == media.CodecAAC:
			aacSetup(a, body)
		case a.CodecPrivate == nil && codec == media.CodecOpus && len(body) >= 19:
			a.CodecPrivate, a.SampleRate, a.Channels = body, 48000, int(body[9])
		case a.CodecPrivate == nil && codec == media.CodecFLAC && len(body) >= 42:
			a.CodecPrivate = body
			x := binary.BigEndian.Uint64(body[18:]) // the STREAMINFO block
			a.SampleRate, a.Channels = int(x>>44), int(x>>41&7)+1
		}
	case codedFrames:
		if a.SampleRate == 0 {
			sniffSound(a, body)
		}
		rd.packet(t, a.ID, body, 0, true)
	}
}

// sniffSound takes the rate and channels of the codecs that have no setup of
// their own from a frame.
func sniffSound(a *media.Track, b []byte) {
	var f frames.Frame
	var ok bool
	switch a.Codec {
	case media.CodecMP3:
		f, _, ok = frames.MPEG(b)
	case media.CodecAC3, media.CodecEAC3:
		f, _, ok = frames.AC3(b)
	}
	if ok {
		a.SampleRate, a.Channels = f.Rate, f.Channels
	}
}

var aacRates = [...]int{96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350}

// aacSetup takes an AudioSpecificConfig into the track: its rate and
// channels, those of the core where SBR doubles them.
func aacSetup(a *media.Track, c []byte) {
	if a.CodecPrivate != nil || len(c) < 2 {
		return
	}
	a.CodecPrivate = c
	var bits uint64
	for i := range 8 {
		bits <<= 8
		if i < len(c) {
			bits |= uint64(c[i])
		}
	}
	at := 0
	read := func(n int) int {
		v := int(bits << at >> (64 - n))
		at += n
		return v
	}
	if read(5) == 31 {
		read(6)
	}
	if i := read(4); i == 15 {
		a.SampleRate = read(24)
	} else if i < len(aacRates) {
		a.SampleRate = aacRates[i]
	}
	if ch := read(4); ch == 7 {
		a.Channels = 8
	} else {
		a.Channels = ch
	}
}
