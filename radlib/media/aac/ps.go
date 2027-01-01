package aac

import (
	"math"

	"git.radon.win/radon/radgo/radlib/media/internal/mdct"
)

// Parametric stereo (HE-AAC v2) makes two channels from one. The stream says
// for up to 20 bands how much louder one side is and how alike the two are.
// The second ingredient of the mix is made here: the sound sent through
// all-pass filters, which is as loud but unlike the first.
//
// It works on the rows of the filter bank that SBR makes, of which the
// lowest three bands are split further, into ten.

const (
	psBands  = 20 // that the stream has values for
	psGroups = 22
	psSplit  = 10 // groups that are one of the split bands
	maxMixes = 5
	// psDelay is how many rows the filter that splits bands looks ahead.
	psDelay = 6
	// Bands of the filter bank below allPassEnd go through all-pass
	// filters, those below longEnd are 14 rows late, the others one.
	allPassEnd = 23
	longEnd    = 35
	longDelay  = 14
)

// psBorders are the groups in bands of the filter bank, from the 11th group
// on. psBand is the band of each group in the stream, and psCenter the middle
// of each split band.
var (
	psBorders = [...]int{3, 4, 5, 6, 7, 8, 9, 11, 14, 18, 23, 35, 64}
	psBand    = [psSplit]int{0, 1, 2, 3, 1, 0, 5, 4, 6, 7}
	psCenter  = [psSplit]float64{1. / 8, 3. / 8, 5. / 8, 7. / 8, -3. / 8, -1. / 8, 7. / 4, 5. / 4, 9. / 4, 11. / 4}
)

// The all-pass filters: how late each of the three is, in rows and in parts of
// a row, and how much goes back in.
var (
	psLinkDelay = [3]int{3, 4, 5}
	psLinkPart  = [3]float64{.43, .75, .347}
	psLinkGain  = [3]float64{.65143905753106, .56471812200776, .48954165955695}
)

var psLevels = [2][]float64{
	{2, 4, 7, 10, 14, 18, 25},
	{2, 4, 6, 8, 10, 13, 16, 19, 22, 25, 30, 35, 40, 45, 50},
}

var psLikeness = [8]float64{1, .937, .84118, .60092, .36764, 0, -.589, -1}

// allPass are the factors for one band.
type allPass struct {
	in   cpx
	part [3]cpx
	gain [3]float32
}

// mix says how the sound (a) and its unlike twin (b) make left and right.
type mix struct{ la, ra, lb, rb float32 }

var (
	psTables struct {
		level [2][2]table // [fine][over time]
		like  [2]table
	}
	psPasses [psSplit + allPassEnd - 3]allPass
	psMixes  [2][31][8]mix // [fine][level][likeness]
	// The filters that split a band into eight and into two.
	psEight [8][13]cpx
	psTwo   = [3]float32{.01899487526049, -.07293139167538, .30596630545168}
)

func makeParametric() {
	psTables.level = [2][2]table{{symbolTable(psIIDFreq, 0), symbolTable(psIIDTime, 0)}, {symbolTable(psIIDFineFreq, 0), symbolTable(psIIDFineTime, 0)}}
	psTables.like = [2]table{symbolTable(psICCFreq, 0), symbolTable(psICCTime, 0)}
	for i := range psPasses {
		center, band := float64(i-psSplit+3)+.5, i-psSplit+3
		if i < psSplit {
			center, band = psCenter[i], 0
		}
		p := &psPasses[i]
		p.in = mdct.Root(.39 * center / 2)
		slope := 1 - .05*float64(max(band-3, 0))
		for j := range p.part {
			p.part[j] = mdct.Root(psLinkPart[j] * center / 2)
			p.gain[j] = float32(psLinkGain[j] * slope)
		}
	}
	for fine, steps := range psLevels {
		for i := range 2*len(steps) + 1 {
			db := 0.0
			if d := i - len(steps); d > 0 {
				db = steps[d-1]
			} else if d < 0 {
				db = -steps[-d-1]
			}
			c := math.Pow(10, db/20)
			right := math.Sqrt2 / math.Sqrt(1+c*c)
			left := right * c
			for j, v := range psLikeness {
				a := math.Acos(v) / 2
				b := a * (right - left) / math.Sqrt2
				psMixes[fine][i][j] = mix{
					la: float32(left * math.Cos(b+a)), ra: float32(right * math.Cos(b-a)),
					lb: float32(left * math.Sin(b+a)), rb: float32(right * math.Sin(b-a)),
				}
			}
		}
	}
	half := [7]float64{.00746082949812, .02270420949825, .04546865930473, .07266113929591, .09885108575264, .11793710567217, .125}
	for q := range psEight {
		for n := range psEight[q] {
			v := mdct.Root((float64(q) + .5) * float64(n-6) / 8)
			f := float32(half[min(n, 12-n)])
			psEight[q][n] = cpx{Re: v.Re * f, Im: v.Im * f}
		}
	}
}

// delayed are a band's last values: before the all-pass filters, and those
// inside each one.
type delayed struct {
	in   [2]cpx
	link [3][5]cpx
}

// parametric makes stereo.
type parametric struct {
	// What the stream said last.
	hasHeader         bool
	levels, likes     bool // are there
	known             bool // lastLevel and lastLike are
	steps             int  // of levels, 1 for fine ones
	levelRes, likeRes int  // 0 for 10 bands, 1 for 20, 2 for 34
	lastLevel         [34]int8
	lastLike          [34]int8

	// The mixes of this packet, and the rows where each ends.
	n     int
	ends  [maxMixes + 1]int
	index [maxMixes][psBands]uint16 // level<<3 | likeness
	mixed bool                      // the packet had some

	last  [psBands]mix // at the end of the last packet
	split [3][2*psDelay + slots]cpx
	low   [psSplit]delayed
	mid   [allPassEnd - 3]delayed
	long  [longEnd - allPassEnd][longDelay]cpx
	short [64 - longEnd]cpx
	top   int

	// Following the loudness of each band.
	peak, power, fall [psBands]float32

	right [slots][64]cpx
	synth synthesisState
}

// reset forgets the sound, and at the start of a stream all.
func (p *parametric) reset(start bool) {
	if start {
		*p = parametric{known: true}
		return
	}
	p.known, p.mixed = false, false
	p.lastLevel, p.lastLike = [34]int8{}, [34]int8{}
	p.split, p.low, p.mid = [3][2*psDelay + slots]cpx{}, [psSplit]delayed{}, [allPassEnd - 3]delayed{}
	p.long, p.short = [longEnd - allPassEnd][longDelay]cpx{}, [64 - longEnd]cpx{}
	p.peak, p.power, p.fall = [psBands]float32{}, [psBands]float32{}, [psBands]float32{}
	clear(p.synth[:])
	p.top = 0
	p.setMono()
}

// setMono makes both channels the same from here on.
func (p *parametric) setMono() {
	for i := range p.last {
		p.last[i] = mix{la: 1, ra: 1}
	}
}

// read reads what the stream says about a packet.
func (p *parametric) read(r *bitReader) {
	p.n, p.mixed = 0, false
	if r.bit() {
		p.hasHeader = true
		if p.levels = r.bit(); p.levels {
			p.levelRes = r.read(3)
			p.steps = p.levelRes / 3 & 1
			p.levelRes %= 3
		}
		if p.likes = r.bit(); p.likes {
			p.likeRes = r.read(3) % 3
		}
		r.bit() // more, which only improves on this
	}
	if !p.hasHeader {
		p.setMono()
		return
	}
	var ends [maxMixes + 1]int
	n := 0
	if r.bit() {
		n = 1 + r.read(2)
		for i := range n {
			ends[i] = r.read(5) + 1
		}
	} else {
		n = [4]int{0, 1, 2, 4}[r.read(2)]
		for i := range n {
			ends[i] = slots / n * (i + 1)
		}
	}
	var level, like [maxMixes][34]int8
	most := len(psLevels[p.steps])
	lastLevel, lastLike := &p.lastLevel, &p.lastLike
	byTime := n == 0 // the first is a difference to the last packet
	if p.levels {
		for i := range n {
			byTime = readPS(r, &psTables.level[p.steps], &level[i], lastLevel, p.levelRes, -most, most) && i == 0 || byTime
			lastLevel = &level[i]
		}
	}
	if p.likes {
		for i := range n {
			byTime = readPS(r, &psTables.like, &like[i], lastLike, p.likeRes, 0, len(psLikeness)-1) && i == 0 || byTime
			lastLike = &like[i]
		}
	}
	if r.over() || byTime && !p.known {
		return
	}
	p.known = true
	if n == 0 {
		// It stays as it is.
		n = 1
		level[0], like[0] = p.lastLevel, p.lastLike
		if !p.levels {
			level[0] = [34]int8{}
		}
		if !p.likes {
			like[0] = [34]int8{}
		}
		ends[0] = slots
	}
	p.lastLevel, p.lastLike = level[n-1], like[n-1]
	if ends[n-1] < slots {
		ends[n], level[n], like[n] = slots, level[n-1], like[n-1]
		n++
	}
	// Each lasts for a row at least.
	from := 0
	for i := range n - 1 {
		ends[i] = max(min(ends[i], slots-n+1+i), from+1)
		from = ends[i]
	}
	p.n, p.ends, p.mixed = n, ends, true
	for i := range n {
		if p.levels && p.levelRes == 2 {
			fewerBands(&level[i])
		}
		if p.likes && p.likeRes == 2 {
			fewerBands(&like[i])
		}
		for j := range p.index[i] {
			p.index[i][j] = uint16((int(level[i][j])+most)<<3 | int(like[i][j]))
		}
	}
}

// readPS reads the values of an envelope, each as the difference to the one
// below or to the one before. It says whether it was the latter.
func readPS(r *bitReader, books *[2]table, x, last *[34]int8, res, least, most int) bool {
	n, step := [3]int{10, 20, 34}[res], 1
	if res == 0 {
		step = 2
	}
	book, byTime := &books[0], r.bit()
	if byTime {
		book = &books[1]
	}
	v := 0
	for i := 0; i < n*step; i += step {
		if byTime {
			v = int(last[i])
		}
		v = min(max(v+r.symbol(*book), least), most)
		x[i], x[i+step-1] = int8(v), int8(v)
	}
	return byTime
}

// fewerBands makes 20 bands of 34.
func fewerBands(x *[34]int8) {
	v := *x
	third := func(twice, once int) int8 { return int8((2*int(v[twice]) + int(v[once])) / 3) }
	x[0], x[1], x[2], x[3] = third(0, 1), third(2, 1), third(3, 4), third(5, 4)
	mean := func(at int) int8 { return int8((int(v[at]) + int(v[at+1])) >> 1) }
	x[4], x[5], x[6], x[7], x[8], x[9] = mean(6), mean(8), v[10], v[11], mean(12), mean(14)
	copy(x[10:14], v[16:20])
	x[14], x[15], x[16], x[17] = mean(20), mean(22), mean(24), mean(26)
	x[18], x[19] = int8((int(v[28])+int(v[29])+int(v[30])+int(v[31]))>>2), mean(32)
}

// psRun has the memory for a packet, which channels share.
type psRun struct {
	band  [psSplit][slots]cpx // the split bands
	power [psBands][slots]float32
	mix   [slots]mix
	twin  [slots]cpx
	left  [3][slots]cpx
	right [3][slots]cpx
}

// process turns the rows of c into the left channel's and makes p.right.
func (p *parametric) process(c *sbrChannel, m *psRun) {
	top := max(p.top, c.top, allPassEnd)
	p.top = c.top
	for k := range p.split {
		x := &p.split[k]
		copy(x[:2*psDelay], x[slots:])
		for l := range slots {
			x[2*psDelay+l] = c.rows[l+rowDelay+psDelay][k]
		}
	}
	m.splitBands(&p.split)
	p.followPower(c, m, top)

	m.left, m.right = [3][slots]cpx{}, [3][slots]cpx{}
	for i := range m.band {
		b := psBand[i]
		p.setMix(m, b)
		p.low[i].run(&m.twin, &m.band[i], &psPasses[i])
		to := 0
		if i >= 6 {
			to = i/2 - 2
		}
		l, r := &m.left[to], &m.right[to]
		for n := range l {
			v, w, h, f := m.band[i][n], m.twin[n], &m.mix[n], m.power[b][n]
			w.Re *= f
			w.Im *= f
			l[n].Re += h.la*v.Re + h.lb*w.Re
			l[n].Im += h.la*v.Im + h.lb*w.Im
			r[n].Re += h.ra*v.Re + h.rb*w.Re
			r[n].Im += h.ra*v.Im + h.rb*w.Im
		}
	}
	for n := range c.out {
		for k := range m.left {
			c.out[n][k], p.right[n][k] = m.left[k][n], m.right[k][n]
		}
	}
	var x [slots]cpx
	for g := range len(psBorders) - 1 {
		b := g + psBands - len(psBorders) + 1
		p.setMix(m, b)
		for k := psBorders[g]; k < min(psBorders[g+1], top); k++ {
			for n := range x {
				x[n] = c.out[n][k&63]
			}
			switch {
			case k < allPassEnd:
				p.mid[k-3].run(&m.twin, &x, &psPasses[k-3+psSplit])
			case k < longEnd:
				d := &p.long[k-allPassEnd]
				copy(m.twin[:], d[:])
				copy(m.twin[longDelay:], x[:])
				copy(d[:], x[slots-longDelay:])
			default:
				d := &p.short[k-longEnd]
				m.twin[0] = *d
				copy(m.twin[1:], x[:])
				*d = x[slots-1]
			}
			for n := range x {
				v, w, h, f := x[n], m.twin[n], &m.mix[n], m.power[b][n]
				w.Re *= f
				w.Im *= f
				c.out[n][k&63] = cpx{Re: h.la*v.Re + h.lb*w.Re, Im: h.la*v.Im + h.lb*w.Im}
				p.right[n][k&63] = cpx{Re: h.ra*v.Re + h.rb*w.Re, Im: h.ra*v.Im + h.rb*w.Im}
			}
		}
	}
	for n := range p.right {
		clear(p.right[n][top:])
	}
	if p.mixed {
		for b := range p.last {
			p.last[b] = p.mixAt(p.n-1, b)
		}
	}
	p.mixed = false
}

func (p *parametric) mixAt(i, b int) mix {
	v := p.index[i][b]
	return psMixes[p.steps][min(v>>3, 30)][v&7]
}

// setMix works out the mix for a band in each row. It moves in a straight
// line to what the stream says for the end of an envelope.
func (p *parametric) setMix(m *psRun, b int) {
	h := p.last[b]
	if !p.mixed {
		for n := range m.mix {
			m.mix[n] = h
		}
		return
	}
	from := 0
	for i, end := range p.ends[:p.n] {
		to := p.mixAt(i, b)
		f := 1 / float32(end-from)
		step := mix{la: (to.la - h.la) * f, ra: (to.ra - h.ra) * f, lb: (to.lb - h.lb) * f, rb: (to.rb - h.rb) * f}
		for n := range m.mix[from:end] {
			t := float32(n + 1)
			m.mix[from+n] = mix{la: h.la + t*step.la, ra: h.ra + t*step.ra, lb: h.lb + t*step.lb, rb: h.rb + t*step.rb}
		}
		h, from = to, end
	}
}

// splitBands splits the lowest band into six and the next two into two.
func (m *psRun) splitBands(x *[3][2*psDelay + slots]cpx) {
	for n := range slots {
		in := (*[13]cpx)(x[0][n:])
		var y [8]cpx
		for q := range y {
			var s cpx
			for i, f := range psEight[q] {
				v := in[i]
				s.Re += v.Re*f.Re - v.Im*f.Im
				s.Im += v.Re*f.Im + v.Im*f.Re
			}
			y[q] = s
		}
		m.band[0][n], m.band[1][n] = y[0], y[1]
		m.band[2][n] = cpx{Re: y[2].Re + y[5].Re, Im: y[2].Im + y[5].Im}
		m.band[3][n] = cpx{Re: y[3].Re + y[4].Re, Im: y[3].Im + y[4].Im}
		m.band[4][n], m.band[5][n] = y[6], y[7]
	}
	for k := range 2 {
		for n := range slots {
			in := (*[13]cpx)(x[1+k][n:])
			var s cpx
			for i, f := range psTwo {
				a, b := in[1+2*i], in[11-2*i]
				s.Re += (a.Re + b.Re) * f
				s.Im += (a.Im + b.Im) * f
			}
			half := cpx{Re: in[6].Re / 2, Im: in[6].Im / 2}
			m.band[6+2*k][n] = cpx{Re: half.Re + s.Re, Im: half.Im + s.Im}
			m.band[7+2*k][n] = cpx{Re: half.Re - s.Re, Im: half.Im - s.Im}
		}
	}
}

// followPower sets the levels of the twin, which is made quieter after an
// attack: smeared over time, that would be heard.
func (p *parametric) followPower(c *sbrChannel, m *psRun, top int) {
	m.power = [psBands][slots]float32{}
	for i := range m.band {
		w := &m.power[psBand[i]]
		for n, v := range m.band[i] {
			w[n] += v.Re*v.Re + v.Im*v.Im
		}
	}
	for n := range slots {
		row := &c.out[n]
		for g := range len(psBorders) - 1 {
			sum := float32(0)
			for _, v := range row[min(psBorders[g], top):min(psBorders[g+1], top)] {
				sum += v.Re*v.Re + v.Im*v.Im
			}
			m.power[g+psBands-len(psBorders)+1][n] = sum
		}
	}
	for b := range m.power {
		peak, power, fall := p.peak[b], p.power[b], p.fall[b]
		w := &m.power[b]
		for n, v := range w {
			peak = max(peak*.765928338364649, v)
			fall += (peak - v - fall) * .25
			power += (v - power) * .25
			w[n] = 1
			if d := 1.5 * fall; d > power {
				w[n] = power / d
			}
		}
		p.peak[b], p.power[b], p.fall[b] = peak, power, fall
	}
}

// run sends a band through the all-pass filters.
func (d *delayed) run(out, x *[slots]cpx, f *allPass) {
	out[0], out[1] = d.in[0].Mul(f.in), d.in[1].Mul(f.in)
	for n, v := range x[:slots-2] {
		out[n+2] = v.Mul(f.in)
	}
	d.in[0], d.in[1] = x[slots-2], x[slots-1]
	for i := range d.link {
		late := psLinkDelay[i]
		var y [slots + 5]cpx
		copy(y[:late], d.link[i][:])
		g, part := f.gain[i], f.part[i]
		for n := range out {
			v, w := out[n], y[n].Mul(part)
			w.Re -= g * v.Re
			w.Im -= g * v.Im
			y[n+late] = cpx{Re: v.Re + g*w.Re, Im: v.Im + g*w.Im}
			out[n] = w
		}
		copy(d.link[i][:late], y[slots:])
	}
}
