package dash

import (
	"bytes"
	"encoding/binary"
	"slices"

	"git.radon.win/radon/radgo/radlib/media"
)

// A decoder is made once, with the setup of the first representation. What
// another one's setup says has to come in its packets then, where decoders
// look for it at every key frame.

// maxSetup is the largest setup that is put into key frames: real ones have a
// few hundred bytes.
const maxSetup = 64 << 10

// bring returns the packet of a key frame with the setup of its
// representation in front, in the form that the packets of a track with the
// setup of first have.
func bring(codec string, data, setup, first []byte, key bool) []byte {
	switch codec {
	case media.CodecH264, media.CodecH265:
		hevc := codec == media.CodecH265
		size, sets := parameterSets(setup, hevc)
		want, _ := parameterSets(first, hevc)
		if size == 0 || want == 0 || len(setup) > maxSetup {
			return data
		}
		if !key {
			if size == want {
				return data
			}
			sets = nil
		}
		return units(data, sets, size, want, hevc)
	case media.CodecAV1:
		// av1C is four bytes and then units.
		if !key || len(setup) <= 4 || len(setup) > maxSetup {
			return data
		}
		at := 0
		if len(data) >= 2 && data[0] == 0x12 && data[1] == 0 {
			at = 2 // the temporal delimiter comes first
		}
		if at < len(data) && data[at]>>3&15 == 1 {
			return data // it has its own
		}
		return slices.Concat(data[:at], setup[4:], data[at:])
	}
	return data
}

// parameterSets reads an avcC or hvcC record: the bytes of a unit's length in
// the packets, or 0 if it can't be read, and the units.
func parameterSets(p []byte, hevc bool) (size int, sets [][]byte) {
	ok := true
	take := func(n int) []byte {
		if n > len(p) {
			ok, p = false, nil
			return make([]byte, min(n, 32))
		}
		b := p[:n]
		p = p[n:]
		return b
	}
	read := func(n int) {
		for ; n > 0 && ok; n-- {
			l := take(2)
			if b := take(int(binary.BigEndian.Uint16(l))); ok && len(b) > 0 {
				sets = append(sets, b)
			}
		}
	}
	if hevc {
		h := take(23)
		size = int(h[21]&3) + 1
		for n := int(h[22]); n > 0 && ok; n-- {
			a := take(3)
			read(int(binary.BigEndian.Uint16(a[1:])))
		}
	} else {
		h := take(6)
		size = int(h[4]&3) + 1
		read(int(h[5] & 31))
		read(int(take(1)[0]))
	}
	if !ok {
		return 0, nil
	}
	return size, sets
}

// units writes a packet again, with lengths of want bytes instead of size and
// with sets before its first unit but an access unit delimiter.
func units(data []byte, sets [][]byte, size, want int, hevc bool) []byte {
	out := make([]byte, 0, len(data)+len(sets)*64+64)
	add := func(u []byte) bool {
		if want < 4 && len(u)>>(8*want) != 0 {
			return false
		}
		var l [4]byte
		binary.BigEndian.PutUint32(l[:], uint32(len(u)))
		out = append(append(out, l[4-want:]...), u...)
		return true
	}
	rest := data
	for len(rest) > 0 {
		n := 0
		if len(rest) < size {
			return data // damaged: the decoder says so
		}
		for _, b := range rest[:size] {
			n = n<<8 | int(b)
		}
		if rest = rest[size:]; n < 0 || n > len(rest) {
			return data
		}
		u := rest[:n]
		rest = rest[n:]
		delimiter := n > 0 && (hevc && u[0]>>1&63 == 35 || !hevc && u[0]&31 == 9)
		if !delimiter {
			for _, s := range sets {
				if !add(s) {
					return data
				}
			}
			sets = nil
		}
		if !add(u) {
			return data
		}
	}
	return out
}

// alike reports whether a sound decoder that was made for one track can go on
// with another.
func alike(a, b *media.Track) bool {
	if a.Codec != b.Codec || a.SampleRate != b.SampleRate || a.Channels != b.Channels {
		return false
	}
	p, q := a.CodecPrivate, b.CodecPrivate
	switch a.Codec {
	case media.CodecAAC:
		// The kind, the rate and the channels; what follows differs between
		// encoders and says the same.
		return len(p) >= 2 && len(q) >= 2 && p[0] == q[0] && p[1]&0xf8 == q[1]&0xf8
	case media.CodecOpus:
		// But for the samples to leave out at the start and the gain.
		return len(p) >= 19 && len(q) >= 19 && bytes.Equal(p[:10], q[:10]) && bytes.Equal(p[18:], q[18:])
	case media.CodecVorbis, media.CodecALAC, media.CodecPCM:
		return bytes.Equal(p, q)
	}
	return true
}
