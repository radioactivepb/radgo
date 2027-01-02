package jxl

import "math"

// Block sizes and kinds.
const (
	blockDCT = iota
	blockIdentity
	blockDCT2
	blockDCT4
	block4x8 = 12
	block8x4 = 13
	blockAFV = 14 // and three more, for the other corners

	blockKinds = 27
)

// blockKind is a way to transform a part of the picture.
type blockKind struct {
	rows, cols int   // in blocks of 8 x 8
	log        uint8 // of their product
	order      uint8 // of the coefficients
	table      uint8 // of quantizers
}

var kinds = [blockKinds]blockKind{
	{1, 1, 0, 0, 0}, {1, 1, 0, 1, 1}, {1, 1, 0, 1, 2}, {1, 1, 0, 1, 3},
	{2, 2, 2, 2, 4}, {4, 4, 4, 3, 5}, {2, 1, 1, 4, 6}, {1, 2, 1, 4, 6},
	{4, 1, 2, 5, 7}, {1, 4, 2, 5, 7}, {4, 2, 3, 6, 8}, {2, 4, 3, 6, 8},
	{1, 1, 0, 1, 9}, {1, 1, 0, 1, 9},
	{1, 1, 0, 1, 10}, {1, 1, 0, 1, 10}, {1, 1, 0, 1, 10}, {1, 1, 0, 1, 10},
	{8, 8, 6, 7, 11}, {8, 4, 5, 8, 12}, {4, 8, 5, 8, 12},
	{16, 16, 8, 9, 13}, {16, 8, 7, 10, 14}, {8, 16, 7, 10, 14},
	{32, 32, 10, 11, 15}, {32, 16, 9, 12, 16}, {16, 32, 9, 12, 16},
}

const maxBlock = 256

// halves are the factors of the inverse transforms of 4, 8, ... 256 numbers.
var halves = func() (t [9][]float32) {
	for log := 2; log < len(t); log++ {
		n := 1 << log
		t[log] = make([]float32, n/2)
		for i := range t[log] {
			t[log][i] = float32(0.5 / math.Cos((float64(i)+0.5)*math.Pi/float64(n)))
		}
	}
	return t
}()

// idct takes back a cosine transform, in place. t is as long as x.
func idct(x, t []float32) {
	switch len(x) {
	case 1:
	case 2:
		x[0], x[1] = x[0]+x[1], x[0]-x[1]
	case 4:
		idct4((*[4]float32)(x))
	case 8:
		idct8((*[8]float32)(x))
	case 16:
		idct16((*[16]float32)(x))
	default:
		n := len(x) / 2
		even, odd := t[:n], t[n:][:n]
		for i := range even {
			even[i], odd[i] = x[2*i], x[2*i+1]
		}
		for i := n - 1; i > 0; i-- {
			odd[i] += odd[i-1]
		}
		odd[0] *= math.Sqrt2
		idct(even, x[:n])
		idct(odd, x[:n])
		mul := halves[log2Floor(2*n)][:n]
		for i, m := range mul {
			a, b := even[i], m*odd[i]
			x[i], x[2*n-1-i] = a+b, a-b
		}
	}
}

const (
	half4a = 0.541196100146197
	half4b = 1.3065629648763764
	half8a = 0.5097955791041592
	half8b = 0.6013448869350453
	half8c = 0.8999762231364156
	half8d = 2.5629154477415055
)

func idct4(x *[4]float32) {
	a, b := x[0]+x[2], x[0]-x[2]
	p, q := x[1]*math.Sqrt2, x[3]+x[1]
	c, d := (p+q)*half4a, (p-q)*half4b
	x[0], x[1], x[2], x[3] = a+c, b+d, b-d, a-c
}

func idct8(x *[8]float32) {
	a, b := x[0]+x[4], x[0]-x[4]
	p, q := x[2]*math.Sqrt2, x[6]+x[2]
	c, d := (p+q)*half4a, (p-q)*half4b
	e0, e1, e2, e3 := a+c, b+d, b-d, a-c

	o0, o1, o2, o3 := x[1]*math.Sqrt2, x[3]+x[1], x[5]+x[3], x[7]+x[5]
	a, b = o0+o2, o0-o2
	p, q = o1*math.Sqrt2, o3+o1
	c, d = (p+q)*half4a, (p-q)*half4b
	o0, o1, o2, o3 = (a+c)*half8a, (b+d)*half8b, (b-d)*half8c, (a-c)*half8d

	x[0], x[1], x[2], x[3] = e0+o0, e1+o1, e2+o2, e3+o3
	x[4], x[5], x[6], x[7] = e3-o3, e2-o2, e1-o1, e0-o0
}

func idct16(x *[16]float32) {
	even := [8]float32{x[0], x[2], x[4], x[6], x[8], x[10], x[12], x[14]}
	odd := [8]float32{
		x[1] * math.Sqrt2, x[3] + x[1], x[5] + x[3], x[7] + x[5],
		x[9] + x[7], x[11] + x[9], x[13] + x[11], x[15] + x[13],
	}
	idct8(&even)
	idct8(&odd)
	mul := (*[8]float32)(halves[4])
	for i, m := range mul {
		a, b := even[i], m*odd[i]
		x[i], x[15-i] = a+b, a-b
	}
}

// workspace is what the transforms of a goroutine need.
type workspace struct {
	a    [maxBlock * maxBlock]float32
	x, t [maxBlock]float32
}

func empty(x []float32) bool {
	for _, v := range x {
		if v != 0 {
			return false
		}
	}
	return true
}

// inverse turns coefficients into rows x cols pixels. They are stored with the
// longer side as the columns; of a square, a row has the vertical frequencies.
func (w *workspace) inverse(coef []float32, rows, cols int, out []float32, stride int) {
	if rows == 8 && cols == 8 {
		w.inverse8(coef, out, stride)
		return
	}
	long, short := max(rows, cols), min(rows, cols)
	a := w.a[:long*short]
	for i := range short {
		row := a[i*long:][:long]
		if copy(row, coef[i*long:]); empty(row) {
			continue // as most rows of large blocks are
		}
		idct(row, w.t[:long])
	}
	if rows < cols {
		x := w.x[:rows]
		for i := range cols {
			for k := range x {
				x[k] = a[k*long+i]
			}
			idct(x, w.t[:rows])
			for k, v := range x {
				out[k*stride+i] = v
			}
		}
		return
	}
	for y := range rows {
		row := out[y*stride:][:cols]
		for k := range row {
			row[k] = a[k*long+y]
		}
		idct(row, w.t[:cols])
	}
}

func (w *workspace) inverse8(coef []float32, out []float32, stride int) {
	c := (*[64]float32)(coef)
	a := (*[64]float32)(w.a[:])
	for i := 0; i < 64; i += 8 {
		x := *(*[8]float32)(c[i:])
		idct8(&x)
		k := i >> 3
		a[k], a[8+k], a[16+k], a[24+k] = x[0], x[1], x[2], x[3]
		a[32+k], a[40+k], a[48+k], a[56+k] = x[4], x[5], x[6], x[7]
	}
	for i := 0; i < 64; i += 8 {
		x := (*[8]float32)(out)
		*x = *(*[8]float32)(a[i:])
		idct8(x)
		if i < 56 {
			out = out[stride:]
		}
	}
}

// pixels turns the coefficients of a block into its pixels.
func (w *workspace) pixels(kind int, coef []float32, out []float32, stride int) {
	switch kind {
	case blockIdentity:
		identity((*[64]float32)(coef), out, stride)
	case blockDCT2:
		pairs((*[64]float32)(coef), out, stride)
	case blockDCT4:
		c := (*[64]float32)(coef)
		for i, dc := range quarters(c) {
			y, x := i>>1, i&1
			var b [16]float32
			for k := range b {
				b[k] = c[(y+k>>2*2)*8+x+k&3*2]
			}
			b[0] = dc
			w.inverse(b[:], 4, 4, out[4*(y*stride+x):], stride)
		}
	case block4x8, block8x4:
		c := (*[64]float32)(coef)
		for i, dc := range [2]float32{c[0] + c[8], c[0] - c[8]} {
			var b [32]float32
			for y := range 4 {
				copy(b[8*y:8*y+8], c[(i+2*y)*8:])
			}
			b[0] = dc
			if kind == block4x8 {
				w.inverse(b[:], 4, 8, out[4*i*stride:], stride)
			} else {
				w.inverse(b[:], 8, 4, out[4*i:], stride)
			}
		}
	case blockAFV, blockAFV + 1, blockAFV + 2, blockAFV + 3:
		w.corner((kind-blockAFV)&1, (kind-blockAFV)>>1, (*[64]float32)(coef), out, stride)
	default:
		w.inverse(coef, 8*kinds[kind].rows, 8*kinds[kind].cols, out, stride)
	}
}

// quarters are the averages of the four parts of a block.
func quarters(c *[64]float32) [4]float32 {
	return [4]float32{
		c[0] + c[1] + c[8] + c[9], c[0] + c[1] - c[8] - c[9],
		c[0] - c[1] + c[8] - c[9], c[0] - c[1] - c[8] + c[9],
	}
}

// identity makes pixels of numbers that are mostly pixels.
func identity(c *[64]float32, out []float32, stride int) {
	for i, dc := range quarters(c) {
		y, x := i>>1, i&1
		sum := float32(0)
		for k := 1; k < 16; k++ {
			sum += c[(y+k>>2*2)*8+x+k&3*2]
		}
		base := dc - sum*(1./16)
		to := out[4*(y*stride+x):]
		for k := 1; k < 16; k++ {
			to[k>>2*stride+k&3] = base + c[(y+k>>2*2)*8+x+k&3*2]
		}
		to[0] = base + c[(y+2)*8+x+2]
		to[stride+1] = base
	}
}

// pairs takes back sums and differences of 2 x 2 numbers, three times.
func pairs(c *[64]float32, out []float32, stride int) {
	a := *c
	for n := 1; n < 8; n *= 2 {
		b := a
		for y := range n {
			for x := range n {
				c00, c01, c10, c11 := b[y*8+x], b[y*8+n+x], b[(y+n)*8+x], b[(y+n)*8+n+x]
				to := a[16*y+2*x:]
				to[0] = c00 + c01 + c10 + c11
				to[1] = c00 + c01 - c10 - c11
				to[8] = c00 - c01 + c10 - c11
				to[9] = c00 - c01 - c10 + c11
			}
		}
	}
	for y := range 8 {
		copy(out[y*stride:][:8], a[8*y:])
	}
}

// corner makes the pixels of a block with a 4 x 4 part, in the corner at right,
// below, that has a diagonal edge.
func (w *workspace) corner(right, below int, c *[64]float32, out []float32, stride int) {
	var b [32]float32
	for k := range 16 {
		b[k] = c[k>>2*16+k&3*2]
	}
	b[0] = (c[0] + c[8] + c[1]) * 4
	to := out[4*(below*stride+right):]
	for y := range 4 {
		for x := range 4 {
			i := (y^3*below)*4 + x ^ 3*right
			v := float32(0)
			for k := range afvBasis {
				v += b[k] * afvBasis[k][i]
			}
			to[y*stride+x] = v
		}
	}
	for k := range 16 {
		b[k] = c[k>>2*16+k&3*2+1]
	}
	b[0] = c[0] + c[8] - c[1]
	w.inverse(b[:16], 4, 4, out[4*(below*stride+1-right):], stride)
	for y := range 4 {
		copy(b[8*y:8*y+8], c[(1+2*y)*8:])
	}
	b[0] = c[0] - c[8]
	w.inverse(b[:], 4, 8, out[4*(1-below)*stride:], stride)
}

var afvBasis = [16][16]float32{
	{0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25},
	{0.876902929799142, 0.2206518106944235, -0.10140050393753763, -0.1014005039375375, 0.2206518106944236, -0.10140050393753777, -0.10140050393753772, -0.10140050393753763, -0.10140050393753758, -0.10140050393753769, -0.1014005039375375, -0.10140050393753768, -0.10140050393753768, -0.10140050393753759, -0.10140050393753763, -0.10140050393753741},
	{0, 0, 0.40670075830260755, 0.44444816619734445, 0, 0, 0.19574399372042936, 0.2929100136981264, -0.40670075830260716, -0.19574399372042872, 0, 0.11379074460448091, -0.44444816619734384, -0.29291001369812636, -0.1137907446044814, 0},
	{0, 0, -0.21255748058288748, 0.3085497062849767, 0, 0.4706702258572536, -0.1621205195722993, 0, -0.21255748058287047, -0.16212051957228327, -0.47067022585725277, -0.1464291867126764, 0.3085497062849487, 0, -0.14642918671266536, 0.4251149611657548},
	{0, -0.7071067811865474, 0, 0, 0.7071067811865476, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0},
	{-0.4105377591765233, 0.6235485373547691, -0.06435071657946274, -0.06435071657946266, 0.6235485373547694, -0.06435071657946284, -0.0643507165794628, -0.06435071657946274, -0.06435071657946272, -0.06435071657946279, -0.06435071657946266, -0.06435071657946277, -0.06435071657946277, -0.06435071657946273, -0.06435071657946274, -0.0643507165794626},
	{0, 0, -0.4517556589999482, 0.15854503551840063, 0, -0.04038515160822202, 0.0074182263792423875, 0.39351034269210167, -0.45175565899994635, 0.007418226379244351, 0.1107416575309343, 0.08298163094882051, 0.15854503551839705, 0.3935103426921022, 0.0829816309488214, -0.45175565899994796},
	{0, 0, -0.304684750724869, 0.5112616136591823, 0, 0, -0.290480129728998, -0.06578701549142804, 0.304684750724884, 0.2904801297290076, 0, -0.23889773523344604, -0.5112616136592012, 0.06578701549142545, 0.23889773523345467, 0},
	{0, 0, 0.3017929516615495, 0.25792362796341184, 0, 0.16272340142866204, 0.09520022653475037, 0, 0.3017929516615503, 0.09520022653475055, -0.16272340142866173, -0.35312385449816297, 0.25792362796341295, 0, -0.3531238544981624, -0.6035859033230976},
	{0, 0, 0.40824829046386274, 0, 0, 0, 0, -0.4082482904638628, -0.4082482904638635, 0, 0, -0.40824829046386296, 0, 0.4082482904638634, 0.408248290463863, 0},
	{0, 0, 0.1747866975480809, 0.0812611176717539, 0, 0, -0.3675398009862027, -0.307882213957909, -0.17478669754808135, 0.3675398009862011, 0, 0.4826689115059883, -0.08126111767175039, 0.30788221395790305, -0.48266891150598584, 0},
	{0, 0, -0.21105601049335784, 0.18567180916109802, 0, 0, 0.49215859013738733, -0.38525013709251915, 0.21105601049335806, -0.49215859013738905, 0, 0.17419412659916217, -0.18567180916109904, 0.3852501370925211, -0.1741941265991621, 0},
	{0, 0, -0.14266084808807264, -0.3416446842253372, 0, 0.7367497537172237, 0.24627107722075148, -0.08574019035519306, -0.14266084808807344, 0.24627107722075137, 0.14883399227113567, -0.04768680350229251, -0.3416446842253373, -0.08574019035519267, -0.047686803502292804, -0.14266084808807242},
	{0, 0, -0.13813540350758585, 0.3302282550303788, 0, 0.08755115000587084, -0.07946706605909573, -0.4613374887461511, -0.13813540350758294, -0.07946706605910261, 0.49724647109535086, 0.12538059448563663, 0.3302282550303805, -0.4613374887461554, 0.12538059448564315, -0.13813540350758452},
	{0, 0, -0.17437602599651067, 0.0702790691196284, 0, -0.2921026642334881, 0.3623817333531167, 0, -0.1743760259965108, 0.36238173335311646, 0.29210266423348785, -0.4326608024727445, 0.07027906911962818, 0, -0.4326608024727457, 0.34875205199302267},
	{0, 0, 0.11354987314994337, -0.07417504595810355, 0, 0.19402893032594343, -0.435190496523228, 0.21918684838857466, 0.11354987314994257, -0.4351904965232251, 0.5550443808910661, -0.25468277124066463, -0.07417504595810233, 0.2191868483885728, -0.25468277124066413, 0.1135498731499429},
}

// forward are the matrices that make the lowest frequencies of a block of 8, 16,
// ... 256 pixels from the averages of its 8 x 8 parts.
var forward = func() (t [6][]float32) {
	for log := range t {
		n := 1 << log
		t[log] = make([]float32, n*n)
		for k := range n {
			u := float64(k) * math.Pi / float64(4*n)
			scale := 1 / (float64(n) * math.Cos(u) * math.Cos(u/2) * math.Cos(u/4))
			if k > 0 {
				scale *= math.Sqrt2
			}
			for i := range n {
				t[log][k*n+i] = float32(scale * math.Cos(float64(k)*(float64(i)+0.5)*math.Pi/float64(n)))
			}
		}
	}
	return t
}()

// lowest fills in the lowest frequencies of a block from the averages.
func (w *workspace) lowest(kind int, dc []float32, stride int, coef []float32) {
	k := &kinds[kind]
	rows, cols := k.rows, k.cols
	if rows*cols == 1 {
		coef[0] = dc[0]
		return
	}
	long := max(rows, cols)
	h, v := forward[log2Floor(cols)], forward[log2Floor(rows)]
	for y := range rows {
		for f := range cols {
			sum := float32(0)
			for x, d := range dc[y*stride:][:cols] {
				sum += d * h[f*cols+x]
			}
			w.a[y*cols+f] = sum
		}
	}
	for g := range rows {
		for f := range cols {
			sum := float32(0)
			for y := range rows {
				sum += w.a[y*cols+f] * v[g*rows+y]
			}
			if rows < cols {
				coef[g*8*long+f] = sum
			} else {
				coef[f*8*long+g] = sum
			}
		}
	}
}

// naturalOrder is where the coefficients of a kind of block go when a file
// does not say otherwise.
func naturalOrder(kind int) []uint32 {
	long, short := max(kinds[kind].rows, kinds[kind].cols), min(kinds[kind].rows, kinds[kind].cols)
	out := make([]uint32, 64*long*short)
	skip := long/short - 1
	log := log2Floor(long / short)
	width := 8 * long
	next := uint32(long * short)
	put := func(x, y int) {
		if y&skip != 0 {
			return
		}
		y >>= log
		at := uint32(y*width + x)
		if x < long && y < short {
			out[y*long+x] = at
			return
		}
		out[next] = at
		next++
	}
	for i := range 2*width - 1 {
		first, last := max(0, i-width+1), min(i, width-1)
		for j := first; j <= last; j++ {
			if i&1 != 0 {
				put(i-j, j)
			} else {
				put(j, i-j)
			}
		}
	}
	return out
}
