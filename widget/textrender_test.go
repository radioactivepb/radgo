package widget

import (
	"bytes"
	"testing"

	"git.radon.win/radon/radui-go/v2/gfx"
)

// Theme.NoTextGamma and NoStemDarkening reach the Root's text renderer
// (#192): switching both off draws other pixels, and switching them back
// draws the first frame again (the glyph cache keys on the settings).
func TestThemeTextRendering(t *testing.T) {
	r, _ := newTestRoot(t, 200, 40, NewLabel("Illuminating text"))
	frame := func() []byte {
		s := gfx.NewSurface(200, 40)
		r.Paint(s)
		return s.Pix
	}
	def := frame()
	r.theme.NoTextGamma, r.theme.NoStemDarkening = true, true
	plain := frame()
	if bytes.Equal(def, plain) {
		t.Error("NoTextGamma and NoStemDarkening changed nothing")
	}
	if !r.text.NoGamma || !r.text.NoStemDarkening {
		t.Error("renderer settings not taken from the theme")
	}
	r.theme.NoTextGamma, r.theme.NoStemDarkening = false, false
	if !bytes.Equal(def, frame()) {
		t.Error("switching back does not give the first frame")
	}
}
