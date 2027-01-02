package mp4

import (
	"encoding/binary"

	"git.radon.win/radon/radgo/radlib/media"
)

// Format flags of a "lpcm" sample entry (QuickTime).
const (
	lpcmFloat          = 1
	lpcmBigEndian      = 2
	lpcmSigned         = 4
	lpcmNonInterleaved = 32
)

// pcmEntry describes the sound of an audio sample entry of uncompressed
// samples, of QuickTime or ISO/IEC 23003-5, in t. body is the whole entry,
// cs its child boxes. It returns false, and changes nothing, if the entry
// does not say what it needs to in a way that media.PCMFormat can express.
func pcmEntry(t *media.Track, format string, body []byte, cs []child) bool {
	be := binary.BigEndian
	f := media.PCMFormat{BitsPerSample: t.PCM.BitsPerSample}
	signed := true
	switch format {
	case "raw ", "NONE":
		// 8 bits are unsigned; QuickTime's 16 are big-endian.
		signed = f.BitsPerSample != 8
		f.BigEndian = true
	case "twos":
		f.BigEndian = true
	case "sowt":
	case "in24", "in32", "fl32", "fl64":
		f.BitsPerSample = map[string]int{"in24": 24, "in32": 32, "fl32": 32, "fl64": 64}[format]
		f.Float = format[0] == 'f'
		// An "enda" box, in the "wave" box, says little-endian.
		f.BigEndian = true
		enda := find(cs, "enda")
		if enda == nil {
			ws, _ := children(find(cs, "wave"))
			enda = find(ws, "enda")
		}
		if len(enda) >= 2 && be.Uint16(enda) != 0 {
			f.BigEndian = false
		}
	case "lpcm":
		// Only version 2 of the entry says what is in it.
		if len(body) < 64 || be.Uint16(body[8:]) != 2 {
			return false
		}
		bits, flags := be.Uint32(body[48:]), be.Uint32(body[52:])
		bytes, frames := uint64(be.Uint32(body[56:])), be.Uint32(body[60:])
		if bits < 1 || bits > 64 || flags&lpcmNonInterleaved != 0 || frames != 1 || bits%8 != 0 || bytes != uint64(t.Channels)*uint64(bits/8) {
			return false
		}
		f = media.PCMFormat{BitsPerSample: int(bits), Float: flags&lpcmFloat != 0, BigEndian: flags&lpcmBigEndian != 0}
		signed = flags&lpcmSigned != 0
	case "ipcm", "fpcm":
		c := find(cs, "pcmC")
		if len(c) < 6 {
			return false
		}
		f = media.PCMFormat{BitsPerSample: int(c[5]), Float: format == "fpcm", BigEndian: c[4]&1 == 0}
	default:
		return false
	}
	switch n := f.BitsPerSample; {
	case f.Float:
		if n != 32 && n != 64 {
			return false
		}
	case n != 8 && n != 16 && n != 24 && n != 32:
		return false
	case n == 8:
		f.BigEndian, f.Signed = false, signed
	case !signed:
		return false // unsigned samples of more than 8 bits
	}
	t.Codec, t.PCM = media.CodecPCM, f
	return true
}

// pcmFrame returns the bytes of one frame of a track whose samples are
// frames of that size, or 0.
func pcmFrame(t *media.Track) int {
	width := 0
	switch t.Codec {
	case media.CodecPCM:
		width = t.PCM.BitsPerSample / 8
	case "alaw", "ulaw":
		width = 1
	}
	if t.Kind != media.KindAudio || t.Channels < 1 || t.Channels > 1024 {
		return 0
	}
	return width * t.Channels
}

// qtBlocks returns the layout of the ADPCM that a QuickTime sample entry
// (the body of stsd) describes: how many frames a block holds and how many
// bytes it is. Both are 0 for other sound. Such a file may count every frame
// as a sample of 1 byte in its tables, and its chunks hold whole blocks.
func qtBlocks(t *media.Track, stsd []byte) (frames, size int) {
	if t.Kind != media.KindAudio || t.Channels < 1 || t.Channels > 32 {
		return 0, 0
	}
	switch t.Codec {
	case "ima4":
		return 64, 34 * t.Channels
	case "ms\x00\x02", "ms\x00\x11":
	default:
		return 0, 0
	}
	es, _ := children(stsd[min(8, len(stsd)):])
	if len(es) == 0 || len(es[0].data) < 44 || binary.BigEndian.Uint16(es[0].data[8:]) != 1 {
		return 0, 0 // only version 1 of the entry says
	}
	f := binary.BigEndian.Uint32(es[0].data[28:])
	n := binary.BigEndian.Uint32(es[0].data[36:])
	if f < 2 || f > 1<<17 || n == 0 || n > 1<<16 {
		return 0, 0
	}
	return int(f), int(n)
}
