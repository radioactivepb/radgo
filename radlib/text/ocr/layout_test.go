package ocr

import (
	"context"
	"errors"
	"image"
	"image/color"
	"math"
	"math/rand"
	"reflect"
	"sort"
	"testing"
)

// paper returns a light page of size w x h.
func paper(w, h int) *image.Gray {
	g := image.NewGray(image.Rect(0, 0, w, h))
	for i := range g.Pix {
		g.Pix[i] = 235
	}
	return g
}

// glyph draws a letter-like shape with 3 px strokes in the box at
// (x, y) of size w x h: a C opening right when upright (h > w), or
// the same C turned 90° counterclockwise (opening up) when w > h.
func drawGlyph(g *image.Gray, x, y, w, h int) {
	for dy := 0; dy < h; dy++ {
		for dx := 0; dx < w; dx++ {
			var on bool
			if h >= w {
				on = dx < 3 || dy < 3 || dy >= h-3
			} else {
				on = dy >= h-3 || dx < 3 || dx >= w-3
			}
			if on {
				g.SetGray(x+dx, y+dy, color.Gray{20})
			}
		}
	}
}

// hLine draws n upright glyphs 10 x 20 at a 16 px pitch from (x, y)
// and returns their ink box.
func hLine(g *image.Gray, x, y, n int) image.Rectangle {
	for k := 0; k < n; k++ {
		drawGlyph(g, x+16*k, y, 10, 20)
	}
	return image.Rect(x, y, x+16*(n-1)+10, y+20)
}

// vLine draws n turned glyphs 20 x 10 at a 16 px pitch down from
// (x, y) and returns their ink box.
func vLine(g *image.Gray, x, y, n int) image.Rectangle {
	for k := 0; k < n; k++ {
		drawGlyph(g, x, y+16*k, 20, 10)
	}
	return image.Rect(x, y, x+20, y+16*(n-1)+10)
}

// drawingPage is a synthetic drawing: a frame, a long wire, a
// three-line horizontal note, a two-line vertical label, a lone
// horizontal label and a lone character.
func drawingPage() (*image.Gray, []Block) {
	g := paper(900, 700)
	for x := 5; x < 895; x++ { // frame (too big to be text)
		for _, y := range []int{5, 6, 693, 694} {
			g.SetGray(x, y, color.Gray{0})
		}
	}
	for y := 5; y < 695; y++ {
		for _, x := range []int{5, 6, 893, 894} {
			g.SetGray(x, y, color.Gray{0})
		}
	}
	for x := 40; x < 860; x++ { // a wire
		g.SetGray(x, 600, color.Gray{0})
		g.SetGray(x, 601, color.Gray{0})
	}
	n1, n2, n3 := hLine(g, 50, 50, 6), hLine(g, 50, 82, 6), hLine(g, 50, 114, 4)
	v1, v2 := vLine(g, 600, 100, 7), vLine(g, 632, 100, 5)
	lone := hLine(g, 300, 400, 3)
	one := hLine(g, 500, 500, 1)
	want := []Block{
		{Bounds: n1.Union(n2).Union(n3), Dir: Horizontal, Lines: []LineBox{{n1, 20}, {n2, 20}, {n3, 20}}},
		{Bounds: v1.Union(v2), Dir: Vertical, Lines: []LineBox{{v1, 20}, {v2, 20}}},
		{Bounds: lone, Dir: Horizontal, Lines: []LineBox{{lone, 20}}},
		{Bounds: one, Dir: Horizontal, Lines: []LineBox{{one, 20}}},
	}
	return g, want
}

func TestFindText(t *testing.T) {
	g, want := drawingPage()
	got, err := FindText(context.Background(), g, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("FindText:\n got %+v\nwant %+v", got, want)
	}
}

func TestFindTextSubImage(t *testing.T) {
	g, want := drawingPage()
	parent := paper(1000, 800)
	off := image.Pt(37, 21)
	for y := 0; y < 700; y++ {
		copy(parent.Pix[(y+off.Y)*parent.Stride+off.X:], g.Pix[y*g.Stride:(y+1)*g.Stride])
	}
	sub := parent.SubImage(image.Rect(off.X, off.Y, off.X+900, off.Y+700))
	got, err := FindText(context.Background(), sub, nil)
	if err != nil {
		t.Fatal(err)
	}
	for bi := range want {
		want[bi].Bounds = want[bi].Bounds.Add(off)
		for li := range want[bi].Lines {
			want[bi].Lines[li].Bounds = want[bi].Lines[li].Bounds.Add(off)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("FindText on a SubImage:\n got %+v\nwant %+v", got, want)
	}
	// a non-Gray image goes through the generic path
	rgba := image.NewRGBA(g.Rect)
	for y := 0; y < 700; y++ {
		for x := 0; x < 900; x++ {
			rgba.Set(x, y, g.GrayAt(x, y))
		}
	}
	got, err = FindText(context.Background(), rgba, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, want0 := drawingPage(); !reflect.DeepEqual(got, want0) {
		t.Fatalf("FindText on RGBA:\n got %+v\nwant %+v", got, want0)
	}
}

// Text turned the other way (clockwise) is found the same way.
func TestFindTextVerticalBothWays(t *testing.T) {
	g := paper(200, 200)
	for k := 0; k < 5; k++ { // C turned clockwise: opening down
		x, y := 50, 30+16*k
		for dy := 0; dy < 10; dy++ {
			for dx := 0; dx < 20; dx++ {
				if dy < 3 || dx < 3 || dx >= 17 {
					g.SetGray(x+dx, y+dy, color.Gray{20})
				}
			}
		}
	}
	got, err := FindText(context.Background(), g, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := image.Rect(50, 30, 70, 30+16*4+10)
	want := []Block{{Bounds: r, Dir: Vertical, Lines: []LineBox{{r, 20}}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

// Small marks join the line they sit on: the dot of an i and a
// trailing period.
func TestFindTextMarks(t *testing.T) {
	g := paper(200, 80)
	r := hLine(g, 20, 30, 4)
	for y := 22; y < 25; y++ { // dot above the second glyph
		for x := 37; x < 40; x++ {
			g.SetGray(x, y, color.Gray{20})
		}
	}
	for y := 47; y < 50; y++ { // period after the line
		for x := 88; x < 91; x++ {
			g.SetGray(x, y, color.Gray{20})
		}
	}
	got, err := FindText(context.Background(), g, nil)
	if err != nil {
		t.Fatal(err)
	}
	r = r.Union(image.Rect(37, 22, 40, 25)).Union(image.Rect(88, 47, 91, 50))
	want := []Block{{Bounds: r, Dir: Horizontal, Lines: []LineBox{{r, 20}}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestFindTextEmptyAndBad(t *testing.T) {
	ctx := context.Background()
	if b, err := FindText(ctx, paper(50, 50), nil); err != nil || b != nil {
		t.Errorf("blank page: %v, %v", b, err)
	}
	if b, err := FindText(ctx, image.NewGray(image.Rectangle{}), nil); err != nil || b != nil {
		t.Errorf("empty image: %v, %v", b, err)
	}
	if _, err := FindText(ctx, nil, nil); err == nil {
		t.Error("nil image: no error")
	}
	if _, err := FindText(ctx, (*image.Gray)(nil), nil); err == nil {
		t.Error("typed nil image: no error")
	}
	if _, err := FindText(ctx, &image.Gray{Rect: image.Rect(0, 0, 10, 10), Stride: 10}, nil); err == nil {
		t.Error("malformed image: no error")
	}
	if _, err := FindText(ctx, paper(100, 100), &Options{MaxPixels: 9999}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("over MaxPixels: %v", err)
	}
	if _, err := FindText(ctx, hugeImage{image.Rect(0, 0, math.MaxInt32, math.MaxInt32)}, nil); !errors.Is(err, ErrTooLarge) {
		t.Errorf("huge bounds: %v", err)
	}
}

func TestFindTextContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	g, _ := drawingPage()
	if _, err := FindText(ctx, g, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("FindText: %v, want context.Canceled", err)
	}
	e := standInEngine(t, Options{})
	if _, err := e.Recognize(ctx, g); !errors.Is(err, context.Canceled) {
		t.Errorf("Recognize: %v, want context.Canceled", err)
	}
}

// combPage is hostile input: rows of 1 px bars, each as tall as the
// largest text, 2 px apart, so every bar is near hundreds of others.
func combPage(w, h int) *image.Gray {
	g := paper(w, h)
	for y0 := 0; y0+250 <= h; y0 += 260 {
		for x := 0; x < w; x += 2 {
			for y := y0; y < y0+250; y++ {
				g.Pix[y*g.Stride+x] = 0
			}
		}
	}
	return g
}

func TestWorkBudget(t *testing.T) {
	ctx := context.Background()
	g, _ := drawingPage()
	if _, err := FindText(ctx, g, &Options{MaxWork: 50}); !errors.Is(err, ErrWorkBudget) {
		t.Errorf("tiny MaxWork: %v, want ErrWorkBudget", err)
	}
	comb := combPage(2000, 520)
	if _, err := FindText(ctx, comb, &Options{MaxWork: 1 << 20}); !errors.Is(err, ErrWorkBudget) {
		t.Errorf("comb, FindText: %v, want ErrWorkBudget", err)
	}
	e := standInEngine(t, Options{MaxWork: 1 << 20})
	if _, err := e.Recognize(ctx, comb); !errors.Is(err, ErrWorkBudget) {
		t.Errorf("comb, Recognize: %v, want ErrWorkBudget", err)
	}
}

// work runs FindText's steps by hand and returns the work spent.
func layoutWork(t *testing.T, g *image.Gray) int {
	f := &finder{ctx: context.Background(), minH: 6, maxH: 200, max: math.MaxInt}
	p := newPage(g)
	if _, err := f.findLines(p); err != nil {
		t.Fatal(err)
	}
	if _, err := f.findLines(transpose(p)); err != nil {
		t.Fatal(err)
	}
	return f.work
}

// A dense page of text costs work in proportion to its size: the row
// strips keep the line finder from comparing every shape on a column
// with every other.
func TestWorkLinear(t *testing.T) {
	page := func(rows int) *image.Gray {
		g := paper(1700, rows*32+20)
		for r := 0; r < rows; r++ {
			for c := 0; c < 10; c++ {
				hLine(g, 10+c*168, 10+r*32, 9)
			}
		}
		return g
	}
	w1, w4 := layoutWork(t, page(25)), layoutWork(t, page(100))
	t.Logf("work: %d for 2250 glyphs, %d for 9000", w1, w4)
	if w4 > 5*w1 {
		t.Errorf("work grew from %d to %d for 4 times the text", w1, w4)
	}
	if w4 > DefaultMaxWork/100 {
		t.Errorf("9000 glyphs took %d work, over 1%% of DefaultMaxWork", w4)
	}
}

func TestDirectionString(t *testing.T) {
	for d, s := range map[Direction]string{Horizontal: "horizontal", Vertical: "vertical", 7: "Direction(7)"} {
		if d.String() != s {
			t.Errorf("%d: %q, want %q", d, d.String(), s)
		}
	}
}

// The strip-indexed finder groups the same components into the same
// lines as the old quadratic scan.
func TestFindLinesMatchesReference(t *testing.T) {
	e := standInEngine(t, Options{})
	rng := rand.New(rand.NewSource(73))
	imgs := []*image.Gray{textImage(image.Rect(0, 0, 130, 40))}
	if g, _ := drawingPage(); true {
		imgs = append(imgs, g)
	}
	for k := 0; k < 60; k++ {
		g := paper(300, 200)
		for n := rng.Intn(80); n > 0; n-- {
			w, h := 1+rng.Intn(14), 1+rng.Intn(30)
			drawGlyph(g, rng.Intn(300-w), rng.Intn(200-h), w, h)
		}
		imgs = append(imgs, g)
	}
	norm := func(ls []lineGroup) [][]int {
		var out [][]int
		for _, l := range ls {
			c := append([]int(nil), l.comps...)
			sort.Ints(c)
			out = append(out, c)
		}
		sort.Slice(out, func(a, b int) bool { return out[a][0] < out[b][0] })
		return out
	}
	for k, g := range imgs {
		p := newPage(g)
		f := &finder{ctx: context.Background(), minH: e.o.MinHeight, maxH: e.o.MaxHeight, max: math.MaxInt}
		got, err := f.findLines(p)
		if err != nil {
			t.Fatal(err)
		}
		want := refFindLines(e, p)
		if !reflect.DeepEqual(norm(got), norm(want)) {
			t.Fatalf("image %d: lines %v, reference %v", k, norm(got), norm(want))
		}
	}
}

// refFindLines is the builtin engine's line finder as it was before #73 (the
// quadratic scan), kept to check that the strip-indexed finder groups
// the same components. Two changes make it deterministic, as the new
// finder is: ties in x sort by component index, and groups are taken in
// the order of their leftmost component instead of map order.
func refFindLines(e *builtin, p *page) []lineGroup {
	minH, maxH := e.o.MinHeight, e.o.MaxHeight*1.4
	// "tall" components: letters and digits of plausible size
	var tall []int
	for i, c := range p.comps {
		h := float64(c.h())
		if c.n < 4 || h < minH || h > maxH || float64(c.w()) > 3*maxH {
			continue
		}
		tall = append(tall, i)
	}
	sort.Slice(tall, func(a, b int) bool {
		if p.comps[tall[a]].x0 != p.comps[tall[b]].x0 {
			return p.comps[tall[a]].x0 < p.comps[tall[b]].x0
		}
		return tall[a] < tall[b]
	})
	parent := make(map[int]int, len(tall))
	var find func(int) int
	find = func(x int) int {
		if parent[x] != x {
			parent[x] = find(parent[x])
		}
		return parent[x]
	}
	for _, i := range tall {
		parent[i] = i
	}
	// link each component to the nearest compatible one on its right
	for ai, i := range tall {
		a := p.comps[i]
		ha := float64(a.h())
		best, bestGap := -1, math.Inf(1)
		for _, j := range tall[ai+1:] {
			b := p.comps[j]
			if float64(b.x0-a.x1) > 1.6*ha {
				break
			}
			hb := float64(b.h())
			if hb > 2.2*ha || ha > 2.2*hb {
				continue
			}
			// vertical overlap of at least half the smaller height
			ov := float64(min(a.y1, b.y1) - max(a.y0, b.y0))
			if ov < 0.5*math.Min(ha, hb) {
				continue
			}
			gap := float64(b.x0 - a.x1)
			if gap < -0.3*math.Min(float64(a.w()), float64(b.w())) {
				// heavily overlapping in x: stacked, not side by side
				if ov < 0.8*math.Min(ha, hb) {
					continue
				}
			}
			if gap < bestGap {
				best, bestGap = j, gap
			}
		}
		if best >= 0 {
			parent[find(i)] = find(best)
		}
	}
	groupOf := map[int]*lineGroup{}
	var groups []*lineGroup
	for _, i := range tall {
		r := find(i)
		g := groupOf[r]
		if g == nil {
			g = &lineGroup{}
			groupOf[r] = g
			groups = append(groups, g)
		}
		g.comps = append(g.comps, i)
	}
	var lines []lineGroup
	used := make([]bool, len(p.comps))
	for _, g := range groups {
		// cap height and baseline from the taller half of the components
		hs := make([]float64, len(g.comps))
		for k, i := range g.comps {
			hs[k] = float64(p.comps[i].h())
		}
		sort.Float64s(hs)
		ref := hs[len(hs)*2/3]
		var tops, bots []float64
		for _, i := range g.comps {
			c := p.comps[i]
			if float64(c.h()) >= 0.75*ref && float64(c.h()) <= 1.3*ref {
				tops = append(tops, float64(c.y0))
				bots = append(bots, float64(c.y1))
			}
		}
		if len(tops) == 0 {
			continue
		}
		sort.Float64s(tops)
		sort.Float64s(bots)
		g.capTop, g.base = tops[len(tops)/2], bots[len(bots)/2]
		g.capH = g.base - g.capTop
		if g.capH < e.o.MinHeight || g.capH > e.o.MaxHeight {
			continue
		}
		for _, i := range g.comps {
			used[i] = true
		}
		lines = append(lines, *g)
	}
	// attach small marks (dots, commas, hyphens, accents, the parts of
	// i j : ; = " %) to the line whose band and span contain them
	for i, c := range p.comps {
		if used[i] || c.n < 2 {
			continue
		}
		cy := float64(c.y0+c.y1) / 2
		best, bestD := -1, math.Inf(1)
		for li := range lines {
			l := &lines[li]
			if float64(c.h()) > 1.2*l.capH || float64(c.w()) > 1.5*l.capH {
				continue
			}
			if cy < l.capTop-0.35*l.capH || cy > l.base+0.45*l.capH {
				continue
			}
			lx0, lx1 := math.Inf(1), math.Inf(-1)
			for _, k := range l.comps {
				lx0 = math.Min(lx0, float64(p.comps[k].x0))
				lx1 = math.Max(lx1, float64(p.comps[k].x1))
			}
			d := math.Max(0, math.Max(lx0-float64(c.x1), float64(c.x0)-lx1))
			if d > 1.0*l.capH {
				continue
			}
			if d < bestD {
				best, bestD = li, d
			}
		}
		if best >= 0 {
			lines[best].comps = append(lines[best].comps, i)
			used[i] = true
		}
	}
	for li := range lines {
		l := &lines[li]
		l.x0, l.y0, l.x1, l.y1 = p.w, p.h, 0, 0
		for _, i := range l.comps {
			c := p.comps[i]
			l.x0, l.y0 = min(l.x0, c.x0), min(l.y0, c.y0)
			l.x1, l.y1 = max(l.x1, c.x1), max(l.y1, c.y1)
		}
	}
	return lines
}

// TestFindTextStackedLines checks that blocks with more lines than
// characters a line keep their direction: in a stack of horizontal
// lines the characters also link into columns (and the lines of a
// vertical block into rows), which must not turn the block.
func TestFindTextStackedLines(t *testing.T) {
	sizes := [][2]int{{2, 1}, {3, 2}, {4, 2}, {5, 3}, {8, 6}, {10, 3}, {12, 8}, {6, 3}, {8, 5}, {3, 7}}
	for _, nm := range sizes {
		n, m := nm[0], nm[1]
		for _, pitch := range []int{26, 30, 33, 36} { // 1.3-1.8 x the 20 px cap height
			for _, d := range []Direction{Horizontal, Vertical} {
				if d == Vertical && m == 1 {
					continue // one character is always Horizontal
				}
				g := paper(60+36*n+16*m, 60+36*n+16*m)
				want := Block{Dir: d}
				for k := 0; k < n; k++ {
					var r image.Rectangle
					if d == Horizontal {
						r = hLine(g, 30, 30+pitch*k, m)
					} else {
						r = vLine(g, 30+pitch*k, 30, m)
					}
					want.Bounds = want.Bounds.Union(r)
					want.Lines = append(want.Lines, LineBox{r, 20})
				}
				got, err := FindText(context.Background(), g, nil)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, []Block{want}) {
					t.Errorf("%d %v lines x %d chars, pitch %d:\n got %+v\nwant %+v", n, d, m, pitch, got, want)
				}
			}
		}
	}
}
