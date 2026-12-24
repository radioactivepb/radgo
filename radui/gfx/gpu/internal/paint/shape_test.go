package paint

import (
	"bytes"
	"image"
	"math/rand/v2"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// flat returns the coverage of s for each pixel of r.
func flat(s *shape, r image.Rectangle) []uint8 {
	out := make([]uint8, r.Dx()*r.Dy())
	row := func(y, x0, x1 int) []uint8 { return out[(y-r.Min.Y)*r.Dx()+x0-r.Min.X:][:x1-x0] }
	fill := func(d []uint8) {
		for i := range d {
			d[i] = 255
		}
	}
	for y := s.box.Min.Y; y < s.box.Max.Y; y++ {
		switch s.form {
		case rectForm:
			fill(row(y, s.box.Min.X, s.box.Max.X))
		case tableForm:
			copy(row(y, s.box.Min.X, s.box.Max.X), s.pix[(y-s.box.Min.Y)*s.stride:])
		}
	}
	for _, q := range s.runs {
		if d := row(int(q.y), int(q.x0), int(q.x1)); q.at < 0 {
			fill(d)
		} else {
			copy(d, s.cov[q.at:])
		}
	}
	return out
}

// The rectangles of a shape have its coverage, and add up to it: none
// covers a pixel that another one covers too.
func TestBuild(t *testing.T) {
	var z gfx.Rasterizer
	var b builder
	var s shape
	pixels, sent := 0, 0
	for seed := range uint64(500) {
		w, h := 30+int(seed%7)*40, 20+int(seed%5)*30
		g := newGen(seed, w, h)
		all := image.Rect(0, 0, w, h)
		s.reset()
		z.Runs(g.path(), gfx.Identity, 0.1, all, all, s.add)
		b.build(&s)
		got := make([]uint8, w*h)
		put := func(r rect, at func(x, y int32) uint8) {
			for y := r.y0; y < r.y1; y++ {
				for x := r.x0; x < r.x1; x++ {
					k := at(x, y)
					if i := int(y)*w + int(x); k != 0 && got[i] != 0 {
						t.Fatalf("seed %d: (%d,%d) is covered twice", seed, x, y)
					} else if k != 0 {
						got[i] = k
					}
				}
			}
		}
		for _, r := range b.solid {
			put(r, func(x, y int32) uint8 { return 255 })
		}
		for _, e := range b.edges {
			n := (e.x1 - e.x0) * (e.y1 - e.y0)
			table := bytes.Repeat([]uint8{77}, int(n))
			b.table(&s, e, table)
			put(e.rect, func(x, y int32) uint8 { return table[(y-e.y0)*(e.x1-e.x0)+x-e.x0] })
			sent += int(n)
		}
		if !bytes.Equal(got, flat(&s, all)) {
			t.Fatalf("seed %d: the rectangles are another shape", seed)
		}
		pixels += w * h
	}
	if t.Logf("%d bytes for %d pixels", sent, pixels); sent > pixels/4 {
		t.Error("too many")
	}
	s.reset()
	s.runs = append(s.runs, run{3, 5, 40, -1}, run{4, 5, 40, -1}, run{6, 5, 40, -1})
	if b.build(&s); len(b.solid) != 2 || len(b.edges) != 0 {
		t.Errorf("rows 3, 4 and 6 became %v and %v", b.solid, b.edges)
	}
}

// A clip multiplies the coverage of each form of shape.
func TestCut(t *testing.T) {
	const w, h = 90, 70
	all := image.Rect(0, 0, w, h)
	var z gfx.Rasterizer
	runs := func(p *gfx.Path) *shape {
		s := new(shape)
		z.Runs(p, gfx.Identity, 0.1, all, all, s.add)
		return s
	}
	for seed := range uint64(300) {
		g := newGen(seed, w, h)
		a := runs(g.path())
		c := newClip(a)
		if c == nil {
			if a.setRect(a.box); len(flat(a, all)) == 0 {
				t.Fatal("no pixels")
			}
			continue
		}
		if !bytes.Equal(flat(&c.shape, all), flat(a, all)) {
			t.Fatalf("seed %d: the clip isn't the shape it was made of", seed)
		}
		r := rand.New(rand.NewPCG(seed, 1))
		box := image.Rect(r.IntN(w), r.IntN(h), r.IntN(w), r.IntN(h))
		square, table := new(shape), new(shape)
		square.setRect(box)
		table.form, table.box, table.stride = tableForm, box, box.Dx()+5
		table.pix = make([]uint8, table.stride*box.Dy())
		for i := range table.pix {
			table.pix[i] = uint8(r.IntN(256))
		}
		for i, o := range []*shape{runs(g.path()), square, table} {
			want := flat(o, all)
			for i, k := range flat(a, all) {
				want[i] = mul255(want[i], k)
			}
			var got shape
			got.cut(o, c)
			if !bytes.Equal(flat(&got, all), want) {
				t.Fatalf("seed %d: form %d is wrong", seed, i)
			}
			if !got.box.In(o.box) {
				t.Fatalf("seed %d: cut to %v, more than %v", seed, got.box, o.box)
			}
		}
	}
}
