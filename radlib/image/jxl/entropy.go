package jxl

import (
	"math/bits"
)

const (
	logTab     = 12 // of the sum of the frequencies of a distribution
	tabSize    = 1 << logTab
	signature  = 0x13 << 16 // the state of an ANS decoder at the end
	maxHuffman = 15         // bits of a prefix code
	rootBits   = 8          // of the first table of a prefix code
	maxWindow  = 1 << 20    // for LZ77
)

// uintConfig says how tokens stand for larger numbers: those from split on have
// some of the highest and lowest bits of the number, and the others follow.
type uintConfig struct {
	split    uint32
	exponent uint8
	msb, lsb uint8
}

func readUintConfig(r *bitReader, logAlpha int) uintConfig {
	e := int(r.bits(uint(bits.Len(uint(logAlpha)))))
	c := uintConfig{exponent: uint8(e)}
	if e != logAlpha {
		msb := int(r.bits(uint(bits.Len(uint(e)))))
		if msb > e {
			fail("number coding")
		}
		lsb := int(r.bits(uint(bits.Len(uint(e - msb)))))
		if msb+lsb > e {
			fail("number coding")
		}
		c.msb, c.lsb = uint8(msb), uint8(lsb)
	}
	c.split = 1 << e
	return c
}

// read returns the number of a token. At most 31 bits follow.
func (c *uintConfig) read(r *bitReader, token uint32) uint32 {
	if token < c.split {
		return token
	}
	in := c.msb + c.lsb
	n := (uint32(c.exponent-in) + (token-c.split)>>in) & 31
	low := token & (1<<c.lsb - 1)
	token = token>>c.lsb&(1<<c.msb-1) | 1<<c.msb
	v := uint64(r.acc & (1<<n - 1))
	r.drop(uint(n))
	return uint32((uint64(token)<<n|v)<<c.lsb | uint64(low))
}

// An aliasEntry is a piece of an alias table, which has two symbols at most: its
// own up to the cutoff and another after it. From the lowest bits on it has the
// cutoff (8 bits), the other symbol (8), the frequency of its own (16),
// what to add to the position for the other (16), and both frequencies xored.
type aliasEntry uint64

// A code is a set of entropy codes, and which of them each context uses.
type code struct {
	contexts []uint8
	config   []uintConfig
	prefix   bool
	logAlpha uint
	alias    []aliasEntry // the tables of all codes
	huffman  [][]huffmanEntry

	lz77      bool
	minSymbol uint32 // tokens from here on are lengths
	minLength uint32
	length    uintConfig
}

// readCode reads the codes for a number of contexts.
func readCode(r *bitReader, contexts int, noLZ77 bool) *code {
	c := new(code)
	c.minSymbol = 1 << 30
	if c.lz77 = r.bool(); c.lz77 {
		if noLZ77 {
			fail("LZ77 where there can be none")
		}
		c.minSymbol = r.u32(dist{0, 224}, dist{0, 512}, dist{0, 4096}, dist{15, 8})
		c.minLength = r.u32(dist{0, 3}, dist{0, 4}, dist{2, 5}, dist{8, 9})
		c.length = readUintConfig(r, 8)
		contexts++
	}
	c.contexts = make([]uint8, contexts)
	n := 1
	if contexts > 1 {
		n = readContextMap(r, c.contexts)
	}
	if c.prefix = r.bool(); c.prefix {
		c.logAlpha = maxHuffman
	} else {
		c.logAlpha = uint(5 + r.bits(2))
	}
	c.config = make([]uintConfig, n)
	for i := range c.config {
		c.config[i] = readUintConfig(r, int(c.logAlpha))
	}
	if c.prefix {
		sizes := make([]int, n)
		for i := range sizes {
			if sizes[i] = r.varLen16() + 1; sizes[i] > 1<<maxHuffman {
				fail("alphabet of %d", sizes[i])
			}
		}
		c.huffman = make([][]huffmanEntry, n)
		for i := range sizes {
			c.huffman[i] = readHuffman(r, sizes[i])
			r.check()
		}
	} else {
		c.alias = make([]aliasEntry, n<<c.logAlpha)
		for i := range n {
			counts := readDistribution(r)
			r.check()
			makeAlias(c.alias[i<<c.logAlpha:][:1<<c.logAlpha], counts, c.logAlpha)
		}
	}
	r.check()
	return c
}

func readContextMap(r *bitReader, contexts []uint8) int {
	if r.bool() { // simple
		if n := uint(r.bits(2)); n > 0 {
			for i := range contexts {
				contexts[i] = uint8(r.bits(n))
			}
		}
	} else {
		mtf := r.bool()
		s := newSymbols(readCode(r, 1, len(contexts) <= 2), r, 0)
		for i := range contexts {
			v := s.read(0)
			if v > 255 {
				fail("context map")
			}
			contexts[i] = uint8(v)
		}
		s.end()
		if mtf {
			var order [256]uint8
			for i := range order {
				order[i] = uint8(i)
			}
			for i, k := range contexts {
				v := order[k]
				copy(order[1:int(k)+1], order[:k])
				order[0], contexts[i] = v, v
			}
		}
	}
	r.check()
	var seen [256]bool
	most, n := 0, 0
	for _, v := range contexts {
		most = max(most, int(v))
		if !seen[v] {
			seen[v] = true
			n++
		}
	}
	if n != most+1 {
		fail("context map leaves out a code")
	}
	return n
}

// logCounts is the prefix code for the logarithms of frequencies: the length
// and the value.
var logCounts = func() (t [128][2]uint8) {
	codes := [14]struct{ code, n uint8 }{ // by value, the code's first bit lowest
		{0x11, 5}, {0xb, 4}, {0xf, 4}, {3, 4}, {9, 4}, {7, 4}, {4, 3}, {2, 3}, {5, 3}, {6, 3}, {0, 3}, {0x21, 6}, {1, 7}, {0x41, 7},
	}
	for v, c := range codes {
		for i := int(c.code); i < 128; i += 1 << c.n {
			t[i] = [2]uint8{c.n, uint8(v)}
		}
	}
	return
}()

// readDistribution reads the frequencies of the symbols, of which the sum is
// tabSize.
func readDistribution(r *bitReader) []int {
	if r.bool() { // one or two symbols
		if !r.bool() {
			counts := make([]int, r.varLen8()+1)
			counts[len(counts)-1] = tabSize
			return counts
		}
		a, b := r.varLen8(), r.varLen8()
		if a == b {
			fail("the same symbol twice")
		}
		counts := make([]int, max(a, b)+1)
		counts[a] = int(r.bits(logTab))
		counts[b] = tabSize - counts[a]
		return counts
	}
	if r.bool() { // all the same
		n := r.varLen8() + 1
		counts := make([]int, n)
		for i := range counts {
			counts[i] = tabSize / n
			if i < tabSize%n {
				counts[i]++
			}
		}
		return counts
	}
	log := uint(0)
	for log < 3 && r.bool() {
		log++
	}
	shift := int(r.bits(log)) + 1<<log - 1
	if shift > logTab+1 {
		fail("precision of a distribution")
	}
	n := r.varLen8() + 3
	counts := make([]int, n)
	logs := make([]int, n)
	same := make([]int, n)
	most, omit := -1, -1
	for i := 0; i < n; i++ {
		r.fill()
		e := logCounts[r.acc&127]
		r.drop(uint(e[0]))
		logs[i] = int(e[1]) - 1
		if logs[i] == logTab { // repeats the one before
			k := r.varLen8()
			same[i] = k + 5
			i += k + 3
			continue
		}
		if logs[i] > most {
			most, omit = logs[i], i
		}
	}
	if omit < 0 || omit+1 < n && logs[omit+1] == logTab {
		fail("distribution")
	}
	total, prev, left := 0, 0, 0
	for i := range counts {
		if same[i] > 0 {
			left, prev = same[i]-1, 0
			if i > 0 {
				prev = counts[i-1]
			}
		}
		switch l := logs[i]; {
		case left > 0:
			counts[i] = prev
			left--
		case i == omit || l < 0:
			continue
		case shift == 0 || l == 0:
			counts[i] = 1 << l
		default:
			k := uint(max(0, min(l, shift-(logTab-l)>>1)))
			counts[i] = 1<<l + int(r.bits(k))<<(uint(l)-k)
		}
		total += counts[i]
	}
	if counts[omit] = tabSize - total; counts[omit] <= 0 {
		fail("distribution is too large")
	}
	return counts
}

func makeAlias(table []aliasEntry, counts []int, logAlpha uint) {
	for len(counts) > 0 && counts[len(counts)-1] == 0 {
		counts = counts[:len(counts)-1]
	}
	if len(counts) == 0 {
		counts = []int{tabSize}
	}
	if len(counts) > len(table) {
		fail("alphabet of %d", len(counts))
	}
	size := tabSize >> logAlpha
	entry := func(cutoff, other, freq, offset, otherFreq int) aliasEntry {
		return aliasEntry(cutoff) | aliasEntry(other)<<8 | aliasEntry(freq)<<16 | aliasEntry(offset&0xffff)<<32 | aliasEntry(freq^otherFreq)<<48
	}
	for s, n := range counts {
		if n == tabSize {
			for i := range table {
				table[i] = entry(0, s, 0, size*i, tabSize)
			}
			return
		}
	}
	var cut, other, offset [256]int
	var small, large []int
	for i := range table {
		if i < len(counts) {
			cut[i] = counts[i]
		}
		if cut[i] > size {
			large = append(large, i)
		}
	}
	// The order matters: those of no frequency are taken first.
	for i := range table {
		if cut[i] < size {
			small = append(small, i)
		}
	}
	for len(large) > 0 {
		l, s := large[len(large)-1], small[len(small)-1]
		large, small = large[:len(large)-1], small[:len(small)-1]
		cut[l] -= size - cut[s]
		other[s], offset[s] = l, cut[l]
		if cut[l] < size {
			small = append(small, l)
		} else if cut[l] > size {
			large = append(large, l)
		}
	}
	freq := func(s int) int {
		if s < len(counts) {
			return counts[s]
		}
		return 0
	}
	for i := range table {
		if cut[i] == size {
			table[i] = entry(0, i, freq(i), 0, freq(i))
		} else {
			table[i] = entry(cut[i], other[i], freq(i), offset[i]-cut[i], freq(other[i]))
		}
	}
}

// symbols reads the numbers of a stream.
type symbols struct {
	*code
	r     *bitReader
	state uint32

	window  []uint32 // grows with what is decoded, up to maxWindow
	decoded uint32
	from    uint32 // where to copy from
	left    uint32 // how many to copy
	special []uint32
}

// newSymbols begins a stream. width is that of the picture for short distances
// of LZ77 to be two-dimensional, or 0.
func newSymbols(c *code, r *bitReader, width int) *symbols {
	s := &symbols{code: c, r: r, state: signature}
	if !c.prefix {
		s.state = r.bits(32)
	}
	if c.lz77 && width > 0 {
		s.special = make([]uint32, len(specialDistances))
		for i, d := range specialDistances {
			s.special[i] = uint32(max(1, int(d[0])+width*int(d[1])))
		}
	}
	return s
}

// end checks the end of a stream.
func (s *symbols) end() {
	s.r.check()
	if s.state != signature {
		fail("checksum of a stream")
	}
}

// token returns the next token of a code. At least 31 bits are loaded after it.
func (s *symbols) token(code int) uint32 {
	r := s.r
	if r.n < 48 {
		r.fill()
	}
	if s.prefix {
		table := s.huffman[code]
		e := table[r.acc&(1<<rootBits-1)]
		if e.bits > rootBits {
			r.drop(rootBits)
			e = table[int(e.value)+int(r.acc&(1<<(e.bits-rootBits)-1))]
		}
		r.drop(uint(e.bits))
		return uint32(e.value)
	}
	pos := s.state & (tabSize - 1)
	i := pos >> (logTab - s.logAlpha)
	e := uint64(s.alias[code<<s.logAlpha+int(i)])
	pos &= 1<<(logTab-s.logAlpha) - 1
	symbol, freq := i, uint32(e>>16&0xffff)
	if pos >= uint32(e&0xff) {
		symbol = uint32(e >> 8 & 0xff)
		pos += uint32(e >> 32 & 0xffff)
		freq ^= uint32(e >> 48)
	}
	state := freq*(s.state>>logTab) + pos
	if state < 1<<16 {
		state = state<<16 | uint32(r.acc&0xffff)
		r.drop(16)
	}
	s.state = state
	return symbol
}

// read returns the next number of a context.
func (s *symbols) read(context int) uint32 { return s.readCode(int(s.contexts[context])) }

// readCode is read for a code.
func (s *symbols) readCode(code int) uint32 {
	if s.lz77 {
		return s.readLZ77(code)
	}
	t := s.token(code)
	return s.config[code].read(s.r, t)
}

func (s *symbols) readLZ77(code int) uint32 {
	if s.left == 0 {
		t := s.token(code)
		if t < s.minSymbol {
			v := s.config[code].read(s.r, t)
			s.push(v)
			return v
		}
		n := s.length.read(s.r, t-s.minSymbol)
		if s.left = n + s.minLength; s.left < n {
			fail("length of a copy")
		}
		distCode := int(s.contexts[len(s.contexts)-1])
		t = s.token(distCode)
		d := s.config[distCode].read(s.r, t)
		if d < uint32(len(s.special)) {
			d = s.special[d]
		} else {
			d = d + 1 - uint32(len(s.special))
		}
		s.from = s.decoded - min(d, s.decoded, maxWindow)
	}
	s.left--
	var v uint32
	if s.from < s.decoded {
		v = s.window[s.from&(maxWindow-1)]
	}
	s.from++
	s.push(v)
	return v
}

func (s *symbols) push(v uint32) {
	if s.decoded < maxWindow {
		s.window = append(s.window, v)
	} else {
		s.window[s.decoded&(maxWindow-1)] = v
	}
	s.decoded++
}

// single returns the number that a code always gives without a bit of data, if
// it does.
func (c *code) single(code int) (uint32, bool) {
	if c.prefix || c.lz77 {
		return 0, false
	}
	e := uint64(c.alias[code<<c.logAlpha])
	v := uint32(e >> 8 & 0xff)
	return v, e&0xff == 0 && e>>48 == tabSize && e>>16&0xffff == 0 && v < c.config[code].split
}

// specialDistances are short distances of LZ77 in columns and rows, as in WebP.
var specialDistances = [120][2]int8{
	{0, 1}, {1, 0}, {1, 1}, {-1, 1}, {0, 2}, {2, 0}, {1, 2}, {-1, 2},
	{2, 1}, {-2, 1}, {2, 2}, {-2, 2}, {0, 3}, {3, 0}, {1, 3}, {-1, 3},
	{3, 1}, {-3, 1}, {2, 3}, {-2, 3}, {3, 2}, {-3, 2}, {0, 4}, {4, 0},
	{1, 4}, {-1, 4}, {4, 1}, {-4, 1}, {3, 3}, {-3, 3}, {2, 4}, {-2, 4},
	{4, 2}, {-4, 2}, {0, 5}, {3, 4}, {-3, 4}, {4, 3}, {-4, 3}, {5, 0},
	{1, 5}, {-1, 5}, {5, 1}, {-5, 1}, {2, 5}, {-2, 5}, {5, 2}, {-5, 2},
	{4, 4}, {-4, 4}, {3, 5}, {-3, 5}, {5, 3}, {-5, 3}, {0, 6}, {6, 0},
	{1, 6}, {-1, 6}, {6, 1}, {-6, 1}, {2, 6}, {-2, 6}, {6, 2}, {-6, 2},
	{4, 5}, {-4, 5}, {5, 4}, {-5, 4}, {3, 6}, {-3, 6}, {6, 3}, {-6, 3},
	{0, 7}, {7, 0}, {1, 7}, {-1, 7}, {5, 5}, {-5, 5}, {7, 1}, {-7, 1},
	{4, 6}, {-4, 6}, {6, 4}, {-6, 4}, {2, 7}, {-2, 7}, {7, 2}, {-7, 2},
	{3, 7}, {-3, 7}, {7, 3}, {-7, 3}, {5, 6}, {-5, 6}, {6, 5}, {-6, 5},
	{8, 0}, {4, 7}, {-4, 7}, {7, 4}, {-7, 4}, {8, 1}, {8, 2}, {6, 6},
	{-6, 6}, {8, 3}, {5, 7}, {-5, 7}, {7, 5}, {-7, 5}, {8, 4}, {6, 7},
	{-6, 7}, {7, 6}, {-7, 6}, {8, 5}, {7, 7}, {-7, 7}, {8, 6}, {8, 7},
}

// readPermutation reads the order of n things, of which the first skip stay.
func readPermutation(s *symbols, skip, n int) []uint32 {
	context := func(v uint32) int { return min(bits.Len32(v), 7) }
	end := int(s.read(context(uint32(n)))) + skip
	if end > n || end < skip {
		fail("size of a permutation")
	}
	lehmer := make([]uint32, end)
	last := uint32(0)
	for i := skip; i < end; i++ {
		last = s.read(context(last))
		if last >= uint32(n-i) {
			fail("permutation")
		}
		lehmer[i] = last
	}
	s.r.check()
	// A Fenwick tree of those that are still free finds the next.
	log := bits.Len(uint(n - 1))
	free := make([]uint32, 1<<log+1)
	for i := 1; i < len(free); i++ {
		free[i] = uint32(i & -i)
	}
	order := make([]uint32, n)
	for i := range order {
		rank := uint32(1)
		if i < end {
			rank += lehmer[i]
		}
		at := 0
		for bit := 1 << log; bit > 0; bit >>= 1 {
			if at+bit < len(free) && free[at+bit] < rank {
				at += bit
				rank -= free[at]
			}
		}
		order[i] = uint32(at)
		for k := at + 1; k < len(free); k += k & -k {
			free[k]--
		}
	}
	return order
}
