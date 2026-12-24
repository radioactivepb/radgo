package paint

import (
	"image"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// shape is the coverage of a drawing in device pixels, in one of these
// forms: a rectangle that is covered fully, a table with the coverage of
// each pixel, the same table in the atlas, or runs.
type shape struct {
	form form
	box  image.Rectangle // nothing outside is covered

	runs []run   // top to bottom, left to right
	cov  []uint8 // of the runs

	pix    []uint8 // the table: rows of box
	stride int

	atlas device.Texture // of the table in it
	first uint32         // where (box.Min) is there, see device.At
}

type form uint8

const (
	runsForm form = iota
	rectForm
	tableForm
	atlasForm
	lcdForm // a table with three coverages a pixel; only drawn
)

// run is a part of a row.
type run struct {
	y, x0, x1 int32
	at        int32 // of the coverage in cov, or -1 if it is full
}

func (s *shape) reset() {
	*s = shape{runs: s.runs[:0], cov: s.cov[:0]}
}

func (s *shape) setRect(r image.Rectangle) {
	s.reset()
	s.form, s.box = rectForm, r
}

// add adds a run. A nil cov is full coverage.
func (s *shape) add(y, x0, x1 int, cov []uint8) {
	s.grow(y, x0, x1)
	at := int32(-1)
	if cov != nil {
		at = int32(len(s.cov))
		s.cov = append(s.cov, cov...)
	}
	s.runs = append(s.runs, run{int32(y), int32(x0), int32(x1), at})
}

func (s *shape) grow(y, x0, x1 int) {
	if len(s.runs) == 0 {
		s.box = image.Rect(x0, y, x1, y+1)
		return
	}
	s.box.Min.X, s.box.Max.X = min(s.box.Min.X, x0), max(s.box.Max.X, x1)
	s.box.Max.Y = y + 1
}

// clip is the coverage of a clip path. It never changes, so that saved
// states can share it.
type clip struct {
	shape
	rows []int32 // for each row of box, and one more, its first run
}

// newClip makes a clip of runs, which it copies. It returns nil if they
// cover all of their box.
func newClip(s *shape) *clip {
	full := len(s.runs) == s.box.Dy()
	for _, r := range s.runs {
		full = full && r.at < 0 && int(r.x0) == s.box.Min.X && int(r.x1) == s.box.Max.X
	}
	if full {
		return nil
	}
	c := &clip{shape: shape{box: s.box, runs: append([]run(nil), s.runs...), cov: append([]uint8(nil), s.cov...)}}
	c.rows = make([]int32, c.box.Dy()+1)
	k := 0
	for i := range c.rows {
		for k < len(c.runs) && int(c.runs[k].y) < c.box.Min.Y+i {
			k++
		}
		c.rows[i] = int32(k)
	}
	return c
}

// row returns the runs of row y.
func (c *clip) row(y int) []run {
	if i := y - c.box.Min.Y; i >= 0 && i < len(c.rows)-1 {
		return c.runs[c.rows[i]:c.rows[i+1]]
	}
	return nil
}

// cut sets s to the part of o inside c, with the coverages multiplied.
func (s *shape) cut(o *shape, c *clip) {
	s.reset()
	if o.form == tableForm {
		s.cutTable(o, c)
		return
	}
	if o.form == rectForm {
		b := o.box.Intersect(c.box)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			s.overlap(o, run{int32(y), int32(b.Min.X), int32(b.Max.X), -1}, c, c.row(y))
		}
		return
	}
	y, left := int32(-1<<31), []run(nil)
	for _, r := range o.runs {
		if r.y != y {
			y, left = r.y, c.row(int(r.y))
		}
		left = s.overlap(o, r, c, left)
	}
}

// overlap adds the parts of r, a run of o, that lie in the runs of c. It
// returns those that the next run of the row may lie in.
func (s *shape) overlap(o *shape, r run, c *clip, in []run) []run {
	for len(in) > 0 && in[0].x1 <= r.x0 {
		in = in[1:]
	}
	for _, q := range in {
		if q.x0 >= r.x1 {
			break
		}
		x0, x1 := max(q.x0, r.x0), min(q.x1, r.x1)
		var a, b []uint8
		if r.at >= 0 {
			a = o.cov[r.at+x0-r.x0:][:x1-x0]
		}
		if q.at >= 0 {
			b = c.cov[q.at+x0-q.x0:][:x1-x0]
		}
		if a == nil {
			a, b = b, nil
		}
		s.add(int(r.y), int(x0), int(x1), a)
		if b != nil {
			d := s.cov[len(s.cov)-len(b):]
			for i, k := range b {
				d[i] = mul255(d[i], k)
			}
		}
	}
	return in
}

func (s *shape) cutTable(o *shape, c *clip) {
	s.form, s.box = tableForm, o.box.Intersect(c.box)
	w := s.box.Dx()
	if n := w * s.box.Dy(); cap(s.cov) < n {
		s.cov = make([]uint8, n)
	} else {
		s.cov = s.cov[:n]
		clear(s.cov)
	}
	s.pix, s.stride = s.cov, w
	for y := s.box.Min.Y; y < s.box.Max.Y; y++ {
		dst := s.pix[(y-s.box.Min.Y)*w:][:w]
		src := o.pix[(y-o.box.Min.Y)*o.stride+s.box.Min.X-o.box.Min.X:][:w]
		for _, q := range c.row(y) {
			x0, x1 := max(int(q.x0), s.box.Min.X), min(int(q.x1), s.box.Max.X)
			if x0 >= x1 {
				continue
			}
			d, v := dst[x0-s.box.Min.X:x1-s.box.Min.X], src[x0-s.box.Min.X:]
			if q.at < 0 {
				copy(d, v)
				continue
			}
			for i, k := range c.cov[int(q.at)+x0-int(q.x0):][:x1-x0] {
				d[i] = mul255(v[i], k)
			}
		}
	}
}

// mul255 returns a*b/255, rounded, as gfx does.
func mul255(a, b uint8) uint8 {
	t := uint32(a)*uint32(b) + 128
	return uint8((t + t>>8) >> 8)
}

// builder splits runs into rectangles: some that are covered fully, and
// some with a table for the edges.
type builder struct {
	solid []rect
	edges []edge

	segs                 []segment
	openSolid, nextSolid []rect
	openEdges, nextEdges []edge
	solidSeen, edgesSeen int // of the open ones, in this row
	y                    int32
}

type rect struct{ x0, y0, x1, y1 int32 }

// segment is a stretch of runs without gaps in one row, drawn from a table.
type segment struct {
	y, x0, x1 int32
	from, to  int32 // runs
	next      int32 // segment of the same edge in the next row, or -1
}

// edge is a rectangle whose coverage is in a table.
type edge struct {
	rect
	first, last int32 // segments
	covered     int32 // pixels in them
}

const (
	// Full runs of fewer pixels go into the table of the edge beside them.
	shortRun = 16
	// Shapes with a smaller box get one table.
	smallBox = 1024
)

func (b *builder) build(s *shape) {
	b.solid, b.edges, b.segs = b.solid[:0], b.edges[:0], b.segs[:0]
	if len(s.runs) == 0 {
		return
	}
	small := s.box.Dx()*s.box.Dy() <= smallBox
	b.y = s.runs[0].y
	for i := 0; i < len(s.runs); {
		r := s.runs[i]
		if r.y != b.y {
			b.nextRow(r.y)
		}
		// Find the runs that touch, up to a long one.
		j, x1, edges := i, r.x0, false
		for j < len(s.runs) {
			q := s.runs[j]
			if q.y != r.y || q.x0 != x1 || q.at < 0 && q.x1-q.x0 >= shortRun && !small {
				break
			}
			edges = edges || q.at >= 0
			x1 = q.x1
			j++
		}
		if !edges {
			b.addSolid(rect{r.x0, r.y, r.x1, r.y + 1})
			i++
			continue
		}
		b.addEdge(segment{y: r.y, x0: r.x0, x1: x1, from: int32(i), to: int32(j), next: -1}, small)
		i = j
	}
	b.nextRow(b.y)
	b.nextRow(b.y)
}

// nextRow finishes what the row that ends has not continued.
func (b *builder) nextRow(y int32) {
	b.solid = append(b.solid, b.openSolid[b.solidSeen:]...)
	b.edges = append(b.edges, b.openEdges[b.edgesSeen:]...)
	b.openSolid, b.nextSolid = b.nextSolid, b.openSolid[:0]
	b.openEdges, b.nextEdges = b.nextEdges, b.openEdges[:0]
	b.solidSeen, b.edgesSeen = 0, 0
	b.y = y
}

func (b *builder) addSolid(r rect) {
	for b.solidSeen < len(b.openSolid) {
		o := b.openSolid[b.solidSeen]
		if o.x0 > r.x0 {
			break
		}
		b.solidSeen++
		if o.x0 == r.x0 && o.x1 == r.x1 && o.y1 == r.y0 {
			o.y1 = r.y1
			b.nextSolid = append(b.nextSolid, o)
			return
		}
		b.solid = append(b.solid, o)
	}
	b.nextSolid = append(b.nextSolid, r)
}

func (b *builder) addEdge(g segment, small bool) {
	n := int32(len(b.segs))
	b.segs = append(b.segs, g)
	for b.edgesSeen < len(b.openEdges) {
		o := b.openEdges[b.edgesSeen]
		q := b.segs[o.last]
		if q.x0 > g.x1+2 {
			break
		}
		b.edgesSeen++
		x0, x1, covered := min(o.x0, g.x0), max(o.x1, g.x1), o.covered+g.x1-g.x0
		if o.y1 == g.y && q.x1+2 >= g.x0 && (small || (x1-x0)*(g.y+1-o.y0) <= 2*covered+64) {
			b.segs[o.last].next = n
			b.nextEdges = append(b.nextEdges, edge{rect{x0, o.y0, x1, g.y + 1}, o.first, n, covered})
			return
		}
		b.edges = append(b.edges, o)
	}
	b.nextEdges = append(b.nextEdges, edge{rect{g.x0, g.y, g.x1, g.y + 1}, n, n, g.x1 - g.x0})
}

// table writes the coverage of e, an edge of s, to dst.
func (b *builder) table(s *shape, e edge, dst []uint8) {
	clear(dst)
	w := e.x1 - e.x0
	for i := e.first; i >= 0; i = b.segs[i].next {
		g := b.segs[i]
		for _, r := range s.runs[g.from:g.to] {
			d := dst[(r.y-e.y0)*w+r.x0-e.x0:][:r.x1-r.x0]
			if r.at >= 0 {
				copy(d, s.cov[r.at:])
				continue
			}
			for k := range d {
				d[k] = 255
			}
		}
	}
}
