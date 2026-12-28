package vp9

// Range is a run of bytes in a packet.
type Range struct{ Offset, Size int }

// Split returns the frames of a packet. A packet with a superframe index at
// its end (Annex B of the specification) holds up to 8 frames, usually a
// hidden one and the shown one after it; any other packet is one frame.
func Split(packet []byte) ([]Range, error) {
	n := len(packet)
	if n == 0 {
		return nil, nil
	}
	whole := []Range{{0, n}}
	marker := packet[n-1]
	if marker&0xe0 != 0xc0 {
		return whole, nil
	}
	mag := int(marker>>3&3) + 1
	frames := int(marker&7) + 1
	index := 2 + mag*frames
	// Without the same marker at its start this is not an index.
	if n < index || packet[n-index] != marker {
		return whole, nil
	}
	out := make([]Range, 0, frames)
	sizes := packet[n-index+1 : n-1]
	off := 0
	for i := range frames {
		var size uint64 // four bytes can pass a 32-bit int
		for j := range mag {
			size |= uint64(sizes[i*mag+j]) << (8 * j)
		}
		if size == 0 || size > uint64(n-index-off) {
			return nil, invalid("superframe index: frame %d of %d bytes does not fit", i, size)
		}
		out = append(out, Range{off, int(size)})
		off += int(size)
	}
	return out, nil
}
