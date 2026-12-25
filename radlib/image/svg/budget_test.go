package svg

import (
	"fmt"
	"image/color"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// TestManySmallEffects draws more small shapes with an effect than
// canvas-sized layers fit in a rendering's budget: a shape costs what it
// covers, not the canvas.
func TestManySmallEffects(t *testing.T) {
	const defs = `<mask id="m" maskUnits="userSpaceOnUse" x="0" y="0" width="400" height="400"><rect width="400" height="400" fill="white"/></mask>` +
		`<clipPath id="c"><path d="M0 0H400V400H0z"/><path d="M0 0H1V1z"/></clipPath>` +
		`<radialGradient id="g"><stop stop-color="green"/><stop offset="1" stop-color="#008100"/></radialGradient>`
	for name, attr := range map[string]string{
		"mask":            `fill="green" mask="url(#m)"`,
		"clip path":       `fill="green" clip-path="url(#c)"`,
		"gradient":        `fill="url(#g)"`,
		"gradient stroke": `fill="none" stroke="url(#g)" stroke-width="4"`,
	} {
		t.Run(name, func(t *testing.T) {
			var b strings.Builder
			b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="400" height="400"><defs>` + defs + `</defs>`)
			for i := range 400 {
				fmt.Fprintf(&b, `<rect x="%d" y="%d" width="12" height="8" %s/>`, i%20*20+4, i/20*20+4, attr)
			}
			b.WriteString(`</svg>`)
			d, err := ParseString(b.String(), nil)
			if err != nil {
				t.Fatal(err)
			}
			s := gfx.NewSurface(400, 400)
			if r := d.render(s); r.dropped != 0 {
				t.Errorf("%d pieces left out", r.dropped)
			}
			for i := range 400 {
				// Inside the shape, or inside the stroke of its left side.
				if c := s.At(i%20*20+5, i/20*20+8).(color.RGBA); c.G < 127 || c.G > 130 || c.R != 0 || c.B != 0 || c.A != 255 {
					t.Fatalf("shape %d is %v, want green", i, c)
				}
			}
		})
	}
}
