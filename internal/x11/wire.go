package x11

import "encoding/binary"

var le = binary.LittleEndian

// enc builds a request body (everything after the 4-byte header).
type enc []byte

func (e *enc) u8(v uint8)   { *e = append(*e, v) }
func (e *enc) u16(v uint16) { *e = le.AppendUint16(*e, v) }
func (e *enc) u32(v uint32) { *e = le.AppendUint32(*e, v) }
func (e *enc) i16(v int16)  { e.u16(uint16(v)) }
func (e *enc) pad(n int) {
	for range n {
		*e = append(*e, 0)
	}
}

// bytes appends b and pads to a multiple of four.
func (e *enc) bytes(b []byte) {
	*e = append(*e, b...)
	e.pad(pad4(len(b)))
}

func pad4(n int) int { return (4 - n&3) & 3 }

// frame puts the request header in front of body (which must already be
// a multiple of four bytes long). It uses the BIG-REQUESTS form when the
// request is longer than a plain header can say. ok is false when the
// request is longer than maxUnits (4-byte units).
func frame(op, data byte, body []byte, maxUnits uint32, big bool) (req []byte, ok bool) {
	hdr, ok := frameHeader(op, data, len(body), maxUnits, big)
	if !ok {
		return nil, false
	}
	return append(append(make([]byte, 0, len(hdr)+len(body)), hdr...), body...), true
}

// frameHeader returns the header for a request with n body bytes.
func frameHeader(op, data byte, n int, maxUnits uint32, big bool) ([]byte, bool) {
	units := uint64(n/4 + 1)
	if units <= 0xffff {
		if units > uint64(maxUnits) {
			return nil, false
		}
		return le.AppendUint16([]byte{op, data}, uint16(units)), true
	}
	if !big || units+1 > uint64(maxUnits) {
		return nil, false
	}
	return le.AppendUint32([]byte{op, data, 0, 0}, uint32(units+1)), true
}

// maxPacket is the longest reply or event accepted from the server.
// Nothing this package asks for comes near it (the largest are a 1 MiB
// property and the keymap); a longer length means a broken or hostile
// server, and trusting it would allocate gigabytes or, on 32-bit,
// overflow int.
const maxPacket = 64 << 20

// packetLen returns the full length of the packet whose first 32 bytes
// are hdr: replies and GenericEvents carry extra 4-byte units. It
// returns false if the length is past maxPacket.
func packetLen(hdr []byte) (int, bool) {
	if hdr[0] == 1 || hdr[0]&0x7f == GenericEvent {
		units := le.Uint32(hdr[4:])
		if units > (maxPacket-32)/4 {
			return 0, false
		}
		return 32 + 4*int(units), true
	}
	return 32, true
}

// widenSeq turns a 16-bit sequence number from the server into the full
// sequence number, given the last full number sent. The server can't
// answer a request not yet sent, so the answer is at or before last.
func widenSeq(last uint64, s uint16) uint64 {
	back := uint16(uint16(last) - s)
	if uint64(back) > last {
		return 0
	}
	return last - uint64(back)
}
