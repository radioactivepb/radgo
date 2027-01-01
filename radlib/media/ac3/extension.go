package ac3

import "math"

// extension makes the high notes of channels from their lower ones and
// noise, clause E.2.6 (spectral extension).
type extension struct {
	used   bool
	on     [maxFull]bool
	first  [maxFull]bool // gains have to follow
	copyAt int           // the first value that is copied
	begin  int           // the first part that is made
	joined [22]bool
	bands  bands
	signal [maxFull][17]float32
	noise  [maxFull][17]float32
}

func (e *extension) start() int { return 25 + 12*e.begin }

func (e *extension) read(r *bitReader, blk, mode, full int) error {
	if blk == 0 || r.bit() {
		if e.used = r.bit(); e.used {
			for ch := range full {
				e.on[ch] = mode == 1 || r.bit()
			}
			from := r.read(2)
			first, last := r.read(3), r.read(3)
			if first < 6 {
				first += 2
			} else {
				first = 2*first - 3
			}
			if last < 3 {
				last += 5
			} else {
				last = 2*last + 3
			}
			if last <= first || from >= first {
				return errExtension
			}
			if r.bit() {
				for i := first + 1; i < last; i++ {
					e.joined[i] = r.bit()
				}
			}
			e.copyAt, e.begin = 25+12*from, first
			e.bands = makeBands(first, last, &e.joined, twelve)
		} else {
			e.on = [maxFull]bool{}
			e.first = [maxFull]bool{true, true, true, true, true}
		}
	}
	if !e.used {
		return nil
	}
	for ch := range full {
		if !e.on[ch] {
			e.first[ch] = true
			continue
		}
		if !e.first[ch] && !r.bit() {
			continue
		}
		e.first[ch] = false
		blend := float64(r.read(5)) / 32
		master := 3 * r.read(2)
		at, end := e.start(), e.start()
		for _, n := range e.bands.size[:e.bands.n] {
			end += n
		}
		for b, n := range e.bands.size[:e.bands.n] {
			x, m := r.read(4), r.read(2)
			if x == 15 {
				m *= 2
			} else {
				m += 4
			}
			gain := float64(m) / 8 * float64(scales[(x+master)&31]) * 32
			share := min(max((float64(at)+float64(n)/2)/float64(end)-blend, 0), 1)
			e.signal[ch][b] = float32(gain * math.Sqrt(1-share))
			// The noise is even between -1/sqrt 2 and 1/sqrt 2.
			e.noise[ch][b] = float32(gain * math.Sqrt(share) * math.Sqrt(6))
			at += n
		}
	}
	return nil
}

// apply makes the high notes of a channel and returns where they end.
// attenuate is 0 or, plus one, how much is taken off where copies meet.
func (e *extension) apply(x *[256]float32, ch, attenuate int, m *mantissas) int {
	start := e.start()
	var level [17]float32
	var meets [17]bool
	from, at := e.copyAt, start
	for b, n := range e.bands.size[:e.bands.n] {
		meets[b] = b == 0
		if from+n > start {
			from = e.copyAt
			meets[b] = true
		}
		sum := float32(0)
		for i := at; i < at+n; i++ {
			if from == start {
				from = e.copyAt
			}
			v := x[from]
			x[i] = v
			sum += v * v
			from++
		}
		level[b] = float32(math.Sqrt(float64(sum / float32(n))))
		at += n
	}
	end := at
	if attenuate > 0 {
		at = start
		for b, n := range e.bands.size[:e.bands.n] {
			if meets[b] {
				a := &attenuations[attenuate-1]
				for i, v := range [5]float32{a[0], a[1], a[2], a[1], a[0]} {
					x[at-2+i] *= v
				}
			}
			at += n
		}
	}
	at = start
	for b, n := range e.bands.size[:e.bands.n] {
		signal, noise := e.signal[ch][b], e.noise[ch][b]*level[b]
		for i := at; i < at+n; i++ {
			x[i] = x[i]*signal + m.noise()*noise
		}
		at += n
	}
	return end
}

// attenuations is table E.2.12.
var attenuations = func() (t [32][3]float32) {
	for i := range t {
		for j := range 3 {
			t[i][j] = float32(math.Exp2(-float64((i+1)*(j+1)) / 15))
		}
	}
	return
}()
