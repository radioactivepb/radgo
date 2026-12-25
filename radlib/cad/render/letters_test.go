package render

import (
	"bytes"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// Many entities of a small file can share one long text, or each have a text
// style of its own. Only so much of that is set; the rest is grey bars.
func TestLetterLimit(t *testing.T) {
	defer func(n int) { maxLetters = n }(maxLetters)
	maxLetters = 1 << 16

	long := &drawing.Drawing{}
	value := strings.Repeat("W", maxRunes)
	for i := range 1000 {
		long.Entities = append(long.Entities, &drawing.Text{Height: 1, Value: value, Insert: pt{Y: float64(2 * i)}})
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := Image(bg, long, &Options{Width: 200, Height: 200}); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	// Setting all of it, to measure and to draw, takes over 500 MB.
	if n := after.TotalAlloc - before.TotalAlloc; n > 100<<20 {
		t.Errorf("Image allocated %d bytes", n)
	}

	// The style counts, too, and text past the limit is still there.
	styles := &drawing.Drawing{}
	for i := range 100 {
		name := fmt.Sprint("s", i)
		styles.TextStyles = append(styles.TextStyles, drawing.TextStyle{Name: name, FontFile: name + ".shx"})
		styles.Entities = append(styles.Entities, &drawing.Text{Height: 1, Value: "IIII", TextStyle: name, Insert: pt{Y: float64(2 * i)}})
	}
	var svg bytes.Buffer
	if err := WriteSVG(bg, &svg, styles, &Options{Height: 2000, Fonts: &Fonts{}}); err != nil {
		t.Fatal(err)
	}
	// The stroke font strokes, and a bar is filled with a part of the colour.
	if n := strings.Count(svg.String(), "fill-opacity"); n == 0 {
		t.Error("no bars for the text past the limit")
	}
	if !strings.Contains(svg.String(), "stroke-width") {
		t.Error("no letters before the limit")
	}
}

// A drawing with more different characters than the caches hold has them
// loaded again and again, so they count for more. ASCII doesn't, and nor
// does a long text in a few hundred characters.
func TestLetterCost(t *testing.T) {
	var few, many strings.Builder
	for r := range rune(maxGlyphs + 1) {
		few.WriteRune(0x4e00 + r%500)
		many.WriteRune(0x4e00 + r)
	}
	var p plotter
	p.spend(few.String())
	if p.letters != few.Len() {
		t.Errorf("few characters: %d letters for %d bytes", p.letters, few.Len())
	}
	p.letters = 0
	p.spend(many.String())
	if want := many.Len() + (maxGlyphs+1)*rareCost; p.letters != want {
		t.Errorf("many characters: %d letters, want %d", p.letters, want)
	}
}
