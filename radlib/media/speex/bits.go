package speex

// bitReader reads a packet from the highest bit of each byte down. Reading
// past the end gives zeros from then on and sets over.
type bitReader struct {
	b    []byte
	pos  int // in bits
	over bool
}

func (r *bitReader) reset(b []byte) { *r = bitReader{b: b} }

// remaining returns how many bits are left, or -1 after a read past the end.
func (r *bitReader) remaining() int {
	if r.over {
		return -1
	}
	return 8*len(r.b) - r.pos
}

func (r *bitReader) get(n int) int {
	if r.over || r.pos+n > 8*len(r.b) {
		r.over = true
		return 0
	}
	v := 0
	for range n {
		v = v<<1 | int(r.b[r.pos>>3]>>(7-r.pos&7))&1
		r.pos++
	}
	return v
}

func (r *bitReader) peek() int {
	if r.over || r.pos+1 > 8*len(r.b) {
		r.over = true
		return 0
	}
	return int(r.b[r.pos>>3]>>(7-r.pos&7)) & 1
}

func (r *bitReader) skip(n int) {
	if r.over || r.pos+n > 8*len(r.b) {
		r.over = true
		return
	}
	r.pos += n
}
