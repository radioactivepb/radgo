package shape

import (
	"encoding/binary"
	"testing"
)

// gsubOneLookup builds a GSUB table whose DFLT script enables 'liga' with
// n copies of lookup, given as the bytes of one Lookup table.
func gsubOneLookup(n int, lookup []byte) []byte {
	be := binary.BigEndian
	var t []byte
	u16 := func(v int) { t = be.AppendUint16(t, uint16(v)) }
	// Header (10) + ScriptList (8+4+8) + FeatureList (8+4+2n) + LookupList.
	scriptOff, featOff := 10, 10+20
	lookupOff := featOff + 12 + 2*n
	u16(1)
	u16(0)
	u16(scriptOff)
	u16(featOff)
	u16(lookupOff)
	// ScriptList: DFLT -> Script with a default LangSys enabling feature 0.
	u16(1)
	t = append(t, "DFLT"...)
	u16(8)
	u16(4) // defaultLangSys
	u16(0)
	u16(0)
	u16(0xFFFF)
	u16(1)
	u16(0)
	// FeatureList: liga -> lookups 0..n-1.
	u16(1)
	t = append(t, "liga"...)
	u16(8)
	u16(0)
	u16(n)
	for i := range n {
		u16(i)
	}
	// LookupList: every entry points at the same Lookup.
	u16(n)
	for range n {
		u16(2 + 2*n)
	}
	return append(t, lookup...)
}

// A chaining context rule with no input glyphs used to index an empty
// slice. HarfBuzz treats it as a rule that matches and does nothing.
func TestChainRuleWithoutInput(t *testing.T) {
	f := loadTestFont(t)
	ga, _ := f.nominalGlyph('a')
	be := binary.BigEndian
	var l []byte
	u16 := func(v int) { l = be.AppendUint16(l, uint16(v)) }
	u16(6) // ChainContextSubst
	u16(0)
	u16(1)
	u16(8)
	// Format 1 at 8: coverage at +10, one rule set at +16.
	u16(1)
	u16(10)
	u16(1)
	u16(16)
	u16(0) // pad
	// Coverage at 18: glyph a.
	u16(1)
	u16(1)
	u16(int(ga))
	// ChainSubRuleSet at 24: one rule at +4.
	u16(1)
	u16(4)
	// ChainSubRule: no backtrack, input count 0, no lookahead, no lookups.
	u16(0)
	u16(0)
	u16(0)
	u16(0)
	f.gsub = parseLayout(gsubOneLookup(1, l), false)
	got := Shape(f, []rune("abc"), nil)
	if len(got) != 3 || uint32(got[0].ID) != ga {
		t.Fatalf("got %v", got)
	}
}

// A table may declare tens of thousands of lookups with as many subtables
// each; only lookups a plan reaches are parsed.
func TestLookupsParsedLazily(t *testing.T) {
	f := loadTestFont(t)
	be := binary.BigEndian
	const subtables = 30000
	l := be.AppendUint16(nil, 1) // SingleSubst
	l = be.AppendUint16(l, 0)
	l = be.AppendUint16(l, subtables)
	for range subtables {
		l = be.AppendUint16(l, 0) // null offsets
	}
	lt := parseLayout(gsubOneLookup(20000, l), false)
	if lt.numLookups() != 20000 {
		t.Fatalf("got %d lookups", lt.numLookups())
	}
	parsed := 0
	for i := range lt.cache {
		if lt.cache[i].Load() != nil {
			parsed++
		}
	}
	if parsed != 0 {
		t.Fatalf("%d lookups parsed before use", parsed)
	}
	f.gsub = lt
	Shape(f, []rune("x"), &Options{Features: []Feature{{Tag: "liga", Value: 0}}})
	for i := range lt.cache {
		if lt.cache[i].Load() != nil {
			parsed++
		}
	}
	if parsed != 0 {
		t.Fatalf("%d lookups parsed with liga off", parsed)
	}
	// With liga on, every lookup is reached; the table's budget stops
	// parsing after 8 subtable references per byte.
	Shape(f, []rune("x"), nil)
	for i := range lt.cache {
		if lt.cache[i].Load() != nil {
			parsed++
		}
	}
	if parsed != lt.numLookups() || lt.budget.Load() >= 0 {
		t.Fatalf("parsed %d lookups, budget %d", parsed, lt.budget.Load())
	}
}

// A cmap format 14 mapping to a glyph past the end of the font gives no
// glyph, as the cmap itself does.
func TestVariationGlyphPastNumGlyphs(t *testing.T) {
	f := loadTestFont(t)
	n := f.numGlyphs()
	f.cmap14 = data(cmap14Seed(uint16(n + 5)))
	if g, ok := f.variationGlyph('a', 0xfe00); ok {
		t.Errorf("a+VS1 = glyph %d of %d", g, n)
	}
	f.cmap14 = data(cmap14Seed(uint16(n - 1)))
	if g, ok := f.variationGlyph('a', 0xfe00); !ok || int(g) != n-1 {
		t.Errorf("a+VS1 = %d, %v; want %d", g, ok, n-1)
	}
	if _, ok := f.variationGlyph('e', 0xfe00); !ok {
		t.Error("e+VS1 (default UVS) not found")
	}
}

// A Script table one byte from the end of GSUB has no room for its
// LangSys count; selecting a language sliced past its end and panicked.
// testdata/fuzz/FuzzGSUB/5b0d59ef91f1f97b is the fuzzer's input.
func TestScriptAtTableEnd(t *testing.T) {
	f := loadTestFont(t)
	f.gsub = parseLayout(data("\x00\x01\x00\x00\x00\x0a\x00\x00\x00\x00\x00\x01DFLT\x00\x08\x00"), false)
	ShapeString(f, "office", nil)
}
