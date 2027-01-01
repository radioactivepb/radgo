package qr

import (
	"unicode/utf8"
)

const maxDigits = 7089 // Version 40-L in numeric mode.

// Encode encodes text in a QR code at the given error correction level,
// in the smallest version that holds it. Text is split into numeric,
// alphanumeric and byte (UTF-8) segments so that the code is as small
// as possible. The level is raised when that fits in the same version.
func Encode(text string, level Level) (*Code, error) {
	if len(text) > maxDigits && level >= L && level <= H {
		return nil, ErrTooLong
	}
	e := Encoder{Level: level}
	return e.Encode([]byte(text))
}

// Encoder holds encoding options. The zero value encodes at level L in
// the smallest version, chooses the mask by the standard's penalty
// rules, and raises the level when that costs no size.
type Encoder struct {
	// Level is the error correction level to use at least.
	Level Level
	// MinVersion and MaxVersion bound the version (1 to 40); 0 means no
	// bound.
	MinVersion, MaxVersion int
	// Mask forces a data mask pattern: 1 to 8 for patterns 0 to 7. 0
	// chooses the best.
	Mask int
	// KeepLevel stops the level being raised when the data would fit at
	// a higher one in the same version.
	KeepLevel bool
	// ECI marks byte segments as UTF-8 with an ECI designator (26). Most
	// readers assume UTF-8 without it; it helps readers that default to
	// ISO-8859-1 for non-ASCII text.
	ECI bool
}

// Encode encodes data. Data that is valid UTF-8 may be split into
// numeric and alphanumeric segments where that is shorter; anything
// else is one byte segment.
func (e *Encoder) Encode(data []byte) (*Code, error) {
	minV, maxV := max(e.MinVersion, 1), e.MaxVersion
	if maxV == 0 || maxV > 40 {
		maxV = 40
	}
	if minV > maxV || e.Level < L || e.Level > H || e.Mask < 0 || e.Mask > 8 {
		return nil, errInvalid
	}
	// Even version 40-L holds at most 7089 digits, the densest mode.
	if len(data) > maxDigits {
		return nil, ErrTooLong
	}
	var segs []segment
	var bits int
	v := minV
	for ; v <= maxV; v++ {
		if v == minV || v == 10 || v == 27 {
			segs = segmentize(data, v, e.ECI)
			bits = segBits(segs, v)
		}
		if bits <= dataCodewords(v, e.Level)*8 {
			break
		}
	}
	if v > maxV {
		return nil, ErrTooLong
	}
	level := e.Level
	if !e.KeepLevel {
		for l := level + 1; l <= H; l++ {
			if bits <= dataCodewords(v, l)*8 {
				level = l
			}
		}
	}
	// Bit stream.
	var bb bitBuf
	for _, s := range segs {
		s.write(&bb, v)
	}
	capBits := dataCodewords(v, level) * 8
	bb.add(0, min(4, capBits-bb.n)) // terminator
	bb.add(0, (8-bb.n%8)%8)
	for pad := 0; bb.n < capBits; pad++ {
		bb.add([2]uint{0xEC, 0x11}[pad%2], 8)
	}
	code := build(v, level, interleave(bb.bytes, v, level), e.Mask-1)
	return code, nil
}

type bitBuf struct {
	bytes []byte
	n     int
}

func (b *bitBuf) add(v uint, n int) {
	for i := n - 1; i >= 0; i-- {
		if b.n%8 == 0 {
			b.bytes = append(b.bytes, 0)
		}
		if v>>uint(i)&1 != 0 {
			b.bytes[b.n/8] |= 0x80 >> uint(b.n%8)
		}
		b.n++
	}
}

// Segment modes.
const (
	modeNumeric = 1
	modeAlnum   = 2
	modeByte    = 4
	modeECI     = 7
	modeKanji   = 8
)

const alnumChars = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ $%*+-./:"

func alnumValue(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'A' && c <= 'Z':
		return int(c-'A') + 10
	}
	switch c {
	case ' ':
		return 36
	case '$':
		return 37
	case '%':
		return 38
	case '*':
		return 39
	case '+':
		return 40
	case '-':
		return 41
	case '.':
		return 42
	case '/':
		return 43
	case ':':
		return 44
	}
	return -1
}

// countBits returns the character count field width of mode in
// version v.
func countBits(mode, v int) int {
	c := 0
	if v >= 27 {
		c = 2
	} else if v >= 10 {
		c = 1
	}
	switch mode {
	case modeNumeric:
		return [3]int{10, 12, 14}[c]
	case modeAlnum:
		return [3]int{9, 11, 13}[c]
	case modeByte:
		return [3]int{8, 16, 16}[c]
	case modeKanji:
		return [3]int{8, 10, 12}[c]
	}
	return 0
}

type segment struct {
	mode int
	data []byte
	eci  int
}

func (s segment) bits(v int) int {
	n := len(s.data)
	switch s.mode {
	case modeNumeric:
		return 4 + countBits(modeNumeric, v) + n/3*10 + [3]int{0, 4, 7}[n%3]
	case modeAlnum:
		return 4 + countBits(modeAlnum, v) + n/2*11 + n%2*6
	case modeByte:
		return 4 + countBits(modeByte, v) + n*8
	case modeECI:
		return 4 + 8
	}
	return 0
}

func segBits(segs []segment, v int) int {
	n := 0
	for _, s := range segs {
		if s.mode != modeECI && len(s.data) >= 1<<countBits(s.mode, v) {
			return 1 << 30 // too many characters for the count field
		}
		n += s.bits(v)
	}
	return n
}

func (s segment) write(b *bitBuf, v int) {
	b.add(uint(s.mode), 4)
	if s.mode == modeECI {
		b.add(uint(s.eci), 8)
		return
	}
	b.add(uint(len(s.data)), countBits(s.mode, v))
	switch s.mode {
	case modeNumeric:
		d := s.data
		for len(d) >= 3 {
			b.add(uint(d[0]-'0')*100+uint(d[1]-'0')*10+uint(d[2]-'0'), 10)
			d = d[3:]
		}
		switch len(d) {
		case 2:
			b.add(uint(d[0]-'0')*10+uint(d[1]-'0'), 7)
		case 1:
			b.add(uint(d[0]-'0'), 4)
		}
	case modeAlnum:
		d := s.data
		for len(d) >= 2 {
			b.add(uint(alnumValue(d[0])*45+alnumValue(d[1])), 11)
			d = d[2:]
		}
		if len(d) == 1 {
			b.add(uint(alnumValue(d[0])), 6)
		}
	case modeByte:
		for _, c := range s.data {
			b.add(uint(c), 8)
		}
	}
}

// segmentize splits data into segments with the fewest bits for
// versions in v's character count class, by dynamic programming over
// the three modes (costs in sixths of a bit, as numeric characters take
// 10/3 bits and alphanumeric ones 11/2).
func segmentize(data []byte, v int, eci bool) []segment {
	var out []segment
	if eci && !isASCII(data) {
		out = append(out, segment{mode: modeECI, eci: 26})
	}
	if len(data) == 0 {
		return out
	}
	if !utf8.Valid(data) {
		return append(out, segment{mode: modeByte, data: data})
	}
	modes := [3]int{modeByte, modeAlnum, modeNumeric}
	n := len(data)
	const inf = 1 << 29
	// cost[i][m]: least cost of data[:i] ending in mode m.
	cost := make([][3]int, n+1)
	from := make([][3]int8, n+1)
	head := func(m int) int { return (4 + countBits(modes[m], v)) * 6 }
	for m := range 3 {
		cost[0][m] = head(m)
	}
	for i := 0; i < n; i++ {
		c := data[i]
		var step [3]int
		step[0] = 8 * 6
		step[1] = inf
		if alnumValue(c) >= 0 {
			step[1] = 33
		}
		step[2] = inf
		if c >= '0' && c <= '9' {
			step[2] = 20
		}
		for m := range 3 {
			best, bf := inf, int8(0)
			if step[m] >= inf {
				cost[i+1][m] = inf
				continue
			}
			// A byte-mode segment must not split a UTF-8 sequence: only
			// switch modes at rune starts.
			for p := range 3 {
				cc := cost[i][p]
				if p != m {
					if i > 0 && !utf8.RuneStart(c) {
						continue
					}
					cc = roundUp6(cc) + head(m)
				}
				if cc < best {
					best, bf = cc, int8(p)
				}
			}
			cost[i+1][m] = best + step[m]
			from[i+1][m] = bf
		}
	}
	// Backtrack.
	m := 0
	for k := 1; k < 3; k++ {
		if roundUp6(cost[n][k]) < roundUp6(cost[n][m]) {
			m = k
		}
	}
	runModes := make([]int, n)
	for i := n; i > 0; i-- {
		runModes[i-1] = m
		m = int(from[i][m])
	}
	start := len(out)
	for i := 0; i < n; {
		j := i
		for j < n && runModes[j] == runModes[i] {
			j++
		}
		out = append(out, segment{mode: modes[runModes[i]], data: data[i:j]})
		i = j
	}
	_ = start
	return out
}

func roundUp6(c int) int { return (c + 5) / 6 * 6 }

func isASCII(b []byte) bool {
	for _, c := range b {
		if c >= 0x80 {
			return false
		}
	}
	return true
}

// interleave splits data codewords into blocks, adds each block's error
// correction and interleaves them as the symbol stores them.
func interleave(data []byte, v int, l Level) []byte {
	nb := int(numBlocks[l][v])
	ecc := int(eccPerBlock[l][v])
	raw := rawModules(v) / 8
	short := nb - raw%nb
	shortLen := raw / nb
	gen := rsGenerator(ecc)
	blocks := make([][]byte, nb)
	eccs := make([][]byte, nb)
	k := 0
	for i := range nb {
		n := shortLen - ecc
		if i >= short {
			n++
		}
		blocks[i] = data[k : k+n]
		k += n
		eccs[i] = rsEncode(blocks[i], gen)
	}
	out := make([]byte, 0, raw)
	for i := 0; i <= shortLen-ecc; i++ {
		for j := range nb {
			if i < len(blocks[j]) {
				out = append(out, blocks[j][i])
			}
		}
	}
	for i := range ecc {
		for j := range nb {
			out = append(out, eccs[j][i])
		}
	}
	return out
}
