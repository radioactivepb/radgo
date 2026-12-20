package color

import (
	"encoding/binary"
	"testing"
)

// aliasVarStore builds the PR #166 review's item variation store: n data
// offsets that all name one item with k regions (each the one region,
// peak +1) and one row of deltas 1.
func aliasVarStore(n, k int) []byte {
	be := binary.BigEndian
	regionOff := 8 + 4*n
	b := be.AppendUint16(nil, 1)
	b = be.AppendUint32(b, uint32(regionOff))
	b = be.AppendUint16(b, uint16(n))
	for range n {
		b = be.AppendUint32(b, uint32(regionOff+10))
	}
	b = be.AppendUint16(b, 1) // axes
	b = be.AppendUint16(b, 1) // regions
	b = be.AppendUint16(b, 0)
	b = be.AppendUint16(b, 0x4000)
	b = be.AppendUint16(b, 0x4000)
	b = be.AppendUint16(b, 1) // rows
	b = be.AppendUint16(b, 0) // no words
	b = be.AppendUint16(b, uint16(k))
	for range k {
		b = be.AppendUint16(b, 0)
	}
	for range k {
		b = append(b, 1)
	}
	return b
}

// varSolid is PaintGlyph(1) over PaintVarSolid(palette 0, alpha 1)
// with VarIndexBase base (a bare solid paint is unbounded and not drawn).
func varSolid(base uint32) []byte {
	return []byte{10, 0, 0, 6, 0, 1, 3, 0, 0, 0x40, 0, byte(base >> 24), byte(base >> 16), byte(base >> 8), byte(base)}
}

// colrWithStore is colrV1 with an item variation store (no
// DeltaSetIndexMap), so VarIndexBase n<<16 names outer item n.
func colrWithStore(base map[uint16][]byte, layers [][]byte, store []byte) []byte {
	b := colrV1(base, layers)
	binary.BigEndian.PutUint32(b[30:], uint32(len(b)))
	return append(b, store...)
}

// TestHostileVarStore is the PR #166 review's end-to-end case: a 1.3 MB
// COLR whose glyphs each paint 63 x 255 PaintVarSolid (each under a PaintGlyph), every one naming
// another outer item, all aliasing one 65,535-region item (1.4 s a glyph
// before the fix). The store costs more than HarfBuzz's sanitizer allows,
// so the instance has no deltas and nothing is computed. A store within
// that budget (64 aliases) computes each remembered row once however many
// paints and glyphs ask for it. Work is counted, not timed.
func TestHostileVarStore(t *testing.T) {
	const glyphs = 4
	// Layers 0..4*63-1: each glyph's 63 PaintColrLayers; then, per glyph,
	// 63 runs of 255 PaintVarSolid, each naming the next outer item.
	base := map[uint16][]byte{}
	var layers [][]byte
	for g := range glyphs {
		base[uint16(g)] = colrLayers(63, uint32(63*g))
		for i := range 63 {
			layers = append(layers, colrLayers(255, uint32(63*glyphs+255*(63*g+i))))
		}
	}
	for n := range glyphs * 63 * 255 {
		layers = append(layers, varSolid(uint32(n)<<16))
	}
	f := buildFont(t, glyphs, map[string][]byte{"COLR": colrWithStore(base, layers, aliasVarStore(65535, 65535))})
	f.colr.setCoords([]int16{0x4000})
	if f.colr.store == nil {
		t.Fatal("store did not parse")
	}
	if f.colr.vars != nil {
		t.Fatal("a store over HarfBuzz's sanitizer budget has deltas")
	}
	if c := paintAll(t, f, glyphs); c.calls < glyphs*63*255 {
		t.Errorf("%d paint calls; the PaintVarSolid were not all reached", c.calls)
	}

	// 64 aliases fit the budget: 4 glyphs x 255 paints, 64 computations.
	var small [][]byte
	for i := range 255 {
		small = append(small, varSolid(uint32(i%64)<<16))
	}
	base = map[uint16][]byte{}
	for g := range glyphs {
		base[uint16(g)] = colrLayers(255, 0)
	}
	f = buildFont(t, glyphs, map[string][]byte{"COLR": colrWithStore(base, small, aliasVarStore(64, 65535))})
	f.colr.setCoords([]int16{0x4000})
	if f.colr.vars == nil {
		t.Fatal("a store within the budget has no deltas")
	}
	if d := f.colr.delta(5<<16, 0); d != 65535 {
		t.Fatalf("delta %v, want 65535", d)
	}
	for range 2 {
		paintAll(t, f, glyphs)
	}
	if n := f.colr.vars.Computed(); n != 64 {
		t.Errorf("%d rows computed, want 64", n)
	}
}
