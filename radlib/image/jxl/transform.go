package jxl

import (
	"slices"
)

const (
	transformColor   = 0
	transformPalette = 1
	transformSqueeze = 2
)

type squeeze struct {
	horizontal, inPlace bool
	first, count        int
}

// transform is a step that the encoder took to make the channels of the modular
// mode smaller.
type transform struct {
	kind      uint32
	first     int // channel
	color     int
	count     int
	colors    int
	deltas    int
	predictor uint8
	squeezes  []squeeze
}

func readFirst(r *bitReader) int {
	return int(r.u32(dist{3, 0}, dist{6, 8}, dist{10, 72}, dist{13, 1096}))
}

func (t *transform) read(r *bitReader) {
	switch t.kind = r.bits(2); t.kind {
	case transformColor:
		t.first = readFirst(r)
		if t.color = int(r.u32(dist{0, 6}, dist{2, 0}, dist{4, 2}, dist{6, 10})); t.color >= 42 {
			fail("color transform %d", t.color)
		}
	case transformPalette:
		t.first = readFirst(r)
		t.count = int(r.u32(dist{0, 1}, dist{0, 3}, dist{0, 4}, dist{13, 1}))
		t.colors = int(r.u32(dist{8, 0}, dist{10, 256}, dist{12, 1280}, dist{16, 5376}))
		t.deltas = int(r.u32(dist{0, 0}, dist{8, 1}, dist{10, 257}, dist{16, 1281}))
		if t.predictor = uint8(r.bits(4)); t.predictor >= predictors {
			fail("predictor %d", t.predictor)
		}
	case transformSqueeze:
		t.squeezes = make([]squeeze, r.u32(dist{0, 0}, dist{4, 1}, dist{6, 9}, dist{8, 41}))
		for i := range t.squeezes {
			s := &t.squeezes[i]
			s.horizontal, s.inPlace = r.bool(), r.bool()
			s.first = readFirst(r)
			s.count = int(r.u32(dist{0, 1}, dist{0, 2}, dist{0, 3}, dist{4, 4}))
		}
	default:
		fail("unknown transform")
	}
}

// same checks that count channels have one size.
func (p *planes) same(first, count int) {
	if first+count > len(p.channels) || first < p.meta && first+count > p.meta {
		fail("channels of a transform")
	}
	a := &p.channels[first]
	for i := first + 1; i < first+count; i++ {
		if b := &p.channels[i]; a.w != b.w || a.h != b.h || a.shiftH != b.shiftH || a.shiftV != b.shiftV {
			fail("channels of a transform differ in size")
		}
	}
}

// plan changes the list of channels to what the stream holds.
func (t *transform) plan(p *planes) {
	switch t.kind {
	case transformColor:
		p.same(t.first, 3)
	case transformPalette:
		p.same(t.first, t.count)
		if t.first >= p.meta {
			p.meta++
		} else {
			p.meta += 2 - t.count
		}
		p.channels = slices.Delete(p.channels, t.first+1, t.first+t.count)
		p.channels = slices.Insert(p.channels, 0, channel{w: t.colors + t.deltas, h: t.count, shiftH: -1, shiftV: -1})
	case transformSqueeze:
		if len(t.squeezes) == 0 {
			t.squeezes = p.usualSqueezes()
		}
		for i := range t.squeezes {
			t.squeezes[i].plan(p)
		}
	}
}

func (t *transform) undo(p *planes) {
	switch t.kind {
	case transformColor:
		p.same(t.first, 3)
		undoColor(p.channels[t.first:t.first+3], t.color)
	case transformPalette:
		t.undoPalette(p)
	case transformSqueeze:
		for i := len(t.squeezes) - 1; i >= 0; i-- {
			t.squeezes[i].undo(p)
		}
	}
}

func undoColor(c []channel, kind int) {
	a, b, d := c[0].pix, c[1].pix, c[2].pix
	b, d = b[:len(a)], d[:len(a)]
	switch kind % 7 {
	case 1:
		for i, v := range a {
			d[i] += v
		}
	case 2:
		for i, v := range a {
			b[i] += v
		}
	case 3:
		for i, v := range a {
			b[i] += v
			d[i] += v
		}
	case 4:
		for i, v := range a {
			b[i] += (v + d[i]) >> 1
		}
	case 5:
		for i, v := range a {
			w := d[i] + v
			d[i] = w
			b[i] += (v + w) >> 1
		}
	case 6:
		for i, y := range a {
			co, cg := b[i], d[i]
			y -= cg >> 1
			blue := y - co>>1
			a[i], b[i], d[i] = blue+co, cg+y, blue
		}
	}
	k := kind / 7
	order := [3]int{k % 3, (k + 1 + k/3) % 3, (k + 2 - k/3) % 3}
	var out [3]channel
	for i, to := range order {
		out[to] = c[i]
	}
	copy(c, out[:])
}

func (t *transform) undoPalette(p *planes) {
	if p.meta < 1 || t.first+1 >= len(p.channels) {
		fail("no palette")
	}
	palette := p.channels[0]
	index := p.channels[t.first+1]
	out := make([]channel, t.count)
	for c := range out {
		out[c] = index
		if c > 0 || t.deltas > 0 || t.predictor != predictZero {
			out[c].alloc()
		}
	}
	if index.w > 0 && index.h > 0 {
		for c := len(out) - 1; c >= 0; c-- {
			t.look(p, &palette, &index, &out[c], c)
		}
	}
	if t.first+1 >= p.meta {
		p.meta--
	} else {
		p.meta -= 2 - t.count
	}
	p.channels = slices.Replace(p.channels, t.first+1, t.first+2, out...)
	p.channels = slices.Delete(p.channels, 0, 1)
}

// look gives the values of the c-th channel for the numbers of colors.
func (t *transform) look(p *planes, palette, index, out *channel, c int) {
	var colors []int32
	if palette.w > 0 {
		colors = palette.row(c)
	}
	depth := uint(min(p.depth, 24))
	if t.deltas == 0 && t.predictor == predictZero {
		one := t.count == 1
		for i, v := range index.pix {
			if one {
				v = max(0, min(v, int32(len(colors))-1))
			}
			if uint(v) < uint(len(colors)) {
				out.pix[i] = colors[v]
			} else {
				out.pix[i] = implicitColor(v, len(colors), c, depth)
			}
		}
		return
	}
	var w *weightedState
	if t.predictor == predictWeighted {
		w = newWeightedState(&p.weights, out.w)
	}
	for y := range out.h {
		row, numbers := out.row(y), index.row(y)
		if w != nil {
			w.row(y)
		}
		for x, v := range numbers {
			var value int32
			if uint(v) < uint(len(colors)) {
				value = colors[v]
			} else {
				value = implicitColor(v, len(colors), c, depth)
			}
			if w != nil || v < int32(t.deltas) {
				guess := out.guess(t.predictor, x, y, w)
				if v < int32(t.deltas) {
					value += int32(guess)
				}
			}
			row[x] = value
			if w != nil {
				w.update(x, int64(value))
			}
		}
	}
}

// guess predicts a pixel from those before it.
func (c *channel) guess(predictor uint8, x, y int, w *weightedState) int64 {
	row := c.row(y)
	up, upup := row, row
	if y > 0 {
		up = c.row(y - 1)
		if upup = up; y > 1 {
			upup = c.row(y - 2)
		}
	}
	var left int32
	if x > 0 {
		left = row[x-1]
	} else if y > 0 {
		left = up[0]
	}
	top, topleft := left, left
	if y > 0 {
		if top = up[x]; x > 0 {
			topleft = up[x-1]
		}
	}
	topright, leftleft, toptop := top, left, top
	if y > 0 && x+1 < c.w {
		topright = up[x+1]
	}
	if x > 1 {
		leftleft = row[x-2]
	}
	if y > 1 {
		toptop = upup[x]
	}
	toprightright := topright
	if y > 0 && x+2 < c.w {
		toprightright = up[x+2]
	}
	if w != nil {
		return w.predict(x, int64(top), int64(left), int64(topright), int64(topleft), int64(toptop))
	}
	return predict(predictor, left, top, toptop, topleft, topright, leftleft, toprightright)
}

// implicitColor is for a number outside the palette: below it small differences,
// above it two cubes of colors.
func implicitColor(v int32, size, c int, depth uint) int32 {
	if c > 2 {
		return 0
	}
	i := int(v)
	if i < 0 {
		i = (-(i + 1)) % (2*len(deltaColors) - 1)
		d := int32(deltaColors[(i+1)>>1][c])
		if i&1 == 0 {
			d = -d
		}
		if depth > 8 {
			d <<= depth - 8
		}
		return d
	}
	top := int64(1)<<depth - 1
	if i -= size; i < 64 {
		return int32(int64(i>>(2*c)&3)*top>>2) + 1<<max(0, int(depth)-3)
	}
	i -= 64
	for range c {
		i /= 5
	}
	return int32(int64(i%5) * top >> 2)
}

var deltaColors = [72][3]int16{
	{0, 0, 0}, {4, 4, 4}, {11, 0, 0}, {0, 0, -13}, {0, -12, 0}, {-10, -10, -10},
	{-18, -18, -18}, {-27, -27, -27}, {-18, -18, 0}, {0, 0, -32}, {-32, 0, 0}, {-37, -37, -37},
	{0, -32, -32}, {24, 24, 45}, {50, 50, 50}, {-45, -24, -24}, {-24, -45, -45}, {0, -24, -24},
	{-34, -34, 0}, {-24, 0, -24}, {-45, -45, -24}, {64, 64, 64}, {-32, 0, -32}, {0, -32, 0},
	{-32, 0, 32}, {-24, -45, -24}, {45, 24, 45}, {24, -24, -45}, {-45, -24, 24}, {80, 80, 80},
	{64, 0, 0}, {0, 0, -64}, {0, -64, -64}, {-24, -24, 45}, {96, 96, 96}, {64, 64, 0},
	{45, -24, -24}, {34, -34, 0}, {112, 112, 112}, {24, -45, -45}, {45, 45, -24}, {0, -32, 32},
	{24, -24, 45}, {0, 96, 96}, {45, -24, 24}, {24, -45, -24}, {-24, -45, 24}, {0, -64, 0},
	{96, 0, 0}, {128, 128, 128}, {64, 0, 64}, {144, 144, 144}, {96, 96, 0}, {-36, -36, 36},
	{45, -24, -45}, {45, -45, -24}, {0, 0, -96}, {0, 128, 128}, {0, 96, 0}, {45, 24, -45},
	{-128, 0, 0}, {24, -45, 24}, {-45, 24, -45}, {64, 0, -64}, {64, -64, -64}, {96, 0, 96},
	{45, -45, 24}, {24, 45, -45}, {64, 64, -64}, {128, 128, 0}, {0, 0, -128}, {-24, 45, -45},
}

// usualSqueezes halve the channels until they are at most 8 in size.
func (p *planes) usualSqueezes() (list []squeeze) {
	if p.meta >= len(p.channels) {
		fail("nothing to squeeze")
	}
	count := len(p.channels) - p.meta
	w, h := p.channels[p.meta].w, p.channels[p.meta].h
	if count > 2 && p.channels[p.meta+1].w == w && p.channels[p.meta+1].h == h {
		list = append(list,
			squeeze{horizontal: true, first: p.meta + 1, count: 2},
			squeeze{first: p.meta + 1, count: 2})
	}
	add := func(horizontal bool, size *int) {
		if *size > 8 {
			list = append(list, squeeze{horizontal: horizontal, inPlace: true, first: p.meta, count: count})
			*size = (*size + 1) / 2
		}
	}
	if w <= h {
		add(false, &h)
	}
	for w > 8 || h > 8 {
		add(true, &w)
		add(false, &h)
	}
	return list
}

func (s *squeeze) plan(p *planes) {
	end := s.first + s.count
	if end > len(p.channels) {
		fail("channels of a squeeze")
	}
	if s.first < p.meta {
		if end > p.meta || !s.inPlace {
			fail("channels of a squeeze")
		}
		p.meta += s.count
	}
	at := len(p.channels)
	if s.inPlace {
		at = end
	}
	if len(p.channels)+s.count > maxChannels {
		tooLarge("%d channels", len(p.channels)+s.count)
	}
	rest := make([]channel, s.count)
	for i := range rest {
		c := &p.channels[s.first+i]
		if c.shiftH > 30 || c.shiftV > 30 || c.w == 0 || c.h == 0 {
			fail("too many squeezes")
		}
		r := *c
		if s.horizontal {
			c.w, r.w = (c.w+1)/2, c.w/2
			if c.shiftH >= 0 {
				c.shiftH++
			}
		} else {
			c.h, r.h = (c.h+1)/2, c.h/2
			if c.shiftV >= 0 {
				c.shiftV++
			}
		}
		r.shiftH, r.shiftV = c.shiftH, c.shiftV
		rest[i] = r
	}
	p.channels = slices.Insert(p.channels, at, rest...)
}

func (s *squeeze) undo(p *planes) {
	end := s.first + s.count
	at := len(p.channels) - s.count
	if s.inPlace {
		at = end
	}
	if at < end || at+s.count > len(p.channels) {
		fail("channels of a squeeze")
	}
	if s.first < p.meta {
		p.meta -= s.count
	}
	for i := range s.count {
		c, r := &p.channels[s.first+i], &p.channels[at+i]
		if s.horizontal {
			if c.w != (c.w+r.w+1)/2 || c.h != r.h {
				fail("channels of a squeeze")
			}
			unsqueezeH(c, r)
		} else {
			if c.h != (c.h+r.h+1)/2 || c.w != r.w {
				fail("channels of a squeeze")
			}
			unsqueezeV(c, r)
		}
		r.pix = nil
	}
	p.channels = slices.Delete(p.channels, at, at+s.count)
}

func unsqueezeH(c, r *channel) {
	out := channel{w: c.w + r.w, h: c.h, shiftH: c.shiftH, shiftV: c.shiftV}
	if out.shiftH > 0 {
		out.shiftH--
	}
	if r.w == 0 {
		c.shiftH = out.shiftH
		return
	}
	out.alloc()
	for y := range out.h {
		avg, rest, to := c.row(y), r.row(y), out.row(y)
		left := int(avg[0])
		for x, d := range rest {
			a := int(avg[x])
			next := a
			if x+1 < len(avg) {
				next = int(avg[x+1])
			}
			diff := int(d) + tendency(left, a, next)
			first := a + diff/2
			left = first - diff
			to[2*x], to[2*x+1] = int32(first), int32(left)
		}
		if len(to)&1 == 1 {
			to[len(to)-1] = avg[len(avg)-1]
		}
	}
	*c = out
}

func unsqueezeV(c, r *channel) {
	out := channel{w: c.w, h: c.h + r.h, shiftH: c.shiftH, shiftV: c.shiftV}
	if out.shiftV > 0 {
		out.shiftV--
	}
	if r.h == 0 {
		c.shiftV = out.shiftV
		return
	}
	out.alloc()
	for y := range r.h {
		avg, rest := c.row(y), r.row(y)
		next := avg
		if y+1 < c.h {
			next = c.row(y + 1)
		}
		above := avg
		if y > 0 {
			above = out.row(2*y - 1)
		}
		a, b := out.row(2*y), out.row(2*y+1)
		next, above, avg, a, b = next[:len(rest)], above[:len(rest)], avg[:len(rest)], a[:len(rest)], b[:len(rest)]
		for x, d := range rest {
			v := int(avg[x])
			diff := int(d) + tendency(int(above[x]), v, int(next[x]))
			first := v + diff/2
			a[x], b[x] = int32(first), int32(first-diff)
		}
	}
	if out.h&1 == 1 {
		copy(out.row(out.h-1), c.row(c.h-1))
	}
	*c = out
}

// tendency is the difference that two pixels likely have, between the one before
// them, their mean and the mean after them.
func tendency(before, mean, next int) int {
	switch {
	case before >= mean && mean >= next:
		d := (4*before - 3*next - mean + 6) / 12
		if d-d&1 > 2*(before-mean) {
			d = 2*(before-mean) + 1
		}
		if d+d&1 > 2*(mean-next) {
			d = 2 * (mean - next)
		}
		return d
	case before <= mean && mean <= next:
		d := (4*before - 3*next - mean - 6) / 12
		if d+d&1 < 2*(before-mean) {
			d = 2*(before-mean) - 1
		}
		if d-d&1 < 2*(mean-next) {
			d = 2 * (mean - next)
		}
		return d
	}
	return 0
}
