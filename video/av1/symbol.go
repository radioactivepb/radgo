//go:build av1wip

package av1

// symbolDecoder is the spec's symbol (arithmetic) decoder (section 8.2).
type symbolDecoder struct {
	data          []byte
	pos           int // bit position in data
	value         int
	rng           int
	maxBits       int
	disableUpdate bool
}

// readBits reads n bits (n <= 16) MSB first; bits past the end are zero.
func (s *symbolDecoder) readBits(n int) int {
	x := 0
	for i := 0; i < n; i++ {
		b := 0
		if j := s.pos >> 3; j < len(s.data) {
			b = int(s.data[j]>>(7-uint(s.pos&7))) & 1
		}
		s.pos++
		x = 2*x + b
	}
	return x
}

// init is init_symbol(sz) over data (sz = len(data)).
func (s *symbolDecoder) init(data []byte, disableUpdate bool) {
	*s = symbolDecoder{data: data, disableUpdate: disableUpdate}
	sz := len(data)
	numBits := min(sz*8, 15)
	buf := s.readBits(numBits)
	padded := buf << (15 - numBits)
	s.value = (1<<15 - 1) ^ padded
	s.rng = 1 << 15
	s.maxBits = 8*sz - 15
}

// symbol is read_symbol(cdf); cdf has N+1 entries, the last a counter.
func (s *symbolDecoder) symbol(cdf []uint16) int {
	n := len(cdf) - 1
	cur := s.rng
	sym := -1
	var prev int
	for {
		sym++
		prev = cur
		f := 1<<15 - int(cdf[sym])
		cur = ((s.rng >> 8) * (f >> ecProbShift)) >> (7 - ecProbShift)
		cur += ecMinProb * (n - sym - 1)
		if s.value >= cur {
			break
		}
	}
	s.rng = prev - cur
	s.value -= cur
	s.renormalize()
	if !s.disableUpdate {
		rate := 3 + min(floorLog2(n), 2)
		if cdf[n] > 15 {
			rate++
		}
		if cdf[n] > 31 {
			rate++
		}
		tmp := 0
		for i := 0; i < n-1; i++ {
			if i == sym {
				tmp = 1 << 15
			}
			c := int(cdf[i])
			if tmp < c {
				cdf[i] -= uint16((c - tmp) >> rate)
			} else {
				cdf[i] += uint16((tmp - c) >> rate)
			}
		}
		if cdf[n] < 32 {
			cdf[n]++
		}
	}
	return sym
}

func (s *symbolDecoder) renormalize() {
	bits := 15 - floorLog2(s.rng)
	if bits == 0 {
		return
	}
	s.rng <<= bits
	numBits := min(bits, max(0, s.maxBits))
	newData := s.readBits(numBits)
	padded := newData << (bits - numBits)
	s.value = padded ^ (((s.value + 1) << bits) - 1)
	s.maxBits -= bits
}

// bool is read_bool: a symbol with a fixed, never-updated 50% cdf.
func (s *symbolDecoder) bool() int {
	// cdf = {1<<14, 1<<15, 0}; only the first comparison matters.
	cur := ((s.rng >> 8) * ((1 << 14) >> ecProbShift)) >> (7 - ecProbShift)
	cur += ecMinProb
	var sym int
	if s.value < cur {
		// Symbol 1, whose lower bound is 0.
		sym = 1
		s.rng = cur
	} else {
		sym = 0
		s.rng -= cur
		s.value -= cur
	}
	s.renormalize()
	return sym
}

// literal is read_literal(n).
func (s *symbolDecoder) literal(n int) int {
	x := 0
	for i := 0; i < n; i++ {
		x = 2*x + s.bool()
	}
	return x
}

// exit is exit_symbol: returns the byte position after the tile's padding.
func (s *symbolDecoder) exit() {
	// Nothing to do: tiles are decoded from their own byte ranges.
}
