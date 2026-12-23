package widget

import (
	"sync"

	"git.radon.win/radon/radgo/radlib/image/colorspace"
	"git.radon.win/radon/radgo/radui/gfx"
)

// labelContrast is the least contrast between a filled label (a badge, a
// coloured button, a selected day) and the text on it: WCAG AA for text.
const labelContrast = 4.5

var labelWhite = gfx.RGB(255, 255, 255)

// labelColors returns the colours of text on a fill of colour face, where
// the theme would write it in on. Light text needs a dark fill, so face is
// deepened until on reads well on it; dark text is only for fills that are
// bright. A fill that is dark enough is returned as it is.
func labelColors(face, on gfx.Color) (fill, text gfx.Color) {
	cs := colorspace.FromColor(on)
	bg := colorspace.FromColor(face)
	if cs.Luminance() < 0.5 || colorspace.Contrast(bg, cs) >= labelContrast {
		return face, on
	}
	key := [2]gfx.Color{face, on}
	deepLabels.Lock()
	deep, ok := deepLabels.of[key]
	deepLabels.Unlock()
	if ok {
		return deep, on
	}
	o := bg.OKLCH()
	// Yellow and amber turn olive when they are only darkened, so they
	// go to burnt orange, a strong one unless the colour is greyish.
	if o.C > 0.03 && o.H > 50 && o.H < 105 {
		o.H = 50
		if o.C > 0.1 {
			o.C = max(o.C, 0.15)
		}
	}
	at := func(l float64) colorspace.RGB {
		d := o
		d.L = l
		return d.RGB().MapToGamut()
	}
	// The lightest fill that is dark enough.
	lo, hi := 0.0, o.L
	for range 12 {
		if mid := (lo + hi) / 2; colorspace.Contrast(at(mid), cs) >= labelContrast+0.05 {
			lo = mid
		} else {
			hi = mid
		}
	}
	c := at(lo).NRGBA()
	deep = gfx.RGBA(c.R, c.G, c.B, face.A)
	deepLabels.Lock()
	if deepLabels.of == nil || len(deepLabels.of) >= 256 {
		deepLabels.of = map[[2]gfx.Color]gfx.Color{}
	}
	deepLabels.of[key] = deep
	deepLabels.Unlock()
	return deep, on
}

// deepLabels keeps what labelColors found for a fill and its text, which
// every label on screen asks for each time it is painted.
var deepLabels struct {
	sync.Mutex
	of map[[2]gfx.Color]gfx.Color
}

// accentLabel returns the fill and text colours of a label filled with
// the theme's accent.
func accentLabel(t *Theme) (fill, text gfx.Color) { return labelColors(t.Accent, t.AccentText) }

// statusLabel returns the fill and text colours of a label filled with c,
// one of the theme's status colours: white on a deep shade of c.
func statusLabel(c gfx.Color) (fill, text gfx.Color) { return labelColors(c, labelWhite) }
