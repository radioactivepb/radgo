package shape

import (
	"encoding/binary"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/font/internal/varstore"
	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// Table-level fuzz targets: the input replaces one layout table of the
// test font, which reaches the lookup code directly instead of through
// FuzzFont's whole-file mutations.
//
//	go test -run '^$' -fuzz '^FuzzGSUB$' -fuzztime 1m

var (
	fuzzOnce sync.Once
	fuzzSF   *sfnt.Font
)

func fuzzBase(t testing.TB) *sfnt.Font {
	fuzzOnce.Do(func() {
		b, err := os.ReadFile("testdata/dejavu-shape.ttf")
		if err != nil {
			t.Fatal(err)
		}
		if fuzzSF, err = sfnt.Parse(b); err != nil {
			t.Fatal(err)
		}
	})
	return fuzzSF
}

var fuzzTexts = []string{
	"office AVATAR fi",
	"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	"سلام لا مَرْحَبًا",
	"שָׁלוֹם",
	"ẹ́ ຄຳ क्षि ក្រុម",
	"‍́a⃣️",
}

// checkShape shapes the fuzz texts in several directions and checks what
// must hold for any font: clusters point into the text, the output is
// bounded by the buffer limits, and shaping ends in reasonable time.
func checkShape(t *testing.T, f *Font) {
	begin := time.Now()
	for _, s := range fuzzTexts {
		for _, opt := range []*Options{nil, {Direction: RTL}, {Direction: TTB}, {Features: []Feature{{Tag: "smcp", Value: 1}, {Tag: "liga", Value: 0, Start: 1, End: 3}}}} {
			// A font that spends the whole budget every time is
			// slow enough for the fuzzer to call all of them a hang.
			if time.Since(begin) > time.Second {
				return
			}
			start := time.Now()
			out := ShapeString(f, s, opt)
			if d := time.Since(start); d > testutil.Scale(5*time.Second) {
				t.Fatalf("%q took %v", s, d)
			}
			// The buffer stops growing once past its limit, which it
			// can overshoot by what one substitution and the rest of
			// the input add.
			if len(out) > 2*max(len(s)*maxLenFactor, maxLenMin)+64 {
				t.Fatalf("%q: %d glyphs", s, len(out))
			}
			for _, g := range out {
				if g.Cluster < 0 || g.Cluster >= len(s) {
					t.Fatalf("%q: cluster %d", s, g.Cluster)
				}
			}
		}
	}
}

func fuzzLayout(f *testing.F, set func(*Font, data), seeds ...[]byte) {
	for _, s := range seeds {
		if s != nil {
			f.Add(s)
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		font := NewFont(fuzzBase(t))
		set(font, data(b))
		checkShape(t, font)
	})
}

func FuzzGSUB(f *testing.F) {
	sf := fuzzBase(f)
	g := uint32(sf.GlyphIndex('a'))
	fuzzLayout(f, func(font *Font, b data) { font.gsub = parseLayout(b, false) },
		sf.Table("GSUB"),
		gsubOneLookup(3, selfContext(g, 0)),
		gsubOneLookup(40, multiple2(g)))
}

func FuzzGPOS(f *testing.F) {
	sf := fuzzBase(f)
	fuzzLayout(f, func(font *Font, b data) { font.gpos = parseLayout(b, true) }, sf.Table("GPOS"))
}

func FuzzGDEF(f *testing.F) {
	sf := fuzzBase(f)
	fuzzLayout(f, func(font *Font, b data) { font.gdef = parseGDEF(b) }, sf.Table("GDEF"))
}

func FuzzKernTable(f *testing.F) {
	k, err := os.ReadFile("../sfnt/testdata/dejavu-kern.ttf")
	if err != nil {
		f.Fatal(err)
	}
	kf, err := sfnt.Parse(k)
	if err != nil {
		f.Fatal(err)
	}
	fuzzLayout(f, func(font *Font, b data) { font.kern, font.gpos = b, nil }, kf.Table("kern"))
}

// cmap14Seed is a format 14 subtable mapping a + VS1 to glyph g (non-default)
// and e + VS1 to the default glyph.
func cmap14Seed(g uint16) []byte {
	be := binary.BigEndian
	var b []byte
	b = be.AppendUint16(b, 14)
	b = be.AppendUint32(b, 10+11+4+4+4+5)
	b = be.AppendUint32(b, 1)
	b = append(b, 0x00, 0xfe, 0x00) // VS1
	b = be.AppendUint32(b, 21)      // default UVS
	b = be.AppendUint32(b, 29)      // non-default UVS
	b = be.AppendUint32(b, 1)       // default: e
	b = append(b, 0, 0, 'e', 0)
	b = be.AppendUint32(b, 1) // non-default: a -> g
	b = append(b, 0, 0, 'a')
	return be.AppendUint16(b, g)
}

func FuzzCmap14(f *testing.F) {
	sf := fuzzBase(f)
	fuzzTexts := append(fuzzTexts, "a︀e︀x︀")
	_ = fuzzTexts
	fuzzLayout(f, func(font *Font, b data) {
		font.cmap14 = b
		for _, r := range "aex" {
			if g, ok := font.variationGlyph(r, 0xfe00); ok && int(g) >= font.numGlyphs() {
				panic("variation glyph past the font")
			}
		}
	}, cmap14Seed(uint16(sf.GlyphIndex('b'))))
}

// FuzzVertical fuzzes vmtx, with vhea and VORG fixed, for TTB shaping.
func FuzzVertical(f *testing.F) {
	sf := fuzzBase(f)
	n := sf.NumGlyphs()
	var vmtx []byte
	for i := range n {
		vmtx = binary.BigEndian.AppendUint16(vmtx, uint16(1000+i))
		vmtx = binary.BigEndian.AppendUint16(vmtx, uint16(i))
	}
	vorg := []byte{0, 1, 0, 0, 3, 0x20, 0, 1, 0, 5, 3, 0}
	fuzzLayout(f, func(font *Font, b data) {
		font.vmtx, font.numVMetric, font.vorg = b, min(n, len(b)/4), vorg
	}, vmtx, vmtx[:40], []byte(strings.Repeat("\xff", 64)))
}

// selfContext is a ContextSubst format 3 lookup matching one glyph g and
// applying lookup 0 (itself) at it.
func selfContext(g uint32, apply int) []byte {
	be := binary.BigEndian
	var l []byte
	u16 := func(v int) { l = be.AppendUint16(l, uint16(v)) }
	u16(5) // ContextSubst
	u16(0)
	u16(1)
	u16(8)
	// subtable at 8: format 3
	u16(3)
	u16(1)  // glyphCount
	u16(1)  // substCount
	u16(12) // coverage offset (relative to subtable)
	u16(0)  // seqIndex
	u16(apply)
	// coverage at 8+12
	u16(1)
	u16(1)
	u16(int(g))
	return l
}

// multiple2 is a MultipleSubst lookup turning g into g g.
func multiple2(g uint32) []byte {
	be := binary.BigEndian
	var l []byte
	u16 := func(v int) { l = be.AppendUint16(l, uint16(v)) }
	u16(2)
	u16(0)
	u16(1)
	u16(8)
	// subtable at 8: format 1, coverage at +8, 1 sequence at +14
	u16(1)
	u16(8)
	u16(1)
	u16(14)
	// coverage at 16
	u16(1)
	u16(1)
	u16(int(g))
	// pad to 22
	// sequence at 8+14=22: count 2, g, g
	u16(2)
	u16(int(g))
	u16(int(g))
	return l
}

var (
	fuzzVarOnce sync.Once
	fuzzVarSF   *sfnt.Font
)

// fuzzVarBase is the FeatureVariations test font at an instance where
// GPOS anchors vary and a FeatureVariations record is chosen.
func fuzzVarBase(t testing.TB) *sfnt.Font {
	fuzzVarOnce.Do(func() {
		b, err := os.ReadFile("testdata/notosansmono-vf-featvar.ttf")
		if err != nil {
			t.Fatal(err)
		}
		sf, err := sfnt.Parse(b)
		if err != nil {
			t.Fatal(err)
		}
		fuzzVarSF = sf.Instance(map[string]float64{"wght": 900, "wdth": 75})
	})
	return fuzzVarSF
}

// fuzzVarLayout is fuzzLayout on the variable font: set replaces a table,
// then FeatureVariations are chosen again as NewFont does.
func fuzzVarLayout(f *testing.F, set func(*Font, data), seeds ...[]byte) {
	for _, s := range seeds {
		if s != nil {
			f.Add(s)
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		font := NewFont(fuzzVarBase(t))
		set(font, data(b))
		font.gsub.selectVariations(font)
		font.gpos.selectVariations(font)
		checkShape(t, font)
	})
}

// FuzzVariableGSUB fuzzes GSUB with its FeatureVariations and condition
// sets, evaluated at an instance.
func FuzzVariableGSUB(f *testing.F) {
	sf := fuzzVarBase(f)
	fuzzVarLayout(f, func(font *Font, b data) { font.gsub = parseLayout(b, false) }, sf.Table("GSUB"))
}

// FuzzVariableGPOS fuzzes GPOS at an instance: device and VariationIndex
// tables in value records and anchors.
func FuzzVariableGPOS(f *testing.F) {
	sf := fuzzVarBase(f)
	fuzzVarLayout(f, func(font *Font, b data) { font.gpos = parseLayout(b, true) }, sf.Table("GPOS"))
}

// FuzzVariableGDEF fuzzes GDEF, including its item variation store, at an
// instance.
func FuzzVariableGDEF(f *testing.F) {
	sf := fuzzVarBase(f)
	fuzzVarLayout(f, func(font *Font, b data) {
		font.gdef = parseGDEF(b)
		font.vars = varstore.NewInstance(font.gdef.store, font.coords)
	}, sf.Table("GDEF"))
}
