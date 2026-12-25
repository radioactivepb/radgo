package pdfcanvas

import (
	"bytes"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// An LCD mask with equal channels is the same picture as a grey mask.
func TestLCDMask(t *testing.T) {
	grey := &gfx.Mask{W: 2, H: 1, Stride: 2, Pix: []uint8{255, 90}}
	lcd := &gfx.Mask{LCD: true, W: 2, H: 1, Stride: 6, Pix: []uint8{255, 255, 255, 90, 90, 90}}
	draw := func(m *gfx.Mask) []byte {
		return issue221PDF(1, false, func(c *Canvas) { c.DrawMask(m, 10, 10, gfx.RGB(0, 0, 0)) })
	}
	if !bytes.Equal(draw(grey), draw(lcd)) {
		t.Error("an LCD mask is not drawn as its grey one")
	}
}
