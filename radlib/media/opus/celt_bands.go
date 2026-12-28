package opus

import (
	"math"
	"math/bits"
	"sync"
)

// maxBand is the most bins in a band: the last one of a 20 ms frame.
const maxBand = 176

// bandCoder decodes the shapes of the bands (RFC 6716, section 4.3.4). What
// the text leaves out is from bands.c and vq.c of appendix A.
type bandCoder struct {
	d         *rangeDecoder
	spread    int
	intensity int
	left      int    // bits left in the frame, in 1/8
	seed      uint32 // of the noise
	flat      bool   // ignore the 180 degree phase of intensity stereo

	norm   [2][800]float32 // the shapes so far, to copy to bands without bits
	masks  [2][bands]uint8 // the short blocks of each band that are not empty
	copied [maxBand]float32
	tmp    [maxBand]float32
	pulses [maxBand]int32
}

func (c *bandCoder) random() uint32 {
	c.seed = 1664525*c.seed + 1013904223
	return c.seed
}

// run decodes the bands from start to end into x and, for stereo, y. adjust
// is the change of the time-frequency resolution of each band, and total the
// bits of the frame in 1/8.
func (c *bandCoder) run(x, y []float32, start, end, lm int, short bool, a *allocator, adjust *[bands]int, total int) {
	blocks := 1
	if short {
		blocks = 1 << lm
	}
	dual := a.dual
	c.intensity = a.intensity
	balance := a.balance
	from := 0 // the band that lower ones are copied from up to
	deep := true
	for i := start; i < end; i++ {
		lo, hi := bandEdge[i]<<lm, bandEdge[i+1]<<lm
		n := hi - lo
		tell := c.d.tellFrac()
		if i != start {
			balance -= tell
		}
		c.left = total - tell - 1
		b := 0
		if i < a.coded {
			b = a.pulses[i] + balance/min(3, a.coded-i)
			b = max(0, min(16383, c.left+1, b))
		}
		first := bandEdge[start] << lm
		// The second band can always copy (RFC 8251, section 9).
		if (lo-n >= first || i == start+1) && (deep || from == 0) {
			from = i
		}
		if i == start+1 {
			n1 := bandEdge[start+1]<<lm - first
			if n > n1 {
				for ch := range c.norm {
					copy(c.norm[ch][first+n1:], c.norm[ch][first+2*n1-n:first+n1])
				}
			}
		}

		// The shape to use for a band without bits, and which of its short
		// blocks are not empty.
		at := -1
		fillX, fillY := uint(1<<blocks-1), uint(1<<blocks-1)
		if from != 0 && (c.spread != 3 || blocks > 1 || adjust[i] < 0) {
			at = max(first, bandEdge[from]<<lm-n)
			j := from - 1
			for bandEdge[j]<<lm > at {
				j--
			}
			fillX, fillY = 0, 0
			for ; ; j++ {
				fillX |= uint(c.masks[0][j])
				fillY |= uint(c.masks[1][j])
				if j+1 >= i || j+1 >= from && bandEdge[j+1]<<lm >= at+n {
					break
				}
			}
		}
		if dual && i == a.intensity {
			dual = false
			for j := first; j < lo; j++ {
				c.norm[0][j] = 0.5 * (c.norm[0][j] + c.norm[1][j])
			}
		}
		var low, low2 []float32
		if at >= 0 {
			low, low2 = c.norm[0][at:at+n], c.norm[1][at:at+n]
		}
		out, out2 := c.norm[0][lo:hi], c.norm[1][lo:hi]
		var mx, my uint
		switch {
		case y == nil:
			mx = c.mono(x[lo:hi], i, b, blocks, adjust[i], low, out, lm, 1, fillX)
			my = mx
		case dual:
			mx = c.mono(x[lo:hi], i, b/2, blocks, adjust[i], low, out, lm, 1, fillX)
			my = c.mono(y[lo:hi], i, b/2, blocks, adjust[i], low2, out2, lm, 1, fillY)
		default:
			mx = c.stereo(x[lo:hi], y[lo:hi], i, b, blocks, adjust[i], low, out, lm, fillX|fillY)
			my = mx
		}
		c.masks[0][i], c.masks[1][i] = uint8(mx), uint8(my)
		balance += a.pulses[i] + tell
		deep = b > n<<eighths
	}
}

// single decodes a band of one bin, which has just a sign.
func (c *bandCoder) single(x []float32) {
	x[0] = 1
	if c.left >= 1<<eighths {
		if c.d.bits(1) == 1 {
			x[0] = -1
		}
		c.left -= 1 << eighths
	}
}

// mono decodes the shape of a band of one channel with b bits. low is what
// to copy if there are none. The shape goes to out as well, for later bands.
// The result has a bit for each short block that is not empty, as fill has
// for low.
func (c *bandCoder) mono(x []float32, band, b, blocks, adjust int, low, out []float32, lm int, gain float32, fill uint) uint {
	n := len(x)
	if n == 1 {
		c.single(x)
		if out != nil {
			out[0] = x[0]
		}
		return 1
	}
	long := blocks == 1
	size := n / blocks
	join := max(adjust, 0)
	if low != nil && (join > 0 || size&1 == 0 && adjust < 0 || blocks > 1) {
		low = c.copied[:copy(c.copied[:], low)]
	}
	// Join short blocks for more resolution in frequency.
	for k := range join {
		if low != nil {
			haar(low, 1<<k)
		}
		fill = halveBits(fill)
	}
	blocks >>= join
	size <<= join
	// Or split long ones for more in time.
	divided := 0
	for ; size&1 == 0 && adjust < 0; adjust++ {
		if low != nil {
			haar(low, blocks)
		}
		fill |= fill << blocks
		blocks <<= 1
		size >>= 1
		divided++
	}
	if blocks > 1 && low != nil {
		c.byBlock(low, size>>join, blocks<<join, long)
	}

	mask := c.part(x, band, b, blocks, low, lm, gain, fill)

	if blocks > 1 {
		c.byBin(x, size>>join, blocks<<join, long)
	}
	for range divided {
		blocks >>= 1
		mask |= mask >> blocks
		haar(x, blocks)
	}
	for k := range join {
		mask = doubleBits(mask)
		haar(x, 1<<k)
	}
	blocks <<= join
	if out != nil {
		g := float32(math.Sqrt(float64(n)))
		for i, v := range x {
			out[i] = g * v
		}
	}
	return mask & (1<<blocks - 1)
}

// halveBits joins each two of 8 bits, doubleBits undoes that.
func halveBits(v uint) uint {
	v = (v | v>>1) & 0x55
	v = (v | v>>1) & 0x33
	return (v | v>>2) & 0x0f
}

func doubleBits(v uint) uint {
	v &= 0x0f
	v = (v | v<<2) & 0x33
	v = (v | v<<1) & 0x55
	return v | v<<1
}

// haar is one level of the Hadamard transform between neighbors in each of
// stride interleaved vectors.
func haar(x []float32, stride int) {
	const h = math.Sqrt2 / 2
	for i := 0; i+2*stride <= len(x); i += 2 * stride {
		a, b := x[i:i+stride], x[i+stride:i+2*stride]
		for j, v := range a {
			v, w := h*v, h*b[j]
			a[j], b[j] = v+w, v-w
		}
	}
}

// sequency is the order of the vectors of a Hadamard transform of 2, 4, 8
// and 16 by how often they change sign, the constant one last.
var sequency = [...][]uint8{
	{1, 0},
	{3, 0, 2, 1},
	{7, 0, 4, 3, 6, 1, 5, 2},
	{15, 0, 8, 7, 12, 3, 11, 4, 14, 1, 9, 6, 13, 2, 10, 5},
}

// byBlock puts the size bins of each block next to each other, and byBin
// undoes that. sorted puts the blocks in the order of sequency.
func (c *bandCoder) byBlock(x []float32, size, blocks int, sorted bool) {
	tmp := c.tmp[:len(x)]
	for i := range blocks {
		k := i
		if sorted {
			k = int(sequency[bits.Len(uint(blocks))-2][i])
		}
		for j := range size {
			tmp[k*size+j] = x[j*blocks+i]
		}
	}
	copy(x, tmp)
}

func (c *bandCoder) byBin(x []float32, size, blocks int, sorted bool) {
	tmp := c.tmp[:len(x)]
	for i := range blocks {
		k := i
		if sorted {
			k = int(sequency[bits.Len(uint(blocks))-2][i])
		}
		for j := range size {
			tmp[j*blocks+i] = x[k*size+j]
		}
	}
	copy(x, tmp)
}

// split is how the energy of a band is divided between its halves, or
// between the middle and the side of a stereo band.
type split struct {
	mid, side float32
	delta     int // how many bits more the middle gets than the side
	angle     int // 0 for only the middle to 16384 for only the side
	used      int // bits read, in 1/8
	invert    bool
}

// readSplit reads a split of a band into parts of n bins. before is the
// number of blocks before the split.
func (c *bandCoder) readSplit(band, n, b, before, lm int, stereo bool) (s split) {
	most := bandLog[band] + lm<<eighths
	offset := most>>1 - 4
	if stereo && n == 2 {
		offset = most>>1 - 16
	}
	steps := 1
	if !stereo || band < c.intensity {
		steps = angleSteps(n, b, offset, most, stereo)
	}
	d := c.d
	tell := d.tellFrac()
	switch {
	case steps == 1:
		if stereo && b > 2<<eighths && c.left > 2<<eighths {
			s.invert = d.bit(2) && !c.flat
		}
	case stereo && n > 2:
		// The angles up to the middle one are three times as likely.
		half := steps / 2
		total := uint32(3*(half+1) + half)
		v := int(d.find(total))
		if v < 3*(half+1) {
			v /= 3
			d.update(uint32(3*v), uint32(3*v+3), total)
			s.angle = v
		} else {
			d.update(uint32(v), uint32(v+1), total)
			s.angle = v - 2*(half+1)
		}
	case stereo || before > 1:
		s.angle = int(d.uint(uint32(steps + 1)))
	default:
		// The probability rises to the middle angle and falls again.
		half := steps / 2
		total := (half + 1) * (half + 1)
		v := int(d.find(uint32(total)))
		lo, width := 0, 0
		if v < half*(half+1)/2 {
			s.angle = (sqrt(8*v+1) - 1) / 2
			width = s.angle + 1
			lo = s.angle * (s.angle + 1) / 2
		} else {
			s.angle = (2*(steps+1) - sqrt(8*(total-v-1)+1)) / 2
			width = steps + 1 - s.angle
			lo = total - (steps+1-s.angle)*(steps+2-s.angle)/2
		}
		d.update(uint32(lo), uint32(lo+width), uint32(total))
	}
	s.angle = s.angle * 16384 / steps
	s.used = d.tellFrac() - tell
	switch s.angle {
	case 0:
		s.mid, s.side, s.delta = 32767./32768, 0, -16384
	case 16384:
		s.mid, s.side, s.delta = 0, 32767./32768, 16384
	default:
		mid, side := cosine(s.angle), cosine(16384-s.angle)
		s.mid, s.side = float32(mid)/32768, float32(side)/32768
		s.delta = mulQ15((n-1)<<7, log2tan(side, mid))
	}
	return s
}

func sqrt(v int) int { return int(math.Sqrt(float64(v))) }

// angleSteps returns the number of steps to 90 degrees of a split.
func angleSteps(n, b, offset, most int, stereo bool) int {
	parts := 2*n - 1
	if stereo && n == 2 {
		parts--
	}
	q := min(b-most-4<<eighths, (b+parts*offset)/parts, 8<<eighths)
	if q < 1<<eighths>>1 {
		return 1
	}
	pow := [8]int{16384, 17866, 19483, 21247, 23170, 25267, 27554, 30048} // 2^(14+i/8)
	return (pow[q&7]>>(14-q>>eighths) + 1) >> 1 << 1
}

func mulQ15(a, b int) int { return (16384 + a*b) >> 15 }

// cosine is the cosine of an angle from 0 to 16384 for 90 degrees, in Q15,
// with the rounding that every decoder must have.
func cosine(x int) int {
	x = (4096 + x*x) >> 13
	return 1 + 32767 - x + mulQ15(x, -7651+mulQ15(x, 8277+mulQ15(-626, x)))
}

// log2tan is the log2 of side/mid in Q11.
func log2tan(side, mid int) int {
	lm, ls := bits.Len(uint(mid)), bits.Len(uint(side))
	mid <<= 15 - lm
	side <<= 15 - ls
	return (ls-lm)<<11 + mulQ15(side, mulQ15(side, -2597)+7932) - mulQ15(mid, mulQ15(mid, -2597)+7932)
}

// share divides b bits after a split.
func (s *split) share(b int) (mid, side int) {
	mid = max(0, min(b, (b-s.delta)/2))
	return mid, b - mid
}

// part decodes a band or, after a split, a part of it.
func (c *bandCoder) part(x []float32, band, b, blocks int, low []float32, lm int, gain float32, fill uint) uint {
	n := len(x)
	cost := pulseBits[pulseIndex[(lm+1)*bands+band]:]
	if lm < 0 || b <= int(cost[cost[0]])+12 || n <= 2 {
		return c.vector(x, cost, b, blocks, low, gain, fill)
	}

	// Too many bits for one code of 32 bits: split the band.
	before := blocks
	n >>= 1
	lm--
	if blocks == 1 {
		fill = fill&1 | fill<<1
	}
	blocks = (blocks + 1) >> 1
	s := c.readSplit(band, n, b, before, lm, false)
	b -= s.used
	switch s.angle {
	case 0:
		fill &= 1<<blocks - 1
	case 16384:
		fill &= (1<<blocks - 1) << blocks
	default:
		// Quiet blocks get more bits than their energy asks for.
		if before > 1 {
			if s.angle > 8192 {
				s.delta -= s.delta >> (4 - lm)
			} else {
				s.delta = min(0, s.delta+n<<eighths>>(5-lm))
			}
		}
	}
	bx, by := s.share(b)
	c.left -= s.used
	var lowX, lowY []float32
	if low != nil {
		lowX, lowY = low[:n], low[n:]
	}
	var mx, my uint
	left := c.left
	if bx >= by {
		mx = c.part(x[:n], band, bx, blocks, lowX, lm, gain*s.mid, fill)
		if spare := bx - (left - c.left); spare > 3<<eighths && s.angle != 0 {
			by += spare - 3<<eighths
		}
		my = c.part(x[n:], band, by, blocks, lowY, lm, gain*s.side, fill>>blocks)
	} else {
		my = c.part(x[n:], band, by, blocks, lowY, lm, gain*s.side, fill>>blocks)
		if spare := by - (left - c.left); spare > 3<<eighths && s.angle != 16384 {
			bx += spare - 3<<eighths
		}
		mx = c.part(x[:n], band, bx, blocks, lowX, lm, gain*s.mid, fill)
	}
	return mx | my<<(before>>1)
}

// stereo decodes a band that both channels share.
func (c *bandCoder) stereo(x, y []float32, band, b, blocks, adjust int, low, out []float32, lm int, fill uint) uint {
	n := len(x)
	if n == 1 {
		c.single(x)
		c.single(y)
		out[0] = x[0]
		return 1
	}
	s := c.readSplit(band, n, b, blocks, lm, true)
	b -= s.used
	var mask uint
	if n == 2 {
		// The side is at a right angle to the middle: one bit is enough.
		sideBits := 0
		if s.angle != 0 && s.angle != 16384 {
			sideBits = 1 << eighths
		}
		c.left -= s.used + sideBits
		u, v := x, y
		if s.angle > 8192 {
			u, v = y, x
		}
		sign := float32(1)
		if sideBits > 0 && c.d.bits(1) == 1 {
			sign = -1
		}
		mask = c.mono(u, band, b-sideBits, blocks, adjust, low, out, lm, 1, fill)
		v[0], v[1] = -sign*u[1], sign*u[0]
		for i := range x {
			m, d := s.mid*x[i], s.side*y[i]
			x[i], y[i] = m-d, m+d
		}
	} else {
		switch s.angle {
		case 0:
			fill &= 1<<blocks - 1
		case 16384:
			fill &= (1<<blocks - 1) << blocks
		}
		bx, by := s.share(b)
		c.left -= s.used
		left := c.left
		if bx >= by {
			mask = c.mono(x, band, bx, blocks, adjust, low, out, lm, 1, fill)
			if spare := bx - (left - c.left); spare > 3<<eighths && s.angle != 0 {
				by += spare - 3<<eighths
			}
			mask |= c.mono(y, band, by, blocks, adjust, nil, nil, lm, s.side, fill>>blocks)
		} else {
			mask = c.mono(y, band, by, blocks, adjust, nil, nil, lm, s.side, fill>>blocks)
			if spare := by - (left - c.left); spare > 3<<eighths && s.angle != 16384 {
				bx += spare - 3<<eighths
			}
			mask |= c.mono(x, band, bx, blocks, adjust, low, out, lm, 1, fill)
		}
		unmix(x, y, s.mid)
	}
	if s.invert {
		for i, v := range y {
			y[i] = -v
		}
	}
	return mask
}

// unmix turns middle and side, which has its gain already, into left and
// right of length 1.
func unmix(x, y []float32, mid float32) {
	var xy, yy float32
	for i, v := range x {
		xy += v * y[i]
		yy += y[i] * y[i]
	}
	xy *= mid
	l, r := mid*mid+yy-2*xy, mid*mid+yy+2*xy
	if l < 6e-4 || r < 6e-4 {
		copy(y, x)
		return
	}
	gl, gr := inverseRoot(l), inverseRoot(r)
	for i, v := range x {
		m, s := mid*v, y[i]
		x[i], y[i] = gl*(m-s), gr*(m+s)
	}
}

func inverseRoot(v float32) float32 { return float32(1 / math.Sqrt(float64(v))) }

// normalize scales x to the length gain.
func normalize(x []float32, gain float32) {
	e := float32(1e-15)
	for _, v := range x {
		e += v * v
	}
	g := gain * inverseRoot(e)
	for i := range x {
		x[i] *= g
	}
}

// vector decodes a shape with one code. cost is the bits for each number of
// pulses.
func (c *bandCoder) vector(x []float32, cost []uint8, b, blocks int, low []float32, gain float32, fill uint) uint {
	// Find the number that costs nearest to b.
	lo, hi := 0, int(cost[0])
	b--
	for range 6 {
		mid := (lo + hi + 1) >> 1
		if int(cost[mid]) >= b {
			hi = mid
		} else {
			lo = mid
		}
	}
	price := func(q int) int {
		if q == 0 {
			return 0
		}
		return int(cost[q]) + 1
	}
	q := hi
	if b-(price(lo)-1) <= int(cost[hi])-b {
		q = lo
	}
	c.left -= price(q)
	for c.left < 0 && q > 0 {
		c.left += price(q)
		q--
		c.left -= price(q)
	}
	if q > 0 {
		k := q
		if q >= 8 {
			k = (8 + q&7) << (q>>3 - 1)
		}
		return c.pyramid(x, k, blocks, gain)
	}

	// No pulses: copy a lower band, or use noise.
	all := uint(1<<blocks - 1)
	fill &= all
	if fill == 0 {
		clear(x)
		return 0
	}
	if low == nil {
		for i := range x {
			x[i] = float32(int32(c.random()) >> 20)
		}
		fill = all
	} else {
		for i := range x {
			v := float32(1. / 256)
			if c.random()&0x8000 == 0 {
				v = -v
			}
			x[i] = low[i] + v
		}
	}
	normalize(x, gain)
	return fill
}

const maxPulses = 128

// counts[n][k] is the number of ways to put k signed pulses in n places,
// up to what fits in 32 bits (section 4.3.4.2).
var counts = sync.OnceValue(func() *[maxBand + 1][maxPulses + 1]uint32 {
	t := new([maxBand + 1][maxPulses + 1]uint32)
	t[0][0] = 1
	for n := 1; n <= maxBand; n++ {
		t[n][0] = 1
		for k := 1; k <= maxPulses; k++ {
			t[n][k] = uint32(min(uint64(t[n-1][k])+uint64(t[n][k-1])+uint64(t[n-1][k-1]), math.MaxUint32))
		}
	}
	return t
})

// pyramid reads a vector of k pulses and scales it to the length gain.
func (c *bandCoder) pyramid(x []float32, k, blocks int, gain float32) uint {
	n := len(x)
	t := counts()
	i := uint64(c.d.uint(t[n][k]))
	total := k
	v := c.pulses[:n]
	energy := 0 // a whole number below 2^24, which a float32 takes exactly
	for j := range v {
		if k == 0 {
			clear(v[j:])
			break
		}
		row := &t[n-j-1]
		p := (uint64(row[k]) + uint64(t[n-j][k])) / 2
		// The sign, all ones for minus, without a branch: it is a coin
		// flip. i and p are below 2^63, so the top bit of p-1-i says
		// whether i is p or more.
		minus := int64(p-1-i) >> 63
		i -= p & uint64(minus)
		was := k
		p -= uint64(row[k])
		for p > i {
			k--
			p -= uint64(row[k])
		}
		i -= p
		m := was - k
		energy += m * m
		v[j] = int32((m ^ int(minus)) - int(minus))
	}
	g := gain * inverseRoot(float32(energy))
	for j, p := range v {
		x[j] = g * float32(p)
	}
	c.rotate(x, total, blocks)
	if blocks == 1 {
		return 1
	}
	mask := uint(0)
	size := n / blocks
	for j := range blocks {
		for _, p := range v[j*size : (j+1)*size] {
			if p != 0 {
				mask |= 1 << j
				break
			}
		}
	}
	return mask
}

// rotate spreads the pulses of a vector with few of them, so that it does
// not sound like single tones (section 4.3.4.3).
func (c *bandCoder) rotate(x []float32, k, blocks int) {
	n := len(x)
	if 2*k >= n || c.spread == 0 {
		return
	}
	g := float64(n) / float64(n+[4]int{0, 15, 10, 5}[c.spread]*k)
	sin64, cos64 := math.Sincos(math.Pi / 4 * g * g)
	sin, cos := float32(sin64), float32(cos64)
	stride := 0
	if n >= 8*blocks { // the root of n/blocks, rounded
		for stride = 1; (stride*stride+stride)*blocks+blocks>>2 < n; {
			stride++
		}
	}
	size := n / blocks
	for i := range blocks {
		part := x[i*size : (i+1)*size]
		if stride > 0 {
			rotate(part, stride, sin, cos)
		}
		rotate(part, 1, cos, sin)
	}
}

func rotate(x []float32, stride int, cos, sin float32) {
	if stride == 1 && len(x) >= 3 {
		// Each step goes on from the value that the last one made, which
		// stays in a register instead of going to memory and back.
		a := x[0]
		for i, b := range x[1:] {
			x[i], a = cos*a-sin*b, cos*b+sin*a
		}
		x[len(x)-1] = a
		b := x[len(x)-2]
		for i := len(x) - 3; i >= 0; i-- {
			a := x[i]
			x[i+1], b = cos*b+sin*a, cos*a-sin*b
		}
		x[0] = b
		return
	}
	for i := range len(x) - stride {
		a, b := x[i], x[i+stride]
		x[i], x[i+stride] = cos*a-sin*b, cos*b+sin*a
	}
	for i := len(x) - 2*stride - 1; i >= 0; i-- {
		a, b := x[i], x[i+stride]
		x[i], x[i+stride] = cos*a-sin*b, cos*b+sin*a
	}
}
