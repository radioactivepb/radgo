package ocr

import (
	"context"
	"fmt"
	"image"
	"math"
	"sort"
	"sync"
	"unicode"
)

// Options adjusts the engines. The zero value (or nil) gives the
// defaults.
type Options struct {
	// MaxPixels limits the input size, in pixels. Zero means
	// DefaultMaxPixels. A negative value means no limit beyond the most
	// pixels the engines' buffers can index (2^31 - 1; 2^29 - 1 on
	// 32-bit platforms), for trusted images only: an image with huge
	// bounds, such as one that draws its pixels on demand, then makes the
	// engine allocate several bytes per pixel and work through them all.
	MaxPixels int
	// MinHeight and MaxHeight bound the cap height of text to read, in
	// pixels. Zero or negative means 6 and 200.
	MinHeight, MaxHeight float64
	// MinConfidence drops characters the model is less sure of (0 to
	// 1). Zero or negative means 0.3. Builtin only.
	MinConfidence float64
	// Language is the BCP-47 tag of the language to read, such as
	// "en-US". Empty means the user's profile languages. Windows only.
	Language string
	// MaxWork limits the work of finding the text layout, counted in
	// comparisons between ink shapes and between lines; past it
	// FindText and Builtin.Recognize return ErrWorkBudget. Zero means
	// DefaultMaxWork. A negative value means no limit, for trusted images
	// only: a page crowded with small shapes can then keep a call busy for
	// minutes, stopped only by its context. Windows ignores it.
	MaxWork int
}

// Builtin is the pure-Go engine. It is safe for concurrent use.
type Builtin struct {
	o   Options
	net *net
	// forward runs the classifier: net.forward, or a cheap stand-in
	// in fuzz tests so they can cover the image code quickly.
	forward func(in []float32) []float32
}

var (
	netOnce sync.Once
	netVal  *net
	netErr  error
)

// NewBuiltin returns the pure-Go engine. It fails with ErrModel if the
// embedded model is missing or damaged. No model has been trained yet,
// so for now it always returns ErrModel.
func NewBuiltin(opt *Options) (*Builtin, error) {
	var o Options
	if opt != nil {
		o = *opt
	}
	netOnce.Do(func() { netVal, netErr = loadNet(modelData) })
	if netErr != nil {
		return nil, netErr
	}
	return newBuiltin(o, netVal), nil
}

// newBuiltin fills in the option defaults; tests use it to run the
// engine with a stand-in network.
func newBuiltin(o Options, n *net) *Builtin {
	return &Builtin{o: o.withDefaults(), net: n, forward: n.forward}
}

// comp is a connected ink component.
type comp struct {
	x0, y0, x1, y1 int // bounds, exclusive max
	n              int
	id             int32
}

func (c comp) w() int { return c.x1 - c.x0 }
func (c comp) h() int { return c.y1 - c.y0 }

// page holds the working images for one Recognize call.
type page struct {
	w, h  int
	gray  []uint8
	paper float64
	lab   []int32
	comps []comp
}

// Recognize reads the horizontal text lines in img. Positions are in
// img's own coordinates (relative to the parent for a SubImage). It
// returns ErrTooLarge for images over Options.MaxPixels, ErrWorkBudget
// when finding the lines needs more than Options.MaxWork comparisons,
// an error wrapping ctx.Err() when ctx ends, and an error for a nil or
// malformed image.
func (e *Builtin) Recognize(ctx context.Context, img image.Image) ([]Line, error) {
	b, err := checkImage(img, e.o.MaxPixels)
	if err != nil {
		return nil, err
	}
	if b.Empty() {
		return nil, nil
	}
	f := &finder{ctx: ctx, minH: e.o.MinHeight, maxH: e.o.MaxHeight, max: e.o.MaxWork}
	if err := f.spend(0); err != nil {
		return nil, err
	}
	p := newPage(img)
	lines, err := f.findLines(p)
	if err != nil {
		return nil, err
	}
	var out []Line
	for _, ln := range lines {
		// Each line can run the network hundreds of times, so check
		// for cancellation before every line.
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("ocr: %w", err)
		}
		if l, ok := e.readLine(p, ln); ok {
			l.Bounds = l.Bounds.Add(b.Min)
			for wi := range l.Words {
				l.Words[wi].Bounds = l.Words[wi].Bounds.Add(b.Min)
				for ci := range l.Words[wi].Chars {
					l.Words[wi].Chars[ci] = l.Words[wi].Chars[ci].Add(b.Min)
				}
			}
			l.Baseline += float64(b.Min.Y)
			out = append(out, l)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Bounds.Min.Y != out[j].Bounds.Min.Y {
			return out[i].Bounds.Min.Y < out[j].Bounds.Min.Y
		}
		return out[i].Bounds.Min.X < out[j].Bounds.Min.X
	})
	return out, nil
}

func newPage(img image.Image) *page {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	p := &page{w: w, h: h, gray: make([]uint8, w*h)}
	if g, ok := img.(*image.Gray); ok {
		for y := 0; y < h; y++ {
			copy(p.gray[y*w:(y+1)*w], g.Pix[(y+b.Min.Y-g.Rect.Min.Y)*g.Stride+(b.Min.X-g.Rect.Min.X):])
		}
	} else {
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				r, gg, bb, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
				r += 0xffff - a
				gg += 0xffff - a
				bb += 0xffff - a
				p.gray[y*w+x] = uint8((19595*r + 38470*gg + 7471*bb + 1<<15) >> 24)
			}
		}
	}
	var hist [256]int
	for _, v := range p.gray {
		hist[v]++
	}
	// paper: median brightness; threshold: Otsu below the paper
	acc, total := 0, w*h
	paper := 255
	for i := 255; i >= 0; i-- {
		acc += hist[i]
		if acc >= total-acc { // not acc*2: no overflow on 32-bit
			paper = i
			break
		}
	}
	p.paper = math.Max(float64(paper), 64)
	t := otsu(hist[:], 0, paper)
	// never call faint noise ink
	t = min(t, int(0.8*p.paper))
	ink := make([]bool, w*h)
	for i, v := range p.gray {
		ink[i] = int(v) < t
	}
	p.lab, p.comps = components(ink, w, h)
	return p
}

func otsu(hist []int, lo, hi int) int {
	total, sum := 0, 0.0
	for i := lo; i <= hi; i++ {
		total += hist[i]
		sum += float64(i) * float64(hist[i]) // float64: i*hist[i] can overflow a 32-bit int
	}
	if total == 0 {
		return (lo + hi) / 2
	}
	wB, sumB, best, bestT := 0, 0.0, -1.0, (lo+hi)/2
	for t := lo; t < hi; t++ {
		wB += hist[t]
		if wB == 0 {
			continue
		}
		wF := total - wB
		if wF == 0 {
			break
		}
		sumB += float64(t) * float64(hist[t])
		mB, mF := sumB/float64(wB), (sum-sumB)/float64(wF)
		if v := float64(wB) * float64(wF) * (mB - mF) * (mB - mF); v > best {
			best, bestT = v, t
		}
	}
	return bestT + 1
}

// components labels 8-connected ink components; ids start at 1 and
// comps[id-1] describes component id.
func components(ink []bool, w, h int) ([]int32, []comp) {
	lab := make([]int32, w*h)
	var comps []comp
	var stack []int
	for i, v := range ink {
		if !v || lab[i] != 0 {
			continue
		}
		id := int32(len(comps) + 1)
		c := comp{x0: w, y0: h, id: id}
		lab[i] = id
		stack = append(stack[:0], i)
		for len(stack) > 0 {
			q := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			x, y := q%w, q/w
			c.n++
			c.x0, c.y0 = min(c.x0, x), min(c.y0, y)
			c.x1, c.y1 = max(c.x1, x+1), max(c.y1, y+1)
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					xx, yy := x+dx, y+dy
					if xx < 0 || yy < 0 || xx >= w || yy >= h {
						continue
					}
					k := yy*w + xx
					if ink[k] && lab[k] == 0 {
						lab[k] = id
						stack = append(stack, k)
					}
				}
			}
		}
		comps = append(comps, c)
	}
	return lab, comps
}

// lineGroup is a set of components on one text line.
type lineGroup struct {
	comps          []int // indexes into page.comps
	capTop, base   float64
	capH           float64
	x0, y0, x1, y1 int
}

// glyph is a character candidate: a set of components, or a slice of
// one, between columns x0 and x1.
type glyph struct {
	comps  []int
	x0, x1 int
	r      rune
	conf   float64
}

func (e *Builtin) readLine(p *page, l lineGroup) (Line, bool) {
	// order components and merge the ones stacked above each other
	cs := append([]int(nil), l.comps...)
	sort.Slice(cs, func(a, b int) bool { return p.comps[cs[a]].x0 < p.comps[cs[b]].x0 })
	var gs []glyph
	for _, i := range cs {
		c := p.comps[i]
		if n := len(gs); n > 0 {
			g := &gs[n-1]
			ov := min(g.x1, c.x1) - max(g.x0, c.x0)
			narrow := min(g.x1-g.x0, c.w())
			if float64(ov) >= 0.5*float64(narrow) {
				g.comps = append(g.comps, i)
				g.x0, g.x1 = min(g.x0, c.x0), max(g.x1, c.x1)
				continue
			}
		}
		gs = append(gs, glyph{comps: []int{i}, x0: c.x0, x1: c.x1})
	}
	// classify; split glyphs that are too wide to be one character
	var out []glyph
	for _, g := range gs {
		if float64(g.x1-g.x0) > 1.05*l.capH {
			out = append(out, e.split(p, l, g)...)
			continue
		}
		g.r, g.conf = e.classify(p, l, g)
		out = append(out, g)
	}
	// drop rejects and low-confidence characters
	keep := out[:0]
	for _, g := range out {
		if g.r != 0 && g.conf >= e.o.MinConfidence {
			keep = append(keep, g)
		}
	}
	out = keep
	if len(out) == 0 {
		return Line{}, false
	}
	// words: split at gaps wider than a fraction of the cap height
	line := Line{CapHeight: l.capH, Baseline: l.base}
	var cur *Word
	var runes []rune
	var confSum float64
	flush := func() {
		if cur != nil {
			cur.Text = fixCase(runes)
			cur.Confidence = confSum / float64(len(runes))
			line.Words = append(line.Words, *cur)
		}
		cur, runes, confSum = nil, nil, 0
	}
	for i, g := range out {
		box := e.glyphBox(p, g)
		if i > 0 && float64(g.x0-out[i-1].x1) > 0.42*l.capH {
			flush()
		}
		if cur == nil {
			cur = &Word{Bounds: box}
		}
		cur.Bounds = cur.Bounds.Union(box)
		cur.Chars = append(cur.Chars, box)
		runes = append(runes, g.r)
		confSum += g.conf
	}
	flush()
	for _, w := range line.Words {
		line.Bounds = line.Bounds.Union(w.Bounds)
	}
	return line, true
}

func (e *Builtin) glyphBox(p *page, g glyph) image.Rectangle {
	y0, y1 := p.h, 0
	for _, i := range g.comps {
		y0 = min(y0, p.comps[i].y0)
		y1 = max(y1, p.comps[i].y1)
	}
	return image.Rect(g.x0, y0, g.x1, y1)
}

// split cuts a wide glyph (touching characters) at the columns that give
// the most confident sequence of characters.
func (e *Builtin) split(p *page, l lineGroup, g glyph) []glyph {
	// column ink profile
	prof := make([]int, g.x1-g.x0)
	in := map[int32]bool{}
	for _, i := range g.comps {
		in[p.comps[i].id] = true
	}
	y0, y1 := p.h, 0
	for _, i := range g.comps {
		y0, y1 = min(y0, p.comps[i].y0), max(y1, p.comps[i].y1)
	}
	for y := y0; y < y1; y++ {
		for x := g.x0; x < g.x1; x++ {
			if in[p.lab[y*p.w+x]] {
				prof[x-g.x0]++
			}
		}
	}
	// candidate cuts: local minima of the profile
	cuts := []int{g.x0}
	minW := int(math.Max(2, 0.18*l.capH))
	for x := 1; x < len(prof)-1; x++ {
		if prof[x] <= prof[x-1] && prof[x] <= prof[x+1] && x >= minW && len(prof)-x >= minW {
			if c := g.x0 + x; c-cuts[len(cuts)-1] >= 2 {
				cuts = append(cuts, c)
			}
		}
	}
	cuts = append(cuts, g.x1)
	if len(cuts) > 24 {
		// keep the deepest minima
		type cv struct{ x, v int }
		var v []cv
		for _, c := range cuts[1 : len(cuts)-1] {
			v = append(v, cv{c, prof[c-g.x0]})
		}
		sort.Slice(v, func(a, b int) bool { return v[a].v < v[b].v })
		v = v[:22]
		sort.Slice(v, func(a, b int) bool { return v[a].x < v[b].x })
		cuts = []int{g.x0}
		for _, c := range v {
			cuts = append(cuts, c.x)
		}
		cuts = append(cuts, g.x1)
	}
	n := len(cuts)
	best := make([]float64, n)
	from := make([]int, n)
	res := make([]glyph, n)
	type key struct{ a, b int }
	cache := map[key]glyph{}
	for j := 1; j < n; j++ {
		best[j] = math.Inf(-1)
		for i := j - 1; i >= 0; i-- {
			w := float64(cuts[j] - cuts[i])
			if w > 1.4*l.capH {
				break
			}
			sg := glyph{comps: g.comps, x0: cuts[i], x1: cuts[j]}
			k := key{i, j}
			if c, ok := cache[k]; ok {
				sg = c
			} else {
				sg.r, sg.conf = e.classify(p, l, sg)
				cache[k] = sg
			}
			s := math.Log(math.Max(sg.conf, 1e-4))
			if sg.r == 0 {
				s = math.Log(1e-4)
			}
			if best[i]+s > best[j] && (i == 0 || !math.IsInf(best[i], -1)) {
				best[j], from[j] = best[i]+s, i
				res[j] = sg
			}
		}
	}
	if math.IsInf(best[n-1], -1) {
		g.r, g.conf = e.classify(p, l, g)
		return []glyph{g}
	}
	var out []glyph
	for j := n - 1; j > 0; j = from[j] {
		out = append(out, res[j])
	}
	for a, b := 0, len(out)-1; a < b; a, b = a+1, b-1 {
		out[a], out[b] = out[b], out[a]
	}
	return out
}

// classify cuts the glyph out exactly as the training data was made and
// runs the network. It returns rune 0 for "not a character".
func (e *Builtin) classify(p *page, l lineGroup, g glyph) (rune, float64) {
	in := e.normalize(p, l, g)
	if in == nil {
		return 0, 0
	}
	prob := e.forward(in)
	bi := 0
	for i, v := range prob {
		if v > prob[bi] {
			bi = i
		}
	}
	if bi >= len(e.net.chars) {
		return 0, float64(prob[bi])
	}
	return e.net.chars[bi], float64(prob[bi])
}

const (
	bandTop = 0.25 // band above the cap line, in cap heights
	bandBot = 0.35 // band below the baseline
)

func (e *Builtin) normalize(p *page, l lineGroup, g glyph) []float32 {
	in := map[int32]bool{}
	for _, i := range g.comps {
		in[p.comps[i].id] = true
	}
	cap := l.capH
	top := l.capTop - bandTop*cap
	hgt := (1 + bandTop + bandBot) * cap
	// working window around the glyph
	wx0, wx1 := max(0, g.x0-2), min(p.w, g.x1+2)
	wy0, wy1 := max(0, int(top)-2), min(p.h, int(top+hgt)+3)
	if wx1 <= wx0 || wy1 <= wy0 {
		return nil
	}
	ww, wh := wx1-wx0, wy1-wy0
	a := make([]float32, ww*wh)
	var vals []float32
	for y := wy0; y < wy1; y++ {
		for x := wx0; x < wx1; x++ {
			// only this glyph's components (dilated by one pixel), and
			// only its columns
			own := false
			if x >= g.x0-1 && x < g.x1+1 {
				for dy := -1; dy <= 1 && !own; dy++ {
					for dx := -1; dx <= 1; dx++ {
						xx, yy := x+dx, y+dy
						if xx >= 0 && yy >= 0 && xx < p.w && yy < p.h && in[p.lab[yy*p.w+xx]] && xx >= g.x0 && xx < g.x1 {
							own = true
							break
						}
					}
				}
			}
			if !own {
				continue
			}
			v := float32((p.paper - float64(p.gray[y*p.w+x])) / p.paper)
			if v < 0 {
				v = 0
			}
			a[(y-wy0)*ww+x-wx0] = v
			if v > 0.1 {
				vals = append(vals, v)
			}
		}
	}
	if len(vals) < 3 {
		return nil
	}
	sort.Slice(vals, func(i, j int) bool { return vals[i] < vals[j] })
	hi := vals[int(0.9*float64(len(vals)-1))]
	if hi < 0.2 {
		hi = 0.2
	}
	for i := range a {
		v := a[i] / hi
		if v > 1 {
			v = 1
		}
		a[i] = v
	}
	// the training mask: dilate (a > 0.45) by a 4-neighbour cross
	m := make([]float32, len(a))
	for y := 0; y < wh; y++ {
		for x := 0; x < ww; x++ {
			i := y*ww + x
			if a[i] > 0.45 || x > 0 && a[i-1] > 0.45 || x < ww-1 && a[i+1] > 0.45 ||
				y > 0 && a[i-ww] > 0.45 || y < wh-1 && a[i+ww] > 0.45 {
				m[i] = a[i]
				if m[i] < 0.12 {
					m[i] = 0
				}
			}
		}
	}
	cx := float64(g.x0+g.x1) / 2
	wid := math.Max(hgt, float64(g.x1-g.x0)*1.15)
	out := make([]float32, netIn*netIn)
	for j := 0; j < netIn; j++ {
		v := top + (float64(j)+0.5)*hgt/netIn - 0.5 - float64(wy0)
		for i := 0; i < netIn; i++ {
			u := cx - wid/2 + (float64(i)+0.5)*wid/netIn - 0.5 - float64(wx0)
			out[j*netIn+i] = sample(m, ww, wh, u, v)
		}
	}
	return out
}

func sample(a []float32, w, h int, u, v float64) float32 {
	x0, y0 := int(math.Floor(u)), int(math.Floor(v))
	fx, fy := float32(u-float64(x0)), float32(v-float64(y0))
	at := func(x, y int) float32 {
		if x < 0 || y < 0 || x >= w || y >= h {
			return 0
		}
		return a[y*w+x]
	}
	return (at(x0, y0)*(1-fx)+at(x0+1, y0)*fx)*(1-fy) + (at(x0, y0+1)*(1-fx)+at(x0+1, y0+1)*fx)*fy
}

// fixCase settles letters whose lower- and upper-case shapes match
// (c o s v w x z) and O/0, l/I/1 by their neighbours in the word.
func fixCase(r []rune) string {
	upper, lower, digit := 0, 0, 0
	for _, c := range r {
		switch {
		case unicode.IsUpper(c):
			upper++
		case unicode.IsLower(c):
			lower++
		case unicode.IsDigit(c):
			digit++
		}
	}
	out := make([]rune, len(r))
	for i, c := range r {
		switch {
		case upper+digit > lower && (c == 'c' || c == 'o' || c == 's' || c == 'v' || c == 'w' || c == 'x' || c == 'z' || c == 'p' || c == 'k' || c == 'u'):
			c = unicode.ToUpper(c)
		case lower > upper && upper == 1 && i > 0 && (c == 'C' || c == 'O' || c == 'S' || c == 'V' || c == 'W' || c == 'X' || c == 'Z'):
			c = unicode.ToLower(c)
		}
		if digit > upper+lower-1 && digit > 0 {
			switch c {
			case 'O', 'o':
				c = '0'
			case 'l', 'I':
				c = '1'
			}
		}
		out[i] = c
	}
	return string(out)
}
