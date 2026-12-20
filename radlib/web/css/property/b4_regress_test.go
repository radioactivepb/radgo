package property

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/web/css"
)

// font's <font-width-css3> part (condensed, expanded, ...) is lost: the
// expander sets "font-stretch", but the font shorthand's longhand is
// font-width (font-stretch is a legacy alias), so the value is dropped
// and font-width is reset to initial.
func TestB4FontShorthandDropsWidth(t *testing.T) {
	r := Standard()
	p := r.Lookup("font")
	out, ok := r.Expand("font", css.ParseComponentValues("condensed 12px serif"))
	if !ok {
		t.Fatal("font: condensed 12px serif did not expand")
	}
	for i, l := range p.Longhands {
		if l == "font-width" || l == "font-stretch" {
			if got := css.Serialize(out[i]); got != "condensed" {
				t.Errorf("%s = %q, want \"condensed\"", l, got)
			}
			return
		}
	}
	t.Fatalf("font has no font-width longhand: %v", p.Longhands)
}
