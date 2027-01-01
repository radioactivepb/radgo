package airplay

import "encoding/binary"

// packetFrames is how many frames go into a packet.
const packetFrames = 352

const packetBytes = packetFrames * frameBytes

// alacBytes is the size of one encoded packet: 55 bits of header, the
// samples, and a 3 bit end mark.
const alacBytes = (55 + packetBytes*8 + 3 + 7) / 8

// alacEncode writes packetBytes of PCM as an ALAC frame of the
// uncompressed kind, which every speaker takes.
func alacEncode(dst *[alacBytes]byte, pcm []byte) {
	pcm = pcm[:packetBytes]
	// 3 bits: a channel pair. 16: element 0 and unused ones. 4: the frame
	// count follows, no extra low bytes, not compressed. 32: the count.
	const head = uint64(1)<<52 | uint64(0b1001)<<32 | packetFrames
	// All that follows is one bit off from whole bytes.
	acc := head
	for i := range 6 {
		dst[i] = byte(acc >> (47 - 8*i))
	}
	out := dst[6:]
	for i := 0; i < packetBytes; i += 4 {
		v := uint64(binary.LittleEndian.Uint16(pcm[i:]))<<16 | uint64(binary.LittleEndian.Uint16(pcm[i+2:]))
		acc = acc<<32 | v
		binary.BigEndian.PutUint32(out[i:], uint32(acc>>7))
	}
	acc = acc<<3 | 7 // the end
	binary.BigEndian.PutUint16(out[packetBytes:], uint16(acc<<6))
}
