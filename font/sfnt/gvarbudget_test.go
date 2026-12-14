package sfnt

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// budgetFont builds a 64-axis TrueType font whose glyph 0 is a composite
// of 4095 references to the empty glyph 1, whose gvar data is gd. The
// work gd asks for is repeated for every reference.
func budgetFont(t *testing.T, gd []byte) *Font {
	t.Helper()
	be := binary.BigEndian
	tables := fontTables(t, "notosansmono-vf-subset.ttf")
	for _, k := range []string{"avar", "HVAR", "MVAR", "STAT"} {
		delete(tables, k)
	}
	numGlyphs := int(be.Uint16(tables["maxp"][4:]))

	fvar := be.AppendUint32(nil, 0x10000)
	fvar = be.AppendUint16(fvar, 16)
	fvar = be.AppendUint16(fvar, 2)
	fvar = be.AppendUint16(fvar, maxAxes)
	fvar = be.AppendUint16(fvar, 20)
	fvar = be.AppendUint16(fvar, 0)
	fvar = be.AppendUint16(fvar, 4+4*maxAxes)
	for i := range maxAxes {
		fvar = append(fvar, fmt.Sprintf("a%03d", i)...)
		fvar = be.AppendUint32(fvar, 0)
		fvar = be.AppendUint32(fvar, 0)
		fvar = be.AppendUint32(fvar, 1<<16)
		fvar = be.AppendUint16(fvar, 0)
		fvar = be.AppendUint16(fvar, 256)
	}
	tables["fvar"] = fvar

	const refs = 4095
	glyph := be.AppendUint16(nil, 0xFFFF) // a composite
	glyph = append(glyph, make([]byte, 8)...)
	for i := range refs {
		flags := uint16(compArgsXY)
		if i < refs-1 {
			flags |= compMore
		}
		glyph = be.AppendUint16(glyph, flags)
		glyph = be.AppendUint16(glyph, 1)
		glyph = append(glyph, 0, 0)
	}
	loca := make([]byte, 4*(numGlyphs+1))
	for i := 1; i <= numGlyphs; i++ {
		be.PutUint32(loca[4*i:], uint32(len(glyph)))
	}
	tables["glyf"], tables["loca"] = glyph, loca
	be.PutUint16(tables["head"][50:], 1)

	offs := 4 * (numGlyphs + 1)
	gvar := be.AppendUint16(nil, 1)
	gvar = be.AppendUint16(gvar, 0)
	gvar = be.AppendUint16(gvar, maxAxes)
	gvar = be.AppendUint16(gvar, 0)
	gvar = be.AppendUint32(gvar, uint32(20+offs))
	gvar = be.AppendUint16(gvar, uint16(numGlyphs))
	gvar = be.AppendUint16(gvar, 1)
	gvar = be.AppendUint32(gvar, uint32(20+offs))
	gvar = be.AppendUint32(gvar, 0)
	gvar = be.AppendUint32(gvar, 0) // glyph 0: no variations
	for i := 2; i <= numGlyphs; i++ {
		gvar = be.AppendUint32(gvar, uint32(len(gd))) // glyph 1: gd
	}
	tables["gvar"] = append(gvar, gd...)

	f, err := Parse(assemble(tables, false))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// TestGvarBudgetHostile is review finding 1 of PR #162: tuple headers
// whose scalar is 0, and shared point numbers decoded before any tuple,
// were not charged against maxGvarWork, so one LoadGlyph of a composite
// of 4095 references took over a second. Both are now charged first, and
// the load fails with an error in a few milliseconds.
func TestGvarBudgetHostile(t *testing.T) {
	be := binary.BigEndian
	const tuples = 4095
	// 4095 tuples peaking at 1 on the last axis only: at an instance
	// that moves only axis 0 every scalar is 0, after a walk over all
	// 64 axes.
	headers := be.AppendUint16(nil, tuples)
	// The data offset is 16-bit and cannot reach past the headers; with
	// every tuple of size 0 it does not matter where it points.
	headers = be.AppendUint16(headers, 4)
	for range tuples {
		headers = be.AppendUint16(headers, 0)
		headers = be.AppendUint16(headers, tupleEmbedded)
		headers = append(headers, make([]byte, 2*(maxAxes-1))...)
		headers = be.AppendUint16(headers, 1<<14)
	}
	// No tuples, but 32,767 shared point numbers in 256 runs.
	points := be.AppendUint16(nil, gvarSharedPoints)
	points = be.AppendUint16(points, 4)
	points = append(points, 0xFF, 0xFF)
	for left := 0x7FFF; left > 0; left -= 128 {
		n := min(left, 128)
		points = append(points, byte(n-1))
		points = append(points, make([]byte, n)...)
	}

	for _, tc := range []struct {
		name string
		gd   []byte
	}{{"tuple headers", headers}, {"shared points", points}} {
		t.Run(tc.name, func(t *testing.T) {
			f := budgetFont(t, tc.gd)
			var o Outline
			if err := f.LoadGlyph(0, &o); err != nil {
				t.Fatalf("default instance: %v", err)
			}
			in := f.Instance(map[string]float64{"a000": 1})
			if in.NormalizedCoords() == nil {
				t.Fatal("not an instance")
			}
			start := time.Now()
			err := in.LoadGlyph(0, &o)
			if !errors.Is(err, ErrMalformed) || !strings.Contains(err.Error(), "too large") {
				t.Fatalf("LoadGlyph: %v", err)
			}
			in.GlyphAdvance(0)
			in.AdvanceWidth(0)
			// Before the fix: 1.3 s and 120 ms on amd64; now a few ms.
			if d := time.Since(start); d > testutil.Scale(250*time.Millisecond) {
				t.Errorf("took %v", d)
			}
		})
	}
}
