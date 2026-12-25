package text

import (
	"encoding/binary"
	"math"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// os2 returns an OS/2 table prefix with the given subscript and
// superscript y sizes and offsets.
func os2(subSize, subOff, supSize, supOff int16) []byte {
	b := make([]byte, 26)
	for _, f := range []struct {
		off int
		v   int16
	}{{12, subSize}, {16, subOff}, {20, supSize}, {24, supOff}} {
		binary.BigEndian.PutUint16(b[f.off:], uint16(f.v))
	}
	return b
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestScriptMetrics(t *testing.T) {
	synth := scriptMetrics{synthScriptScale, synthSuperRise, synthScriptScale, synthSubDrop}
	for _, c := range []struct {
		name string
		os2  []byte
		want scriptMetrics
	}{
		{"no table", nil, synth},
		{"short table", make([]byte, 20), synth},
		{"zeros", os2(0, 0, 0, 0), synth},
		{"plausible", os2(600, 150, 700, 350), scriptMetrics{0.7, 0.35, 0.6, 0.15}},
		{"negative subscript offset", os2(600, -150, 700, 350), scriptMetrics{0.7, 0.35, 0.6, 0.15}},
		// Junk in one field falls back for that field only.
		{"huge size", os2(5000, 150, 700, 350), scriptMetrics{0.7, 0.35, synthScriptScale, 0.15}},
		{"superscript below baseline", os2(600, 150, 700, -300), scriptMetrics{0.7, synthSuperRise, 0.6, 0.15}},
		{"extremes", os2(-32768, 32767, 32767, -32768), synth},
	} {
		got := newScriptMetrics(c.os2, 1000)
		if !near(got.supScale, c.want.supScale) || !near(got.supRise, c.want.supRise) ||
			!near(got.subScale, c.want.subScale) || !near(got.subDrop, c.want.subDrop) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
	// DejaVu Sans says 1433/2048 for both sizes, 983 up and 286 down.
	dv, _ := testFonts(t)
	want := scriptMetrics{1433.0 / 2048, 983.0 / 2048, 1433.0 / 2048, 286.0 / 2048}
	if g := dv.data().script; !near(g.supScale, want.supScale) || !near(g.supRise, want.supRise) ||
		!near(g.subScale, want.subScale) || !near(g.subDrop, want.subDrop) {
		t.Errorf("DejaVu: got %+v, want %+v", g, want)
	}
}

func TestRichSuperscript(t *testing.T) {
	dv, _ := testFonts(t)
	body := NewFace(20, dv)
	m := body.Metrics()
	sup, rise := positioned(body, Superscript)
	sub, drop := positioned(body, Subscript)
	if !near(sup.Size, 20*dv.data().script.supScale) || !near(rise, 20*dv.data().script.supRise) {
		t.Fatalf("superscript face %v rise %v", sup.Size, rise)
	}
	if !near(sub.Size, 20*dv.data().script.subScale) || !near(drop, -20*dv.data().script.subDrop) {
		t.Fatalf("subscript face %v rise %v", sub.Size, drop)
	}
	spans := []Span{
		{Text: "E = mc", Style: Style{Face: body}},
		{Text: "2", Style: Style{Position: Superscript}}, // no face: the base face, raised
		{Text: " and H", Style: Style{Face: body}},
		{Text: "2", Style: Style{Face: body, Position: Subscript}},
		{Text: "O", Style: Style{Face: body}},
	}
	l := LayoutRich(spans, Options{})
	checkCover(t, l.Layout)
	if len(l.Lines) != 1 {
		t.Fatalf("%d lines", len(l.Lines))
	}
	ln := l.Lines[0]
	runOf := func(k int) Run {
		for _, r := range ln.Runs {
			if r.Span == k {
				return r
			}
		}
		t.Fatalf("no run for span %d", k)
		return Run{}
	}
	sr, br := runOf(1), runOf(3)
	if !near(sr.Size, sup.Size) || !near(br.Size, sub.Size) {
		t.Errorf("run sizes %v, %v; want %v, %v", sr.Size, br.Size, sup.Size, sub.Size)
	}
	full := body.Advance("2")
	if !near(sr.Advance, sup.Advance("2")) || sr.Advance >= full {
		t.Errorf("superscript advance %v, full size %v", sr.Advance, full)
	}
	for _, g := range sr.Glyphs {
		if !near(g.Y, -rise) {
			t.Errorf("superscript glyph Y %v, want %v", g.Y, -rise)
		}
	}
	for _, g := range br.Glyphs {
		if !near(g.Y, -drop) {
			t.Errorf("subscript glyph Y %v, want %v", g.Y, -drop)
		}
	}
	// Runs follow one another; the line width is the sum of advances.
	x := 0.0
	for _, r := range ln.Runs {
		if !near(r.X, x) {
			t.Errorf("run %d at %v, want %v", r.Span, r.X, x)
		}
		x += r.Advance
	}
	if !near(ln.Width, x) {
		t.Errorf("line width %v, advances sum to %v", ln.Width, x)
	}
	// The line holds the raised and the lowered text.
	sm, bm := sup.Metrics(), sub.Metrics()
	if want := max(m.Ascent, sm.Ascent+rise); !near(ln.Ascent, want) {
		t.Errorf("line ascent %v, want %v", ln.Ascent, want)
	}
	if want := max(m.Descent, bm.Descent-drop); !near(ln.Descent, want) {
		t.Errorf("line descent %v, want %v", ln.Descent, want)
	}
	if ln.Y-ln.Ascent < -1e-9 || !near(l.Height, ln.Y+ln.Descent) {
		t.Errorf("line box %v-%v, layout height %v", ln.Y-ln.Ascent, ln.Y+ln.Descent, l.Height)
	}
	// Hit testing and carets: the middle of the raised digit is span 1,
	// and its carets are its own edges.
	i := l.starts[1]
	x0, top, bottom := l.Caret(i)
	x1, _, _ := l.Caret(i + 1)
	if !near(x0, ln.X+sr.X) || !near(x1, x0+sr.Advance) {
		t.Errorf("superscript carets %v..%v, run %v+%v", x0, x1, sr.X, sr.Advance)
	}
	if !near(top, ln.Y-ln.Ascent) || !near(bottom, ln.Y+ln.Descent) {
		t.Errorf("caret %v..%v, line %v..%v", top, bottom, ln.Y-ln.Ascent, ln.Y+ln.Descent)
	}
	midY := ln.Y - rise - sm.Ascent/3
	if k := l.SpanAt((x0+x1)/2, midY); k != 1 {
		t.Errorf("SpanAt over the superscript = %d", k)
	}
	if got := l.Index(x0+(x1-x0)*0.3, midY); got != i {
		t.Errorf("Index left of the superscript's middle = %d, want %d", got, i)
	}
	if got := l.Index(x0+(x1-x0)*0.7, midY); got != i+1 {
		t.Errorf("Index right of the superscript's middle = %d, want %d", got, i+1)
	}
	// The top of the line, above the base text's ascent, still hits it.
	if k := l.SpanAt((x0+x1)/2, ln.Y-ln.Ascent+0.5); k != 1 {
		t.Errorf("SpanAt at the top of the raised line = %d", k)
	}
}

// A superscript at the start of a later line raises that line; the
// lines before keep their height, and baselines stay ordered.
func TestRichSuperscriptWrap(t *testing.T) {
	dv, _ := testFonts(t)
	body := NewFace(16, dv)
	spans := []Span{
		{Text: "plain words that wrap onto more lines ", Style: Style{Face: body}},
		{Text: "12", Style: Style{Face: body, Position: Superscript}},
		{Text: " tail", Style: Style{Face: body}},
	}
	plain := LayoutRich([]Span{{Text: "x", Style: Style{Face: body}}}, Options{})
	w := body.Advance("plain words that wrap")
	l := LayoutRich(spans, Options{MaxWidth: w})
	checkCover(t, l.Layout)
	var hit bool
	for i, ln := range l.Lines {
		if ln.Width > w+1e-9 {
			t.Errorf("line %d is %v wide, max %v", i, ln.Width, w)
		}
		if i > 0 && ln.Y <= l.Lines[i-1].Y {
			t.Error("baselines not increasing")
		}
		has := false
		for _, r := range ln.Runs {
			has = has || r.Span == 1
		}
		if has {
			hit = true
			if ln.Ascent <= plain.Lines[0].Ascent {
				t.Errorf("line %d with the superscript has ascent %v, plain %v", i, ln.Ascent, plain.Lines[0].Ascent)
			}
		} else if !near(ln.Ascent, plain.Lines[0].Ascent) {
			t.Errorf("line %d without it has ascent %v, plain %v", i, ln.Ascent, plain.Lines[0].Ascent)
		}
	}
	if !hit {
		t.Fatal("superscript not laid out")
	}
}

// DrawRich puts the superscript's ink above the base text's baseline,
// and its underline under the raised digits, not under the line.
func TestDrawRichSuperscript(t *testing.T) {
	dv, _ := testFonts(t)
	body := NewFace(32, dv)
	spans := []Span{
		{Text: "x", Style: Style{Face: body}},
		{Text: "2", Style: Style{Face: body, Position: Superscript, Underline: true}},
	}
	l := LayoutRich(spans, Options{})
	s := gfx.NewSurface(100, 80)
	s.Clear(gfx.RGB(255, 255, 255))
	const ox, oy = 10, 10
	NewRenderer().DrawRich(s, l, ox, oy, gfx.RGB(0, 0, 0))
	ln := l.Lines[0]
	r := ln.Runs[1]
	_, rise := positioned(body, Superscript)
	baseline := oy + ln.Y
	// Rows with ink in the superscript's columns.
	lo, hi := 1<<30, -1
	for y := 0; y < 80; y++ {
		for x := int(ox + ln.X + r.X + 1); x < int(ox+ln.X+r.X+r.Advance-1); x++ {
			if s.Pixel(x, y).R < 128 {
				lo, hi = min(lo, y), max(hi, y)
			}
		}
	}
	if hi < 0 {
		t.Fatal("no superscript ink")
	}
	// The underline sits just below the raised baseline, well above the
	// line's baseline.
	if float64(hi) > baseline-rise+r.Size*0.12+max(1, r.Size/14)+1 {
		t.Errorf("superscript ink reaches row %d; raised baseline %v, line baseline %v", hi, baseline-rise, baseline)
	}
	if float64(lo) < oy {
		t.Errorf("superscript ink at row %d, above the layout's top %v", lo, float64(oy))
	}
}
