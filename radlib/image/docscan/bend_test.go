package docscan

import (
	"bytes"
	"image"
	"math"
	"runtime"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// The sheet of these tests is 11x17 inches.
const bentW, bentH = 431.8, 279.4

func crest(x, dir, height, reach float64) crease { return crease{height, x, 0.5, dir, reach} }

var paperBends = map[string]paperBend{
	"curl along":  {Curl: 1},
	"curl across": {Curl: 1, CurlDir: 90},
	"fold":        {Folds: [2]crease{crest(.5, 0, 1, 90)}},
	"fold across": {Folds: [2]crease{crest(.5, 90, 1, 70)}},
	"two folds":   {Folds: [2]crease{crest(.33, 0, 1, 60), crest(.66, 0, 1, 60)}},
	"cross folds": {Folds: [2]crease{crest(.5, 0, 1, 80), crest(.5, 90, .7, 60)}},
	"slant fold":  {Folds: [2]crease{crest(.6, 25, 1, 80)}},
}

// plot is a line drawing in mm.
type plot struct {
	level, upright [][3]float64 // place across, from, to
	arches         [][4]float64 // y of the ends, from x, to x, and how high it rises
	posts          [][4]float64 // the same upright: x, from y, to y, bulge to the right
	slants         [][4]float64 // y at the left, from x, to x, and how much lower the right end is
}

func (p plot) at(u, v float64) bool {
	const hw = 0.25 // half the width of a line
	on := func(ls [][3]float64, along, across float64) bool {
		return slices.ContainsFunc(ls, func(l [3]float64) bool {
			return math.Abs(across-l[0]) <= hw && along >= l[1]-hw && along <= l[2]+hw
		})
	}
	bowed := func(ls [][4]float64, along, across, sign float64) bool {
		return slices.ContainsFunc(ls, func(l [4]float64) bool {
			if along < l[1] || along > l[2] {
				return false
			}
			x := (2*along - l[1] - l[2]) / (l[2] - l[1])
			return math.Abs(across-l[0]-sign*l[3]*(1-x*x)) <= hw
		})
	}
	if slices.ContainsFunc(p.slants, func(l [4]float64) bool {
		return u >= l[1] && u <= l[2] && math.Abs(v-l[0]-l[3]*(u-l[1])/(l[2]-l[1])) <= hw
	}) {
		return true
	}
	return on(p.level, u, v) || on(p.upright, v, u) || bowed(p.arches, u, v, -1) || bowed(p.posts, v, u, 1)
}

// box adds a rectangle in mm from the sheet's sides.
func (p plot) box(in float64) plot {
	p.level = append(slices.Clone(p.level), [3]float64{in, in, bentW - in}, [3]float64{bentH - in, in, bentW - in})
	p.upright = append(slices.Clone(p.upright), [3]float64{in, in, bentH - in}, [3]float64{bentW - in, in, bentH - in})
	return p
}

// gridPlot is a plan of level and upright lines in a frame.
func gridPlot() plot {
	var p plot
	for i := range 5 {
		p.level = append(p.level, [3]float64{50 + 45*float64(i), 60, 370})
		p.upright = append(p.upright, [3]float64{75 + 70*float64(i), 40, 240})
	}
	return p.box(8)
}

// bentScene is a phone photo of p on paper bent by b, which moves it by up
// to mm.
func bentScene(p plot, b paperBend, mm, tilt, pan float64) scene {
	b.Shift = mm
	s := scene{W: 1500, H: 1125, SheetW: bentW, SheetH: bentH, Fill: .85, Tilt: tilt, Pan: pan, Draw: p.at, Bend: b, Noise: 3, Seed: 5}
	s.defaults()
	return s
}

// options gives Process the sheet's true corners and shape.
func (s scene) options(unbend bool) *Options {
	q := s.corners()
	return &Options{Corners: &q, Aspect: s.SheetW / s.SheetH, Unbend: unbend}
}

func process(t *testing.T, img image.Image, o *Options) *Result {
	t.Helper()
	res, err := Process(img, o)
	if err != nil {
		t.Fatal(err)
	}
	if res.Unbent && res.LooksBent || res.Unbent != (res.bend != nil) {
		t.Fatalf("Unbent %v, LooksBent %v, bend %v", res.Unbent, res.LooksBent, res.bend != nil)
	}
	return res
}

// skipRace skips a test that is slow under the race detector and runs no
// code concurrently that TestUnbendWorkers does not.
func skipRace(t *testing.T) {
	t.Helper()
	if testutil.RaceEnabled {
		t.Skip("slow under -race; TestUnbendWorkers runs the same code")
	}
}

func sameImages(a, b *Result) bool {
	return a.Gray.Rect == b.Gray.Rect && bytes.Equal(a.Gray.Pix, b.Gray.Pix) && bytes.Equal(a.Ink.Pix, b.Ink.Pix) && a.StrokeWidth == b.StrokeWidth
}

// wander returns the most that a level or upright line of p leaves a
// straight line from side to side in r's ink image, in pixels. It reads the
// image alone: where the ink is nearest to where each line is drawn.
func wander(t *testing.T, r *Result, p plot) float64 {
	t.Helper()
	w, h := r.Ink.Rect.Dx(), r.Ink.Rect.Dy()
	k, most := float64(w)/bentW, 0.0
	reach := int(12 * k) // less than half way to the next line
	for _, upright := range []bool{false, true} {
		ls, others := p.level, p.upright
		if upright {
			ls, others = others, ls
		}
		for _, l := range ls {
			var pts []Point
			for a := l[1] + 5; a < l[2]-5; a += 2 {
				if slices.ContainsFunc(others, func(o [3]float64) bool { return math.Abs(o[0]-a) < 12 }) {
					continue // beside a line that crosses it
				}
				at := int(l[0] * k)
				ink := func(d int) bool {
					x, y := int(a*k), at+d
					if upright {
						x, y = y, x
					}
					return x >= 0 && y >= 0 && x < w && y < h && r.Ink.Pix[y*w+x] == 0
				}
				for d := range reach {
					if !ink(d) && !ink(-d) {
						continue
					}
					if !ink(d) {
						d = -d
					}
					lo, hi := d, d
					for ink(lo - 1) {
						lo--
					}
					for ink(hi + 1) {
						hi++
					}
					pts = append(pts, Point{a * k, float64(at) + float64(lo+hi+1)/2})
					break
				}
			}
			if len(pts) < 20 {
				t.Fatalf("line %v not found in the ink", l)
			}
			f := fitLine(pts)
			lo, hi := math.Inf(1), math.Inf(-1)
			for _, q := range pts {
				d := -(q.X-f.px)*f.dy + (q.Y-f.py)*f.dx
				lo, hi = math.Min(lo, d), math.Max(hi, d)
			}
			most = math.Max(most, hi-lo)
		}
	}
	return most
}

// misplaced returns how far, in photo pixels, r says that places on the
// sheet lie from where the camera saw them: root mean square and most.
func misplaced(r *Result, s scene) (rms, most float64) {
	H := s.homography()
	k, n := float64(r.Gray.Rect.Dx())/s.SheetW, 0.0
	cx, cy := float64(r.Gray.Rect.Dx())/2, float64(r.Gray.Rect.Dy())/2
	sin, cos := math.Sincos(r.Skew)
	for v := 5.0; v < s.SheetH; v += 10 {
		for u := 5.0; u < s.SheetW; u += 10 {
			// Where deskewing put it.
			x, y := u*k-cx, v*k-cy
			p := Point{cx + cos*x + sin*y, cy - sin*x + cos*y}
			d := dist(r.ToInput(p), applyH(H, s.Bend.seen(Point{u, v})))
			rms, most, n = rms+d*d, math.Max(most, d), n+1
		}
	}
	return math.Sqrt(rms / n), most
}

// Lines on folded and curled paper come out straight, and ToInput gives the
// place in the photo.
func TestUnbendBentPaper(t *testing.T) {
	skipRace(t)
	p := gridPlot()
	for _, c := range []struct {
		bend          string
		mm, tilt, pan float64
	}{
		{"fold", 7, 12, 4},
		{"cross folds", 3, -15, 5},
		{"curl along", 1.5, 0, 0},
		{"curl across", 3, 20, -8},
		{"slant fold", 3, 12, 4},
	} {
		if testing.Short() && c.bend != "cross folds" {
			continue
		}
		s := bentScene(p, paperBends[c.bend], c.mm, c.tilt, c.pan)
		img := s.render()
		was, is := process(t, img, s.options(false)), process(t, img, s.options(true))
		if !is.Unbent || was.Unbent || was.LooksBent {
			t.Errorf("%s: Unbent %v, and %v without Unbend", c.bend, is.Unbent, was.Unbent)
			continue
		}
		wasBow, bow := wander(t, was, p), wander(t, is, p)
		wasRMS, wasMost := misplaced(was, s)
		rms, most := misplaced(is, s)
		t.Logf("%-11s %.1f mm: lines wander %5.2f -> %.2f px, ToInput off by %.2f rms, %5.2f most -> %.2f, %.2f px", c.bend, c.mm, wasBow, bow, wasRMS, wasMost, rms, most)
		if wasBow < 3 || bow > 0.45*wasBow || c.mm <= 3 && bow > 3 {
			t.Errorf("%s: lines wander %.2f px, before %.2f", c.bend, bow, wasBow)
		}
		if rms > 0.7*wasRMS || most > 0.5*wasMost || c.mm <= 3 && (rms > 1.3 || most > 2.6) {
			t.Errorf("%s: ToInput off by %.2f px rms, %.2f most", c.bend, rms, most)
		}
		if is.Gray.Rect != was.Gray.Rect || is.Homography != was.Homography {
			t.Errorf("%s: size %v or homography changed", c.bend, is.Gray.Rect)
		}
	}
}

// What is drawn curved, and paper that is only worn, stays as it is to the
// last byte when the paper lies flat.
func TestUnbendKeepsFlatPaper(t *testing.T) {
	bows := func(a float64) func(float64) float64 {
		return func(u float64) float64 { return a * math.Sin(math.Pi*u) }
	}
	arches := func(p plot, y ...float64) plot {
		for _, y := range y {
			p.arches = append(slices.Clone(p.arches), [4]float64{y, 40, 390, 3})
		}
		return p
	}
	camber := gridPlot()
	camber.arches = [][4]float64{{26, 40, 390, 1}}
	sparse := plot{level: [][3]float64{{130, 60, 380}}}
	table := plot{}
	for i := range 6 {
		table.level = append(table.level, [3]float64{60 + 35*float64(i), 40, 390})
	}
	table.arches = [][4]float64{{26, 40, 390, 1}}
	tank := plot{
		level:  [][3]float64{{140, 60, 370}},
		arches: [][4]float64{{30, 40, 390, 3}, {250, 40, 390, -3}},
		posts:  [][4]float64{{40, 30, 250, -3}, {390, 30, 250, 3}},
	}.box(8)
	for _, c := range []struct {
		name string
		p    plot
		worn [4]func(float64) float64
	}{
		{"grid", gridPlot(), [4]func(float64) float64{}},
		{"arches in a frame", arches(plot{}, 24, 28, 260).box(8), [4]func(float64) float64{}},
		{"curved walls", plot{posts: [][4]float64{{20, 20, 260, -3}, {24, 20, 260, -3}, {405, 20, 260, 3}, {409, 20, 260, 3}}, level: [][3]float64{{140, 24, 405}}}, [4]func(float64) float64{}},
		{"top hollow, a camber beside it", camber, [4]func(float64) float64{bows(-0.7)}},
		{"top bulges as the camber beside it", table, [4]func(float64) float64{bows(1)}},
		{"all sides a little hollow", sparse, [4]func(float64) float64{bows(-0.5), bows(-0.5), bows(-0.5), bows(-0.5)}},
		{"all sides hollow, a tank in a frame", tank, [4]func(float64) float64{bows(-1), bows(-1), bows(-1), bows(-1)}},
	} {
		if testing.Short() && c.name != "arches in a frame" {
			continue
		}
		s := bentScene(c.p, paperBend{}, 0, 12, 4)
		s.W, s.H, s.Focal = 1200, 900, 0
		s.Worn = c.worn
		img := s.render()
		was, is := process(t, img, s.options(false)), process(t, img, s.options(true))
		if is.Unbent || is.LooksBent || !sameImages(was, is) {
			t.Errorf("%s: Unbent %v, LooksBent %v, same images %v", c.name, is.Unbent, is.LooksBent, sameImages(was, is))
		}
	}
}

// Curves drawn on bent paper keep their shape while the frame around them
// is straightened.
func TestUnbendKeepsDrawnCurves(t *testing.T) {
	if testing.Short() {
		t.Skip("two photos")
	}
	p := gridPlot()
	p.level, p.upright = nil, nil
	frame := p.box(8)
	p = frame
	for i := range 3 {
		p.posts = append(p.posts, [4]float64{130 + 30*float64(i), 30, 250, 5})
	}
	s := bentScene(p, paperBends["cross folds"], 1.5, 12, 4)
	img := s.render()
	was, is := process(t, img, s.options(false)), process(t, img, s.options(true))
	a, b := wander(t, was, frame), wander(t, is, frame)
	rms, most := misplaced(is, s)
	t.Logf("frame wanders %.2f -> %.2f px, ToInput off by %.2f rms, %.2f most", a, b, rms, most)
	if !is.Unbent || b > 0.4*a || rms > 1.2 || most > 3 {
		t.Errorf("Unbent %v, frame wanders %.2f px, was %.2f, ToInput off by %.2f rms, %.2f most", is.Unbent, b, a, rms, most)
	}
}

// Lines drawn half a degree off level on bent paper are not taken for level
// ones, which would pull the whole sheet askew.
func TestUnbendKeepsDrawnSlants(t *testing.T) {
	if testing.Short() {
		t.Skip("one photo is enough")
	}
	p := plot{}.box(8)
	for i := range 5 {
		p.slants = append(p.slants, [4]float64{50 + 40*float64(i), 40, 390, 350 * math.Tan(0.5*math.Pi/180)})
	}
	s := bentScene(p, paperBends["curl along"], 3, 12, 4)
	img := s.render()
	o := s.options(true)
	o.NoDeskew = true // it would make the slants level
	r := process(t, img, o)
	rms, most := misplaced(r, s)
	t.Logf("ToInput off by %.2f rms, %.2f most", rms, most)
	if !r.Unbent || rms > 1.5 || most > 3 {
		t.Errorf("Unbent %v, ToInput off by %.2f px rms, %.2f most", r.Unbent, rms, most)
	}
}

// A drawing that lies turned on bent paper comes out level, as on flat
// paper, though the paper is straightened by its sides.
func TestUnbendTurnedDrawing(t *testing.T) {
	skipRace(t)
	for _, deg := range []float64{0.3, -1, 2} {
		s := bentScene(gridPlot(), paperBends["cross folds"], 3, 12, 4)
		draw, turn := s.Draw, deg*math.Pi/180
		s.Draw = func(u, v float64) bool {
			sin, cos := math.Sincos(turn)
			u, v = u-bentW/2, v-bentH/2
			return draw(bentW/2+cos*u+sin*v, bentH/2-sin*u+cos*v)
		}
		img, o := s.render(), s.options(true)
		r := process(t, img, o)
		rms, most := misplaced(r, s)
		left := measureSkew(r.Ink, 5*math.Pi/180) * 180 / math.Pi
		t.Logf("turned %v: Skew %.3f, left %.3f, ToInput off by %.2f rms, %.2f most", deg, r.Skew*180/math.Pi, left, rms, most)
		// A third of a degree is within what paper does: the correction
		// takes it out, and Skew has nothing left.
		small := math.Abs(deg) < 0.5
		if !r.Unbent || math.Abs(left) > 0.1 || !small && (math.Abs(r.Skew*180/math.Pi-deg) > 0.1 || rms > 1.5 || most > 5) {
			t.Errorf("turned %v: Unbent %v, Skew %.3f, left %.3f, ToInput off by %.2f rms, %.2f most", deg, r.Unbent, r.Skew*180/math.Pi, left, rms, most)
		}
		o.NoDeskew = true
		if r := process(t, img, o); !r.Unbent || r.Skew != 0 {
			t.Errorf("turned %v, NoDeskew: Unbent %v, Skew %v", deg, r.Unbent, r.Skew)
		}
	}
}

// Paper that is plainly bent, with too little drawn on it to tell how, is
// left as it is and said to look bent.
func TestUnbendLooksBent(t *testing.T) {
	skipRace(t)
	p := plot{level: [][3]float64{{130, 60, 380}}}
	s := bentScene(p, paperBends["curl along"], 3, 12, 4)
	img := s.render()
	was, is := process(t, img, s.options(false)), process(t, img, s.options(true))
	if is.Unbent || !is.LooksBent || !sameImages(was, is) {
		t.Errorf("Unbent %v, LooksBent %v, same images %v", is.Unbent, is.LooksBent, sameImages(was, is))
	}
	if q := (Point{100, 50}); is.ToInput(q) != applyH(is.Homography, q) {
		t.Error("ToInput is not by Homography")
	}
}

// Without a page there are no edges to go by, and a scan stays as it is
// though its lines bend.
func TestUnbendNeedsPage(t *testing.T) {
	skipRace(t)
	s := bentScene(gridPlot(), paperBends["fold"], 3, 0, 0)
	s.W, s.H, s.Focal, s.Desk = 900, 675, 0, s.Paper
	img := s.render()
	for _, noPage := range []bool{true, false} {
		was, is := process(t, img, &Options{NoPage: noPage}), process(t, img, &Options{NoPage: noPage, Unbend: true})
		if is.PageFound || is.Unbent || is.LooksBent || !sameImages(was, is) {
			t.Errorf("NoPage %v: PageFound %v, Unbent %v, LooksBent %v", noPage, is.PageFound, is.Unbent, is.LooksBent)
		}
	}
}

// The straightened images follow the other options, positions are the
// parent image's for a SubImage, and the page may be found by Process.
func TestUnbendOptions(t *testing.T) {
	if testing.Short() {
		t.Skip("four photos")
	}
	s := bentScene(gridPlot(), paperBends["cross folds"], 3, 12, 4)
	img := s.render()
	off := image.Pt(40, 25)
	_, sub := embed(img, off)
	found := process(t, sub, &Options{Aspect: bentW / bentH, Unbend: true})
	if !found.PageFound || !found.Unbent {
		t.Fatalf("PageFound %v, Unbent %v", found.PageFound, found.Unbent)
	}
	k := float64(found.Gray.Rect.Dx()) / bentW
	want := applyH(s.homography(), s.Bend.seen(Point{200, 100}))
	want = Point{want.X + float64(off.X), want.Y + float64(off.Y)}
	if d := dist(found.ToInput(Point{200 * k, 100 * k}), want); d > 3 {
		t.Errorf("in a SubImage ToInput is off by %.2f px", d)
	}

	o := s.options(true)
	o.Threshold, o.NoDespeckle, o.MaxPixels = 0.7, true, img.Rect.Dx()*img.Rect.Dy()
	r := process(t, img, o)
	if !r.Unbent {
		t.Fatal("not straightened with a threshold")
	}
	for i, v := range r.Gray.Pix {
		if (v < 178) != (r.Ink.Pix[i] == 0) { // 0.7*255
			t.Fatalf("pixel %d: gray %d, ink %d", i, v, r.Ink.Pix[i])
		}
	}
	if sw := strokeWidth(r.Ink); sw != r.StrokeWidth {
		t.Errorf("StrokeWidth %v, the ink's is %v", r.StrokeWidth, sw)
	}
	o.NoDespeckle, o.Despeckle = false, 1<<20
	d := process(t, img, o)
	if n := bytes.Count(d.Ink.Pix, []byte{0}); n != 0 {
		t.Errorf("%d ink pixels left of specks up to any size", n)
	}
}

// The result does not depend on the number of CPUs.
func TestUnbendWorkers(t *testing.T) {
	s := bentScene(gridPlot(), paperBends["slant fold"], 3, 10, 5)
	img := s.render()
	a := process(t, img, s.options(true))
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	b := process(t, img, s.options(true))
	if !a.Unbent || !b.Unbent || !sameImages(a, b) || !slices.Equal(a.bend.x, b.bend.x) || !slices.Equal(a.bend.y, b.bend.y) {
		t.Error("differs with one CPU")
	}
}

// Corners that outline no sheet, or lie anywhere, give a result or an error
// and finite places.
func TestUnbendWildCorners(t *testing.T) {
	skipRace(t)
	s := bentScene(gridPlot(), paperBends["fold"], 3, 12, 4)
	s.W, s.H, s.Focal = 600, 450, 0
	img := s.render()
	q := s.corners()
	w, h := 600.0, 450.0
	for name, c := range map[string][4]Point{
		"crossing":      {q[0], q[2], q[1], q[3]},
		"anticlockwise": {q[0], q[3], q[2], q[1]},
		"turned":        {q[2], q[3], q[0], q[1]},
		"one point":     {{5, 5}, {5, 5}, {5, 5}, {5, 5}},
		"two the same":  {q[0], q[0], q[2], q[3]},
		"in a line":     {{0, 0}, {200, 100}, {400, 200}, {600, 300}},
		"three in line": {q[0], q[1], {(q[1].X + q[3].X) / 2, (q[1].Y + q[3].Y) / 2}, q[3]},
		"hollow":        {q[0], q[1], {w / 2, h / 3}, q[3]},
		"far":           {{-1e5, -1e5}, {1e5, -1e5}, {1e5, 1e5}, {-1e5, 1e5}},
		"far to a side": {{1e7, 1e7}, {1e7 + 600, 1e7}, {1e7 + 600, 1e7 + 450}, {1e7, 1e7 + 450}},
		"very far":      {{-1e300, 0}, {1e300, 0}, {1e300, 1e300}, {0, 1e300}},
		"far and near":  {q[0], {1e18, 0}, q[2], q[3]},
		"tiny":          {{300, 200}, {300.001, 200}, {300.001, 200.001}, {300, 200.001}},
	} {
		r, err := Process(img, &Options{Corners: &c, MaxPixels: 600 * 450, Unbend: true})
		if err != nil {
			continue
		}
		if name == "far to a side" && (r.Unbent || r.LooksBent) {
			t.Errorf("%s: a bend where there is no photo", name)
		}
		if r.bend == nil {
			continue
		}
		t.Logf("%s: straightened", name)
		for _, p := range []Point{{0, 0}, {1e6, -1e6}, {-1e300, 1e300}, {math.MaxFloat64, 0}} {
			if x, y := r.bend.shift(p); !finite(x) || !finite(y) {
				t.Errorf("%s: %v is moved by %v, %v", name, p, x, y)
			}
		}
	}
}

// A Result that Process did not make maps by its Homography.
func TestToInputByHand(t *testing.T) {
	r := &Result{Homography: [9]float64{2, 0, 10, 0, 3, 20, 0, 0, 1}}
	if p := r.ToInput(Point{4, 5}); p != (Point{18, 35}) {
		t.Errorf("ToInput gives %v", p)
	}
	r.Unbent = true
	if p := r.ToInput(Point{4, 5}); p != (Point{18, 35}) {
		t.Errorf("ToInput gives %v with Unbent set by hand", p)
	}
}

// The sides of the paper are followed to a fraction of a millimetre, past
// something that hides a part, and are empty where they cannot be seen.
func TestFollowSides(t *testing.T) {
	skipRace(t)
	follow := func(s scene, spoil func(g *image.Gray)) ([4]longLine, float64) {
		g := s.render()
		if spoil != nil {
			spoil(g)
		}
		const w, h = 1000, 1000 * bentH / bentW
		q := s.corners()
		inv, ok := invertH(homographyRectToQuad(w, h, q))
		if !ok {
			t.Fatal("no inverse")
		}
		return followSides(g, q, func(p Point) (Point, bool) { return inFront(inv, p) }), w / bentW
	}
	hide := func(from, to int) func(g *image.Gray) { // the bottom side, as light as paper
		return func(g *image.Gray) {
			for y := 900; y < 1100; y++ {
				for x := from; x < to; x++ {
					g.Pix[y*g.Stride+x] = 230
				}
			}
		}
	}
	flat, fold := bentScene(gridPlot(), paperBend{}, 0, 0, 0), bentScene(gridPlot(), paperBends["fold"], 3, 0, 0)
	for _, c := range []struct {
		name  string
		s     scene
		spoil func(g *image.Gray)
		found [4]bool
	}{
		{"flat", flat, nil, [4]bool{true, true, true, true}},
		{"fold", fold, nil, [4]bool{true, true, true, true}},
		{"partly hidden", fold, hide(300, 550), [4]bool{true, true, true, true}},
		{"mostly hidden", flat, hide(200, 1100), [4]bool{true, true, false, true}},
	} {
		if testing.Short() && c.name != "partly hidden" {
			continue
		}
		sides, k := follow(c.s, c.spoil)
		inv, _ := invertH(homographyRectToQuad(1000, 1000*bentH/bentW, c.s.corners()))
		H := c.s.homography()
		for i, e := range sides {
			if (len(e.t) > 0) != c.found[i] {
				t.Errorf("%s: side %d has %d points", c.name, i, len(e.t))
			}
			if len(e.t) == 0 {
				continue
			}
			if !slices.IsSorted(e.t) {
				t.Errorf("%s: side %d runs back", c.name, i)
			}
			worst := 0.0
			for u := 0.05; u < 0.95; u += 0.01 {
				p := [4]Point{{u * bentW, 0}, {bentW, u * bentH}, {u * bentW, bentH}, {0, u * bentH}}[i]
				f := applyH(inv, applyH(H, c.s.Bend.seen(p)))
				if i%2 == 1 {
					f.X, f.Y = f.Y, f.X
				}
				if at, ok := e.at(f.X); ok {
					worst = math.Max(worst, math.Abs(at-f.Y)/k)
				}
			}
			limit := 0.4 // about a pixel
			if c.s.Bend.Shift > 0 {
				limit = 0.6 // the crest of a fold comes out rounded
			}
			if worst > limit {
				t.Errorf("%s: side %d is off by %.2f mm", c.name, i, worst)
			}
		}
	}
	flat.Desk = flat.Paper
	sides, _ := follow(flat, nil)
	for i, e := range sides {
		if len(e.t) != 0 {
			t.Errorf("side %d found on a desk as light as the paper", i)
		}
	}
}

// The point under the camera is found from the outline and the focal length.
func TestFootOf(t *testing.T) {
	for _, c := range []struct{ tilt, pan float64 }{{0, 0}, {12, 4}, {-20, 8}} {
		s := bentScene(plot{}, paperBends["fold"], 1, c.tilt, c.pan)
		H := mulH(s.homography(), scaleH(1.0/3)) // 3 pixels per mm
		p := footOf(H, 3*bentW, 3*bentH, float64(s.W), float64(s.H), s.Focal)
		if d := dist(p, Point{3 * s.Bend.camX, 3 * s.Bend.camY}); d > 0.01 {
			t.Errorf("tilt %.0f, pan %.0f: %v, off by %.2f px", c.tilt, c.pan, p, d)
		}
	}
	if p := footOf([9]float64{}, 300, 200, 100, 100, 100); p != (Point{150, 100}) {
		t.Errorf("no mapping: %v", p)
	}
}

func TestInvertH(t *testing.T) {
	H := bentScene(plot{}, paperBend{}, 0, 20, -8).homography()
	inv, ok := invertH(H)
	if p, front := inFront(inv, applyH(H, Point{100, 50})); !ok || !front || dist(p, Point{100, 50}) > 1e-6 {
		t.Errorf("and back: %v %v %v", p, ok, front)
	}
	if _, ok := invertH([9]float64{1, 2, 3, 2, 4, 6, 1, 1, 1}); ok {
		t.Error("a singular matrix has an inverse")
	}
	if _, front := inFront([9]float64{1, 0, 0, 0, 1, 0, -1, 0, 1}, Point{2, 0}); front {
		t.Error("a point behind the camera is in front")
	}
}

func TestSkyline(t *testing.T) {
	want := []float64{1, -2, 3, 0.5}
	rows := [][]float64{{4}, {1, 5}, {0, 2, 6}, {1, 0, -1, 3}}
	s := newSkyline(4)
	b := make([]float64, 4)
	for i, r := range rows {
		for j, v := range r {
			s.add(i, j, v)
			b[i] += v * want[j]
			if i != j {
				b[j] += v * want[i]
			}
		}
	}
	if !s.solve(b) {
		t.Fatal("not positive")
	}
	for i := range b {
		if math.Abs(b[i]-want[i]) > 1e-12 {
			t.Errorf("x[%d] = %v, want %v", i, b[i], want[i])
		}
	}
	s.clear()
	s.add(0, 0, 1)
	s.add(1, 0, 2)
	s.add(1, 1, 1)
	if s.solve(make([]float64, 2)) {
		t.Error("solved a matrix that is not positive")
	}
}

// Large sheets full of lines, waves and noise, with every side bent so that
// all the work is done, take bounded time.
func TestFindBendBounded(t *testing.T) {
	if testing.Short() || testutil.RaceEnabled {
		t.Skip("9 MP images")
	}
	const w, h = 3600, 2400
	for name, ink := range map[string]func(x, y int) bool{
		"lines": func(x, y int) bool { return y%6 < 2 },
		"waves": func(x, y int) bool { return (y+int(8*math.Sin(float64(x)/200)))%8 < 2 },
		"noise": func(x, y int) bool { return hash(float64(x), float64(y)) < 0.5 },
	} {
		g := image.NewGray(image.Rect(0, 0, w, h))
		for i := range g.Pix {
			if !ink(i%w, i/w) {
				g.Pix[i] = 255
			}
		}
		f := &flatSheet{gray: g, ink: g, sw: 2.5, foot: Point{w / 2, h / 2}, mid: Point{w / 2, h / 2}}
		for i := range f.sides {
			along, at := float64(w), [4]float64{0, w, h, 0}[i]
			if i%2 == 1 {
				along = h
			}
			for j := range edgeBins {
				u := (float64(j) + 0.5) / edgeBins
				f.sides[i].t = append(f.sides[i].t, u*along)
				f.sides[i].c = append(f.sides[i].c, at+40*math.Sin(u*math.Pi))
			}
			f.sides[i].len = along
		}
		start := time.Now()
		findBend(f)
		d := time.Since(start)
		t.Logf("%s: %v", name, d)
		if d > testutil.Scale(20*time.Second) {
			t.Errorf("%s: %v", name, d)
		}
	}
}
