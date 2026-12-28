package outlinetext

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"os"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode"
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
	Tag   int // caller's index, returned in Run.Tags; it need not be unique
}

// Glyph is a recognised character with its pen origin and advance end.
type Glyph struct {
	Rune        string
	Origin, End drawing.Point
	kind        inkKind
	tags        []int // indexes of the cluster's polygons (on its first glyph)
	score       float64
	// For misfit, in em: how much wider the ink is than the template's, and
	// the room before it over what the font leaves. NaN: not known.
	off, gap float64
	ink      float64 // the template's ink width in em, 0 where off is NaN
	cut      bool    // in a word that has lost a sign (markCut)
}

// Run is a recognised piece of text on one baseline.
type Run struct {
	Glyphs []Glyph // spaces included
	Size   float64 // em size in drawing units
	CapH   float64 // cap height in drawing units
	Angle  float64 // radians
	Width  float64 // how wide the letters are set, as a multiple of the font's
	Bold   bool
	Key    string
	Tags   []int // Poly.Tag of each polygon consumed
	Score  float64

	// A sign that was not read stands against the first or the last word,
	// which is then no whole word (cutWords).
	cutHead, cutTail bool
	doubt            bool  // see markPartWords: not text after all, and nor are Tags
	substitute       bool  // read with a DejaVu face, see dropForeign
	shadow           []Run // the line as the other faces read it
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
// Options.MaxPolys, or so many over each other that comparing them would
// take minutes.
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
	faces []*face // of the drawing's font; see also dejaVuFaces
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
	setShapes(faces)
	return &Recognizer{opt: o, faces: faces}, nil
}

// dejaVuFaces are the faces that a program may have put in place of the
// drawing's font, whatever that is, for want of it. All recognizers share
// them, and they are made when the first one reads something: that takes as
// long as the rest of [New]. They are not changed after.
var dejaVuFaces = sync.OnceValue(func() []*face {
	var faces []*face
	for _, f := range []struct {
		name string
		data []byte
		bold bool
	}{{"dejavu", dejaVuTTF, false}, {"dejavu-bold", dejaVuBoldTTF, true}} {
		d, err := loadFace(f.name, f.data, f.bold)
		if err != nil {
			// They are part of the package, and tested.
			panic(fmt.Sprintf("outlinetext: bundled font %s: %v", f.name, err))
		}
		d.substitute = true
		faces = append(faces, d)
	}
	setShapes(faces)
	return faces
})

// setShapes fills in the counters and the solidity of the templates of the
// faces and variants of one font. A line can be read with the other weight's
// templates (the face vote picks one face per line), so a template accepts
// the solidity range of its character over all of them.
func setShapes(faces []*face) {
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
	percent        bool // a ring, a slash and a ring (joinPercent)
}

func (f *framed) w() float64 { return f.x1 - f.x0 }
func (f *framed) h() float64 { return f.y1 - f.y0 }

type rec struct {
	polys []Poly
	blobs []blob
	opt   Options
	faces []*face
	done  <-chan struct{} // the context's Done channel
	// tooMany is set when more polygons lie side by side than makeBlobs
	// compares.
	tooMany bool
}

// Recognize finds text among the polygons and returns it as runs, best
// first by score. Each polygon is used by at most one run (see Run.Tags).
// It does not keep polys. It returns an error wrapping ErrTooLarge for
// more than Options.MaxPolys polygons, or for so many over each other that
// comparing them would take minutes.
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
	if r.tooMany {
		return nil, fmt.Errorf("%w: they lie over each other", ErrTooLarge)
	}
	// Words that lost a sign are taken out last: they still tell the
	// typeface and hold their places until then.
	runs := cutWords(r.dropPartWords(dropForeign(r.run())))
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Until here a run's Tags are indexes into polys: the caller's tags need
	// not tell the polygons apart.
	for i := range runs {
		tags := make([]int, len(runs[i].Tags))
		for k, p := range runs[i].Tags {
			tags[k] = polys[p].Tag
		}
		runs[i].Tags, runs[i].shadow = tags, nil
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
	// A polygon too large for text drops the blob it is in, so all such can be
	// one blob from the start: a page can have a great many over each other.
	huge, first := make([]bool, n), -1
	for _, i := range idx {
		m := 2 * r.opt.MaxCapH
		if huge[i] = m > 0 && (bbs[i][2]-bbs[i][0] > m || bbs[i][3]-bbs[i][1] > m); !huge[i] {
			continue
		}
		if first < 0 {
			first = i
		}
		par[i] = first
	}
	sorted := make([][4]float64, len(idx)) // side by side: there may be billions of pairs
	for a, i := range idx {
		sorted[a] = bbs[i]
	}
	pairs := touchPairs
	for a, i := range idx {
		if a%1024 == 0 && r.stopped() {
			return
		}
		e := r.opt.TouchEps + rounding(bbs[i])
		p := sorted[a]
		for b := a + 1; b < len(sorted); b++ {
			q := &sorted[b]
			if q[0] > p[2]+e {
				break
			}
			if pairs--; pairs < 0 {
				r.tooMany = true
				return
			}
			if !touch.spend(1) {
				return
			}
			if q[1] > p[3]+e || p[1] > q[3]+e {
				continue
			}
			j := idx[b]
			if huge[i] && huge[j] || r.polys[i].Key != r.polys[j].Key {
				continue
			}
			// idx is in order of the left sides, so j is never around i, and
			// level[i] is final: all that lies around i came before it.
			nested := !huge[i] && boxInside(bbs[j], bbs[i])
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
	// pairs calls f for every two blobs of a key that are no further apart
	// than reach, and reports false if it was stopped. There may be billions.
	steps := 0
	pairs := func(f func(i, j int)) bool {
		for x, i := range idx {
			for _, j := range idx[x+1:] {
				if steps++; steps%4096 == 0 && r.stopped() {
					return false
				}
				if fr[j].x0 > fr[i].x1+reach {
					break
				}
				if r.blobs[cands[i]].key == r.blobs[cands[j]].key {
					f(i, j)
				}
			}
		}
		return !r.stopped()
	}
	marks := make([]*mark, len(cands)) // the blobs that may be accents, drawn once each
	accent := func(i, j int) bool {
		if !markOver(fr[i], fr[j]) {
			return false
		}
		if marks[j] == nil {
			if r.stopped() {
				return false
			}
			marks[j] = newMark(r.frame([]int{cands[j]}, a).rings)
		}
		return r.faces[0].accentShaped(fr[i].h(), marks[j], r.opt.TouchEps)
	}
	bars := make([]bool, len(cands))  // a letter is beside it, as beside an underscore
	ruled := make([]bool, len(cands)) // a letter is over it: a rule, not an underscore
	if !pairs(func(i, j int) {
		fi, fj := fr[i], fr[j]
		for _, p := range [2][2]int{{i, j}, {j, i}} {
			beside, under := underscore(fr[p[0]], fr[p[1]])
			bars[p[1]], ruled[p[1]] = bars[p[1]] || beside, ruled[p[1]] || under
		}
		if dotOver(fi, fj) || dotOver(fj, fi) || accent(i, j) || accent(j, i) {
			par[find(i)] = find(j)
			return
		}
		hmin, hmax := math.Min(fi.h(), fj.h()), math.Max(fi.h(), fj.h())
		ov := math.Min(fi.y1, fj.y1) - math.Max(fi.y0, fj.y0)
		if ov < 0.4*hmin || hmin <= 0 || fj.x0-fi.x1 > 0.9*hmax {
			return
		}
		// a much taller neighbour is not part of the same line unless the
		// small one sits inside its band (punctuation)
		par[find(i)] = find(j)
	}) {
		return nil
	}
	if slices.Contains(bars, true) {
		// A bar in a row with a rule is none either: a dashed line. rule is
		// how far the next one is from each bar.
		var rules []*framed
		for i, is := range ruled {
			if is {
				rules = append(rules, fr[i])
			}
		}
		rule := make([]float64, len(cands))
		for i, is := range bars {
			rule[i] = math.Inf(1)
			if !is {
				continue
			}
			if r.stopped() {
				return nil
			}
			b := fr[i]
			for _, c := range rules {
				if math.Abs(c.y1-b.y1) < 0.5*b.h() {
					rule[i] = min(rule[i], max(c.x0-b.x1, b.x0-c.x1))
				}
			}
		}
		// The letters of each bar are looked for again: to keep them from the
		// first time could take a list as long as all the pairs.
		if !pairs(func(i, j int) {
			for _, p := range [2][2]int{{i, j}, {j, i}} {
				if a, b := p[0], p[1]; bars[b] && rule[b] >= 3*fr[a].h() {
					if beside, _ := underscore(fr[a], fr[b]); beside {
						par[find(a)] = find(b)
					}
				}
			}
		}) {
			return nil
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

// underscore looks at whether b is an underscore of the letter a: a flat bar
// about as wide as a letter, under the baseline, so that it shares no height
// with the letters of its word. beside is set if it stands next to the
// letter, as an underscore does, and under if it lies below the letter.
func underscore(a, b *framed) (beside, under bool) {
	h := a.h()
	gap := a.y0 - b.y1
	if !(gap > 0.05*h && gap < 0.45*h && b.h() < 0.2*h && b.w() > 0.45*h) || a.h() < 0.3*a.w() {
		return false, false
	}
	if over := math.Min(a.x1, b.x1) - math.Max(a.x0, b.x0); over > 0.4*math.Min(a.w(), b.w()) {
		return false, true
	}
	return b.w() < 1.4*h && max(b.x0-a.x1, a.x0-b.x1) < 0.35*h, false
}

// markOver reports whether b is the accent of the letter a: small, close
// above it and over its middle.
func markOver(a, b *framed) bool {
	h := a.h()
	gap := b.y0 - a.y1
	mid := (b.x0 + b.x1) / 2
	wide, lean := 1.2*a.w(), 0.0
	if a.w() < 0.3*h {
		// The accent of an í is wider than its stem and leans off it.
		wide, lean = 3*a.w(), a.w()
	}
	return gap > 0.03*h && gap < 0.3*h && b.h() < 0.4*h && b.w() < wide && b.w() > 0.1*h &&
		mid > a.x0-lean && mid < a.x1+lean
}

// dotOver reports whether b is the dot of the i or j whose stem is a. Beside
// low letters only ("rev") nothing else of the line reaches up to it. It
// stands a fifth of the stem's height above an i and a seventh above a j,
// a tenth in bold; what lies closer is a piece of a symbol.
func dotOver(a, b *framed) bool {
	h := a.h()
	gap := b.y0 - a.y1
	return gap > 0.07*h && gap < 0.25*h && a.w() < 0.35*h &&
		b.h() < 0.3*h && b.w() < 0.35*h && b.w() < 1.5*a.w() && b.w() > 0.4*b.h() && b.w() < 2.5*b.h() &&
		math.Min(a.x1, b.x1)-math.Max(a.x0, b.x0) >= 0.5*math.Min(a.w(), b.w())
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
	var once sync.Once
	var panicked any // the first panic of a worker
	next := make(chan int)
	read := func(i int) {
		// A panic in a goroutine of ours would end the program whatever
		// the caller recovers, so it is raised again in the caller's.
		defer func() {
			if v := recover(); v != nil {
				once.Do(func() { panicked = v })
			}
		}()
		var best []Run
		bestScore := 0.0
		for k, a := range jobs[i].angles {
			// Prefer upright readings (6/9, u/n). A character alone
			// ("0", "N") has four: upside down it must fit clearly
			// better than upright, since many look the same both ways,
			// and it is read from the right side of the sheet rather
			// than from the left.
			weight := [...]float64{1, 0.97, 0.97 * 0.97, 0.97 * 0.97 * 0.98}[k]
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
	for range min(len(jobs), runtime.GOMAXPROCS(0)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				read(i)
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
	if panicked != nil {
		panic(panicked)
	}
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

// wellRead is the mean score per character, spaces counted, from which
// lettering set at another width than the font's is taken to read well.
const wellRead = 0.85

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
	windows map[placeKey][]uint64
	buf     []uint64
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
		b0.blank()
		c.fillInto(&b0)
		if pc.windows == nil {
			pc.windows = map[placeKey][]uint64{}
		}
		pc.windows[key] = b0.bits
	}
	n := len(b0.bits)
	if cap(pc.buf) < n {
		pc.buf = make([]uint64, n)
	}
	b1 := b0
	b1.bits = pc.buf[:n]
	pc.edges = placedEdges(pc.edges[:0], t, em, ox, base)
	box := b1.fillEdges(pc.edges, &pc.fs, false)
	s := tolerantAbove(&b0, &b1, floor, strict)
	for j := box.j0; j <= box.j1; j++ {
		clear(b1.row(j))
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

	drawn bitmap // template raster, blank between calls
	edges []edge
	hits  []hit
	winds map[placed]*windRaster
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
	s.edges = placedEdges(s.edges[:0], pl.t, s.em, pl.ox, s.base)
	w := s.win.windEdges(s.edges, &s.hits)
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
	if s.drawn.bits == nil {
		s.drawn = *s.win
		s.drawn.blank()
	}
	var ws [4]*windRaster
	list := ws[:0]
	j0, j1 := s.win.h, -1 // the rows drawn in
	for _, pl := range ps {
		if w := s.wind(pl); !w.box.empty() {
			list = append(list, w)
			j0, j1 = min(j0, w.box.j0), max(j1, w.box.j1)
		}
	}
	defer func() {
		for j := j0; j <= j1; j++ {
			clear(s.drawn.row(j))
		}
	}()
	nb, mb, in := 0, 0, 0
	n := words(s.win.w)
	for i, r := range list {
		for j := r.box.j0; j <= r.box.j1; j++ {
			row := s.drawn.row(j)
			for k, v := range r.ink[(j-r.box.j0)*n:][:n] {
				// Where two are drawn, their windings may cancel.
				for both := row[k] & v; both != 0; both &= both - 1 {
					if x := k*64 + bits.TrailingZeros64(both); windAt(list[:i+1], x, j) == 0 {
						v &^= both & -both
						row[k] &^= both & -both
					}
				}
				row[k] |= v
			}
		}
	}
	for j := j0; j <= j1; j++ {
		win, dil := s.win.row(j), s.dil.row(j)
		for k, v := range s.drawn.row(j) {
			nb += bits.OnesCount64(v)
			mb += bits.OnesCount64(v & dil[k])
			in += bits.OnesCount64(v & win[k])
		}
	}
	if nb == 0 {
		return 0
	}
	if un := s.n + nb - in; un > 0 {
		ub := 0.5*(float64(mb)/float64(nb)) + 0.5*float64(in)/float64(un)
		if ub < floor || (strict && ub == floor) {
			return 0
		}
	}
	// cluster pixels with a template pixel in their 3×3 neighbourhood
	ma := 0
	for j := max(j0-1, 0); j <= min(j1+1, s.win.h-1); j++ {
		for k, v := range s.win.row(j) {
			if v != 0 {
				ma += bits.OnesCount64(v & s.drawn.near(j, k))
			}
		}
	}
	un := s.n + nb - in
	if un == 0 {
		return 0
	}
	ra, rb := float64(ma)/float64(s.n), float64(mb)/float64(nb)
	return 0.5*(ra*rb) + 0.5*float64(in)/float64(un)
}

// windAt is the winding number of pixel (i, j) in all of ws together.
func windAt(ws []*windRaster, i, j int) (n int32) {
	for _, w := range ws {
		if b := w.box; i >= b.i0 && i <= b.i1 && j >= b.j0 && j <= b.j1 {
			n += w.wind[(j-b.j0)*(b.i1-b.i0+1)+i-b.i0]
		}
	}
	return n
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
	if f.substitute {
		g = dropBarPairs(g, em, f, stub)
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
	settleBars(out)
	r.Glyphs = out
	r.Tags = nil
	for _, q := range out {
		r.Tags = append(r.Tags, q.tags...)
	}
}

// barRoom is how much further apart than its advance, in em, two bars must
// be for them to be no letters of one word, and wordRoom how much further a
// bar must be from the letter beside it than the letters of a word are.
const barRoom, wordRoom = 0.07, 0.02

// dropBarPairs takes off either end of a run two bars that stand further
// apart than letters do: the contacts of a drawing. In the drawing's font
// the second of them is a word of its own, which tidy drops, but the bars
// of DejaVu are wide enough to reach each other.
func dropBarPairs(g []Glyph, em float64, f *face, stub func(Glyph) bool) []Glyph {
	blank := func(q Glyph) bool { return q.Rune == " " }
	// Lettering may be spaced wide: the bars are held against the closest
	// letters of the run, two bars side by side left out.
	wide := math.Inf(1)
	for i := range len(g) - 1 {
		if a, b := g[i], g[i+1]; !blank(a) && !blank(b) && !(stub(a) && stub(b)) {
			wide = min(wide, max(0, a.Origin.Dist(b.Origin)-f.adv(a.Rune)*em))
		}
	}
	loose := func(a, b Glyph, room float64) bool {
		return a.Origin.Dist(b.Origin) > (f.adv(a.Rune)+room)*em+wide
	}
	apart := func(a, b Glyph) bool { return stub(a) && stub(b) && loose(a, b, barRoom) }
	trim := func() {
		for len(g) > 0 && blank(g[0]) {
			g = g[1:]
		}
		for len(g) > 0 && blank(g[len(g)-1]) {
			g = g[:len(g)-1]
		}
	}
	if len(g) > 2 {
		j := 1
		for j < len(g)-1 && blank(g[j]) {
			j++
		}
		// The second bar must stand off the word too: it may be its
		// first letter, an I, with one contact before it.
		if apart(g[0], g[j]) && (blank(g[j+1]) || loose(g[j], g[j+1], wordRoom)) {
			g = g[j+1:]
			trim()
		}
	}
	if len(g) > 2 {
		i := len(g) - 2
		for i > 0 && blank(g[i]) {
			i--
		}
		if apart(g[i], g[len(g)-1]) && i > 0 && (blank(g[i-1]) || loose(g[i-1], g[i], wordRoom)) {
			g = g[:i]
			trim()
		}
	}
	return g
}

// settleBars tells I and l apart by the letters beside them: in Arial both
// are a bar, a hair apart in width. A word in capitals has I, and after a
// small letter comes l. Where a word does not say, the shape decides.
func settleBars(g []Glyph) {
	bar := func(i int) bool { return g[i].Rune == "I" || g[i].Rune == "l" }
	at := func(i int) rune {
		if i < 0 || i >= len(g) {
			return 0
		}
		return []rune(g[i].Rune)[0]
	}
	for i := 0; i < len(g); i++ {
		if !bar(i) {
			continue
		}
		// All bars in a row have the same letters beside them.
		j := i + 1
		for j < len(g) && bar(j) {
			j++
		}
		prev, next, to := at(i-1), at(j), ""
		switch {
		case unicode.IsLower(prev), unicode.IsUpper(prev) && unicode.IsLower(next):
			to = "l"
		case unicode.IsUpper(next) && !unicode.IsLetter(prev), unicode.IsUpper(prev) && unicode.IsUpper(next),
			unicode.IsUpper(prev) && next == '_': // DI_1: a name, in capitals
			to = "I"
		}
		for ; i < j; i++ {
			if to != "" {
				g[i].Rune = to
			}
		}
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
	fs = r.joinPercent(fs)
	var cl []*framed
	for _, f := range fs {
		if n := len(cl); n > 0 {
			p := cl[n-1]
			ov := math.Min(p.x1, f.x1) - math.Max(p.x0, f.x0)
			if ov >= 0.5*math.Min(p.w(), f.w()) {
				p.add(f)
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
	// pass 1: size-free matching of the taller clusters, with the faces of
	// the drawing's font (0) and apart from them with the DejaVu faces (1)
	vote := [2]vote{{faces: r.faces}, {faces: dejaVuFaces()}}
	for g := range vote {
		vote[g].score = make([]float64, len(vote[g].faces))
	}
	for _, c := range cl {
		if r.stopped() {
			return nil, 0
		}
		if c.h() < 0.5*maxH || r.kind(c) == inkBar {
			continue
		}
		pc := &placeCache{c: c}
		for g := range vote {
			var best match
			for _, f := range vote[g].faces {
				for _, t := range f.glyphs {
					if t.h() < 0.3 || t.mark != nil || cedilla(t.r) {
						// The other letters give the size of a line: a
						// shape without a mark would take that of a letter
						// with one.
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
						best = match{t: t, f: f, score: s, em: em, base: c.y0 - t.minY*em}
					}
				}
			}
			if best.score >= r.opt.MinScore {
				v := &vote[g]
				v.ems = append(v.ems, best.em)
				v.bases = append(v.bases, best.base)
				v.total += best.score
				for fi, f := range v.faces {
					if f == best.f {
						v.score[fi] += best.score
					}
				}
			}
		}
	}
	runs, total := r.readVoted(cl, a, vote[0], maxH)
	// The DejaVu faces take a line only where they explain clearly more of
	// it: many of their letters are close to Arial's.
	if vote[1].total > dejaVuWorth*vote[0].total {
		runs2, total2 := r.readVoted(cl, a, vote[1], maxH)
		n, fit := glyphs(runs2), dejaVuFit
		if n < dejaVuFew {
			fit = dejaVuSure // a block with two holes is nearly a B
		}
		if total2 > total*dejaVuBetter && total2 >= fit*float64(n) && !sameButCase(runs, runs2) && tellsCase(runs2) {
			if len(runs2) > 0 {
				runs2[0].shadow = runs
			}
			return runs2, total2
		}
	}
	return runs, total
}

// vote is what the letters of a line say about its face and size.
type vote struct {
	faces      []*face
	score      []float64 // by face
	total      float64
	ems, bases []float64
}

// A line is read with the DejaVu faces too when its letters fit them nearly
// as well as those of the drawing's font. That reading is kept when it scores
// this much more and its letters fit: lettering of a third kind matches
// neither, and a little more of it with DejaVu says nothing.
const (
	dejaVuWorth  = 0.97
	dejaVuBetter = 1.02
	dejaVuFit    = 0.9 // mean score of a character; its own lettering has 0.98
	dejaVuFew    = 3   // fewer characters than this must fit dejaVuSure
	dejaVuSure   = 0.96
)

// sameButCase reports whether the two readings differ in the case of their
// letters at most. The shapes of "cs" and "CS" are alike, and only the size
// tells them apart: the drawing's font says it better.
func sameButCase(a, b []Run) bool {
	text := func(runs []Run) string {
		var s []string
		for i := range runs {
			s = append(s, runs[i].Text())
		}
		return strings.Join(s, " ")
	}
	x, y := text(a), text(b)
	return x != y && strings.EqualFold(x, y)
}

// tellsCase reports whether some character of the runs is more than a small
// or a large one of the same shape: "xcs" alone may as well be "XCS".
func tellsCase(runs []Run) bool {
	for i := range runs {
		if strings.Trim(runs[i].Text(), "cosuvwxzCOSUVWXZ ") != "" {
			return true
		}
	}
	return false
}

// glyphs counts the characters of runs, without the spaces.
func glyphs(runs []Run) (n int) {
	for _, r := range runs {
		for _, g := range r.Glyphs {
			if g.Rune != " " {
				n++
			}
		}
	}
	return n
}

// readVoted reads a line with the face that v votes for.
func (r *rec) readVoted(cl []*framed, a float64, v vote, maxH float64) ([]Run, float64) {
	if len(v.ems) == 0 {
		return nil, 0
	}
	em, base := median(v.ems), median(v.bases)
	fbest := 0
	for fi := range v.faces {
		if v.score[fi] > v.score[fbest] {
			fbest = fi
		}
	}
	f := v.faces[fbest]
	runs, total := r.readFace(cl, a, f, em, base, maxH)
	well := clearVote * float64(len(cl))
	if len(v.ems) > maxVoteless || v.total >= clearVote*float64(len(v.ems)) || total >= well {
		return runs, total
	}
	// Too few letters for a vote, and the voted face reads the line poorly:
	// the face that fits one shape best at its own size can be the wrong one
	// ("1" as a bold "l"). Another face is taken only if it reads the line
	// well, its scores over all the shapes: with every face free to read what
	// it can, more of logos and other shapes came out as text.
	for i, g := range v.faces {
		if i == fbest {
			continue
		}
		if other, t := r.readFace(cl, a, g, em, base, maxH); t > total && t >= well {
			runs, total = other, t
		}
	}
	return runs, total
}

// maxVoteless is the most letters a line may have for other faces than the
// voted one to be tried on it.
const maxVoteless = 4

// clearVote is the mean score from which the voted face is trusted however
// few letters voted, and which another face has to reach.
const clearVote = 0.85

// add makes the shapes of g part of f.
func (f *framed) add(g *framed) {
	f.blobs = append(f.blobs, g.blobs...)
	for _, e := range g.ends {
		f.ends = append(f.ends, len(f.rings)+e)
	}
	f.rings = append(f.rings, g.rings...)
	f.x0, f.y0 = math.Min(f.x0, g.x0), math.Min(f.y0, g.y0)
	f.x1, f.y1 = math.Max(f.x1, g.x1), math.Max(f.y1, g.y1)
	f.percent = false
}

// joinPercent makes one cluster of the three shapes of a % sign: a slash, a
// ring at its upper left and one at its lower right. A ring and the slash
// lie over each other by half the ring or a little less, which is too near
// the limit for clusters: the sign fell apart and was left off its number.
// The shapes are sorted by x0.
func (r *rec) joinPercent(fs []*framed) []*framed {
	var used []bool
	for i, s := range fs {
		if r.stopped() {
			return nil
		}
		if len(s.rings) != 1 || s.h() <= 0 || s.w() > s.h() {
			continue
		}
		// half reports whether f is a ring of about half the slash's height.
		half := func(f *framed) bool {
			return len(f.rings) == 2 && f.h() > 0.35*s.h() && f.h() < 0.65*s.h() && f.w() < s.w() &&
				math.Min(f.x1, s.x1)-math.Max(f.x0, s.x0) > 0.2*f.w()
		}
		up, down := -1, -1
		for j := i - 1; j >= 0 && fs[j].x0 > s.x0-s.w(); j-- {
			if f := fs[j]; (used == nil || !used[j]) && half(f) && math.Abs(f.y1-s.y1) < 0.1*s.h() {
				up = j
				break
			}
		}
		for j := i + 1; up >= 0 && j < len(fs) && fs[j].x0 < s.x1; j++ {
			if f := fs[j]; half(f) && math.Abs(f.y0-s.y0) < 0.1*s.h() && f.x1 > s.x1 {
				down = j
				break
			}
		}
		if down < 0 {
			continue
		}
		if used == nil {
			used = make([]bool, len(fs))
		}
		cp := *fs[up] // fs[up] holds one shape, so nothing is shared with it
		cp.add(s)
		cp.add(fs[down])
		cp.percent = true
		fs[up], used[i], used[down] = &cp, true, true
	}
	if used == nil {
		return fs
	}
	out := fs[:0]
	for i, f := range fs {
		if !used[i] {
			out = append(out, f)
		}
	}
	return out
}

// readFace reads a line's clusters with one face at em size em, and at the
// size that makes its tallest clusters, of height maxH, capitals.
func (r *rec) readFace(cl []*framed, a float64, f *face, em, base, maxH float64) ([]Run, float64) {
	// The size-free pass can read a line of capitals as a larger line of
	// lower case (SOV1 as "sov", dropping the 1), most often when the
	// drawing's font is not available. Also try the size that makes the
	// tallest characters capitals, and keep the reading that explains
	// more of the line.
	runs, total, width := r.pass2(cl, a, f, em, base)
	var capBases []float64
	for _, c := range cl {
		if c.h() > 0.9*maxH && r.kind(c) != inkBar {
			capBases = append(capBases, c.y0)
		}
	}
	if em2 := maxH / f.capH; len(capBases) > 0 && math.Abs(em2-em) > 0.08*em {
		base2 := median(capBases)
		if runs2, total2, width2 := r.pass2(cl, a, f, em2, base2); total2 > total || em2 < em && total2 > sameCase*total {
			runs, total, width, em, base = runs2, total2, width2, em2, base2
		}
	}
	// Lettering set wider or narrower than the font fits it poorly, and
	// letters that touch do not fit at all. At its own width it must read
	// well, or it is another typeface.
	if math.Abs(width-1) > minStretch && width > 0.6 && width < 1.6 {
		n := 0
		runs2, total2, more := r.pass2(cl, a, f.scaledX(width), em, base)
		// The first measure is rough where letters were misread.
		if w := width * more; math.Abs(more-1) > 0.01 && w > 0.6 && w < 1.6 {
			if runs3, total3, _ := r.pass2(cl, a, f.scaledX(w), em, base); total3 > total2 {
				runs2, total2, width = runs3, total3, w
			}
		}
		for i := range runs2 {
			runs2[i].Width = width
			n += runs2[i].shapes()
		}
		if total2 > total && total2 >= wellRead*float64(n) {
			runs, total = runs2, total2
		}
	}
	if n := r.tall(cl, maxH, nil); n >= minNarrow && total < wellRead*float64(n) {
		if runs2, total2 := r.readNarrow(cl, a, f, em, base, maxH); total2 > total {
			return runs2, total2
		}
		if em2 := maxH / f.capH; len(capBases) > 0 && math.Abs(em2-em) > 0.02*em {
			if runs2, total2 := r.readNarrow(cl, a, f, em2, median(capBases), maxH); total2 > total {
				return runs2, total2
			}
		}
	}
	return runs, total
}

// Lettering set narrow, of which too little reads at the font's own width to
// tell how narrow it is, is tried at a common width. All of it must read
// then, and well.
const (
	commonNarrow = 0.85
	minNarrow    = 4 // letters
)

// tall counts the clusters of a line that are as high as letters. If read is
// not nil, only those with a polygon in it.
func (r *rec) tall(cl []*framed, maxH float64, read map[int]bool) (n int) {
	for _, c := range cl {
		if c.h() > 0.5*maxH && (read == nil || read[r.blobs[c.blobs[0]].polys[0]]) {
			n++
		}
	}
	return n
}

// readNarrow reads a line with the face set narrow. It returns nothing if
// a letter does not read or they do not read well.
func (r *rec) readNarrow(cl []*framed, a float64, f *face, em, base, maxH float64) (best []Run, most float64) {
	w := commonNarrow
	for range 3 {
		runs, total, more := r.pass2(cl, a, f.scaledX(w), em, base)
		read, n := map[int]bool{}, 0
		for i := range runs {
			runs[i].Width = w
			for _, t := range runs[i].Tags {
				read[t] = !runs[i].doubt
			}
			n += runs[i].shapes()
		}
		if total > most && total >= wellRead*float64(n) && r.tall(cl, maxH, read) == r.tall(cl, maxH, nil) {
			best, most = runs, total
		}
		if w *= more; math.Abs(more-1) < 0.01 || w < 0.6 || w > 1 {
			break
		}
	}
	return best, most
}

// shapes is how many shapes the run was read from: two letters that touch
// are one, with one score.
func (r *Run) shapes() (n int) {
	for _, g := range r.Glyphs {
		if len(g.tags) > 0 {
			n++
		}
	}
	return n
}

// minStretch is how far the letters' widths must be off the font's to try
// the font at their width.
const minStretch = 0.025

// markFits reports whether a small mark (a period, a hyphen, a quote) has
// the proportions of template t. The limits above are shares of the em,
// which for a mark are as large as the mark itself: a round dot half way
// up a line passed for a bold hyphen. The size may be off by TouchEps,
// the step the plotter rounds to, before it counts.
//
// A period may be that of either weight: lettering set a little wide fits
// the letters of the bold face, but its period is a third smaller. Without
// it "24.5" read as "24" and "5". That goes for square ones, as Arial has:
// a round dot may be a junction of the drawing.
func markFits(c *framed, t *template, em float64) bool {
	if math.Max(t.w(), t.h()) > 0.45 {
		return true
	}
	if least, most := lightDot*em, heavyDot*em; t.r == "." && min(c.w(), c.h()) >= least && max(c.w(), c.h()) <= most && c.clusterFill() > squareDot {
		return true
	}
	off := func(have, want float64) float64 {
		d := math.Max(0, math.Abs(have-want)-math.Max(c.seam, 0))
		return math.Log(1 + d/math.Max(math.Min(have, want), 1e-300))
	}
	return off(c.w(), t.w()*em)+off(c.h(), t.h()*em) < 0.4
}

// The sides of a period, in em, lie between these: 0.09 in Arial and 0.14 in
// its bold, less or more by the width the lettering is set at.
const lightDot, heavyDot = 0.08, 0.16

// squareDot is the share of its box that a square dot fills at least; a
// round one fills 0.79.
const squareDot = 0.9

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
// width is the median width of the letters over the font's, or 1 when there
// are too few to tell.
func (r *rec) pass2(cl []*framed, a float64, f *face, em, base float64) (_ []Run, total, width float64) {
	if r.opt.MinCapH > 0 && em*f.capH < r.opt.MinCapH {
		return nil, 0, 1
	}
	var runs []Run
	var cur *Run
	var lastEnd float64
	var unread *framed               // the last cluster that did not read, if it is a sign
	before := -1                     // the run that ends against unread
	var n [3]int                     // glyphs of each inkKind
	first, past := 0, 0              // the clusters of cur are among cl[first:past]
	read := make([]int, len(cl))     // 1 + index in runs of the run each cluster went to; 0 unread
	wide := make([]float64, len(cl)) // ink width over the template's, for whole letters; 0 unknown, -1 a pair
	odd := make([]bool, len(cl))     // read with an accent or a cedilla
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
					read[i], odd[i] = 0, false
				}
			}
		}
		cur = nil
		n = [3]int{}
	}
	alt := map[string]match{}
	for ci, c := range cl {
		if r.stopped() {
			return nil, 0, 1
		}
		if c.w() > 4*em || c.h() > 4*em {
			// Not a character, and too big to rasterise at glyph
			// resolution.
			flush()
			continue
		}
		var best match
		sc := newScorer(c, em, base)
		accented := c.accented(em)
		var marked []*template
		if accented {
			marked = c.marked(f, em)
		}
		for _, t := range f.glyphs {
			if accented != (t.mark != nil) || accented && !slices.Contains(marked, t) {
				continue // a mark over the letter is part of it, or it is not
			}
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
		if best.score < r.opt.MinScore && c.percent && kind == inkGlyph && r.afterNumber(cur, c, lastEnd, em, f.capH*em, base) {
			// The % of one font can be far from that of another, but
			// nothing else after a number is made like this.
			if t := f.byRune["%"]; t != nil {
				best = match{t: t, f: f, score: r.opt.MinScore}
			}
		}
		var glyphs []placed
		score := best.score
		if best.t != nil && strings.Contains("Oo0", best.t.r) && !best.t.round && c.assembled().circle {
			// a terminal or a lamp drawn with a pen, not a letter
			flush()
			continue
		}
		if best.score >= r.opt.MinScore && !(kind != inkGlyph && !strings.Contains(straightChars, best.t.r)) {
			glyphs = []placed{{best.t, c.x0 - best.t.minX*em}}
		}
		if poor := best.score < r.opt.MinScore+pairMargin && best.t != nil && c.w() > max((best.t.w()+farOff)*em, farWide*best.t.w()*em); (glyphs == nil || poor) &&
			kind == inkGlyph && c.w() > 0.45*em {
			// kerned letters that touch (TA, WY, AV...) form one blob
			if ps, sc2 := r.splitPair(sc, f, accented, marked); sc2 >= math.Max(r.opt.MinScore, score)+pairMargin {
				glyphs, score = ps, sc2
			}
		}
		if glyphs == nil {
			if isSign(c, em, f.capH*em, base) {
				unread, before = c, -1
				if cur != nil && math.Abs(c.x0-lastEnd) < attach*em {
					if c.drawnAsSign() {
						cur.cutTail = true
					}
					n := len(runs)
					flush()
					if len(runs) > n {
						before = n
					}
				}
			}
			flush()
			continue
		}
		for gi, pl := range glyphs {
			t, ox := pl.t, pl.ox
			end := ox + t.adv*em
			off, room, ink := math.NaN(), math.NaN(), 0.0
			if len(glyphs) == 1 {
				off, ink = c.w()/em-t.w(), t.w()
			}
			if cur != nil && gi == 0 {
				gap := ox - lastEnd
				room = gap / em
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
				cur = &Run{Size: em, CapH: em * f.capH, Angle: a, Width: 1, Bold: f.bold, Key: r.blobs[c.blobs[0]].key, substitute: f.substitute}
				if unread != nil && math.Abs(c.x0-unread.x1) < attach*em {
					// A rectangle or a triangle may be of the drawing,
					// but not with letters against both its sides.
					cur.cutHead = unread.drawnAsSign() || before >= 0
					if before >= 0 {
						runs[before].cutTail = true
					}
				}
				unread, before = nil, -1
			}
			cur.Glyphs = append(cur.Glyphs, Glyph{Rune: t.r,
				Origin: unrotPt(drawing.Point{X: ox, Y: base}, a),
				End:    unrotPt(drawing.Point{X: end, Y: base}, a),
				score:  score / float64(len(glyphs)), off: off, gap: room, ink: ink})
			lastEnd = end
		}
		first := len(cur.Glyphs) - len(glyphs)
		for _, b := range c.blobs {
			cur.Glyphs[first].tags = append(cur.Glyphs[first].tags, r.blobs[b].polys...)
		}
		for k := first; k < len(cur.Glyphs); k++ {
			cur.Glyphs[k].kind = kind
		}
		n[kind]++
		read[ci] = len(runs) + 1
		past = ci + 1
		for _, g := range glyphs {
			odd[ci] = odd[ci] || g.t.mark != nil || cedilla(g.t.r)
		}
		if len(glyphs) > 1 {
			wide[ci] = -1
		} else if kind == inkGlyph && !c.percent {
			wide[ci] = c.w() / (glyphs[0].t.w() * em)
		}
		cur.Score += score
		total += score
	}
	flush()
	r.markPartWords(cl, read, odd, wide, runs, em, f.capH*em, f.substitute)
	if f.substitute {
		markStrange(runs)
	}
	markCut(runs)
	// Thin letters are left out: their width is mostly that of the pen.
	var ws []float64
	for i, w := range wide {
		if w > 0 && read[i] > 0 && cl[i].w() > 0.3*em {
			ws = append(ws, w)
		}
	}
	if len(ws) < 4 {
		return runs, total, 1
	}
	return runs, total, median(ws)
}

// attach is the widest gap, in em, between a word and a sign of it: less
// than a space.
const attach = 0.2

// isSign reports whether a cluster that did not read looks like a sign of
// the lettering on the line: smaller than its capitals and at their height,
// and no dot, which is read on its own later, nor a ring or a long bar. A
// lost sign is small or raised; symbols as high as the capitals are drawn
// against labels.
func isSign(c *framed, em, capH, base float64) bool {
	size := math.Max(c.w(), c.h())
	in := math.Min(c.y1, base+capH) - math.Max(c.y0, base)
	return size > 0.28*em && c.h() < 0.6*capH && c.w() < em &&
		in > 0.5*math.Min(c.h(), capH) && !c.assembled().circle
}

// drawnAsSign reports whether a cluster has the outline of a sign such as an
// asterisk: many corners, or a hole, and not convex all round. Arrowheads and
// bars are drawn against labels too.
func (c *framed) drawnAsSign() bool {
	n, dents := 0, 0
	for _, ring := range c.rings {
		n += len(ring)
		turn := [2]bool{}
		for i, p := range ring {
			q, s := ring[(i+1)%len(ring)], ring[(i+2)%len(ring)]
			x := (q.X-p.X)*(s.Y-q.Y) - (q.Y-p.Y)*(s.X-q.X)
			turn[0], turn[1] = turn[0] || x > 0, turn[1] || x < 0
		}
		if turn[0] && turn[1] {
			dents++
		}
	}
	return n >= 8 && (dents > 0 || len(c.rings) > 1)
}

// A line set in a DejaVu face fits its templates all but exactly: one whose
// letters fit exactScore as the median does not end in a letter that fits
// less than strangeScore. That is a symbol beside it.
const exactScore, strangeScore = 0.97, 0.86

// markStrange marks the DejaVu runs that have such a shape at an end, for
// markCut: whether the word is whole without it cannot be told.
func markStrange(runs []Run) {
	for i := range runs {
		g := runs[i].Glyphs
		// Only shapes read as one letter count: a letter of a pair has a
		// share of the pair's score, and no width of its own (off).
		var scores []float64
		for _, q := range g {
			if !math.IsNaN(q.off) && q.Rune != " " {
				scores = append(scores, q.score)
			}
		}
		if len(scores) < 3 || median(scores) < exactScore {
			continue
		}
		strange := func(q Glyph) bool { return !math.IsNaN(q.off) && q.score < strangeScore }
		runs[i].cutHead = runs[i].cutHead || strange(g[0])
		runs[i].cutTail = runs[i].cutTail || strange(g[len(g)-1])
	}
}

// markCut marks the letters of the words that have lost a sign: a value
// without its sign is wrong, and the whole of it stays as drawn (cutWords).
func markCut(runs []Run) {
	for _, run := range runs {
		g := run.Glyphs
		if run.cutHead {
			for i := 0; i < len(g) && g[i].Rune != " "; i++ {
				g[i].cut = true
			}
		}
		if run.cutTail {
			for i := len(g) - 1; i >= 0 && g[i].Rune != " "; i-- {
				g[i].cut = true
			}
		}
	}
}

// cutWords takes the letters that markCut marked out of their runs.
func cutWords(runs []Run) []Run {
	out := runs[:0]
	for _, run := range runs {
		g := run.Glyphs
		if !slices.ContainsFunc(g, func(q Glyph) bool { return q.cut }) {
			out = append(out, run)
			continue
		}
		skip := func(q Glyph) bool { return q.cut || q.Rune == " " }
		for len(g) > 0 && skip(g[0]) {
			g = g[1:]
		}
		for len(g) > 0 && skip(g[len(g)-1]) {
			g = g[:len(g)-1]
		}
		run.Glyphs, run.Tags, run.Score = g, nil, 0
		for _, q := range g {
			run.Tags = append(run.Tags, q.tags...)
			run.Score += q.score
		}
		if len(g) > 0 && hasAlnum(&run) {
			out = append(out, run)
		}
	}
	return out
}

// afterNumber reports whether c stands on the line's baseline, as high as a
// capital, right after or one space after a number that run cur ends in.
func (r *rec) afterNumber(cur *Run, c *framed, lastEnd, em, capH, base float64) bool {
	if cur == nil || math.Abs(c.h()-capH) > 0.15*capH || math.Abs(c.y0-base) > 0.1*em ||
		c.x0-lastEnd > min(r.opt.MaxGapEm, 0.6)*em || c.x0-lastEnd < -0.2*em {
		return false
	}
	for i := len(cur.Glyphs) - 1; i >= 0; i-- {
		if g := cur.Glyphs[i].Rune; g != " " {
			return g >= "0" && g <= "9"
		}
	}
	return false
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
func (r *rec) markPartWords(cl []*framed, read []int, odd []bool, wide []float64, runs []Run, em, capH float64, substitute bool) {
	tall := capH
	// Capitals read as small letters are as high as those.
	top := 0.0
	for i, c := range cl {
		if read[i] > 0 && r.kind(c) == inkGlyph {
			top = math.Max(top, c.h())
		}
	}
	if top > 0 && top < 0.8*capH {
		capH = top
	}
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
					runs[first].Tags = append(runs[first].Tags, r.blobs[b].polys...)
				}
			}
		}
	}
	chains(0.35*em, func(i, j, got, lost int) {
		if lost >= 2 && 2*lost >= got {
			mark(i, j, func(run *Run) bool { return !strings.Contains(run.Text(), " ") })
		}
	})
	// Letters of other alphabets can look like Latin ones with an accent (a
	// Greek ό is an ó), and those beside them do not read: a word with an
	// accent against such a shape is left as drawn. So is one read with a
	// DejaVu face, whose letters are close to those of other typefaces.
	chains(0.2*em, func(i, j, _, _ int) {
		accent, unread := substitute, false
		for k := i; k < j; k++ {
			c := cl[k]
			accent = accent || odd[k]
			// as large as a letter, or two that touch
			unread = unread || read[k] == 0 && c.h() > 0.45*em && c.h() < 1.6*tall && c.w() < 2.2*em
		}
		if accent && unread {
			mark(i, j, func(*Run) bool { return true })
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

// farOff is how much wider than a letter, in em, a shape is that passes for
// it only for want of a better one, so that a pair is tried too: an "r" and
// a "t" that touch come near an "h".
const farOff = 0.08

// farWide is the same over the letter's own width: a W of lettering set a
// little wide is no two V.
const farWide = 1.2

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
// meets the cluster's; the implied kerning must be small. One of the two has
// the accent of an accented cluster (RÁ), one of marked, neither that of any
// other.
func (r *rec) splitPair(sc *scorer, f *face, accented bool, marked []*template) ([]placed, float64) {
	c, em := sc.c, sc.em
	touches := func(t *template) bool {
		if t.mark != nil {
			return slices.Contains(marked, t)
		}
		return canTouch(t.r)
	}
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
		if t1.w()*em > c.w() || !touches(t1) || t1.r == "²" || t1.r == "³" {
			continue
		}
		if t1.minY*em+sc.base < c.y0-0.1*em || t1.maxY*em+sc.base > c.y1+0.1*em {
			continue
		}
		o1 := c.x0 - t1.minX*em
		for _, t2 := range f.glyphs {
			o2 := c.x1 - t2.maxX*em
			kern := (o2 - (o1 + t1.adv*em)) / em
			if accented != (t1.mark != nil != (t2.mark != nil)) || !touches(t2) || kern > loose || kern < -0.1 && (kern < -0.2 || !kerned(t1.r, t2.r)) {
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
	// The second letter's right side is the cluster's: see preferCommon.
	if len(best) == 2 && (best[1].t.r == "f" || best[1].t.r == "t") {
		if other := f.byRune[c.footTells(best[1].t.r, em)]; other != nil {
			ps := []placed{best[0], {other, c.x1 - other.maxX*em}}
			if s := sc.scoreAt(ps); s >= bestScore-0.1 {
				return ps, s
			}
		}
	}
	return best, bestScore
}

// footTells returns the other of f and t if the foot of a cluster says that
// r is that one.
func (c *framed) footTells(r string, em float64) string {
	if d := c.footReach(); r == "f" && d > 0.05*em {
		return "t"
	} else if r == "t" && d < -0.05*em {
		return "f"
	}
	return ""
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
	if _, gap := c.markGap(em); gap && best.t.r != "i" && best.t.r != "j" {
		// The dot stands clear of the stem.
		if near("i", 0.2) && alt["i"].score >= alt["j"].score {
			return alt["i"]
		} else if near("j", 0.2) {
			return alt["j"]
		}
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
	case "f", "t":
		// An f reaches out at the top and a t at the foot. The bundled t is
		// shorter than Arial's, which an f then fits as well.
		if other := c.footTells(best.t.r, em); near(other, 0.1) {
			return alt[other]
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
