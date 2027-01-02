package jxl

import (
	"math/bits"
	"sync"
	"sync/atomic"
)

const (
	maxTree       = 1 << 20
	maxGlobalTree = 1 << 22
	maxTreeHeight = 2048

	predictZero     = 0
	predictWeighted = 6
	predictors      = 14

	propGradient = 9
	propWeighted = 15
	propRefs     = 16 // four for each channel before
)

// node is one of a decision tree. It compares a property of the pixel, or, as a
// leaf, says how to predict it and how to read the difference.
type node struct {
	value       int32 // that the property has to be above for left, or an offset
	left, right int32 // or the context and the factor
	property    uint8
	leaf        bool
	predictor   uint8
}

// tree is a decision tree and the code for the numbers at its leaves.
type tree struct {
	nodes []node
	code  *code

	// Most trees are another one for each channel and stream. One that isn't
	// is made ready once.
	varies bool
	same   func() pruned
	// left is how many nodes may still be looked at for channels: a large tree
	// takes a few bytes, and a picture has many channels in many groups.
	left atomic.Int64
}

// pruned is the part of a tree that a channel uses.
type pruned struct {
	nodes      []node
	properties int // the last property it looks at, plus 1
	weighted   bool
}

// readTree reads a tree of up to about limit nodes and its code, for so many
// samples.
func readTree(r *bitReader, limit int, samples int64) *tree {
	const (
		contextValue = iota
		contextProperty
		contextPredictor
		contextOffset
		contextShift
		contextFactor
		contexts
	)
	c := readCode(r, contexts, false)
	if v, ok := c.single(int(c.contexts[contextProperty])); ok && v > 0 {
		fail("endless tree")
	}
	s := newSymbols(c, r, 0)
	t := &tree{}
	leaves := int32(0)
	for left := 1; left > 0; {
		r.check()
		if len(t.nodes) > limit {
			fail("tree is too large")
		}
		left--
		property := s.read(contextProperty)
		if property > 256 {
			fail("property %d", property)
		}
		if property > 0 {
			value := unpackSigned(s.read(contextValue))
			next := int32(len(t.nodes) + left + 1)
			t.varies = t.varies || property <= 2
			t.nodes = append(t.nodes, node{value: value, left: next, right: next + 1, property: uint8(property - 1)})
			left += 2
			continue
		}
		predictor := s.read(contextPredictor)
		if predictor >= predictors {
			fail("predictor %d", predictor)
		}
		offset := unpackSigned(s.read(contextOffset))
		shift := s.read(contextShift)
		if shift >= 31 {
			fail("factor of a leaf")
		}
		factor := s.read(contextFactor)
		if factor >= 1<<(31-shift)-1 {
			fail("factor of a leaf")
		}
		t.nodes = append(t.nodes, node{
			value: offset, left: leaves, right: int32((factor + 1) << shift), leaf: true, predictor: uint8(predictor),
		})
		leaves++
	}
	s.end()
	t.validate()
	t.left.Store(1<<16 + 4*int64(len(t.nodes)) + 2*samples)
	t.same = sync.OnceValue(func() pruned { return t.prune(nil, 0, 0) })
	t.code = readCode(r, int(leaves), false)
	for i := range t.nodes {
		if n := &t.nodes[i]; n.leaf {
			n.left = int32(t.code.contexts[n.left])
		}
	}
	return t
}

// validate checks that each node can go both ways.
func (t *tree) validate() {
	type step struct {
		at       int32
		stage    uint8
		low, top int32
	}
	var ranges [256][2]int32
	for i := range ranges {
		ranges[i] = [2]int32{-1 << 31, 1<<31 - 1}
	}
	stack := []step{{}}
	for len(stack) > 0 {
		if len(stack) >= maxTreeHeight {
			fail("tree is too high")
		}
		s := &stack[len(stack)-1]
		n := &t.nodes[s.at]
		if n.leaf {
			stack = stack[:len(stack)-1]
			continue
		}
		r := &ranges[n.property]
		switch s.stage {
		case 0:
			if r[0] > n.value || r[1] <= n.value {
				fail("tree with a dead end")
			}
			s.low, s.top, s.stage = r[0], r[1], 1
			r[0] = n.value + 1
			stack = append(stack, step{at: n.left})
		case 1:
			s.stage = 2
			r[0], r[1] = s.low, n.value
			stack = append(stack, step{at: n.right})
		default:
			r[1] = s.top
			stack = stack[:len(stack)-1]
		}
	}
}

// prune returns the part of the tree for a channel of a stream. It may use the
// memory of nodes.
func (t *tree) prune(nodes []node, channel, stream int32) (p pruned) {
	left, seen := t.left.Load(), int64(0)
	see := func() {
		if seen++; seen > left {
			tooLarge("trees of the channels")
		}
	}
	skip := func(at int32) int32 {
		see()
		for n := &t.nodes[at]; !n.leaf && n.property < 2; n = &t.nodes[at] {
			see()
			v := channel
			if n.property == 1 {
				v = stream
			}
			if at = n.right; v > n.value {
				at = n.left
			}
		}
		return at
	}
	out := append(nodes[:0], t.nodes[skip(0)])
	for i := 0; i < len(out); i++ {
		n := &out[i]
		if n.leaf {
			p.weighted = p.weighted || n.predictor == predictWeighted
			continue
		}
		p.properties = max(p.properties, int(n.property)+1)
		p.weighted = p.weighted || n.property == propWeighted
		left, right := t.nodes[skip(n.left)], t.nodes[skip(n.right)]
		n.left, n.right = int32(len(out)), int32(len(out)+1)
		out = append(out, left, right)
	}
	t.left.Add(-seen)
	p.nodes = out
	return p
}

// maxSteps is how far down a tree the pixels of a channel may go on average.
const maxSteps = 64

// maxSplit is how many channels squeezes may make of one, and of a stream in
// all cases. Those of every usual encoder make up to 2 for each halving of the
// width and the height.
const maxSplit = 64

// channel is a plane of whole numbers.
type channel struct {
	w, h           int
	shiftH, shiftV int // of the picture, or -1 for a palette
	pix            []int32
}

func (c *channel) row(y int) []int32 { return c.pix[y*c.w : y*c.w+c.w : y*c.w+c.w] }

func (c *channel) alloc() { c.pix = make([]int32, c.w*c.h) }

// planes are what one stream of the modular mode holds.
type planes struct {
	depth      int
	meta       int // how many of the channels are palettes and such
	channels   []channel
	transforms []transform
	weights    weightHeader
}

// weightHeader has the parameters of the weighted predictor.
type weightHeader struct {
	p1, p2 int64
	p3     [5]int64
	w      [4]uint32
}

var defaultWeights = weightHeader{p1: 16, p2: 10, p3: [5]int64{7, 7, 7, 0, 0}, w: [4]uint32{13, 12, 12, 12}}

func readWeightHeader(r *bitReader) weightHeader {
	if r.bool() {
		return defaultWeights
	}
	var h weightHeader
	h.p1, h.p2 = int64(r.bits(5)), int64(r.bits(5))
	for i := range h.p3 {
		h.p3[i] = int64(r.bits(5))
	}
	for i := range h.w {
		h.w[i] = r.bits(4)
	}
	return h
}

// decode reads a stream into the channels. Those above limit in width or height,
// and the ones after them, stay without pixels. global is the tree of the frame,
// or nil.
func (p *planes) decode(r *bitReader, stream, limit int, global *tree) {
	if len(p.channels) == 0 {
		return
	}
	samples, given := int64(0), len(p.channels)
	for i := range p.channels {
		samples += int64(p.channels[i].w) * int64(p.channels[i].h)
	}
	own := !r.bool()
	p.weights = readWeightHeader(r)
	p.transforms = make([]transform, r.u32(dist{0, 0}, dist{0, 1}, dist{4, 2}, dist{8, 18}))
	for i := range p.transforms {
		p.transforms[i].read(r)
		r.check()
	}
	for i := range p.transforms {
		p.transforms[i].plan(p)
	}
	p.validate(limit)

	width, used, all := 0, 0, int64(0)
	for i := range p.channels {
		c := &p.channels[i]
		if i >= p.meta && (c.w > limit || c.h > limit) {
			break
		}
		if c.w > 0 && c.h > 0 {
			width = max(width, c.w)
			used++
			all += int64(c.w) * int64(c.h)
		}
	}
	if used == 0 {
		return
	}
	if used > maxSplit*(given+1) {
		tooLarge("%d channels made of %d", used, given)
	}
	// Palettes can be larger than what they are for. Most are those of the
	// whole frame.
	slack := int64(1 << 14)
	if stream == 0 {
		slack = 1 << 18
	}
	if all > 4*samples+slack {
		tooLarge("%d numbers for %d pixels", all, samples)
	}
	t := global
	if own {
		t = readTree(r, int(min(maxTree, 1024+all)), all)
	} else if t == nil {
		fail("no tree")
	}
	s := newSymbols(t.code, r, width)
	d := planeReader{planes: p, symbols: s, tree: t, stream: int32(stream)}
	for i := range p.channels {
		c := &p.channels[i]
		if i >= p.meta && (c.w > limit || c.h > limit) {
			break
		}
		if c.w > 0 && c.h > 0 {
			c.alloc()
			d.channel(i)
			r.check()
		}
	}
	s.end()
}

// validate checks that the groups have a part of each channel.
func (p *planes) validate(limit int) {
	i := p.meta
	for ; i < len(p.channels); i++ {
		if c := &p.channels[i]; c.w > limit || c.h > limit {
			break
		}
	}
	for ; i < len(p.channels); i++ {
		c := &p.channels[i]
		if c.w == 0 || c.h == 0 {
			continue
		}
		dim := limit
		if min(c.shiftH, c.shiftV) >= 3 {
			dim *= 8
		}
		if dim>>max(c.shiftH, c.shiftV, 0) == 0 {
			fail("channel is too small for its groups")
		}
	}
}

// undo takes the transforms back.
func (p *planes) undo() {
	for i := len(p.transforms) - 1; i >= 0; i-- {
		p.transforms[i].undo(p)
	}
	p.transforms = nil
}

type planeReader struct {
	*planes
	*symbols
	tree   *tree
	stream int32
	nodes  []node
	props  [256]int32
}

func (d *planeReader) channel(index int) {
	c := &d.channels[index]
	var t pruned
	if d.tree.varies {
		t = d.tree.prune(d.nodes, int32(index), d.stream)
		d.nodes = t.nodes
	} else {
		t = d.tree.same()
	}
	nodes, properties, weighted := t.nodes, t.properties, t.weighted
	var w *weightedState
	if weighted {
		w = newWeightedState(&d.weights, c.w)
	}
	if properties == 0 {
		d.leaf(c, &nodes[0], w)
		return
	}
	var refs []*channel
	for i := index - 1; i >= 0 && propRefs+4*len(refs) < properties; i-- {
		if r := &d.channels[i]; r.w == c.w && r.h == c.h && r.shiftH == c.shiftH && r.shiftV == c.shiftV {
			refs = append(refs, r)
		}
	}
	clear(d.props[:])
	zero := make([]int32, c.w)
	props := &d.props
	steps := int64(0)
	for y := range c.h {
		if steps > maxSteps*int64(y)*int64(c.w)+1<<16 {
			tooLarge("a tree that is too deep")
		}
		row := c.row(y)
		up, upup := zero, zero
		if y > 0 {
			up = c.row(y - 1)
			if upup = up; y > 1 {
				upup = c.row(y - 2)
			}
			up, upup = up[:len(row)], upup[:len(row)]
		}
		if w != nil {
			w.row(y)
		}
		props[2] = int32(y)
		props[propGradient] = 0
		var left, top, topleft, leftleft int32
		if y > 0 {
			left = up[0]
			leftleft, topleft = left, left
		}
		for x := range row {
			top = left
			toptop := left
			if y > 0 {
				top = up[x]
				toptop = upup[x]
			}
			topright := top
			if y > 0 && x+1 < len(up) {
				topright = up[x+1]
			}
			if x > 0 {
				if topleft = left; y > 0 {
					topleft = up[x-1]
				}
			}
			props[3] = int32(x)
			props[4] = abs32(top)
			props[5] = abs32(left)
			props[6] = top
			props[7] = left
			props[8] = left - props[propGradient]
			props[propGradient] = left + top - topleft
			props[10] = left - topleft
			props[11] = topleft - top
			props[12] = top - topright
			props[13] = top - toptop
			props[14] = left - leftleft
			var guess int64
			if w != nil {
				guess = w.predict(x, int64(top), int64(left), int64(topright), int64(topleft), int64(toptop))
				props[propWeighted] = w.worst
			}
			for i, r := range refs {
				r.properties(x, y, (*[4]int32)(props[propRefs+4*i:]))
			}
			n := &nodes[0]
			for !n.leaf {
				at := n.right
				if props[n.property] > n.value {
					at = n.left
				}
				n = &nodes[at]
				steps++
			}
			if n.predictor != predictWeighted {
				toprightright := topright
				if n.predictor == predictors-1 && y > 0 && x+2 < len(up) {
					toprightright = up[x+2]
				}
				guess = predict(n.predictor, left, top, toptop, topleft, topright, leftleft, toprightright)
			}
			v := unpackSigned(d.readCode(int(n.left)))*n.right + n.value + int32(guess)
			row[x] = v
			if w != nil {
				w.update(x, int64(v))
			}
			if leftleft = left; x == 0 {
				leftleft = v
			}
			left = v
		}
	}
}

// leaf reads a channel whose tree is a single leaf.
func (d *planeReader) leaf(c *channel, n *node, w *weightedState) {
	code := int(n.left)
	single, same := d.single(code)
	same32 := unpackSigned(single)*n.right + n.value
	if same && n.predictor == predictZero {
		for i := range c.pix {
			c.pix[i] = same32
		}
		return
	}
	zero := make([]int32, c.w)
	for y := range c.h {
		row := c.row(y)
		if n.predictor == predictZero {
			for x := range row {
				row[x] = unpackSigned(d.readCode(code))*n.right + n.value
			}
			continue
		}
		up, upup := zero, zero
		if y > 0 {
			up = c.row(y - 1)
			if upup = up; y > 1 {
				upup = c.row(y - 2)
			}
			up, upup = up[:len(row)], upup[:len(row)]
		}
		if w != nil {
			w.row(y)
		}
		var left, topleft int32
		if y > 0 {
			left = up[0]
			topleft = left
		}
		leftleft := left
		for x := range row {
			top, toptop := left, left
			if y > 0 {
				top, toptop = up[x], upup[x]
			}
			if y == 0 {
				topleft = left
			}
			var guess int64
			if n.predictor == 5 {
				guess = int64(gradient(left, top, topleft))
			} else {
				topright := top
				if y > 0 && x+1 < len(up) {
					topright = up[x+1]
				}
				if w != nil {
					guess = w.predict(x, int64(top), int64(left), int64(topright), int64(topleft), int64(toptop))
				} else {
					toprightright := topright
					if y > 0 && x+2 < len(up) {
						toprightright = up[x+2]
					}
					guess = predict(n.predictor, left, top, toptop, topleft, topright, leftleft, toprightright)
				}
			}
			v := same32
			if !same {
				v = unpackSigned(d.readCode(code))*n.right + n.value
			}
			v += int32(guess)
			row[x] = v
			if w != nil {
				w.update(x, int64(v))
			}
			if leftleft = left; x == 0 {
				leftleft = v
			}
			left = v
			topleft = top
		}
	}
}

// properties gives the four of a channel before the current one.
func (c *channel) properties(x, y int, p *[4]int32) {
	row := c.row(y)
	v := row[x]
	var left, top, topleft int32
	if x > 0 {
		left = row[x-1]
	}
	top, topleft = left, left
	if y > 0 {
		up := c.row(y - 1)
		if top = up[x]; x > 0 {
			topleft = up[x-1]
		}
	}
	d := int64(v) - int64(gradient(left, top, topleft))
	p[0], p[1], p[2], p[3] = abs32(v), v, int32(abs64(d)), int32(d)
}

func abs32(v int32) int32 {
	s := v >> 31
	return (v ^ s) - s
}

func abs64(v int64) int64 {
	s := v >> 63
	return (v ^ s) - s
}

func gradient(left, top, topleft int32) int32 {
	low, high := min(left, top), max(left, top)
	switch {
	case topleft > high:
		return low
	case topleft < low:
		return high
	}
	return left + top - topleft
}

func predict(p uint8, left, top, toptop, topleft, topright, leftleft, toprightright int32) int64 {
	switch p {
	case 1:
		return int64(left)
	case 2:
		return int64(top)
	case 3:
		return (int64(left) + int64(top)) / 2
	case 4:
		q := int64(left) + int64(top) - int64(topleft)
		if abs64(q-int64(left)) < abs64(q-int64(top)) {
			return int64(left)
		}
		return int64(top)
	case 5:
		return int64(gradient(left, top, topleft))
	case 7:
		return int64(topright)
	case 8:
		return int64(topleft)
	case 9:
		return int64(leftleft)
	case 10:
		return (int64(left) + int64(topleft)) / 2
	case 11:
		return (int64(topleft) + int64(top)) / 2
	case 12:
		return (int64(top) + int64(topright)) / 2
	case 13:
		return (6*int64(top) - 2*int64(toptop) + 7*int64(left) + int64(leftleft) +
			int64(toprightright) + 3*int64(topright) + 8) / 16
	}
	return 0
}

// inverse64 has 2^24 through 1 to 64.
var inverse64 = func() (t [64]uint32) {
	for i := range t {
		t[i] = 1 << 24 / uint32(i+1)
	}
	return t
}()

// weightedState is the predictor that learns which of four others was right
// around a pixel.
type weightedState struct {
	header     *weightHeader
	width      int
	errs       [][4]uint32 // of each of the four, in two rows
	diff       []int32     // of the result, in eighths
	errCur     [][4]uint32
	errUp      [][4]uint32
	diffCur    []int32
	diffUp     []int32
	four       [4]int64
	prediction int64
	worst      int32 // the largest difference around the pixel
}

func newWeightedState(h *weightHeader, width int) *weightedState {
	return &weightedState{header: h, width: width, errs: make([][4]uint32, 2*(width+2)), diff: make([]int32, 2*(width+2))}
}

func (s *weightedState) row(y int) {
	n := s.width + 2
	s.errCur, s.errUp = s.errs[n:], s.errs[:n]
	s.diffCur, s.diffUp = s.diff[n:], s.diff[:n]
	if y&1 == 1 {
		s.errCur, s.errUp = s.errUp, s.errCur
		s.diffCur, s.diffUp = s.diffUp, s.diffCur
	}
}

func (s *weightedState) predict(x int, n, w, ne, nw, nn int64) int64 {
	h := s.header
	right, left := x, x
	if x < s.width-1 {
		right++
	}
	if x > 0 {
		left--
	}
	e0, e1, e2 := &s.errUp[x], &s.errUp[right], &s.errUp[left]
	var weights [4]uint32
	sum := uint32(0)
	for i := range weights {
		e := uint64(e0[i]+e1[i]+e2[i]) + 1
		shift := uint(max(bits.Len64(e)-6, 0))
		weights[i] = 4 + h.w[i]*inverse64[((e-1)>>shift)&63]>>(shift&31)
		sum += weights[i]
	}
	n, w, ne, nw, nn = n<<3, w<<3, ne<<3, nw<<3, nn<<3
	dw := int64(0)
	if x > 0 {
		dw = int64(s.diffCur[x-1])
	}
	dn, dnw, dne := int64(s.diffUp[x]), int64(s.diffUp[left]), int64(s.diffUp[right])
	worst := dw
	if abs64(dn) > abs64(worst) {
		worst = dn
	}
	if abs64(dnw) > abs64(worst) {
		worst = dnw
	}
	if abs64(dne) > abs64(worst) {
		worst = dne
	}
	s.worst = int32(worst)
	s.four[0] = w + ne - n
	s.four[1] = n - (dn+dw+dne)*h.p1>>5
	s.four[2] = w - (dn+dw+dnw)*h.p2>>5
	s.four[3] = n - (dnw*h.p3[0]+dn*h.p3[1]+dne*h.p3[2]+(nn-n)*h.p3[3]+(nw-w)*h.p3[4])>>5

	shift := uint(bits.Len32(sum)-5) & 31
	sum = 0
	var total int64
	for i := range weights {
		v := weights[i] >> shift
		sum += v
		total += s.four[i] * int64(v)
	}
	total += int64(sum>>1) - 1
	p := total * int64(inverse64[(sum-1)&63]) >> 24
	if (dn^dw)|(dn^dnw) <= 0 {
		p = max(min(w, ne, n), min(max(w, ne, n), p))
	}
	s.prediction = p
	return (p + 3) >> 3
}

func (s *weightedState) update(x int, v int64) {
	v <<= 3
	s.diffCur[x] = int32(s.prediction - v)
	cur, up := &s.errCur[x], &s.errUp[x+1]
	for i := range cur {
		e := uint32((abs64(s.four[i]-v) + 3) >> 3)
		cur[i] = e
		up[i] += e
	}
}
