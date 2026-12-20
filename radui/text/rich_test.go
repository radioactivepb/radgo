package text

import (
	"image/png"
	"os"
	"strings"
	"testing"

	"git.radon.win/radon/radui-go/v2/gfx"
)

func TestRichLayout(t *testing.T) {
	dv, in := testFonts(t)
	body, big, mono := NewFace(14, in), NewFace(28, in), NewFace(13, dv)
	link := "https://example.com"
	spans := []Span{
		{Text: "Rich text ", Style: Style{Face: body}},
		{Text: "mixes sizes", Style: Style{Face: big}},
		{Text: ", ", Style: Style{Face: body}},
		{Text: "code()", Style: Style{Face: mono, Background: gfx.RGB(230, 230, 230)}},
		{Text: "", Style: Style{Face: body}}, // empty spans are allowed
		{Text: " and links", Style: Style{Face: body, Underline: true, Data: link}},
		{Text: " across wrapped lines.\nA second paragraph with שלום inside.", Style: Style{Face: body}},
	}
	for _, w := range []float64{80, 150, 300, 2000} {
		l := LayoutRich(spans, Options{MaxWidth: w})
		checkCover(t, l.Layout)
		for i, ln := range l.Lines {
			if ln.Width > w+1e-9 {
				t.Errorf("w=%v line %d %q is %v wide", w, i, l.Text[ln.Start:ln.End], ln.Width)
			}
			for _, r := range ln.Runs {
				if got := l.SpanOf(r.Start); got != r.Span {
					t.Errorf("run at %d: span %d, SpanOf says %d", r.Start, r.Span, got)
				}
			}
			if i > 0 && ln.Y <= l.Lines[i-1].Y {
				t.Error("baselines not increasing")
			}
		}
	}
	l := LayoutRich(spans, Options{MaxWidth: 2000})
	if n := len(l.Lines); n != 2 {
		t.Fatalf("%d lines at width 2000", n)
	}
	// The first line is as tall as the big face.
	if a := l.Lines[0].Ascent; a < big.Metrics().Ascent {
		t.Errorf("line ascent %v below the 28px face's %v", a, big.Metrics().Ascent)
	}
	// Hit testing finds the link span.
	i := strings.Index(l.Text, "links")
	x, top, bottom := l.Caret(i + 2)
	if k := l.SpanAt(x, (top+bottom)/2); k < 0 || l.Spans[k].Style.Data != link {
		t.Errorf("SpanAt over the link = %d", k)
	}
	if got := l.Index(x, (top+bottom)/2); got != i+2 {
		t.Errorf("Index at the caret of %d = %d", i+2, got)
	}
	if k := l.SpanAt(l.Width+50, (top+bottom)/2); k != -1 {
		t.Errorf("SpanAt past the line = %d", k)
	}
	// Hebrew is a right-to-left run on the second line.
	rtl := false
	for _, r := range l.Lines[1].Runs {
		rtl = rtl || r.RTL
	}
	if !rtl {
		t.Error("no right-to-left run for the Hebrew word")
	}

	// One span lays out as a plain layout does.
	s := "The quick brown fox jumps over the lazy dog. Pack my box with five dozen liquor jugs!"
	plain := body.Layout(s, Options{MaxWidth: 120})
	rich := LayoutRich([]Span{{Text: s, Style: Style{Face: body}}}, Options{MaxWidth: 120})
	if len(plain.Lines) != len(rich.Lines) {
		t.Fatalf("plain %d lines, rich %d", len(plain.Lines), len(rich.Lines))
	}
	for k := range plain.Lines {
		if plain.Lines[k].Start != rich.Lines[k].Start {
			t.Errorf("line %d starts at %d plain, %d rich", k, plain.Lines[k].Start, rich.Lines[k].Start)
		}
	}
	// Nothing at all.
	if e := LayoutRich(nil, Options{}); len(e.Lines) != 1 {
		t.Errorf("empty: %d lines", len(e.Lines))
	}

	// Draw it (RICH_PNG=path writes the picture).
	s2 := gfx.NewSurface(320, 200)
	s2.Clear(gfx.RGB(255, 255, 255))
	NewRenderer().DrawRich(s2, LayoutRich(spans, Options{MaxWidth: 300}), 10, 10, gfx.RGB(0, 0, 0))
	if p := os.Getenv("RICH_PNG"); p != "" {
		f, _ := os.Create(p)
		png.Encode(f, s2)
		f.Close()
	}
}
