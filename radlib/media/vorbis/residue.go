package vorbis

// residue is the fine part of the spectrum (section 8): sums of vectors
// from the codebooks, in up to 8 passes. The class of a partition says
// which book each pass uses.
type residue struct {
	kind       int
	begin, end int
	size       int // of a partition
	classes    int
	classbook  *codebook
	books      [][8]*codebook // by class and pass, nil for none
	passes     int
}

func (s *setup) readResidue(r *bitReader) (x residue, err error) {
	x.kind = int(r.read(16))
	if x.kind > 2 {
		return x, badSetup("unknown kind of residue")
	}
	x.begin, x.end, x.size = int(r.read(24)), int(r.read(24)), int(r.read(24))+1
	x.classes = int(r.read(6)) + 1
	if x.classbook, err = s.book(int(r.read(8)), false); err != nil {
		return x, err
	}
	n := 1
	for range x.classbook.dims {
		if n *= x.classes; n > x.classbook.entries {
			return x, badSetup("codebook too small for the classes of a residue")
		}
		if x.classes == 1 {
			break
		}
	}
	if x.classbook.dims == 0 {
		return x, badSetup("codebook without classes")
	}
	x.books = make([][8]*codebook, x.classes)
	cascade := make([]uint32, x.classes)
	for i := range cascade {
		cascade[i] = r.read(3)
		if r.flag() {
			cascade[i] |= r.read(5) << 3
		}
	}
	for i, c := range cascade {
		for pass := range 8 {
			if c>>pass&1 == 0 {
				continue
			}
			if x.books[i][pass], err = s.book(int(r.read(8)), true); err != nil {
				return x, err
			}
			x.passes = max(x.passes, pass+1)
		}
	}
	if r.end {
		return x, errSetupEnd
	}
	return x, nil
}

// residueBuffers are used again for each packet.
type residueBuffers struct {
	classes []uint8
	vector  []float32
}

// decode adds the residue to the spectra, which are zero before. The
// channels in skip have none.
func (x *residue) decode(r *bitReader, specs [][]float32, skip []bool, buf *residueBuffers) {
	size, streams := len(specs[0]), len(specs)
	if x.kind == 2 {
		all := true
		for _, s := range skip {
			all = all && s
		}
		if all {
			return
		}
		size, streams = size*len(specs), 1
	}
	begin, end := min(x.begin, size), min(x.end, size)
	parts := max(end-begin, 0) / x.size
	if parts == 0 {
		return
	}
	if len(buf.classes) < parts*streams {
		buf.classes = make([]uint8, parts*streams)
	}
	if n := min(x.size, size); len(buf.vector) < n {
		buf.vector = make([]float32, n)
	}
	group := min(x.classbook.dims, parts)
	for pass := range max(x.passes, 1) {
		for first := 0; first < parts; first += group {
			last := min(first+group, parts)
			if pass == 0 {
				for s := range streams {
					if x.kind != 2 && skip[s] {
						continue
					}
					e := x.classbook.decode(r)
					if e < 0 {
						return
					}
					c := buf.classes[s*parts : (s+1)*parts]
					clear(c[first:last])
					// The class of the last partition is the lowest digit.
					for i := first + x.classbook.dims - 1; i >= first && e > 0 && x.classes > 1; i-- {
						if i < last {
							c[i] = uint8(e % x.classes)
						}
						e /= x.classes
					}
				}
			}
			for part := first; part < last; part++ {
				at := begin + part*x.size
				for s := range streams {
					if x.kind != 2 && skip[s] {
						continue
					}
					b := x.books[buf.classes[s*parts+part]][pass]
					if b == nil {
						continue
					}
					ok := false
					switch x.kind {
					case 0:
						ok = b.addSpread(r, specs[s][at:at+x.size], buf.vector)
					case 1:
						ok = b.addInOrder(r, specs[s][at:at+x.size], buf.vector)
					default:
						ok = b.addInterleaved(r, specs, at, x.size, buf.vector)
					}
					if !ok {
						return
					}
				}
			}
		}
	}
}

// addSpread decodes a partition of kind 0: the values of a vector lie a
// step apart.
func (c *codebook) addSpread(r *bitReader, dst, buf []float32) bool {
	step := len(dst) / c.dims
	for i := range step {
		e := c.decode(r)
		if e < 0 {
			return false
		}
		for j, v := range c.vector(e, c.dims, buf) {
			dst[i+j*step] += v
		}
	}
	return true
}

// addInOrder decodes a partition of kind 1.
func (c *codebook) addInOrder(r *bitReader, dst, buf []float32) bool {
	for len(dst) > 0 {
		e := c.decode(r)
		if e < 0 {
			return false
		}
		v := c.vector(e, len(dst), buf)
		d := dst[:len(v)]
		for i, x := range v {
			d[i] += x
		}
		dst = dst[len(v):]
	}
	return true
}

// addInterleaved decodes a partition of kind 2, n values from at on: the
// first ones of all channels, then the second ones.
func (c *codebook) addInterleaved(r *bitReader, specs [][]float32, at, n int, buf []float32) bool {
	ch, i := at%len(specs), at/len(specs)
	if len(specs) == 2 && ch == 0 && c.dims&1 == 0 && n&1 == 0 {
		a, b := specs[0][i:i+n/2], specs[1][i:i+n/2]
		for len(a) > 0 {
			e := c.decode(r)
			if e < 0 {
				return false
			}
			v := c.vector(e, 2*len(a), buf)
			for j := 0; j+1 < len(v); j += 2 {
				a[j/2] += v[j]
				b[j/2] += v[j+1]
			}
			a, b = a[len(v)/2:], b[len(v)/2:]
		}
		return true
	}
	for n > 0 {
		e := c.decode(r)
		if e < 0 {
			return false
		}
		v := c.vector(e, n, buf)
		n -= len(v)
		for _, x := range v {
			specs[ch][i] += x
			if ch++; ch == len(specs) {
				ch = 0
				i++
			}
		}
	}
	return true
}
