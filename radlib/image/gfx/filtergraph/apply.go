package filtergraph

import (
	"fmt"
	"image"
	"math"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// A buffer is one intermediate image: premultiplied B, G, R, A pixels
// covering the filter region, in sRGB or linear light, with the
// subregion outside which it is transparent.
type buffer struct {
	pix    []byte
	linear bool
	sub    image.Rectangle // region-local pixels
}

// evalCtx is the state of one Apply.
type evalCtx struct {
	w, h   int         // region size in pixels
	origin image.Point // region's top-left in src pixels
	xf     gfx.Affine  // user units to region-local pixels
	sx, sy float64     // |scale| of xf
	src    *gfx.Surface
	// work and live point at the counters: Options.Work and
	// Options.Live when given, so nested Apply calls share them, or
	// own and ownLive. ownLive always counts this Apply's live pixels.
	work, live   *int64
	own, ownLive int64
	opts         Options

	sourceGraphic, sourceAlpha, transparent *buffer
	// pool holds the pixels of freed buffers, for reuse. They are not
	// live, but together with the live ones they stay inside MaxLive.
	pool [][]byte
}

// nodeCtx is what an op sees of its node: the node, its subregion in
// region-local pixels, its converted inputs and their subregions.
type nodeCtx struct {
	node *Node
	sub  image.Rectangle
	in   []*buffer
}

func (c *evalCtx) pixels() int64 { return int64(c.w) * int64(c.h) }

// charge counts work of perPixel operations on every region pixel.
func (c *evalCtx) charge(perPixel float64) error {
	return c.chargeN(float64(c.pixels()), perPixel)
}

// chargeN counts work of perPixel operations on n pixels.
func (c *evalCtx) chargeN(n, perPixel float64) error {
	w := n * math.Max(perPixel, 1)
	if !(w <= float64(c.opts.MaxWork-*c.work)) {
		return fmt.Errorf("%w: work", ErrTooLarge)
	}
	*c.work += int64(w)
	return nil
}

// The costs per pixel of the work every node shares. One unit is about
// a nanosecond on a 2020s server core; BenchmarkCosts compares them.
const (
	costNode    = 1000 // per node, whatever its size
	costBuffer  = 2    // making, clearing and clipping a buffer
	costCopy    = 1    // copying one
	costConvert = 9    // converting one between sRGB and linear light
)

// alloc returns a new transparent buffer, charging for it and counting
// it as live.
func (c *evalCtx) alloc(linear bool) (*buffer, error) {
	n := c.pixels()
	if *c.live+n > c.opts.MaxLive {
		return nil, fmt.Errorf("%w: live buffers", ErrTooLarge)
	}
	if err := c.charge(costBuffer); err != nil {
		return nil, err
	}
	c.addLive(n)
	var pix []byte
	if k := len(c.pool); k > 0 {
		pix, c.pool = c.pool[k-1], c.pool[:k-1]
		clear(pix)
	} else {
		pix = make([]byte, c.w*c.h*4)
	}
	return &buffer{pix: pix, linear: linear, sub: image.Rect(0, 0, c.w, c.h)}, nil
}

// scratch counts n pixels of temporary memory as live until the
// returned function is called.
func (c *evalCtx) scratch(n int64) (func(), error) {
	if n < 0 || *c.live+n > c.opts.MaxLive {
		return nil, fmt.Errorf("%w: live buffers", ErrTooLarge)
	}
	if *c.live+n+int64(len(c.pool))*c.pixels() > c.opts.MaxLive {
		c.pool = nil
	}
	c.addLive(n)
	return func() { c.addLive(-n) }, nil
}

// addLive counts n more (or, negative, fewer) live pixels.
func (c *evalCtx) addLive(n int64) {
	if c.live != &c.ownLive {
		*c.live += n
	}
	c.ownLive += n
}

// free stops counting a buffer as live and keeps its pixels for the
// next alloc.
func (c *evalCtx) free(b *buffer) {
	if b != nil && b.pix != nil {
		c.addLive(-c.pixels())
		c.pool = append(c.pool, b.pix)
		b.pix = nil
	}
}

// Apply runs g over src, whose pixels are premultiplied sRGB, and
// returns the result covering the filter region in src's pixel grid
// (pixels outside src count as transparent) and the position of its
// top-left pixel in src. An empty region returns a nil surface and no
// error.
func (g *Graph) Apply(src *gfx.Surface, opts *Options) (dst *gfx.Surface, at image.Point, err error) {
	var o Options
	if opts != nil {
		o = *opts
	}
	if o.Transform == (gfx.Affine{}) {
		o.Transform = gfx.Identity
	}
	if o.MaxPixels <= 0 {
		o.MaxPixels = DefaultMaxPixels
	}
	if o.MaxNodes <= 0 {
		o.MaxNodes = DefaultMaxNodes
	}
	if o.MaxWork <= 0 {
		o.MaxWork = DefaultMaxWork
	}
	if o.MaxLive <= 0 {
		o.MaxLive = DefaultMaxLive
	}
	t := o.Transform
	if t.B != 0 || t.C != 0 || t.A == 0 || t.D == 0 || !finiteAffine(t) {
		return nil, at, fmt.Errorf("%w: transform must scale and translate", ErrInvalid)
	}
	if src == nil {
		return nil, at, fmt.Errorf("%w: nil source", ErrInvalid)
	}
	if len(g.Nodes) == 0 {
		return nil, at, fmt.Errorf("%w: no nodes", ErrInvalid)
	}
	if len(g.Nodes) > o.MaxNodes {
		return nil, at, fmt.Errorf("%w: %d nodes", ErrTooLarge, len(g.Nodes))
	}
	for i := range g.Nodes {
		if g.Nodes[i].Op == nil {
			return nil, at, fmt.Errorf("%w: node %d has no op", ErrInvalid, i)
		}
	}
	reg, ok := pixelRect(g.Region, t, false)
	if !ok {
		return nil, at, fmt.Errorf("%w: region", ErrInvalid)
	}
	if reg.Empty() {
		return nil, at, nil
	}
	if reg.Dx() <= 0 || reg.Dy() <= 0 || float64(reg.Dx())*float64(reg.Dy()) > float64(o.MaxPixels) ||
		float64(reg.Dx())*float64(reg.Dy())*4 > math.MaxInt32 {
		return nil, at, fmt.Errorf("%w: region of %dx%d pixels", ErrTooLarge, reg.Dx(), reg.Dy())
	}
	c := &evalCtx{
		w: reg.Dx(), h: reg.Dy(), origin: reg.Min,
		xf: t.Then(gfx.Translate(-float64(reg.Min.X), -float64(reg.Min.Y))),
		sx: math.Abs(t.A), sy: math.Abs(t.D),
		src: src, opts: o,
	}
	c.work, c.live = &c.own, &c.ownLive
	if o.Work != nil {
		c.work = o.Work
	}
	if o.Live != nil {
		c.live = o.Live
	}
	out, err := c.run(g)
	if o.Live != nil {
		// Everything this Apply counted is released: the result
		// belongs to the caller.
		*o.Live -= c.ownLive
	}
	if err != nil {
		return nil, at, err
	}
	if out.linear {
		if err := c.charge(costConvert); err != nil {
			return nil, at, err
		}
		toSpace(out, false)
	}
	return gfx.NewSurfaceFrom(out.pix, c.w, c.h, c.w*4), reg.Min, nil
}

func finiteAffine(m gfx.Affine) bool {
	for _, v := range [...]float64{m.A, m.B, m.C, m.D, m.E, m.F} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

// pixelRect is the pixel rectangle covering r under t (scale and
// translation), or false for a NaN one. Edges past ±2^29 make it
// invalid too, or with clamp are clamped to that range, so that its
// sides fit an int on 32-bit platforms. Edges
// within 1e-4 of a whole pixel snap to it.
func pixelRect(r gfx.Rect, t gfx.Affine, clamp bool) (image.Rectangle, bool) {
	x0, x1 := t.A*r.X+t.E, t.A*(r.X+r.W)+t.E
	y0, y1 := t.D*r.Y+t.F, t.D*(r.Y+r.H)+t.F
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	const lim = 1 << 29
	for _, v := range [...]*float64{&x0, &x1, &y0, &y1} {
		if math.IsNaN(*v) || (!clamp && math.Abs(*v) > lim) {
			return image.Rectangle{}, false
		}
		*v = math.Max(-lim, math.Min(lim, *v))
	}
	if !(r.W > 0 && r.H > 0) {
		return image.Rectangle{}, true
	}
	const eps = 1e-4
	return image.Rect(int(math.Floor(x0+eps)), int(math.Floor(y0+eps)), int(math.Ceil(x1-eps)), int(math.Ceil(y1-eps))), true
}

// inputs lists the inputs a node reads.
func (n *Node) inputs() []Input {
	switch op := n.Op.(type) {
	case Merge:
		return op.Inputs
	case *Merge:
		return op.Inputs
	}
	switch n.Op.arity() {
	case 1:
		return []Input{n.In}
	case 2:
		return []Input{n.In, n.In2}
	}
	return nil
}

// resolve maps an input to the index of the node whose result it is,
// or to -1 - kind for a standard input.
func resolve(nodes []Node, i int, in Input) int {
	switch in.Kind {
	case SourceGraphic, SourceAlpha, Transparent:
		return -1 - int(in.Kind)
	case Named:
		// An empty name names no result: it reads the previous one.
		for j := i - 1; j >= 0 && in.Name != ""; j-- {
			if nodes[j].Result == in.Name {
				return j
			}
		}
	}
	if i == 0 {
		return -1 - int(SourceGraphic)
	}
	return i - 1
}

func (c *evalCtx) run(g *Graph) (*buffer, error) {
	nodes := g.Nodes
	refs := make([][]int, len(nodes))
	last := make([]int, len(nodes))
	read := make([]bool, len(nodes))
	for i := range nodes {
		ins := nodes[i].inputs()
		if len(ins) > c.opts.MaxNodes {
			return nil, fmt.Errorf("%w: node %d has %d inputs", ErrTooLarge, i, len(ins))
		}
		for _, in := range ins {
			j := resolve(nodes, i, in)
			refs[i] = append(refs[i], j)
			if j >= 0 {
				last[j], read[j] = i, true
			}
		}
	}
	last[len(nodes)-1] = len(nodes)
	results := make([]*buffer, len(nodes))
	subs := make([]image.Rectangle, len(nodes))
	full := image.Rect(0, 0, c.w, c.h)
	for i := range nodes {
		n := &nodes[i]
		if err := c.chargeN(1, costNode); err != nil {
			return nil, err
		}
		// Default subregion: the union of the inputs' subregions, or the
		// region for standard inputs and primitives with no input.
		std := len(refs[i]) == 0
		var union image.Rectangle
		for _, j := range refs[i] {
			if j < 0 {
				std = true
				continue
			}
			union = union.Union(subs[j])
		}
		sub := full
		if !std && !isTile(n.Op) {
			// feTile fills the whole region by default.
			sub = union
		}
		if sr := n.Subregion; sr != (gfx.Rect{}) && !(math.IsNaN(sr.X) && math.IsNaN(sr.Y) && math.IsNaN(sr.W) && math.IsNaN(sr.H)) {
			sub = c.subregion(sr, sub)
		}
		sub = sub.Intersect(full)
		nc := &nodeCtx{node: n, sub: sub}
		for _, j := range refs[i] {
			var b *buffer
			var err error
			switch {
			case j >= 0:
				b = results[j]
			case j == -1-int(SourceGraphic):
				b, err = c.source(false)
			case j == -1-int(SourceAlpha):
				b, err = c.source(true)
			default:
				if c.transparent == nil {
					c.transparent, err = c.alloc(false)
				}
				b = c.transparent
			}
			if err != nil {
				return nil, err
			}
			nc.in = append(nc.in, b)
		}
		out, err := n.Op.eval(c, nc)
		if err != nil {
			return nil, err
		}
		clipTo(out, sub, c.w)
		out.sub = sub
		results[i], subs[i] = out, sub
		if !read[i] && i != len(nodes)-1 {
			// Nothing reads this result.
			c.free(out)
			results[i] = nil
		}
		// Free results no later node reads.
		for _, j := range refs[i] {
			if j >= 0 && last[j] == i && results[j] != out {
				c.free(results[j])
				results[j] = nil
			}
		}
	}
	return results[len(nodes)-1], nil
}

// subregion resolves a subregion in user units, NaN fields taking the
// default def (in pixels), to region-local pixels.
func (c *evalCtx) subregion(sr gfx.Rect, def image.Rectangle) image.Rectangle {
	inv := func(px, scale, off float64) float64 { return (px - off) / scale }
	t := c.xf
	// The default in user units.
	dx0, dx1 := inv(float64(def.Min.X), t.A, t.E), inv(float64(def.Max.X), t.A, t.E)
	dy0, dy1 := inv(float64(def.Min.Y), t.D, t.F), inv(float64(def.Max.Y), t.D, t.F)
	if dx0 > dx1 {
		dx0, dx1 = dx1, dx0
	}
	if dy0 > dy1 {
		dy0, dy1 = dy1, dy0
	}
	r := gfx.Rect{X: dx0, Y: dy0, W: dx1 - dx0, H: dy1 - dy0}
	if !math.IsNaN(sr.X) {
		r.X = sr.X
	}
	if !math.IsNaN(sr.Y) {
		r.Y = sr.Y
	}
	if !math.IsNaN(sr.W) {
		r.W = sr.W
	}
	if !math.IsNaN(sr.H) {
		r.H = sr.H
	}
	p, ok := pixelRect(r, t, true)
	if !ok {
		return image.Rectangle{}
	}
	return p
}

// source returns SourceGraphic or SourceAlpha, made once.
func (c *evalCtx) source(alpha bool) (*buffer, error) {
	if c.sourceGraphic == nil {
		if err := c.charge(costCopy); err != nil {
			return nil, err
		}
		b, err := c.alloc(false)
		if err != nil {
			return nil, err
		}
		r := image.Rect(c.origin.X, c.origin.Y, c.origin.X+c.w, c.origin.Y+c.h).Intersect(image.Rect(0, 0, c.src.W, c.src.H))
		for y := r.Min.Y; y < r.Max.Y; y++ {
			copy(b.pix[((y-c.origin.Y)*c.w+r.Min.X-c.origin.X)*4:], c.src.Pix[y*c.src.Stride+r.Min.X*4:y*c.src.Stride+r.Max.X*4])
		}
		c.sourceGraphic = b
	}
	if !alpha {
		return c.sourceGraphic, nil
	}
	if c.sourceAlpha == nil {
		if err := c.charge(costCopy); err != nil {
			return nil, err
		}
		b, err := c.alloc(false)
		if err != nil {
			return nil, err
		}
		for i := 3; i < len(b.pix); i += 4 {
			b.pix[i] = c.sourceGraphic.pix[i]
		}
		c.sourceAlpha = b
	}
	return c.sourceAlpha, nil
}

// clipTo clears the pixels of b outside r.
func clipTo(b *buffer, r image.Rectangle, w int) {
	h := len(b.pix) / 4 / max(w, 1)
	for y := 0; y < h; y++ {
		row := b.pix[y*w*4 : (y+1)*w*4]
		if y < r.Min.Y || y >= r.Max.Y || r.Empty() {
			clear(row)
			continue
		}
		clear(row[:r.Min.X*4])
		clear(row[r.Max.X*4:])
	}
}

// input returns input k converted to the node's colour space, copying
// only when it must.
func (n *nodeCtx) input(c *evalCtx, k int) (*buffer, error) {
	b := n.in[k]
	if b.linear == n.node.LinearRGB {
		return b, nil
	}
	if err := c.charge(costCopy + costConvert); err != nil {
		return nil, err
	}
	out, err := c.alloc(n.node.LinearRGB)
	if err != nil {
		return nil, err
	}
	copy(out.pix, b.pix)
	out.linear = b.linear
	out.sub = b.sub
	toSpace(out, n.node.LinearRGB)
	return out, nil
}

// release frees a converted input once the op is done with it.
func (n *nodeCtx) release(c *evalCtx, b *buffer) {
	for _, in := range n.in {
		if in == b {
			return
		}
	}
	c.free(b)
}

func isTile(op Op) bool {
	switch op.(type) {
	case Tile, *Tile:
		return true
	}
	return false
}
