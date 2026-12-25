package text

import (
	"container/list"
	"fmt"
	"maps"
	"math"
	"os"
	"sync"
	"sync/atomic"

	"git.radon.win/radon/radgo/internal/fontfile"
	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/font/shape"
	"git.radon.win/radon/radgo/radlib/image/gfx/colorglyph"
)

var fontSerial atomic.Uint64 // the last Font.serial given out

// Font is a font of a font file. It is immutable and safe to share between
// faces, layouts and goroutines.
//
// A fallback font of a Catalog reads its file when it is first asked for
// something that is in there: a character it has, its Sfnt, its metrics. Has
// is answered without that for the characters it lacks, so a font that no
// text needs takes next to no memory. Where the file cannot be read any more,
// such a Font has no characters. All else is of one version of the file.
type Font struct {
	serial uint64 // names the Font in caches that must not keep it alive
	head   *head  // what is known without the file; nil for a Font of the app

	// loaded is what the parsed file gives, nil until it is read. Use
	// data, or glyph and covers, which do not read it for nothing. The
	// lock is held while the file is read.
	loaded atomic.Pointer[fontData]
	loadMu sync.Mutex

	kernOnce sync.Once
	kernTab  []int16 // [(a-32)*95 + b-32] for printable a, b

	shapeOnce sync.Once
	shaper    *shape.Font // OpenType shaping plans, made on first use

	stemOnce sync.Once
	stem     float64 // vertical stem width in font units, for stem darkening

	hintOnce       sync.Once
	hint           [hintScripts]hintMetrics // slight hinting's zones, by script
	hintScriptOnce sync.Once
	hintScript     []uint8 // script by glyph, on the default instance only

	// Variable fonts: def is the default instance this Font is an
	// Instance of (nil when it is the default itself), and the default's
	// insts holds its Instances by normalized coordinates, with instLRU
	// ordering them most recently used first.
	def     *Font
	instMu  sync.Mutex
	insts   map[string]*list.Element // of *instEntry
	instLRU list.List

	// pingFang is set for the downloaded PingFang (pingfang.go), which
	// behind other fonts draws only the characters of cjkText and asks no
	// more of a line than pingFangAscent and pingFangDescent.
	pingFang bool

	// San Francisco (optical.go): sized is whether the font is fitted to
	// the size of the text, axes the values an Instance was asked for.
	sized          bool
	axes           map[string]float64
	sizesMu        sync.Mutex
	sizes          map[float64]*Font
	opszOnce       sync.Once
	opszLo, opszHi float64
	trakOnce       sync.Once
	trak           [][2]float64

	// Synthetic italic (oblique.go): upright is the Font this one is
	// slanted from (nil for a Font drawn as its file has it), and slanted
	// the upright Font's one slanted copy, made on first use.
	upright     *Font
	obliqueOnce sync.Once
	slanted     *Font
}

// fontData is what a Font has from its parsed file.
type fontData struct {
	sf      *sfnt.Font
	upem    float64
	family  string
	metrics sfnt.Metrics
	script  scriptMetrics // superscript and subscript geometry

	// Printable ASCII is most of what UI text shapes, so its glyphs and
	// advances (and Font.kernTab's kerning pairs) are looked up once
	// rather than through cmap, hmtx and GPOS coverage tables for every
	// character.
	ascii    [128]sfnt.GlyphID
	asciiAdv [128]float64 // font units

	col *colorglyph.Font // colour glyphs, nil for a font without any

	file *fontfile.File // keeps the file shared; nil for one of the app's
	err  error          // why sf is blankFont
}

// instEntry is one cached Instance.
type instEntry struct {
	key string
	f   *Font
}

// maxInstances caps the Instances one variable font keeps, so that an
// app stepping an axis through many values (an animation) cannot grow
// it without bound. Past it, the least recently used Instance is
// dropped from the cache (a Font already returned keeps working).
const maxInstances = 64

// Instance returns f drawn at other variation axis values, keyed by axis
// tag in the axis's design units, such as {"wght": 700} or {"wght": 300,
// "wdth": 87.5}. As in sfnt.Font.Instance, values are clamped to their
// axis's range, NaN values and tags the font has no axis for are
// ignored, and axes not given take their defaults (not f's values, when
// f is itself an instance). Sfnt().Axes lists the axes, and
// Sfnt().NamedInstances the font's named styles with their values.
//
// Calls whose values give the same normalized coordinates return the
// same *Font, so the Renderer, whose glyph cache is keyed by Font,
// rasterizes each glyph once per instance. The default instance is the
// Font the instances were made from, and a font that is not variable
// returns f. Outlines (gvar, CFF2), advances (HVAR or gvar phantom
// points), metrics (MVAR), shaping (GSUB and GPOS variations, through
// radlib's font/shape) and colour glyphs (COLR, through font/color) vary
// with the instance. Instance is safe for concurrent use.
//
// The default instance keeps the 64 most recently used instances. An
// app that animates an axis should step it through a few dozen values
// (round them) rather than a new value every frame, so that instances
// and their glyphs are reused instead of made and rasterized afresh.
func (f *Font) Instance(axes map[string]float64) *Font {
	if f.upright != nil {
		return f.upright.Instance(axes).oblique()
	}
	d := f
	if f.def != nil {
		d = f.def
	}
	var sf *sfnt.Font
	var nc []float64
	if dd := d.loaded.Load(); dd != nil {
		sf = dd.sf.Instance(axes)
		nc = sf.NormalizedCoords()
	} else {
		nc = d.head.normalize(axes)
	}
	// An optical size chosen by the caller, also the default one, is kept
	// at every size of text, so such a font is not the one without it.
	_, chosen := axes["opsz"]
	chosen = chosen && d.sized
	if nc == nil && !chosen {
		return d
	}
	key := make([]byte, 0, 2*len(nc)+1)
	if chosen {
		key = append(key, 1)
	}
	for _, c := range nc {
		v := uint16(int16(math.Round(c * 16384)))
		key = append(key, byte(v>>8), byte(v))
	}
	d.instMu.Lock()
	defer d.instMu.Unlock()
	if e := d.insts[string(key)]; e != nil {
		d.instLRU.MoveToFront(e)
		return e.Value.(*instEntry).f
	}
	g := &Font{serial: fontSerial.Add(1), head: d.head}
	if sf != nil {
		g.loaded.Store(newFontData(sf))
	}
	g.def, g.sized, g.pingFang, g.axes = d, d.sized, d.pingFang, maps.Clone(axes)
	if d.insts == nil {
		d.insts = map[string]*list.Element{}
	}
	if len(d.insts) >= maxInstances {
		old := d.instLRU.Back()
		delete(d.insts, d.instLRU.Remove(old).(*instEntry).key)
	}
	d.insts[string(key)] = d.instLRU.PushFront(&instEntry{string(key), g})
	return g
}

// shapeFont returns the font's shaper.
func (f *Font) shapeFont() *shape.Font {
	if f.upright != nil {
		return f.upright.shapeFont()
	}
	f.shapeOnce.Do(func() { f.shaper = shape.NewFont(f.data().sf) })
	return f.shaper
}

const asciiLo, asciiN = 32, 95

// fixedWidth reports whether f has letters, digits, a space and a full
// stop all equally wide. The post table's isFixedPitch is not asked:
// not every fixed-width font sets it.
func (f *Font) fixedWidth() bool {
	d := f.data()
	for _, r := range "ilW0. " {
		if d.ascii[r] == 0 || d.asciiAdv[r] != d.asciiAdv['W'] {
			return false
		}
	}
	return true
}

// glyph maps r to a glyph. The file is not read for a character that the
// font lacks; a glyph is always of the file as it was read.
func (f *Font) glyph(r rune) sfnt.GlyphID {
	d := f.loaded.Load()
	if d == nil {
		if !f.head.has(r) {
			return 0
		}
		d = f.load()
	}
	if r >= 0 && r < 128 {
		return d.ascii[r]
	}
	return d.sf.GlyphIndex(r)
}

// advance returns the advance of glyph id, which r maps to, in font units.
func (f *Font) advance(r rune, id sfnt.GlyphID) float64 {
	d := f.data()
	if r >= 0 && r < 128 && d.ascii[r] == id {
		return d.asciiAdv[r]
	}
	a, _ := d.sf.GlyphAdvance(id)
	return float64(a)
}

// kern returns the kerning between glyphs a and b, which ra and rb map
// to, in font units.
func (f *Font) kern(ra, rb rune, a, b sfnt.GlyphID) int {
	d := f.data()
	if ra >= asciiLo && ra < asciiLo+asciiN && rb >= asciiLo && rb < asciiLo+asciiN &&
		d.ascii[ra] == a && d.ascii[rb] == b {
		if f.upright != nil {
			f = f.upright // one kerning table for both
		}
		f.kernOnce.Do(f.buildKern)
		return int(f.kernTab[int(ra-asciiLo)*asciiN+int(rb-asciiLo)])
	}
	return d.sf.Kern(a, b)
}

func (f *Font) buildKern() {
	d := f.data()
	t := make([]int16, asciiN*asciiN)
	for i := 0; i < asciiN; i++ {
		a := d.ascii[asciiLo+i]
		if a == 0 {
			continue
		}
		for j := 0; j < asciiN; j++ {
			if b := d.ascii[asciiLo+j]; b != 0 {
				t[i*asciiN+j] = int16(max(-32768, min(32767, d.sf.Kern(a, b))))
			}
		}
	}
	f.kernTab = t
}

// Parse parses a TrueType or OpenType font. For a collection it returns the
// first font; use ParseCollection for the others. The font keeps b, which
// must not be modified afterwards. It returns an error for data that is
// not a TrueType or OpenType font.
func Parse(b []byte) (*Font, error) {
	sf, err := sfnt.Parse(b)
	if err != nil {
		return nil, err
	}
	return newFont(sf), nil
}

// ParseCollection parses font i of a collection (.ttc/.otc). A plain font
// file is a collection of one. It returns an error for data that is not a
// font or collection, or an i outside the collection. The font keeps b,
// which must not be modified afterwards.
func ParseCollection(b []byte, i int) (*Font, error) {
	c, err := sfnt.ParseCollection(b)
	if err != nil {
		return nil, err
	}
	sf, err := c.Font(i)
	if err != nil {
		return nil, err
	}
	return newFont(sf), nil
}

// Open reads and parses font i of the file at path (0 for a plain font
// file). It returns the file's read error, or a parse error that names the
// path. The Font keeps the whole file in memory.
func Open(path string, i int) (*Font, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	f, err := ParseCollection(b, i)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return f, nil
}

func newFont(sf *sfnt.Font) *Font {
	f := &Font{serial: fontSerial.Add(1)}
	f.loaded.Store(newFontData(sf))
	return f
}

func newFontData(sf *sfnt.Font) *fontData {
	upem := float64(sf.UnitsPerEm())
	if upem <= 0 {
		upem = 1000
	}
	f := &fontData{sf: sf, upem: upem, family: familyName(sf), metrics: sf.Metrics()}
	f.script = newScriptMetrics(sf.Table("OS/2"), upem)
	if c := colorglyph.New(sf); c.HasColor() {
		f.col = c
	}
	for r := range f.ascii {
		f.ascii[r] = sf.GlyphIndex(rune(r))
		a, _ := sf.GlyphAdvance(f.ascii[r])
		f.asciiAdv[r] = float64(a)
	}
	return f
}

// familyName returns the name that a font goes by.
func familyName(sf *sfnt.Font) string {
	if fam := sf.Name(sfnt.NameTypographicFamily); fam != "" {
		return fam
	}
	return sf.Name(sfnt.NameFamily)
}

// Sfnt returns the underlying font file. It is never nil: for a Font of a
// Catalog whose file is gone or damaged since the scan it has no glyphs.
func (f *Font) Sfnt() *sfnt.Font { return f.data().sf }

// Family returns the font's family name.
func (f *Font) Family() string {
	if f.head != nil {
		return f.head.family
	}
	return f.data().family
}

// Has reports whether the font maps r to a glyph.
func (f *Font) Has(r rune) bool { return f.glyph(r) != 0 }
