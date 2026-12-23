package widget

import (
	"bytes"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// Theme.NoTextGamma and NoStemDarkening reach the Root's text renderer
// (#192): setting only one leaves the other's effect on on every system, setting
// both gives plain text, and switching them back draws the first frame
// again (the glyph cache keys on the settings).
func TestThemeTextRendering(t *testing.T) {
	r, _ := newTestRoot(t, 200, 40, NewLabel("Illuminating text"))
	frame := func() []byte {
		s := gfx.NewSurface(200, 40)
		r.Paint(s)
		return s.Pix
	}
	def := frame()
	// With only NoStemDarkening set text has gamma correction on every
	// system, whatever its defaults.
	r.theme.NoStemDarkening = true
	gamma := frame()
	r.theme.NoTextGamma = true
	if bytes.Equal(gamma, frame()) {
		t.Error("NoTextGamma changed nothing")
	}
	if !r.text.NoGamma || !r.text.NoStemDarkening {
		t.Error("renderer settings not taken from the theme")
	}
	r.theme.NoTextGamma, r.theme.NoStemDarkening = false, false
	if !bytes.Equal(def, frame()) {
		t.Error("switching back does not give the first frame")
	}
}
