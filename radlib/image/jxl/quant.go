package jxl

import (
	"math"
	"sync"
)

const quantTables = 17

// The ways a table of quantizers is written.
const (
	quantLibrary = iota
	quantIdentity
	quantDCT2
	quantDCT4
	quantDCT4x8
	quantAFV
	quantDCT
	quantRaw
)

// quantTable describes the steps of the coefficients of some block sizes.
type quantTable struct {
	mode   uint32
	params [3][9]float32
	bands  [3][]float32 // by distance from the lowest frequency
	bands4 [3][]float32 // for the 4 x 4 part of an AFV block
	raw    []int32
	unit   float32 // of raw
}

// quantSizes are the rows and columns of the tables, in blocks.
var quantSizes = [quantTables][2]int{
	{1, 1}, {1, 1}, {1, 1}, {1, 1}, {2, 2}, {4, 4}, {1, 2}, {1, 4}, {2, 4},
	{1, 1}, {1, 1}, {8, 8}, {4, 8}, {16, 16}, {8, 16}, {32, 32}, {16, 32},
}

const tiny = 1e-8

// readQuantTable reads table i. tables decodes one that is a picture.
func readQuantTable(r *bitReader, i int, picture func(w, h int) []channel) quantTable {
	rows, cols := quantSizes[i][0], quantSizes[i][1]
	t := quantTable{mode: r.bits(3)}
	params := func(n, scaled int, signed bool) {
		for c := range t.params {
			for k := range n {
				v := r.f16()
				if signed && abs(v) < tiny {
					fail("quantizer table")
				}
				if k < scaled {
					v *= 64
				}
				t.params[c][k] = v
			}
		}
	}
	bands := func() (b [3][]float32) {
		n := int(r.bits(4)) + 1
		for c := range b {
			b[c] = make([]float32, n)
			for k := range b[c] {
				b[c][k] = r.f16()
			}
			if b[c][0] < tiny {
				fail("quantizer table")
			}
			b[c][0] *= 64
		}
		return b
	}
	if rows*cols != 1 && t.mode != quantLibrary && t.mode != quantDCT && t.mode != quantRaw {
		fail("kind of a quantizer table")
	}
	switch t.mode {
	case quantLibrary:
		t = library[i]
	case quantIdentity:
		params(3, 3, true)
	case quantDCT2:
		params(6, 6, true)
	case quantDCT4:
		params(2, 0, true)
		t.bands = bands()
	case quantDCT4x8:
		params(1, 0, true)
		t.bands = bands()
	case quantAFV:
		params(9, 6, false)
		t.bands = bands()
		t.bands4 = bands()
	case quantDCT:
		t.bands = bands()
	case quantRaw:
		if t.unit = r.f16(); t.unit < tiny {
			fail("quantizer table")
		}
		for _, c := range picture(8*rows, 8*cols) {
			for _, v := range c.pix {
				if v <= 0 {
					fail("quantizer table")
				}
			}
			t.raw = append(t.raw, c.pix...)
		}
	}
	r.check()
	return t
}

func abs(v float32) float32 { return math.Float32frombits(math.Float32bits(v) &^ (1 << 31)) }

// bandEdges turns the steps from one band to the next into the values of each.
func bandEdges(b []float32) []float64 {
	out := make([]float64, len(b))
	for i, v := range b {
		switch {
		case i == 0:
			out[0] = float64(v)
		case v > 0:
			out[i] = out[i-1] * (1 + float64(v))
		default:
			out[i] = out[i-1] / (1 - float64(v))
		}
		if !(out[i] >= tiny) {
			fail("quantizer table")
		}
	}
	return out
}

func between(bands []float64, pos float64) float64 {
	i := min(int(pos), len(bands)-2)
	return bands[i] * math.Pow(bands[i+1]/bands[i], pos-float64(i))
}

// bandWeights makes the weights of a block of some size from its bands.
func bandWeights(rows, cols int, bands [3][]float32) [3][]float64 {
	var out [3][]float64
	for c := range out {
		edges := bandEdges(bands[c])
		out[c] = make([]float64, rows*cols)
		scale := float64(len(edges)-1) / (math.Sqrt2 + 1e-6)
		for y := range rows {
			for x := range cols {
				if len(edges) == 1 {
					out[c][y*cols+x] = edges[0]
					continue
				}
				dx, dy := float64(x)*scale/float64(cols-1), float64(y)*scale/float64(rows-1)
				out[c][y*cols+x] = between(edges, math.Sqrt(dx*dx+dy*dy))
			}
		}
	}
	return out
}

// steps returns what to multiply the coefficients with, one color after the
// other. i is the number of the table.
func (t *quantTable) steps(i int) []float32 {
	rows, cols := 8*quantSizes[i][0], 8*quantSizes[i][1]
	n := rows * cols
	out := make([]float32, 3*n)
	if t.mode == quantRaw {
		for i, v := range t.raw {
			out[i] = t.unit * float32(v)
		}
		for _, v := range out {
			if !(v > tiny && v <= 1/tiny) {
				fail("quantizer table")
			}
		}
		return out
	}
	weights := [3][]float64{make([]float64, n), make([]float64, n), make([]float64, n)}
	switch t.mode {
	case quantIdentity:
		for c, w := range weights {
			p := &t.params[c]
			for i := range w {
				w[i] = float64(p[0])
			}
			w[1], w[8], w[9] = float64(p[1]), float64(p[1]), float64(p[2])
		}
	case quantDCT2:
		for c, w := range weights {
			for i := range w {
				y, x := i>>3, i&7
				level := log2Floor(max(x, y, 1)) // the 2 x 2, 4 x 4 and 8 x 8 parts
				k := 2 * level
				if min(x, y)>>level != 0 {
					k++
				}
				w[i] = float64(t.params[c][k])
			}
		}
	case quantDCT4:
		small := bandWeights(4, 4, t.bands)
		for c, w := range weights {
			for i := range w {
				w[i] = small[c][i>>4*4+i&7>>1]
			}
			p := &t.params[c]
			w[1] /= float64(p[0])
			w[8] /= float64(p[0])
			w[9] /= float64(p[1])
		}
	case quantDCT4x8:
		small := bandWeights(4, 8, t.bands)
		for c, w := range weights {
			for i := range w {
				w[i] = small[c][i>>4*8+i&7]
			}
			w[8] /= float64(t.params[c][0])
		}
	case quantDCT:
		weights = bandWeights(rows, cols, t.bands)
	case quantAFV:
		wide := bandWeights(4, 8, t.bands)
		small := bandWeights(4, 4, t.bands4)
		for c, w := range weights {
			p := &t.params[c]
			edges := bandEdges(p[5:])
			for i := range w {
				y, x := i>>3, i&7
				switch {
				case y&1 == 1:
					w[i] = wide[c][y>>1*8+x]
				case x&1 == 1:
					w[i] = small[c][y>>1*4+x>>1]
				default:
					const low, high = 0.8517778890324296, 12.97166202570235
					w[i] = between(edges, 3*(afvFrequencies[y>>1*4+x>>1]-low)/(high-low+1e-6))
				}
			}
			w[0] = 1
			w[8], w[1], w[16], w[2], w[18] = float64(p[0]), float64(p[1]), float64(p[2]), float64(p[3]), float64(p[4])
		}
	}
	for c, w := range weights {
		for i, v := range w {
			if !(v >= tiny && v < 1/tiny) {
				fail("quantizer table")
			}
			out[c*n+i] = float32(1 / v)
		}
	}
	return out
}

// afvFrequencies orders the coefficients of the 4 x 4 corner of an AFV block.
// The first ones have steps of their own.
var afvFrequencies = [16]float64{
	1, 1, 0.8517778890324296, 5.37778436506804,
	1, 1, 4.734747904497923, 5.449245381693219,
	1.6598270267479331, 4, 7.275749096817861, 10.423227632456525,
	2.662932286148962, 7.630657783650829, 8.962388608184032, 12.97166202570235,
}

var librarySteps [quantTables]func() []float32

func init() {
	for i := range librarySteps {
		librarySteps[i] = sync.OnceValue(func() []float32 { return library[i].steps(i) })
	}
}

// library holds the tables that a file need not have.
var library = [quantTables]quantTable{
	// 8 x 8
	{mode: quantDCT, bands: [3][]float32{
		{3150, 0, -0.4, -0.4, -0.4, -2},
		{560, 0, -0.3, -0.3, -0.3, -0.3},
		{512, -2, -1, 0, -1, -2},
	}},
	// pixels
	{mode: quantIdentity, params: [3][9]float32{
		{280, 3160, 3160},
		{60, 864, 864},
		{18, 200, 200},
	}},
	// 2 x 2
	{mode: quantDCT2, params: [3][9]float32{
		{3840, 2560, 1280, 640, 480, 300},
		{960, 640, 320, 180, 140, 120},
		{640, 320, 128, 64, 32, 16},
	}},
	// 4 x 4
	{mode: quantDCT4, params: [3][9]float32{
		{1, 1},
		{1, 1},
		{1, 1},
	},
		bands: [3][]float32{
			{2200, 0, 0, 0},
			{392, 0, 0, 0},
			{112, -0.25, -0.25, -0.5},
		}},
	// 16 x 16
	{mode: quantDCT, bands: [3][]float32{
		{8996.8725711814115328, -1.3000777393353804, -0.49424529824571225, -0.439093774457103443, -0.6350101832695744, -0.90177264050827612, -1.6162099239887414},
		{3191.48366296844234752, -0.67424582104194355, -0.80745813428471001, -0.44925837484843441, -0.35865440981033403, -0.31322389111877305, -0.37615025315725483},
		{1157.50408145487200256, -2.0531423165804414, -1.4, -0.50687130033378396, -0.42708730624733904, -1.4856834539296244, -4.9209142884401604},
	}},
	// 32 x 32
	{mode: quantDCT, bands: [3][]float32{
		{15718.40830982518931456, -1.025, -0.98, -0.9012, -0.4, -0.48819395464, -0.421064, -0.27},
		{7305.7636810695983104, -0.8041958212306401, -0.7633036457487539, -0.55660379990111464, -0.49785304658857626, -0.43699592683512467, -0.40180866526242109, -0.27321683125358037},
		{3803.53173721215041536, -3.060733579805728, -2.0413270132490346, -2.0235650159727417, -0.5495389509954993, -0.4, -0.4, -0.3},
	}},
	// 8 x 16
	{mode: quantDCT, bands: [3][]float32{
		{7240.7734393502, -0.7, -0.7, -0.2, -0.2, -0.2, -0.5},
		{1448.15468787004, -0.5, -0.5, -0.5, -0.2, -0.2, -0.2},
		{506.854140754517, -1.4, -0.2, -0.5, -0.5, -1.5, -3.6},
	}},
	// 8 x 32
	{mode: quantDCT, bands: [3][]float32{
		{16283.2494710648897, -1.7812845336559429, -1.6309059012653515, -1.0382179034313539, -0.85, -0.7, -0.9, -1.2360638576849587},
		{5089.15750884921511936, -0.320049391452786891, -0.35362849922161446, -0.30340000000000003, -0.61, -0.5, -0.5, -0.6},
		{3397.77603275308720128, -0.321327362693153371, -0.34507619223117997, -0.70340000000000003, -0.9, -1, -1, -1.1754605576265209},
	}},
	// 16 x 32
	{mode: quantDCT, bands: [3][]float32{
		{13844.97076442300573, -0.97113799999999995, -0.658, -0.42026, -0.22712, -0.2206, -0.226, -0.6},
		{4798.964084220744293, -0.61125308982767057, -0.83770786552491361, -0.79014862079498627, -0.2692727459704829, -0.38272769465388551, -0.22924222653091453, -0.20719098826199578},
		{1807.236946760964614, -1.2, -1.2, -0.7, -0.7, -0.7, -0.4, -0.5},
	}},
	// 4 x 8
	{mode: quantDCT4x8, params: [3][9]float32{
		{1},
		{1},
		{1},
	},
		bands: [3][]float32{
			{2198.050556016380522, -0.96269623020744692, -0.76194253026666783, -0.6551140670773547},
			{764.3655248643528689, -0.92630200888366945, -0.9675229603596517, -0.27845290869168118},
			{527.107573587542228, -1.4594385811273854, -1.450082094097871593, -1.5843722511996204},
		}},
	// AFV
	{mode: quantAFV, params: [3][9]float32{
		{3072, 3072, 256, 256, 256, 414, 0, 0, 0},
		{1024, 1024, 50, 50, 50, 58, 0, 0, 0},
		{384, 384, 12, 12, 12, 22, -0.25, -0.25, -0.25},
	},
		bands: [3][]float32{
			{2198.050556016380522, -0.96269623020744692, -0.76194253026666783, -0.6551140670773547},
			{764.3655248643528689, -0.92630200888366945, -0.9675229603596517, -0.27845290869168118},
			{527.107573587542228, -1.4594385811273854, -1.450082094097871593, -1.5843722511996204},
		},
		bands4: [3][]float32{
			{2200, 0, 0, 0},
			{392, 0, 0, 0},
			{112, -0.25, -0.25, -0.5},
		}},
	// 64 x 64
	{mode: quantDCT, bands: [3][]float32{
		{0.9 * 26629.073922049845, -1.025, -0.78, -0.65012, -0.19041574084286472, -0.20819395464, -0.421064, -0.32733845535848671},
		{0.9 * 9311.3238710010046, -0.3041958212306401, -0.3633036457487539, -0.35660379990111464, -0.3443074455424403, -0.33699592683512467, -0.30180866526242109, -0.27321683125358037},
		{0.9 * 4992.2486445538634, -1.2, -1.2, -0.8, -0.7, -0.7, -0.4, -0.5},
	}},
	// 32 x 64
	{mode: quantDCT, bands: [3][]float32{
		{0.65 * 23629.073922049845, -1.025, -0.78, -0.65012, -0.19041574084286472, -0.20819395464, -0.421064, -0.32733845535848671},
		{0.65 * 8611.3238710010046, -0.3041958212306401, -0.3633036457487539, -0.35660379990111464, -0.3443074455424403, -0.33699592683512467, -0.30180866526242109, -0.27321683125358037},
		{0.65 * 4492.2486445538634, -1.2, -1.2, -0.8, -0.7, -0.7, -0.4, -0.5},
	}},
	// 128 x 128
	{mode: quantDCT, bands: [3][]float32{
		{1.8 * 26629.073922049845, -1.025, -0.78, -0.65012, -0.19041574084286472, -0.20819395464, -0.421064, -0.32733845535848671},
		{1.8 * 9311.3238710010046, -0.3041958212306401, -0.3633036457487539, -0.35660379990111464, -0.3443074455424403, -0.33699592683512467, -0.30180866526242109, -0.27321683125358037},
		{1.8 * 4992.2486445538634, -1.2, -1.2, -0.8, -0.7, -0.7, -0.4, -0.5},
	}},
	// 64 x 128
	{mode: quantDCT, bands: [3][]float32{
		{1.3 * 23629.073922049845, -1.025, -0.78, -0.65012, -0.19041574084286472, -0.20819395464, -0.421064, -0.32733845535848671},
		{1.3 * 8611.3238710010046, -0.3041958212306401, -0.3633036457487539, -0.35660379990111464, -0.3443074455424403, -0.33699592683512467, -0.30180866526242109, -0.27321683125358037},
		{1.3 * 4492.2486445538634, -1.2, -1.2, -0.8, -0.7, -0.7, -0.4, -0.5},
	}},
	// 256 x 256
	{mode: quantDCT, bands: [3][]float32{
		{3.6 * 26629.073922049845, -1.025, -0.78, -0.65012, -0.19041574084286472, -0.20819395464, -0.421064, -0.32733845535848671},
		{3.6 * 9311.3238710010046, -0.3041958212306401, -0.3633036457487539, -0.35660379990111464, -0.3443074455424403, -0.33699592683512467, -0.30180866526242109, -0.27321683125358037},
		{3.6 * 4992.2486445538634, -1.2, -1.2, -0.8, -0.7, -0.7, -0.4, -0.5},
	}},
	// 128 x 256
	{mode: quantDCT, bands: [3][]float32{
		{2.6 * 23629.073922049845, -1.025, -0.78, -0.65012, -0.19041574084286472, -0.20819395464, -0.421064, -0.32733845535848671},
		{2.6 * 8611.3238710010046, -0.3041958212306401, -0.3633036457487539, -0.35660379990111464, -0.3443074455424403, -0.33699592683512467, -0.30180866526242109, -0.27321683125358037},
		{2.6 * 4492.2486445538634, -1.2, -1.2, -0.8, -0.7, -0.7, -0.4, -0.5},
	}},
}
