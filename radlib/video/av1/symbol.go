package av1

import (
	"encoding/binary"
	"math/bits"
)

// symbolDecoder is the spec's symbol (arithmetic) decoder (section 8.2).
//
// The specification's SymbolValue holds the inverted bits of the stream and
// takes in as many bits as each symbol uses. Here dif holds the same value
// with extra more bits below it, so that the stream is read in words:
// SymbolValue is dif >> extra. Bits past the end of the data are zeros,
// which inverted are ones.
type symbolDecoder struct {
	dif           uint64
	extra         int
	rng           uint32
	data          []byte
	disableUpdate bool
}

// init is init_symbol(sz) over data (sz = len(data)).
func (s *symbolDecoder) init(data []byte, disableUpdate bool) {
	*s = symbolDecoder{data: data, disableUpdate: disableUpdate, rng: 1 << 15, extra: -15}
	s.refill()
}

// refill adds whole bytes below dif until it has 41 to 48 extra bits.
func (s *symbolDecoder) refill() {
	n := (48 - s.extra) >> 3
	if len(s.data) >= 8 {
		// n is at most 7: extra is never below -15 and dif is empty then.
		w := ^binary.BigEndian.Uint64(s.data)
		s.dif = s.dif<<(8*uint(n)) | w>>(64-8*uint(n))
		s.data = s.data[n:]
		s.extra += 8 * n
		return
	}
	for ; n > 0; n-- {
		b := byte(0xff)
		if len(s.data) > 0 {
			b = ^s.data[0]
			s.data = s.data[1:]
		}
		s.dif = s.dif<<8 | uint64(b)
		s.extra += 8
	}
}

// take ends the reading of a symbol: the range is now rng, and dif has had
// the symbol's lower bound subtracted.
func (s *symbolDecoder) take(dif uint64, rng uint32) {
	d := bits.LeadingZeros16(uint16(rng))
	s.dif = dif
	s.rng = rng << uint(d)
	s.extra -= d
	if s.extra < 0 {
		s.refill()
	}
}

// symbol is read_symbol(cdf); cdf has N+1 entries, the last a counter.
func (s *symbolDecoder) symbol(cdf []uint16) int {
	n := len(cdf) - 1
	r := s.rng >> 8
	v := uint32(s.dif >> (uint(s.extra) & 63))
	prev := s.rng
	var cur uint32
	sym := 0
	low := uint32(ecMinProb * (n - 1))
	for {
		cur = (r*((1<<15-uint32(cdf[sym]))>>ecProbShift))>>(7-ecProbShift) + low
		if v >= cur {
			break
		}
		prev = cur
		low -= ecMinProb
		sym++
	}
	s.take(s.dif-uint64(cur)<<(uint(s.extra)&63), prev-cur)
	if s.disableUpdate {
		return sym
	}
	cnt := cdf[n]
	rate := uint(4 + cnt>>4)
	if n > 3 {
		rate++
	}
	if cnt < 32 {
		cdf[n] = cnt + 1
	}
	rate &= 15
	c := cdf[:n-1]
	for i := range c {
		if i < sym {
			c[i] -= c[i] >> rate
		} else {
			c[i] += (1<<15 - c[i]) >> rate
		}
	}
	return sym
}

// symbol4 is symbol for the four-valued symbols of the coefficients.
func (s *symbolDecoder) symbol4(cdf *[5]uint16) int {
	r := s.rng >> 8
	e := uint(s.extra) & 63
	v := uint32(s.dif >> e)
	c0, c1, c2 := uint32(cdf[0]), uint32(cdf[1]), uint32(cdf[2])
	// A level is hard to guess, so this has no branches: the lower bounds of the
	// symbols are all computed, and v counts those above it.
	k0 := (r*((1<<15-c0)>>ecProbShift))>>(7-ecProbShift) + 3*ecMinProb
	k1 := (r*((1<<15-c1)>>ecProbShift))>>(7-ecProbShift) + 2*ecMinProb
	k2 := (r*((1<<15-c2)>>ecProbShift))>>(7-ecProbShift) + ecMinProb
	bounds := [8]uint32{s.rng, k0, k1, k2}
	sym := int((v-k0)>>31 + (v-k1)>>31 + (v-k2)>>31)
	prev, cur := bounds[sym&3], bounds[sym&3+1]
	s.take(s.dif-uint64(cur)<<e, prev-cur)
	if s.disableUpdate {
		return sym
	}
	cnt := cdf[4]
	rate := uint(5+cnt>>4) & 15
	if cnt < 32 {
		cdf[4] = cnt + 1
	}
	if sym > 0 {
		c0 -= c0 >> rate
	} else {
		c0 += (1<<15 - c0) >> rate
	}
	if sym > 1 {
		c1 -= c1 >> rate
	} else {
		c1 += (1<<15 - c1) >> rate
	}
	if sym > 2 {
		c2 -= c2 >> rate
	} else {
		c2 += (1<<15 - c2) >> rate
	}
	cdf[0], cdf[1], cdf[2] = uint16(c0), uint16(c1), uint16(c2)
	return sym
}

// bool is read_bool: a symbol with a fixed, never-updated 50% cdf.
func (s *symbolDecoder) bool() int {
	// cdf = {1<<14, 1<<15, 0}; only the first comparison matters. Symbol 1,
	// whose lower bound is 0, is as likely as 0, so this has no branches.
	cur := ((s.rng>>8)*((1<<14)>>ecProbShift))>>(7-ecProbShift) + ecMinProb
	e := uint(s.extra) & 63
	sym := (uint32(s.dif>>e) - cur) >> 31
	zero := sym - 1 // all bits set for symbol 0
	s.take(s.dif-uint64(cur&zero)<<e, cur^(cur^(s.rng-cur))&zero)
	return int(sym)
}

// literal is read_literal(n).
func (s *symbolDecoder) literal(n int) int {
	x := 0
	for i := 0; i < n; i++ {
		x = 2*x + s.bool()
	}
	return x
}
