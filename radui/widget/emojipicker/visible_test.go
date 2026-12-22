package emojipicker

import (
	"runtime"
	"testing"

	"git.radon.win/radon/radgo/radlib/unicode/emoji"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
)

// TestSystemEmojiVisible draws every emoji the picker offers with the
// system's fonts, as a grid tile and as text of the body size, and
// reports those with no visible pixels (radgo #108: Apple Color Emoji
// of macOS 26 left some tiles blank). A display's scale picks another
// bitmap strike of the font, and not every strike has every emoji.
func TestSystemEmojiVisible(t *testing.T) {
	th, err := widget.NewTheme(widget.Light)
	if err != nil {
		t.Skip("no system fonts:", err)
	}
	face := th.Face(widget.Regular, DefaultTileSize*emojiScale)
	if !CanDraw(face, "\U0001F600") {
		if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
			t.Fatal("the system's emoji font draws no emoji")
		}
		t.Skip("no colour emoji font installed")
	}
	fl := newFilter(nil)
	fl.setFace(face)
	var base, all []*emoji.Emoji // all: base and the tone variants
	for _, g := range pickGroups() {
		for _, e := range g.Emoji() {
			if !fl.ok(e) {
				continue
			}
			base = append(base, e)
			all = append(append(all, e), variants(e, fl)...)
		}
	}
	const tile = DefaultTileSize
	for _, scale := range []float64{1, 2} {
		list := base
		if scale == 2 && !testing.Short() {
			list = all
		}
		px := int(tile * scale)
		s := gfx.NewSurface(px, px)
		s.Scale(scale, scale)
		pt := &widget.Painter{Canvas: s, Text: text.NewRenderer(), Theme: th, Scale: scale}
		visible := func(draw func(pt *widget.Painter)) bool {
			clear(s.Pix)
			draw(pt)
			for i := 3; i < len(s.Pix); i += 4 {
				if s.Pix[i] != 0 {
					return true
				}
			}
			return false
		}
		blank := 0
		for _, e := range list {
			grid := visible(func(pt *widget.Painter) {
				paintEmoji(pt, e, gfx.Rect{W: tile, H: tile}, tile*emojiScale)
			})
			area := visible(func(pt *widget.Painter) {
				pt.DrawText(th.Body(), e.String(), 4, 4, th.Text)
			})
			if !grid || !area {
				if blank++; blank <= 40 {
					t.Errorf("scale %g: %s (%+q): visible in the grid %v, as text %v", scale, e.Name(), e.String(), grid, area)
				}
			}
		}
		t.Logf("scale %g: %d of %d emoji blank", scale, blank, len(list))
	}
}
