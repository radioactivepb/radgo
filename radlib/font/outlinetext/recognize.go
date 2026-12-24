package outlinetext

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/font/sysfont"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// Poly is one filled path (even-odd rule, one or more rings) in drawing
// coordinates.
type Poly struct {
	// Rings are the closed outlines. A letter may also come as several
	// polygons: what any of them fills is ink, except that a polygon inside
	// another one, without touching it, cuts a hole in it, so a counter may
	// be a polygon of its own. A polygon with a NaN or infinite coordinate
	// is ignored, and so are touching polygons whose combined width or
	// height overflows float64.
	Rings [][]drawing.Point
	Key   string // polygons are only combined with others of the same key (colour/layer)
	// Strip marks a thin filled strip that may also be a plotted line. A
	// character that is one bar (e.g. "l", "-") is accepted only next to
	// other characters, and one that strips form a shape of ("T", "H", or
	// as well a junction) only next to another like it or a character with
	// other ink. A character is taken for strips when they are three
	// quarters of its area or more.
	Strip bool
	Tag   int // caller's index
}

// Glyph is a recognised character with its pen origin and advance end.
type Glyph struct {
	Rune        string
	Origin, End drawing.Point
	kind        inkKind
	tags        []int // polygons of the cluster (on its first glyph)
}

// Run is a recognised piece of text on one baseline.
type Run struct {
	Glyphs []Glyph // spaces included
	Size   float64 // em size in drawing units
	CapH   float64 // cap height in drawing units
	Angle  float64 // radians
	Bold   bool
	Key    string
	Tags   []int // polygons consumed
	Score  float64

	doubt bool // see markPartWords: not text after all, and nor are Tags
}

// Text returns the run's string.
func (r *Run) Text() string {
	var b strings.Builder
	for _, g := range r.Glyphs {
		b.WriteString(g.Rune)
	}
	return b.String()
}

// Default limits and settings for [Options].
const (
	// DefaultMaxPolys is the default limit on polygons per call.
	DefaultMaxPolys = 1 << 18
	// DefaultShapeTol is the default Options.ShapeTol.
	DefaultShapeTol = 0.2
	// DefaultMaxPairSolidity is the default Options.MaxPairSolidity.
	DefaultMaxPairSolidity = 0.8
	// DefaultMinScore is the default match score a glyph needs.
	DefaultMinScore = 0.62
)

// ErrTooLarge is returned, wrapped, when a call has more polygons than
// Options.MaxPolys.
var ErrTooLarge = errors.New("outlinetext: too many polygons")

// ErrBadOption is returned, wrapped with the option's name, by [New] for
// an option that is NaN.
var ErrBadOption = errors.New("outlinetext: invalid option")

// maxGapSpaces is the most spaces one gap between characters adds to a
// run, however wide the gap (see Options.MaxGapEm).
const maxGapSpaces = 32

// Options tune recognition. Sizes are in drawing units. The zero value and
// nil are the defaults. A NaN in any float64 field is refused by [New]
// with [ErrBadOption]; an infinity is allowed and means what the field's
// comparison makes of it (for example, no limit).
type Options struct {
	// MinScore is the match score, 0 to 1, a glyph needs. Zero or negative
	// means DefaultMinScore.
	MinScore float64
	// MaxCapH: blobs taller than this are never text. Zero means no limit.
	MaxCapH float64
	// MinCapH: lines with a smaller cap height are ignored. Zero means no
	// limit.
	MinCapH float64
	// TouchEps: pieces closer than this belong to the same glyph; it is
	// their outlines that are compared, not their boxes. Zero means
	// touching only. For letters cut into pieces give the step the
	// coordinates are rounded to, or a little more.
	TouchEps float64
	// MaxGapEm: a gap between characters wider than this, in em between
	// advance boxes, splits a run. Zero means 1. A gap adds one space per
	// space width it spans, at most 32.
	//
	// MaxGapEm can only lower the split point, not raise it. Characters
	// are first grouped into lines, before their em size is known, and a
	// line never spans an ink gap of more than 0.9 times the taller
	// neighbour's height: about 0.65 em between capitals, about 0.45 em
	// between lower-case letters, less the side bearings between advance
	// boxes. So values above about 0.6 em, the default of 1 included,
	// have no further effect, and a gap within a run adds at most about 2
	// spaces. The line limit stays because each line is read at one em
	// size: wider lines would join text of a different size close beside
	// it and lose it.
	MaxGapEm float64
	// SpaceRatio is the gap, in space widths, that counts as a space.
	// Zero or negative means 0.5.
	SpaceRatio float64

	// Regular and Bold are TrueType or OpenType font files of the text's
	// font, as bytes. Nil means the installed Arial (or Helvetica) when
	// there is one, else the bundled Liberation Sans, with extra shape
	// variants so text in Arial-like fonts still reads.
	Regular, Bold []byte
	// NoSystemFonts skips looking for installed fonts.
	NoSystemFonts bool
	// MaxPolys limits the polygons per call. Zero means DefaultMaxPolys.
	// A negative value means no limit, for trusted input only: a hostile
	// page can then hold millions of glyph-sized shapes and keep
	// Recognize busy for hours unless RecognizeContext's deadline stops it.
	MaxPolys int
	// ShapeTol: a template is tried only on a cluster whose solidity
	// (area over convex hull area) lies within ShapeTol of the range
	// the template's character spans over the template faces. Zero
	// means DefaultShapeTol; negative turns the check off.
	ShapeTol float64
	// MaxPairSolidity: a cluster more solid than this is never read as
	// two touching characters. Zero or negative means
	// DefaultMaxPairSolidity; 1 or more turns the check off.
	MaxPairSolidity float64
	// NoHoleMatch tries templates whatever their number of counters
	// (holes); by default a template, or a touching pair, is tried only
	// on a cluster with as many holes as it has. Counters are found
	// in a raster of the pieces of a glyph split into several polygons,
	// and in a single polygon both as rings of their own and, for outlines
	// joined to their counters by a zero-width bridge, once the edges such
	// input has twice, in opposite directions, cancel; such input need not
	// set it. A polygon with more than 8,192 edges, or whose edges retrace
	// into more than 64 loops, keeps the plain ring count.
	NoHoleMatch bool
	// Debug, if not nil, receives a line per character cluster tried,
	// each written whole in one Write call. Writes are serialized per
	// Recognizer; a writer shared by several Recognizers must itself be
	// safe for concurrent use. Write errors are ignored.
	Debug io.Writer
}

// lockedWriter serializes writes to w, so concurrent debug lines
// (each one Write) never interleave or race.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// Recognizer reads text drawn as filled outlines. Use [New]; it is safe
// for concurrent use.
type Recognizer struct {
	opt   Options
	faces []*face
}

// New loads the template fonts and returns a recognizer. It returns an
// error if Options.Regular or Bold is not a usable font. The recognizer
// keeps the font data but not opt.
func New(opt *Options) (*Recognizer, error) {
	var o Options
	if opt != nil {
		o = *opt
	}
	for _, f := range []struct {
		name string
		v    float64
	}{
		{"MinScore", o.MinScore}, {"MaxCapH", o.MaxCapH}, {"MinCapH", o.MinCapH},
		{"TouchEps", o.TouchEps}, {"MaxGapEm", o.MaxGapEm}, {"SpaceRatio", o.SpaceRatio},
		{"ShapeTol", o.ShapeTol}, {"MaxPairSolidity", o.MaxPairSolidity},
	} {
		if math.IsNaN(f.v) {
			return nil, fmt.Errorf("%w: %s is NaN", ErrBadOption, f.name)
		}
	}
	if o.ShapeTol == 0 {
		o.ShapeTol = DefaultShapeTol
	}
	if o.MaxPairSolidity <= 0 {
		o.MaxPairSolidity = DefaultMaxPairSolidity
	}
	if o.MinScore <= 0 {
		o.MinScore = DefaultMinScore
	}
	if o.MaxGapEm <= 0 {
		o.MaxGapEm = 1.0
	}
	if o.SpaceRatio <= 0 {
		o.SpaceRatio = 0.5
	}
	switch {
	case o.MaxPolys == 0:
		o.MaxPolys = DefaultMaxPolys
	case o.MaxPolys < 0:
		o.MaxPolys = math.MaxInt
	}
	if o.Debug != nil {
		// Recognize writes debug lines from several goroutines.
		o.Debug = &lockedWriter{w: o.Debug}
	}
	reg, bld := o.Regular, o.Bold
	if reg == nil && !o.NoSystemFonts {
		reg, bld = systemArial()
	}
	fallback := reg == nil
	if reg == nil {
		reg = regularTTF
	}
	if bld == nil {
		bld = boldTTF
		if !fallback {
			bld = reg // a given regular face without bold: use it for both
		}
	}
	r, err := loadFace("regular", reg, false)
	if err != nil {
		return nil, fmt.Errorf("outlinetext: regular font: %w", err)
	}
	b, err := loadFace("bold", bld, true)
	if err != nil {
		return nil, fmt.Errorf("outlinetext: bold font: %w", err)
	}
	faces := []*face{r, b}
	if fallback {
		// Without the drawing's own font, also try the fallback
		// stretched to Arial and Helvetica's taller capitals; the
		// line-level face vote keeps whichever fits.
		faces = append(faces, r.scaledY(1.045), b.scaledY(1.045))
	}
	// A line can be read with the other weight's templates (the face
	// vote picks one face per line), so a template accepts the solidity
	// range of its character over all faces and variants.
	lo, hi := map[string]float64{}, map[string]float64{}
	for _, f := range faces {
		for _, t := range f.glyphs {
			t.holes = holeCount(t.rings)
			if strings.Contains("Oo0", t.r) {
				t.round = circular(t)
			}
			s := solidity(t.rings)
			if v, ok := lo[t.r]; !ok || s < v {
				lo[t.r] = s
			}
			if v, ok := hi[t.r]; !ok || s > v {
				hi[t.r] = s
			}
		}
	}
	for _, f := range faces {
		for _, t := range f.glyphs {
			t.solLo, t.solHi = lo[t.r], hi[t.r]
		}
	}
	return &Recognizer{opt: o, faces: faces}, nil
}

// systemArial returns the installed Arial or Helvetica, regular and bold,
// or nil.
func systemArial() (regular, bold []byte) { return arialOf(sysfont.Scan()) }

// arialOf is systemArial among fonts, which it changes.
func arialOf(fonts []sysfont.Font) (regular, bold []byte) {
	// The bytes are read as the file has them: a variable font counts by
	// its default weight only.
	for i := range fonts {
		fonts[i].MinWeight, fonts[i].MaxWeight = 0, 0
	}
	pick := func(weight int) []byte {
		f, ok := sysfont.Match(fonts, []string{"Arial", "Helvetica"}, weight, false)
		if !ok || (!strings.EqualFold(f.Family, "Arial") && !strings.EqualFold(f.Family, "Helvetica")) {
			return nil
		}
		if (weight >= 600) != (f.Style.Weight >= 600) || f.Index != 0 {
			return nil
		}
		b, err := os.ReadFile(f.Path)
		if err != nil {
			return nil
		}
		return b
	}
	regular = pick(400)
	if regular == nil {
		return nil, nil
	}
	return regular, pick(700)
}

type blob struct {
	polys []int
	ink   [][]int    // polys as filled shapes: a polygon and the ones that cut holes in it
	bb    [4]float64 // drawing coordinates
	key   string
}

// framed is a blob or cluster in a text-line frame (rotated so text runs +x).
type framed struct {
	blobs          []int
	rings          [][]drawing.Point
	ends           []int // len(rings) after each shape of blob.ink; nil: one
	x0, y0, x1, y1 float64
	asm            shape // see assembled
	asmDone        bool
	seam           float64 // Options.TouchEps: how wide a hairline between pieces may be
	inkKind        inkKind // see rec.kind
	kindDone       bool
	fill           float64 // see clusterFill
	fillDone       bool
	holes          int // see clusterHoles
	holesDone      bool
	seamHoles      int // see holesMatch
	seamed         bool
	seamDone       bool
	sol            float64 // see clusterSolidity
	solDone        bool
}

func (f *framed) w() float64 { return f.x1 - f.x0 }
func (f *framed) h() float64 { return f.y1 - f.y0 }

type rec struct {
	polys []Poly
	blobs []blob
	opt   Options
	faces []*face
	done  <-chan struct{} // the context's Done channel
}

// Recognize finds text among the polygons and returns it as runs, best
// first by score. Each polygon is used by at most one run (see Run.Tags).
// It does not keep polys. It returns an error wrapping ErrTooLarge for
// more than Options.MaxPolys polygons.
//
// Recognition costs roughly linear time in the number of glyph-sized
// shapes, which on hostile input can be minutes; use RecognizeContext to
// bound it.
func (rz *Recognizer) Recognize(polys []Poly) ([]Run, error) {
	return rz.RecognizeContext(context.Background(), polys)
}

// RecognizeContext is Recognize that stops when ctx is done, returning
// nil and ctx.Err(). Use a deadline (context.WithTimeout) to bound the
// time one page of untrusted input can take.
func (rz *Recognizer) RecognizeContext(ctx context.Context, polys []Poly) ([]Run, error) {
	if len(polys) > rz.opt.MaxPolys {
		return nil, fmt.Errorf("%w: %d, limit %d", ErrTooLarge, len(polys), rz.opt.MaxPolys)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r := &rec{polys: polys, opt: rz.opt, faces: rz.faces, done: ctx.Done()}
	r.makeBlobs()
	runs := r.run()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return runs, nil
}

// stopped reports whether the context is done. Loops check it between
// clusters; the work in between is bounded.
func (r *rec) stopped() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}

func bbox(pts []drawing.Point) [4]float64 {
	b := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for _, p := range pts {
		b[0], b[1] = math.Min(b[0], p.X), math.Min(b[1], p.Y)
		b[2], b[3] = math.Max(b[2], p.X), math.Max(b[3], p.Y)
	}
	return b
}

// maxAround is the most polygons one hole is cut in: the copies of a
// letter's outline drawn over each other. It bounds the work on hostile
// input.
const maxAround = 4

// makeBlobs unions touching polygons of the same key into connected blobs.
func (r *rec) makeBlobs() {
	n := len(r.polys)
	bbs := make([][4]float64, n)
	for i, p := range r.polys {
		var all []drawing.Point
		for _, rg := range p.Rings {
			all = append(all, rg...)
		}
		bbs[i] = bbox(all)
	}
	par := make([]int, n)
	for i := range par {
		par[i] = i
	}
	var find func(int) int
	find = func(a int) int {
		for par[a] != a {
			par[a] = par[par[a]]
			a = par[a]
		}
		return a
	}
	// A polygon with a non-finite coordinate is never text; leaving it
	// out also keeps NaN out of the sort below, which would scramble it.
	finite := func(b [4]float64) bool {
		for _, v := range b {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return false
			}
		}
		return true
	}
	idx := make([]int, 0, n)
	for i := range n {
		if finite(bbs[i]) {
			idx = append(idx, i)
		}
	}
	sort.Slice(idx, func(a, b int) bool { return bbs[idx[a]][0] < bbs[idx[b]][0] })
	// A polygon inside another one without touching it cuts a hole in it, as
	// a ring of its own would: some callers pass each ring as a polygon. One
	// inside a hole is ink again, and so on, so what counts is how many
	// levels deep a polygon lies, not in how many others: a letter drawn
	// twice for bold has two outlines on one level.
	level := make([]int, n)
	around := make([][]int, n) // the polygons it lies inside one level up, at most maxAround
	unsure := make([]bool, n)  // it may be a hole in another, see ringsUnsure
	touch := &toucher{rec: r}
	for a, i := range idx {
		if a%1024 == 0 && r.stopped() {
			return
		}
		e := r.opt.TouchEps + rounding(bbs[i])
		for _, j := range idx[a+1:] {
			if bbs[j][0] > bbs[i][2]+e {
				break
			}
			if !touch.spend(1) {
				return
			}
			if r.polys[i].Key != r.polys[j].Key || bbs[j][1] > bbs[i][3]+e || bbs[i][1] > bbs[j][3]+e {
				continue
			}
			// idx is in order of the left sides, so j is never around i, and
			// level[i] is final: all that lies around i came before it.
			nested := boxInside(bbs[j], bbs[i])
			if !nested && find(i) == find(j) {
				continue
			}
			switch touch.rings(r.polys[j].Rings, r.polys[i].Rings, bbs[j], bbs[i], e) {
			case ringsApart:
				continue
			case ringsUnsure:
				if nested { // else neither is a hole in the other
					unsure[j] = true
				}
			case ringsInside:
				if !nested {
					break
				}
				if l := level[i] + 1; l > level[j] {
					level[j], around[j] = l, append(around[j][:0], i)
				} else if l == level[j] && len(around[j]) < maxAround {
					around[j] = append(around[j], i)
				}
			}
			par[find(i)] = find(j)
		}
	}
	cuts := func(i int) bool { return level[i]%2 == 1 }
	groups := map[int][]int{}
	var order []int
	for i := 0; i < n; i++ {
		if !finite(bbs[i]) {
			continue
		}
		root := find(i)
		if _, ok := groups[root]; !ok {
			order = append(order, root)
		}
		groups[root] = append(groups[root], i)
	}
	for _, root := range order {
		g := groups[root]
		b := blob{polys: g, key: r.polys[g[0]].Key}
		b.bb = [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
		for _, i := range g {
			b.bb[0], b.bb[1] = math.Min(b.bb[0], bbs[i][0]), math.Min(b.bb[1], bbs[i][1])
			b.bb[2], b.bb[3] = math.Max(b.bb[2], bbs[i][2]), math.Max(b.bb[3], bbs[i][3])
		}
		rings, sure := 0, true
		for _, i := range g {
			rings += len(r.polys[i].Rings)
			sure = sure && !unsure[i]
		}
		if !sure && rings <= maxShapeRings {
			// Which polygons are holes is not known: all of them are one
			// shape by the even-odd rule, where a hole is one either way.
			// With more rings it is no letter, and as one shape it would
			// be drawn over every template (see shapeChecked).
			b.ink = [][]int{g}
		} else {
			at := map[int]int{} // index in b.ink of each polygon that is ink
			for _, i := range g {
				if !cuts(i) {
					at[i] = len(b.ink)
					b.ink = append(b.ink, []int{i})
				}
			}
			for _, i := range g {
				if cuts(i) {
					for _, o := range around[i] {
						b.ink[at[o]] = append(b.ink[at[o]], i)
					}
				}
			}
		}
		w, h := b.bb[2]-b.bb[0], b.bb[3]-b.bb[1]
		// A blob whose width or height overflows is never text, and its
		// infinite size would join every blob beside it into its line
		// and turn the line's sizes into infinities and NaNs (#86).
		if math.IsInf(w, 0) || math.IsInf(h, 0) {
			continue
		}
		if r.opt.MaxCapH > 0 && (w > 2*r.opt.MaxCapH || h > 2*r.opt.MaxCapH) {
			continue
		}
		r.blobs = append(r.blobs, b)
	}
}

func rotPt(p drawing.Point, a float64) drawing.Point {
	c, s := math.Cos(a), math.Sin(a)
	return drawing.Point{X: p.X*c + p.Y*s, Y: -p.X*s + p.Y*c}
}

func unrotPt(p drawing.Point, a float64) drawing.Point { return rotPt(p, -a) }

// frame puts blobs into the frame of angle a.
func (r *rec) frame(blobs []int, a float64) *framed {
	f := &framed{blobs: blobs, seam: r.opt.TouchEps, x0: math.Inf(1), y0: math.Inf(1), x1: math.Inf(-1), y1: math.Inf(-1)}
	for _, bi := range blobs {
		for _, ink := range r.blobs[bi].ink {
			for _, pi := range ink {
				for _, rg := range r.polys[pi].Rings {
					ring := make([]drawing.Point, len(rg))
					for k, p := range rg {
						q := rotPt(p, a)
						ring[k] = q
						f.x0, f.y0 = math.Min(f.x0, q.X), math.Min(f.y0, q.Y)
						f.x1, f.y1 = math.Max(f.x1, q.X), math.Max(f.y1, q.Y)
					}
					f.rings = append(f.rings, ring)
				}
			}
			f.ends = append(f.ends, len(f.rings))
		}
	}
	return f
}

// lines groups blob indices into candidate text lines in frame a.
func (r *rec) lines(cands []int, a float64) [][]int {
	fr := make([]*framed, len(cands))
	for i, bi := range cands {
		b := r.blobs[bi].bb
		c := []drawing.Point{{X: b[0], Y: b[1]}, {X: b[2], Y: b[1]}, {X: b[2], Y: b[3]}, {X: b[0], Y: b[3]}}
		f := &framed{x0: math.Inf(1), y0: math.Inf(1), x1: math.Inf(-1), y1: math.Inf(-1)}
		for _, p := range c {
			q := rotPt(p, a)
			f.x0, f.y0 = math.Min(f.x0, q.X), math.Min(f.y0, q.Y)
			f.x1, f.y1 = math.Max(f.x1, q.X), math.Max(f.y1, q.Y)
		}
		fr[i] = f
	}
	idx := make([]int, len(cands))
	for i := range idx {
		idx[i] = i
	}
	sort.Slice(idx, func(x, y int) bool { return fr[idx[x]].x0 < fr[idx[y]].x0 })
	par := make([]int, len(cands))
	for i := range par {
		par[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		for par[x] != x {
			par[x] = par[par[x]]
			x = par[x]
		}
		return x
	}
	reach := r.opt.MaxCapH
	if reach <= 0 {
		reach = math.Inf(1)
	}
	for x, i := range idx {
		if x%1024 == 0 && r.stopped() {
			return nil
		}
		fi := fr[i]
		for _, j := range idx[x+1:] {
			fj := fr[j]
			if fj.x0 > fi.x1+reach {
				break
			}
			if r.blobs[cands[i]].key != r.blobs[cands[j]].key {
				continue
			}
			hmin, hmax := math.Min(fi.h(), fj.h()), math.Max(fi.h(), fj.h())
			ov := math.Min(fi.y1, fj.y1) - math.Max(fi.y0, fj.y0)
			if ov < 0.4*hmin || hmin <= 0 {
				continue
			}
			gap := fj.x0 - fi.x1
			if gap > 0.9*hmax {
				continue
			}
			// a much taller neighbour is not part of the same line unless the
			// small one sits inside its band (punctuation)
			par[find(i)] = find(j)
		}
	}
	groups := map[int][]int{}
	var order []int
	for _, i := range idx {
		root := find(i)
		if _, ok := groups[root]; !ok {
			order = append(order, root)
		}
		groups[root] = append(groups[root], cands[i])
	}
	out := make([][]int, 0, len(order))
	for _, root := range order {
		out = append(out, groups[root])
	}
	return out
}

func (r *rec) run() []Run {
	all := make([]int, len(r.blobs))
	for i := range all {
		all[i] = i
	}
	// Every blob belongs to one candidate line in the horizontal frame and
	// one in the vertical frame. Both readings are recognised; the better
	// runs win (a period sits with the capital beside it, not with the
	// column of periods of a numbered list).
	g0 := r.lines(all, 0)
	g90 := r.lines(all, math.Pi/2)
	n90 := map[int]int{}
	for _, g := range g90 {
		for _, b := range g {
			n90[b] = len(g)
		}
	}
	type job struct {
		blobs  []int
		angles []float64
	}
	var jobs []job
	for _, g := range g0 {
		if len(g) == 1 && n90[g[0]] == 1 {
			jobs = append(jobs, job{g, []float64{0, math.Pi / 2, math.Pi, -math.Pi / 2}})
			continue
		}
		jobs = append(jobs, job{g, []float64{0, math.Pi}})
	}
	for _, g := range g90 {
		if len(g) > 1 {
			jobs = append(jobs, job{g, []float64{math.Pi / 2, -math.Pi / 2}})
		}
	}
	results := make([][]Run, len(jobs))
	var wg sync.WaitGroup
	next := make(chan int)
	for w := 0; w < runtime.NumCPU(); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				var best []Run
				bestScore := 0.0
				for k, a := range jobs[i].angles {
					// Prefer upright readings (6/9, u/n), and for a character
					// alone ("0", "N") the one read from the right side of
					// the sheet to the one read from the left.
					weight := [...]float64{1, 0.97, 0.97, 0.97 * 0.98}[k]
					// A shape scores at most 1, so the angles left cannot
					// change the result once the best is as good as that.
					if bestScore >= weight*float64(len(jobs[i].blobs)) {
						break
					}
					rs, sc := r.recognizeLine(jobs[i].blobs, a)
					if sc *= weight; sc > bestScore {
						best, bestScore = rs, sc
					}
				}
				results[i] = best
			}
		}()
	}
feed:
	for i := range jobs {
		select {
		case next <- i:
		case <-r.done:
			break feed
		}
	}
	close(next)
	wg.Wait()
	if r.stopped() {
		return nil
	}
	var cands []Run
	for _, rs := range results {
		cands = append(cands, rs...)
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].Score > cands[j].Score })
	used := map[int]bool{}
	var runs []Run
	for _, c := range cands {
		clash := false
		for _, t := range c.Tags {
			if used[t] {
				clash = true
				break
			}
		}
		if clash {
			continue
		}
		for _, t := range c.Tags {
			used[t] = true
		}
		if !c.doubt {
			runs = append(runs, c)
		}
	}
	return runs
}

type match struct {
	t      *template
	f      *face
	score  float64
	em     float64
	base   float64
	origin float64
}

// place scores template t at em size with its ink left edge at x and its
// baseline at base against cluster c.
func place(c *framed, t *template, em, x, base float64) float64 {
	return placeAbove(c, t, em, x, base, math.Inf(-1), false, nil)
}

// placeCache serves the place calls of one cluster. The cluster's raster
// depends only on the window, and templates of the same height share a
// window, so each window's raster is kept; the template raster reuses one
// buffer. It is not safe for concurrent use.
type placeCache struct {
	c       *framed
	windows map[placeKey][]bool
	buf     []bool
	edges   []edge
	fs      fillScratch
}

type placeKey struct {
	x0, y0, px float64
	w, h       int
}

// placeAbove is place with tolerantAbove's early exit. pc, if not nil,
// must have been made for c.
func placeAbove(c *framed, t *template, em, x, base, floor float64, strict bool, pc *placeCache) float64 {
	if pc == nil {
		pc = &placeCache{c: c}
	}
	ox := x - t.minX*em
	tx0, ty0 := ox+t.minX*em, base+t.minY*em
	tx1, ty1 := ox+t.maxX*em, base+t.maxY*em
	px := em / 28
	b0 := windowBitmap(math.Min(c.x0, tx0)-px, math.Min(c.y0, ty0)-px, math.Max(c.x1, tx1)+px, math.Max(c.y1, ty1)+px, px)
	key := placeKey{b0.x0, b0.y0, b0.px, b0.w, b0.h}
	if bits, ok := pc.windows[key]; ok {
		b0.bits = bits
	} else {
		b0.bits = make([]bool, b0.w*b0.h)
		c.fillInto(&b0)
		if pc.windows == nil {
			pc.windows = map[placeKey][]bool{}
		}
		pc.windows[key] = b0.bits
	}
	n := b0.w * b0.h
	if cap(pc.buf) < n {
		pc.buf = make([]bool, n)
	}
	b1 := b0
	b1.bits = pc.buf[:n]
	pc.edges = pc.edges[:0]
	for _, rg := range t.rings {
		m := len(rg)
		for k := 0; k < m; k++ {
			p, q := rg[k], rg[(k+1)%m]
			pc.edges = appendEdge(pc.edges,
				drawing.Point{X: ox + p.X*em, Y: base + p.Y*em},
				drawing.Point{X: ox + q.X*em, Y: base + q.Y*em})
		}
	}
	box := b1.fillEdges(pc.edges, &pc.fs, false)
	s := tolerantAbove(&b0, &b1, floor, strict)
	for j := box.j0; j <= box.j1; j++ {
		clear(b1.bits[j*b1.w+box.i0 : j*b1.w+box.i1+1])
	}
	return s
}

// scorer compares many templates against one cluster at a fixed em size
// and baseline, rasterising the cluster once. A scorer is not safe for
// concurrent use: it keeps scratch buffers and a cache between calls.
type scorer struct {
	c        *framed
	em, base float64
	win      *bitmap
	dil      *bitmap
	n        int

	buf   []bool // template raster, all false between calls
	edges []edge
	winds map[placed]*windRaster
	sum   []int32
}

func newScorer(c *framed, em, base float64) *scorer {
	px := em / 28
	x0, x1 := c.x0-0.15*em, math.Max(c.x1, c.x0+1.1*em)+0.15*em
	y0, y1 := math.Min(c.y0, base-0.3*em)-px, math.Max(c.y1, base+1.0*em)+px
	b := newBitmap(x0, y0, x1, y1, px)
	c.fillInto(b)
	return &scorer{c: c, em: em, base: base, win: b, dil: b.dilate(), n: b.count()}
}

type placed struct {
	t  *template
	ox float64 // pen origin along the line
}

func (s *scorer) score(t *template) float64 {
	return s.scoreAt([]placed{{t, s.c.x0 - t.minX*s.em}})
}

// wind returns the winding raster of one placed template in the cluster's
// window, rasterising it on first use.
func (s *scorer) wind(pl placed) *windRaster {
	if w, ok := s.winds[pl]; ok {
		return w
	}
	em := s.em
	s.edges = s.edges[:0]
	for _, rg := range pl.t.rings {
		n := len(rg)
		for k := 0; k < n; k++ {
			p, q := rg[k], rg[(k+1)%n]
			s.edges = appendEdge(s.edges,
				drawing.Point{X: pl.ox + p.X*em, Y: s.base + p.Y*em},
				drawing.Point{X: pl.ox + q.X*em, Y: s.base + q.Y*em})
		}
	}
	w := s.win.windEdges(s.edges)
	if s.winds == nil {
		s.winds = map[placed]*windRaster{}
	}
	s.winds[pl] = w
	return w
}

// scoreAt scores the placed templates, drawn together with the nonzero
// rule, against the cluster. The templates' winding numbers add, so each
// template is rasterised once per placement and pairs (splitPair) only
// sum two small rasters. Only the pixels near the templates' ink are
// visited: elsewhere the template raster is empty, so those pixels add
// only to the cluster's own count s.n.
func (s *scorer) scoreAt(ps []placed) float64 {
	return s.scoreAbove(ps, math.Inf(-1), false)
}

// scoreAbove is scoreAt, except that it returns 0 early for a placement
// whose score cannot exceed floor (or reach it, when orEqual is false).
// The bound used is exact: with ra <= 1 the score is at most
// 0.5*rb + 0.5*in/un, and those terms come from the first, cheaper pass.
func (s *scorer) scoreAbove(ps []placed, floor float64, strict bool) float64 {
	if s.n == 0 {
		return 0
	}
	if s.buf == nil {
		s.buf = make([]bool, len(s.win.bits))
	}
	var ws [4]*windRaster
	list := ws[:0]
	box := pixBox{s.win.w, s.win.h, -1, -1}
	for _, pl := range ps {
		w := s.wind(pl)
		if w.box.empty() {
			continue
		}
		list = append(list, w)
		box = pixBox{min(box.i0, w.box.i0), min(box.j0, w.box.j0), max(box.i1, w.box.i1), max(box.j1, w.box.j1)}
	}
	if box.empty() {
		return 0
	}
	w, h := s.win.w, s.win.h
	win, dil, v := s.win.bits, s.dil.bits, s.buf
	nb, mb, in := 0, 0, 0
	set := pixBox{w, h, -1, -1}
	if n := box.i1 - box.i0 + 1; cap(s.sum) < n {
		s.sum = make([]int32, n)
	}
	sum := s.sum[:box.i1-box.i0+1]
	for j := box.j0; j <= box.j1; j++ {
		clear(sum)
		for _, r := range list {
			if j < r.box.j0 || j > r.box.j1 {
				continue
			}
			bw := r.box.i1 - r.box.i0 + 1
			row := r.wind[(j-r.box.j0)*bw : (j-r.box.j0+1)*bw]
			dst := sum[r.box.i0-box.i0:]
			for i, x := range row {
				dst[i] += x
			}
		}
		for i := box.i0; i <= box.i1; i++ {
			if sum[i-box.i0] == 0 {
				continue
			}
			k := j*w + i
			v[k] = true
			set = pixBox{min(set.i0, i), min(set.j0, j), max(set.i1, i), max(set.j1, j)}
			nb++
			if dil[k] {
				mb++
			}
			if win[k] {
				in++
			}
		}
	}
	if set.empty() {
		return 0
	}
	if un := s.n + nb - in; un > 0 {
		ub := 0.5*(float64(mb)/float64(nb)) + 0.5*float64(in)/float64(un)
		if ub < floor || (strict && ub == floor) {
			for j := set.j0; j <= set.j1; j++ {
				clear(v[j*w+set.i0 : j*w+set.i1+1])
			}
			return 0
		}
	}
	// cluster pixels with a template pixel in their 3×3 neighbourhood
	ma := 0
	for j := max(set.j0-1, 0); j <= min(set.j1+1, h-1); j++ {
		for i := max(set.i0-1, 0); i <= min(set.i1+1, w-1); i++ {
			if !win[j*w+i] {
				continue
			}
		near:
			for y := max(j-1, 0); y <= min(j+1, h-1); y++ {
				for x := max(i-1, 0); x <= min(i+1, w-1); x++ {
					if v[y*w+x] {
						ma++
						break near
					}
				}
			}
		}
	}
	for j := set.j0; j <= set.j1; j++ {
		clear(v[j*w+set.i0 : j*w+set.i1+1])
	}
	un := s.n + nb - in
	if un == 0 {
		return 0
	}
	ra, rb := float64(ma)/float64(s.n), float64(mb)/float64(nb)
	return 0.5*(ra*rb) + 0.5*float64(in)/float64(un)
}

// tidy drops strip-only glyphs standing apart at the ends of a run (wire
// stubs next to labels; a colon is no stub), joins two single quotes drawn
// as one double quote, and collects the run's polygon tags.
func tidy(r *Run, em float64, f *face) {
	g := r.Glyphs
	isSpace := func(i int) bool { return i >= 0 && i < len(g) && g[i].Rune == " " }
	stub := func(q Glyph) bool { return q.kind != inkGlyph && q.Rune != ":" && q.Rune != ";" }
	for len(g) > 0 && stub(g[0]) && (len(g) == 1 || isSpace(1)) {
		g = g[1:]
		for len(g) > 0 && g[0].Rune == " " {
			g = g[1:]
		}
	}
	for n := len(g); n > 0 && stub(g[n-1]) && (n == 1 || isSpace(n-2)); n = len(g) {
		g = g[:n-1]
		for len(g) > 0 && g[len(g)-1].Rune == " " {
			g = g[:len(g)-1]
		}
	}
	// The strokes of a double quote stand 0.18 em apart and two single
	// quotes typed one after the other 0.19 em, which cannot be told apart
	// on a plotter's grid; it is taken for the double quote.
	apart := math.Max(0.17, f.adv("'")+0.02)
	var out []Glyph
	for i := 0; i < len(g); i++ {
		if g[i].Rune == "'" && i+1 < len(g) && g[i+1].Rune == "'" && g[i+1].Origin.Dist(g[i].Origin) < apart*em {
			q := g[i]
			q.Rune = "\""
			q.End = q.Origin.Add(g[i].End.Sub(g[i].Origin).Scale(f.adv("\"") / f.adv("'")))
			q.tags = append(append([]int(nil), g[i].tags...), g[i+1].tags...)
			out = append(out, q)
			i++
			continue
		}
		out = append(out, g[i])
	}
	r.Glyphs = out
	r.Tags = nil
	for _, q := range out {
		r.Tags = append(r.Tags, q.tags...)
	}
}

// hasAlnum requires a letter or digit that is more than a vertical bar:
// runs of only "I", "l", "|", "i" are usually hatching or line work.
func hasAlnum(r *Run) bool {
	for _, g := range r.Glyphs {
		for _, c := range g.Rune {
			if strings.ContainsRune("Il|i", c) {
				continue
			}
			if c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == 'Ω' || c == 'µ' {
				return true
			}
		}
	}
	return false
}

func median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	return s[len(s)/2]
}

// recognizeLine recognises one candidate line in frame a. It returns the runs
// and the total score (sum of matched glyph scores).
func (r *rec) recognizeLine(blobs []int, a float64) ([]Run, float64) {
	// clusters: blobs overlapping along the line belong to one character
	fs := make([]*framed, len(blobs))
	for i, b := range blobs {
		fs[i] = r.frame([]int{b}, a)
	}
	sort.Slice(fs, func(i, j int) bool { return fs[i].x0 < fs[j].x0 })
	var cl []*framed
	for _, f := range fs {
		if n := len(cl); n > 0 {
			p := cl[n-1]
			ov := math.Min(p.x1, f.x1) - math.Max(p.x0, f.x0)
			if ov >= 0.5*math.Min(p.w(), f.w()) {
				p.blobs = append(p.blobs, f.blobs...)
				for _, e := range f.ends {
					p.ends = append(p.ends, len(p.rings)+e)
				}
				p.rings = append(p.rings, f.rings...)
				p.x0, p.y0 = math.Min(p.x0, f.x0), math.Min(p.y0, f.y0)
				p.x1, p.y1 = math.Max(p.x1, f.x1), math.Max(p.y1, f.y1)
				continue
			}
		}
		cp := *f
		cl = append(cl, &cp)
	}
	maxH := 0.0
	for _, c := range cl {
		maxH = math.Max(maxH, c.h())
	}
	if maxH <= 0 || (r.opt.MinCapH > 0 && maxH < r.opt.MinCapH) {
		return nil, 0
	}
	// pass 1: size-free matching of the taller clusters
	var ems, bases []float64
	faceScore := make([]float64, len(r.faces))
	for _, c := range cl {
		if r.stopped() {
			return nil, 0
		}
		if c.h() < 0.5*maxH || r.kind(c) == inkBar {
			continue
		}
		var best match
		pc := &placeCache{c: c}
		for fi, f := range r.faces {
			for _, t := range f.glyphs {
				if t.h() < 0.3 {
					continue
				}
				em := c.h() / t.h()
				if math.Abs(c.w()/em-t.w()) > 0.12+0.15*t.w() || !r.mayMatch(c, t) {
					continue
				}
				// best is kept only if it reaches MinScore, so a
				// template that can neither beat it nor reach MinScore
				// need not be scored in full
				floor, strict := r.opt.MinScore, false
				if best.score >= floor {
					floor, strict = best.score, true
				}
				s := placeAbove(c, t, em, c.x0, c.y0-t.minY*em, floor, strict, pc)
				if s > best.score {
					best = match{t: t, f: r.faces[fi], score: s, em: em, base: c.y0 - t.minY*em}
				}
			}
		}
		if best.score >= r.opt.MinScore {
			ems = append(ems, best.em)
			bases = append(bases, best.base)
			for fi, f := range r.faces {
				if f == best.f {
					faceScore[fi] += best.score
				}
			}
		}
	}
	if len(ems) == 0 {
		return nil, 0
	}
	em, base := median(ems), median(bases)
	fbest := 0
	for fi := range r.faces {
		if faceScore[fi] > faceScore[fbest] {
			fbest = fi
		}
	}
	f := r.faces[fbest]
	// The size-free pass can read a line of capitals as a larger line of
	// lower case (SOV1 as "sov", dropping the 1), most often when the
	// drawing's font is not available. Also try the size that makes the
	// tallest characters capitals, and keep the reading that explains
	// more of the line.
	runs, total := r.pass2(cl, a, f, em, base)
	var capBases []float64
	for _, c := range cl {
		if c.h() > 0.9*maxH && r.kind(c) != inkBar {
			capBases = append(capBases, c.y0)
		}
	}
	if em2 := maxH / f.capH; len(capBases) > 0 && math.Abs(em2-em) > 0.08*em {
		if runs2, total2 := r.pass2(cl, a, f, em2, median(capBases)); total2 > total || em2 < em && total2 > sameCase*total {
			runs, total = runs2, total2
		}
	}
	return runs, total
}

// markFits reports whether a small mark (a period, a hyphen, a quote) has
// the proportions of template t. The limits above are shares of the em,
// which for a mark are as large as the mark itself: a round dot half way
// up a line passed for a bold hyphen. The size may be off by TouchEps,
// the step the plotter rounds to, before it counts.
func markFits(c *framed, t *template, em float64) bool {
	if math.Max(t.w(), t.h()) > 0.45 {
		return true
	}
	off := func(have, want float64) float64 {
		d := math.Max(0, math.Abs(have-want)-math.Max(c.seam, 0))
		return math.Log(1 + d/math.Max(math.Min(have, want), 1e-300))
	}
	return off(c.w(), t.w()*em)+off(c.h(), t.h()*em) < 0.4
}

// sameCase is how near the reading of a line as capitals must come to the
// one as small letters to be preferred. "SOV", "X" and "COZ" have the same
// shapes in both, and lettering on drawings is in capitals.
const sameCase = 0.95

// gapSpaces returns the spaces a gap of sp space widths adds to a run: sp
// rounded, at least 1 and at most maxGapSpaces, so a huge MaxGapEm (or a
// font with a zero-width space, making sp infinite) cannot add an
// unbounded number. The caller has checked sp > SpaceRatio.
func gapSpaces(sp float64) int {
	sp = math.Round(sp)
	if !(sp > 1) { // also NaN
		return 1
	}
	return int(min(sp, maxGapSpaces))
}

// pass2 recognises the clusters of a line at a fixed em size and baseline.
func (r *rec) pass2(cl []*framed, a float64, f *face, em, base float64) ([]Run, float64) {
	if r.opt.MinCapH > 0 && em*f.capH < r.opt.MinCapH {
		return nil, 0
	}
	var runs []Run
	total := 0.0
	var cur *Run
	var lastEnd float64
	var n [3]int                     // glyphs of each inkKind
	first, past := 0, 0              // the clusters of cur are among cl[first:past]
	read := make([]int, len(cl))     // 1 + index in runs of the run each cluster went to; 0 unread
	wide := make([]float64, len(cl)) // ink width over the template's, for whole letters; 0 unknown, -1 a pair
	flush := func() {
		if cur != nil {
			tidy(cur, em, f)
		}
		if cur != nil && len(cur.Glyphs) > 0 && lettering(n) && hasAlnum(cur) {
			runs = append(runs, *cur)
		} else if cur != nil {
			total -= cur.Score
			// only cur's own clusters, not the line, which would be
			// quadratic for a long line of runs that are dropped
			for i := first; i < past; i++ {
				if read[i] == len(runs)+1 {
					read[i] = 0
				}
			}
		}
		cur = nil
		n = [3]int{}
	}
	alt := map[string]match{}
	for ci, c := range cl {
		if r.stopped() {
			return nil, 0
		}
		if c.w() > 4*em || c.h() > 4*em {
			// Not a character, and too big to rasterise at glyph
			// resolution.
			flush()
			continue
		}
		var best match
		sc := newScorer(c, em, base)
		for _, t := range f.glyphs {
			if math.Abs(c.w()-t.w()*em) > 0.12*em+0.2*t.w()*em {
				continue
			}
			if math.Abs(c.h()-t.h()*em) > 0.06*em+0.1*t.h()*em || !markFits(c, t, em) || !r.mayMatch(c, t) {
				continue
			}
			s := sc.score(t)
			if s > alt[t.r].score {
				alt[t.r] = match{t: t, f: f, score: s}
			}
			if s > best.score {
				best = match{t: t, f: f, score: s}
			}
		}
		best = preferCommon(best, alt, c, em, base)
		clear(alt)
		if best.score < r.opt.MinScore {
			// Marks that fonts set at different heights, and a colon that
			// is a text of its own between a name and its value, set a
			// little off the baseline of either.
			for _, m := range []string{":", "+", "°"} {
				t := f.byRune[m]
				if t == nil || math.Abs(c.w()-t.w()*em) > 0.05*em || math.Abs(c.h()-t.h()*em) > 0.05*em ||
					math.Abs(c.y0-base-t.minY*em) > 0.12*em {
					continue
				}
				if s := newScorer(c, em, c.y0-t.minY*em).score(t); s >= r.opt.MinScore && s > best.score {
					best = match{t: t, f: f, score: s}
				}
			}
		}
		if r.opt.Debug != nil {
			name := "?"
			if best.t != nil {
				name = best.t.r
			}
			fmt.Fprintf(r.opt.Debug, "outlinetext a=%.0f em=%.4f cl w=%.3f h=%.3f y0=%.3f base=%.3f best=%q %.2f\n", a*180/math.Pi, em, c.w()/em, c.h()/em, (c.y0-base)/em, base, name, best.score)
		}
		kind := r.kind(c)
		var glyphs []placed
		score := best.score
		if best.t != nil && strings.Contains("Oo0", best.t.r) && !best.t.round && c.assembled().circle {
			// a terminal or a lamp drawn with a pen, not a letter
			flush()
			continue
		}
		if best.score >= r.opt.MinScore && !(kind != inkGlyph && !strings.Contains(straightChars, best.t.r)) {
			glyphs = []placed{{best.t, c.x0 - best.t.minX*em}}
		} else if kind == inkGlyph && c.w() > 0.45*em {
			// kerned letters that touch (TA, WY, AV...) form one blob
			if ps, sc2 := r.splitPair(sc, f); sc2 >= r.opt.MinScore+pairMargin {
				glyphs, score = ps, sc2
			}
		}
		if glyphs == nil {
			flush()
			continue
		}
		for gi, pl := range glyphs {
			t, ox := pl.t, pl.ox
			end := ox + t.adv*em
			if cur != nil && gi == 0 {
				gap := ox - lastEnd
				if gap > r.opt.MaxGapEm*em || gap < -0.4*em {
					flush()
				} else if sp := gap / (f.spaceAdv * em); sp > r.opt.SpaceRatio {
					for k := range gapSpaces(sp) {
						o := ox - gap + float64(k)*f.spaceAdv*em
						cur.Glyphs = append(cur.Glyphs, Glyph{Rune: " ",
							Origin: unrotPt(drawing.Point{X: o, Y: base}, a),
							End:    unrotPt(drawing.Point{X: o + f.spaceAdv*em, Y: base}, a)})
					}
				}
			}
			if cur == nil {
				first = ci
				cur = &Run{Size: em, CapH: em * f.capH, Angle: a, Bold: f.bold, Key: r.blobs[c.blobs[0]].key}
			}
			cur.Glyphs = append(cur.Glyphs, Glyph{Rune: t.r,
				Origin: unrotPt(drawing.Point{X: ox, Y: base}, a),
				End:    unrotPt(drawing.Point{X: end, Y: base}, a)})
			lastEnd = end
		}
		first := len(cur.Glyphs) - len(glyphs)
		for _, b := range c.blobs {
			cur.Glyphs[first].tags = append(cur.Glyphs[first].tags, r.blobTags(b)...)
		}
		for k := first; k < len(cur.Glyphs); k++ {
			cur.Glyphs[k].kind = kind
		}
		n[kind]++
		read[ci] = len(runs) + 1
		past = ci + 1
		if len(glyphs) > 1 {
			wide[ci] = -1
		} else if kind == inkGlyph {
			wide[ci] = c.w() / (glyphs[0].t.w() * em)
		}
		cur.Score += score
		total += score
	}
	flush()
	r.markPartWords(cl, read, wide, runs, em, f.capH*em)
	return runs, total
}

// maxMisfit is how far the letters of a line may be off the template
// font's widths, as the median, for a line with letters that read as
// nothing. Arial, Helvetica, Liberation Sans and FreeSans keep each
// other's widths to 1% or so, and a line read at the size of its capitals
// can be another 4.5% off.
const maxMisfit = 0.07

// markPartWords marks what was read of lettering that is not in the
// template font, such as a logo, as doubtful. The letters of it that do fit
// a template are as doubtful as the ones that do not, so all of it stays as
// drawn. The signs are, besides letters that read as nothing:
//
//   - they are a third or more of a word's letters, and at least two; or
//   - the letters around them are wider or narrower than the font's.
//
// Letters of another width that are spaced out one by one ("C O N T") are
// such lettering too, whether or not all of them read.
//
// read[i] is 1 + the index in runs of the run cluster i is in, or 0; wide
// is its ink width over its template's, 0 if not known or -1 for a pair. A
// doubtful run is not returned, but it takes its letters and the lost ones
// beside them with it, or they would come out as other text read upside
// down or one by one across the line.
func (r *rec) markPartWords(cl []*framed, read []int, wide []float64, runs []Run, em, capH float64) {
	letter := func(c *framed) bool {
		return c.h() > 0.8*capH && c.h() < 1.25*capH && c.w() < 1.2*em && r.kind(c) == inkGlyph
	}
	// chains calls f for every stretch of clusters no further apart than
	// gap, with the number of clusters read and of letters lost in it.
	chains := func(gap float64, f func(i, j, got, lost int)) {
		for i := 0; i < len(cl); {
			j, got, lost, x1 := i, 0, 0, math.Inf(-1)
			for ; j < len(cl) && (j == i || cl[j].x0-x1 < gap); j++ {
				x1 = math.Max(x1, cl[j].x1)
				switch {
				case read[j] > 0:
					got++
				case letter(cl[j]):
					lost++
				}
			}
			f(i, j, got, lost)
			i = j
		}
	}
	mark := func(i, j int, ok func(*Run) bool) {
		first, last, take := -1, -1, false
		for k := i; k < j; k++ {
			q := read[k] - 1
			if q >= 0 && q != last {
				// once a run: ok may look at all its text
				last, take = q, ok(&runs[q])
			}
			if q >= 0 && take {
				runs[q].doubt = true
				if first < 0 {
					first = q
				}
			}
		}
		if first < 0 {
			return
		}
		for k := i; k < j; k++ {
			if read[k] == 0 && letter(cl[k]) {
				for _, b := range cl[k].blobs {
					runs[first].Tags = append(runs[first].Tags, r.blobTags(b)...)
				}
			}
		}
	}
	chains(0.35*em, func(i, j, got, lost int) {
		if lost >= 2 && 2*lost >= got {
			mark(i, j, func(run *Run) bool { return !strings.Contains(run.Text(), " ") })
		}
	})
	chains(em, func(i, j, got, lost int) {
		var w []float64
		for k := i; k < j; k++ {
			switch {
			case wide[k] > 0:
				w = append(w, wide[k])
			case wide[k] < 0:
				lost++ // two letters may patch up one of another typeface
			}
		}
		if len(w) < 3 || math.Abs(median(w)-1) <= maxMisfit {
			return
		}
		words, single := 0, 0
		for k, last := i, -1; k < j; k++ {
			if q := read[k] - 1; q >= 0 && q != last {
				last = q
				for _, word := range strings.Fields(runs[q].Text()) {
					words++
					if len([]rune(word)) == 1 {
						single++
					}
				}
			}
		}
		if lost >= 1 || single >= 2 && 2*single >= words {
			mark(i, j, func(*Run) bool { return true })
		}
	})
}

// pairMargin is how much more than one letter a pair must score. There are
// some two thousand pairs to try on a shape, so one of them often comes
// near a shape that is neither: without the margin 400 random polygons
// read as 34 runs instead of 29 (TestJunkDense).
const pairMargin = 0.1

// canTouch reports whether a character may be one of two that touch.
// Letters, digits and the signs that reach as far to the side as they do
// may, and so may the signs of drawings beyond ASCII ("10KΩ", "5µA",
// "Ø20", "80°", "±5", "m²"); a quote, a period or a bracket keeps its
// distance, and as part of a pair only patches up a letter that fits no
// template ("O" as "'D").
func canTouch(r string) bool {
	c, _ := utf8.DecodeRuneInString(r)
	return c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' ||
		strings.ContainsRune("/_-#&°±µØΩ²³", c)
}

// kerned reports whether a pair is one that fonts and typesetters move
// closer together (AV, LT, Ty, P7): a letter that leaves room beside it,
// next to one without an upright stem on that side. Others are set at most
// a little tight, never by both their side bearings, which is what it
// takes to read an "N" as "I" and "M" or as "K" and "I".
func kerned(l, r string) bool {
	return (strings.Contains("AFKLPRTVWXY7krvwxy/", l) || strings.Contains("ATVWXY7tvwxy/", r)) &&
		!strings.Contains("HIJMNUadhilmnqu1", l) && !strings.Contains("BDEFHIKLMNPRUbhiklmnpru", r)
}

// splitPair reads a cluster as two touching characters. The first is
// placed at the cluster's left ink edge, the second so its right ink edge
// meets the cluster's; the implied kerning must be small.
func (r *rec) splitPair(sc *scorer, f *face) ([]placed, float64) {
	c, em := sc.c, sc.em
	shape := c.shapeChecked()
	if mp := r.opt.MaxPairSolidity; shape && mp < 1 && c.clusterSolidity() > mp {
		return nil, 0 // a convex blob, not two touching letters
	}
	// The letters touch, so there is no room between them beyond their side
	// bearings, but the em size is only known to a few percent (capitals of
	// Arial and Helvetica differ by 2%), which over two wide letters adds up.
	loose := 0.03 + 0.03*c.w()/em
	var best []placed
	bestScore := 0.0
	for _, t1 := range f.glyphs {
		// A superscript follows what it is raised on ("m²"), so it is only
		// ever the second of a pair; first, it made "²t" of junk.
		if t1.w()*em > c.w() || !canTouch(t1.r) || t1.r == "²" || t1.r == "³" {
			continue
		}
		if t1.minY*em+sc.base < c.y0-0.1*em || t1.maxY*em+sc.base > c.y1+0.1*em {
			continue
		}
		o1 := c.x0 - t1.minX*em
		for _, t2 := range f.glyphs {
			o2 := c.x1 - t2.maxX*em
			kern := (o2 - (o1 + t1.adv*em)) / em
			if !canTouch(t2.r) || kern > loose || kern < -0.1 && (kern < -0.2 || !kerned(t1.r, t2.r)) {
				continue
			}
			if t2.minY*em+sc.base < c.y0-0.1*em || t2.maxY*em+sc.base > c.y1+0.1*em {
				continue
			}
			if shape && !r.opt.NoHoleMatch && !c.holesMatch(func(n int) bool { return n == t1.holes+t2.holes }) {
				continue
			}
			ps := []placed{{t1, o1}, {t2, o2}}
			// A pair must beat bestScore, and the caller drops a best
			// below MinScore+pairMargin: pairs that can do neither are
			// skipped.
			floor, strict := r.opt.MinScore+pairMargin, false
			if bestScore >= floor {
				floor, strict = bestScore, true
			}
			if s := sc.scoreAbove(ps, floor, strict); s > bestScore {
				best, bestScore = ps, s
			}
		}
	}
	return best, bestScore
}

// inkKind says what a cluster is made of, as evidence that it is a letter
// rather than plotted line work.
type inkKind uint8

const (
	inkGlyph inkKind = iota // shapes no plotted line has
	inkBar                  // one thin strip, or strips in one line: "l", "-", "i"
	inkBars                 // several strips that form a shape: "H", "T", "=", but also a corner or a contact
)

// kind returns the inkKind of a cluster. Letters cut into pieces have
// strips among them (two of the three pieces of an "N"), so strips alone
// decide only when they are nearly all of the ink.
func (r *rec) kind(c *framed) inkKind {
	if c.kindDone {
		return c.inkKind
	}
	strips, all := 0.0, 0.0
	for _, b := range c.blobs {
		for _, p := range r.blobs[b].polys {
			a := 0.0
			for _, rg := range r.polys[p].Rings {
				a += abs(ringArea(rg))
			}
			all += a
			if r.polys[p].Strip {
				strips += a
			}
		}
	}
	switch {
	case all > 0 && strips < 0.75*all:
		c.inkKind = inkGlyph
	case strips == 0:
		c.inkKind = inkGlyph // no area at all
	case c.pieces() == 1 || c.assembled().solidity > 0.8:
		c.inkKind = inkBar
	default:
		c.inkKind = inkBars
	}
	c.kindDone = true
	return c.inkKind
}

// lettering reports whether a run with n glyphs of each kind is text on
// the evidence of its ink: at least one shape that no plotted line has and
// no more bars than such shapes, or two shapes made of several strips each
// and no more bars than those. One shape of strips alone ("T", "H", "L")
// may as well be a junction or a corner.
func lettering(n [3]int) bool {
	if n[inkGlyph] > 0 {
		return n[inkBar] <= n[inkGlyph]+n[inkBars]
	}
	return n[inkBars] >= 2 && n[inkBar] <= n[inkBars]
}

func (r *rec) blobTags(b int) []int {
	out := make([]int, len(r.blobs[b].polys))
	for i, p := range r.blobs[b].polys {
		out[i] = r.polys[p].Tag
	}
	return out
}

// preferCommon settles look-alike shapes by what drawings usually contain,
// so a font that differs from the templates still reads right: S over $,
// round brackets over braces, and Q over O when the shape descends below
// the baseline (an O never does).
func preferCommon(best match, alt map[string]match, c *framed, em, base float64) match {
	if best.t == nil {
		return best
	}
	near := func(r string, margin float64) bool {
		a, ok := alt[r]
		return ok && a.score >= best.score-margin
	}
	switch best.t.r {
	case "$":
		if near("S", 0.2) {
			return alt["S"]
		}
	case "}":
		if near(")", 0.2) {
			return alt[")"]
		}
	case "{":
		if near("(", 0.2) {
			return alt["("]
		}
	case "O", "0":
		if c.y0 < base-0.04*em && near("Q", 0.25) {
			return alt["Q"]
		}
	case "²", "³":
		for _, r := range []string{"2", "3", "a"} {
			if near(r, 0.1) {
				return alt[r]
			}
		}
	}
	return best
}
