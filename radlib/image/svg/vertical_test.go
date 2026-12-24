package svg

import (
	"math"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sysfont"
	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// verticalFonts has Noto Sans and a few Japanese characters of M PLUS 1p.
func verticalFonts() *FontSet {
	return NewFontSet(sysfont.Scan("testdata/resvg/fonts"), nil)
}

// verticalInk returns the box of the glyphs of one text element.
func verticalInk(t *testing.T, body string) gfx.Rect {
	t.Helper()
	gs := textGroups(buildText(t, `<g font-size="20" font-family="'Noto Sans', 'M PLUS 1p'">`+body+`</g>`, &Options{Fonts: verticalFonts()}))
	if len(gs) != 1 {
		t.Fatalf("%s: %d text groups", body, len(gs))
	}
	r := gs[0].Children[0].(*Path).Data.Bounds()
	for _, n := range gs[0].Children[1:] {
		b := n.(*Path).Data.Bounds()
		x, y := min(r.X, b.X), min(r.Y, b.Y)
		r = gfx.Rect{X: x, Y: y, W: max(r.X+r.W, b.X+b.W) - x, H: max(r.Y+r.H, b.Y+b.H) - y}
	}
	return r
}

func TestVerticalWritingModes(t *testing.T) {
	const down, up, across = "down", "up", "across"
	for _, tc := range []struct{ attr, want string }{
		{``, across},
		{`writing-mode="tb"`, down},
		{`writing-mode="TB-RL"`, down},
		{`writing-mode="vertical-rl"`, down},
		{`writing-mode="vertical-lr"`, down},
		{`style="writing-mode: tb"`, down},
		{`style="writing-mode: sideways-rl"`, down},
		{`style="writing-mode: sideways-lr"`, up},
		{`writing-mode="lr"`, across},
		{`writing-mode="rl-tb"`, across},
		{`writing-mode="sideways"`, across},
		{`writing-mode="tb" style="writing-mode: horizontal-tb"`, across},
	} {
		b := verticalInk(t, `<text x="100" y="50" `+tc.attr+`>lllllll</text>`)
		got := across
		if b.H > b.W {
			if got = down; b.Y+b.H < 50.5 {
				got = up
			}
		}
		if got != tc.want {
			t.Errorf("%s: runs %s, want %s (%+v)", tc.attr, got, tc.want, b)
		}
	}
	// The style of an ancestor beats an attribute further out.
	b := verticalInk(t, `<g writing-mode="tb"><g style="writing-mode: horizontal-tb"><text x="100" y="50">lllllll</text></g></g>`)
	if b.H > b.W*3 {
		t.Errorf("inner horizontal-tb ignored: %+v", b)
	}
}

func TestVerticalUpright(t *testing.T) {
	near := func(got, want float64) bool { return math.Abs(got-want) < 1 }
	// Upright characters are centred on the line, one em apart.
	one := verticalInk(t, `<text x="100" y="20" writing-mode="tb">日</text>`)
	two := verticalInk(t, `<text x="100" y="20" writing-mode="tb">日日</text>`)
	if !near(one.X+one.W/2, 100) || one.Y < 20 || one.Y+one.H > 40 {
		t.Errorf("日 at %+v", one)
	}
	if !near(two.H-one.H, 20) || !near(two.W, one.W) {
		t.Errorf("two are %+v, one is %+v", two, one)
	}
	// On its side its width and height change places.
	flat := verticalInk(t, `<text x="100" y="20">日</text>`)
	side := verticalInk(t, `<text x="100" y="20" style="writing-mode: vertical-rl; text-orientation: sideways">日</text>`)
	if !near(one.W, flat.W) || !near(side.W, flat.H) || !near(side.H, flat.W) {
		t.Errorf("flat %+v, upright %+v, sideways %+v", flat, one, side)
	}
	// Latin letters lie on their side unless text-orientation is upright.
	mixed := verticalInk(t, `<text x="100" y="20" writing-mode="tb">l</text>`)
	upright := verticalInk(t, `<text x="100" y="20" style="writing-mode: vertical-rl; text-orientation: upright">l</text>`)
	if mixed.W < mixed.H || upright.H < upright.W || !near(upright.X+upright.W/2, 100) {
		t.Errorf("mixed %+v, upright %+v", mixed, upright)
	}
	// Punctuation takes its vertical glyph: the opening bracket is at the
	// bottom right of its square across, and at the bottom, lying, down
	// the page. The long vowel mark stands.
	bracket := verticalInk(t, `<text x="100" y="20" writing-mode="tb">「</text>`)
	if bracket.W < bracket.H || bracket.Y < 30 {
		t.Errorf("「 at %+v", bracket)
	}
	bar := verticalInk(t, `<text x="100" y="20" writing-mode="tb">ー</text>`)
	if bar.H < 3*bar.W {
		t.Errorf("ー at %+v", bar)
	}
}

func TestVerticalShifts(t *testing.T) {
	at := func(body string) gfx.Rect { return verticalInk(t, body) }
	base := at(`<text x="100" y="20" writing-mode="tb">日</text>`)
	moved := func(name, body string, dx, dy float64) {
		t.Helper()
		b := at(body)
		if math.Abs(b.X-base.X-dx) > 0.5 || math.Abs(b.Y-base.Y-dy) > 0.5 {
			t.Errorf("%s: moved by %.1f, %.1f, want %.1f, %.1f", name, b.X-base.X, b.Y-base.Y, dx, dy)
		}
	}
	moved("dx dy", `<text x="100" y="20" dx="5" dy="7" writing-mode="tb">日</text>`, 5, 7)
	moved("middle", `<text x="100" y="20" text-anchor="middle" writing-mode="tb">日</text>`, 0, -10)
	moved("end", `<text x="100" y="20" text-anchor="end" writing-mode="tb">日</text>`, 0, -20)
	moved("shift", `<text x="100" y="20" writing-mode="tb"><tspan baseline-shift="5">日</tspan></text>`, 5, 0)
	// The next chunk goes on from the end of the last one.
	one := at(`<text x="100" y="20" writing-mode="tb">日日</text>`)
	two := at(`<text x="100" y="20" writing-mode="tb">日<tspan x="100">日</tspan></text>`)
	if math.Abs(one.H-two.H) > 0.5 || math.Abs(one.X-two.X) > 0.5 {
		t.Errorf("chunks: %+v, want %+v", two, one)
	}
}

func TestVerticalOrientationTable(t *testing.T) {
	for r, want := range map[rune]uint8{
		'A': voRotated, 'م': voRotated, '日': voUpright, '한': voUpright, '😀': voUpright, '©': voUpright,
		'、': voTransformedUpright, 'ぁ': voTransformedUpright, '「': voTransformedRotated, 'ー': voTransformedRotated,
		0x20000: voUpright, 0x10FFFF: voRotated,
	} {
		if got := voTable.Lookup(r); got != want {
			t.Errorf("%U: %d, want %d", r, got, want)
		}
	}
}

// TestVerticalRightToLeft checks that upright Hebrew puts its last letter
// on top, as Chrome does.
func TestVerticalRightToLeft(t *testing.T) {
	doc := buildText(t, `<text x="100" y="0" font-size="40" style="writing-mode:vertical-rl;text-orientation:upright">וש</text>`, nil)
	top, bottom := [2]float64{1e9, -1e9}, [2]float64{1e9, -1e9} // extent across the line
	all := textGroups(doc)[0].Children[0].(*Path).Data
	b := all.Bounds()
	all.Walk(func(_ gfx.PathOp, pts []gfx.Point) {
		for _, p := range pts {
			h := &top
			if p.Y > b.Y+b.H/2 {
				h = &bottom
			}
			h[0], h[1] = min(h[0], p.X), max(h[1], p.X)
		}
	})
	if top[1]-top[0] < 1.5*(bottom[1]-bottom[0]) {
		t.Errorf("top %v, bottom %v: shin is not on top of vav", top, bottom)
	}
}
