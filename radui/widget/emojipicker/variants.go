package emojipicker

import (
	"git.radon.win/radon/radgo/radlib/unicode/emoji"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// chooser is the small grid in the variants and tone popovers.
type chooser struct {
	widget.Base
	grid  *widget.GridView
	items []*emoji.Emoji
	cols  int
	tile  float64
}

// newChooser returns a grid of items, cols wide, named by name, that
// calls pick with the index of the one chosen.
func newChooser(items []*emoji.Emoji, cols int, tile float64, label string, name func(i int) string, pick func(i int)) *chooser {
	c := &chooser{items: items, cols: max(1, min(cols, len(items))), tile: tile}
	c.grid = widget.NewGridView(len(items), name)
	c.grid.SetLabel(label)
	c.grid.ClickActivates = true
	c.grid.NoTypeAhead = true
	c.grid.Spacing = 0
	c.grid.TileWidth, c.grid.TileHeight = tile, tile
	c.grid.OnActivate = pick
	c.grid.PaintTile = func(pt *widget.Painter, i int, r gfx.Rect, st widget.TileState) {
		th := pt.Theme
		switch {
		case st.Cursor:
			pt.FillRound(r, th.Radius, th.Selection)
		case st.Hovered:
			pt.FillRound(r, th.Radius, th.Hover)
		}
		paintEmoji(pt, c.items[i], r, r.H*emojiScale)
	}
	c.SetChildren(c.grid)
	return c
}

// follow makes c take the picker's theme and direction: its popover
// belongs to no widget.
func (c *chooser) follow(p *Picker) {
	c.SetThemeFunc(func(*widget.Theme) *widget.Theme { return p.Theme() })
	c.SetDirection(p.Direction())
}

func (c *chooser) Measure(cs widget.Constraints) widget.Size {
	rows := (len(c.items) + c.cols - 1) / c.cols
	s := cs.Clamp(widget.Size{W: float64(c.cols)*c.tile + gridChromW, H: float64(rows)*c.tile + gridPadH})
	widget.MeasureChild(c.grid, widget.Tight(s))
	return s
}

func (c *chooser) Arrange() { c.grid.WidgetBase().SetRect(c.Bounds()) }

func (c *chooser) Paint(pt *widget.Painter) { pt.Fill(c.Bounds(), pt.Theme.Surface) }

// showSub shows c in a popover at anchor (window coordinates) and puts
// the focus on its grid at tile cur.
func (p *Picker) showSub(c *chooser, anchor gfx.Rect, cur int) {
	r := p.Root()
	if r == nil {
		return
	}
	p.closeSub()
	c.follow(p)
	p.subGen++
	gen := p.subGen
	p.sub = r.ShowPopoverAt(c, anchor, window.PopupBelow, func() {
		if p.subGen == gen {
			p.sub = nil // closed by Escape or a click outside
		}
	})
	c.grid.Select(max(0, cur))
	r.SetFocus(c.grid)
}

// closeSub closes the variants or tone popover, if one is open.
func (p *Picker) closeSub() {
	if c := p.sub; c != nil {
		p.sub = nil
		c()
	}
}

// openVariants opens the skin tone variants of grid tile i at pos (the
// picker's coordinates) when byPointer, else at the tile. It reports
// whether tile i has variants to show.
func (p *Picker) openVariants(i int, pos gfx.Point, byPointer bool) bool {
	if i < 0 || i >= len(p.items) {
		return false
	}
	vs := variants(p.items[i], p.filter)
	if len(vs) == 0 {
		return false
	}
	cols := 6 // the base and five tones on a row
	if sq := square(vs); sq != nil {
		// Two-person emoji: the 25 tone pairs as a 5 by 5 square, one
		// row per first person's tone, and the base alone below.
		cols = 5
		vs = sq
	}
	cur := 0
	for k, v := range vs {
		if v == p.items[i] {
			cur = k
		}
	}
	c := newChooser(vs, cols, p.tileSize(), p.str.Variants,
		func(k int) string { return p.name(vs[k]) },
		func(k int) {
			keep := p.shiftHeld()
			p.closeSub()
			p.pick(vs[k], keep)
		})
	wr := p.WindowRect()
	var anchor gfx.Rect
	if byPointer {
		anchor = gfx.Rect{X: wr.X + pos.X, Y: wr.Y + pos.Y, W: 1, H: 1}
	} else {
		// The keyboard cursor's tile is not exposed; hang it from the
		// preview line, under the grid.
		anchor = gfx.Rect{X: wr.X + p.prevRect.X, Y: wr.Y + p.prevRect.Y, W: p.prevRect.W, H: 1}
	}
	p.showSub(c, anchor, cur)
	return true
}

// openTone opens the tone swatches under the tone button.
func (p *Picker) openTone() {
	items := make([]*emoji.Emoji, len(tones))
	cur := 0
	for k, t := range tones {
		items[k] = toneSwatch(t)
		if t == p.tone {
			cur = k
		}
	}
	c := newChooser(items, len(items), p.tileSize(), p.str.SkinTone,
		func(k int) string { return toneName(p.ann, &p.str, tones[k]) },
		func(k int) {
			p.closeSub()
			p.userTone(tones[k])
		})
	wr := p.toneBtn.WindowRect()
	p.showSub(c, wr, cur)
}

// userTone sets the tone the user chose and tells the app.
func (p *Picker) userTone(t emoji.Tone) {
	if t == p.tone {
		return
	}
	p.SetTone(t)
	if p.OnToneChange != nil {
		p.OnToneChange(t)
	}
}

// square returns vs, the base and the 25 tone pairs of a two-person
// emoji, arranged as a 5 by 5 square (row: the first person's tone,
// column: the second's) followed by the base. It returns nil when vs is
// not that: a one-person emoji, or some pairs hidden.
func square(vs []*emoji.Emoji) []*emoji.Emoji {
	if len(vs) != 26 {
		return nil
	}
	out := make([]*emoji.Emoji, 26)
	for _, v := range vs {
		ts := v.Tones()
		switch len(ts) {
		case 0:
			out[25] = v
			continue
		case 1:
			ts = []emoji.Tone{ts[0], ts[0]} // the same tone is one modifier
		}
		k := int(ts[0]-1)*5 + int(ts[len(ts)-1]-1)
		if len(ts) != 2 || ts[0] < emoji.Light || ts[0] > emoji.Dark || ts[1] < emoji.Light || ts[1] > emoji.Dark || out[k] != nil {
			return nil
		}
		out[k] = v
	}
	for _, v := range out {
		if v == nil {
			return nil
		}
	}
	return out
}
