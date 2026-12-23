package emojipicker

import (
	"git.radon.win/radon/radgo/radlib/unicode/emoji"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
)

// recentIcon is the category bar's picture for the recent section.
const recentIcon = "\U0001F558" // clock face nine o'clock

// groupIcons are the category bar's pictures, by emoji-test.txt group.
var groupIcons = map[string]string{
	"Smileys & Emotion": "\U0001F600",   // grinning face
	"People & Body":     "\U0001F9D1",   // person
	"Animals & Nature":  "\U0001F43B",   // bear
	"Food & Drink":      "\U0001F354",   // hamburger
	"Travel & Places":   "\u2708\uFE0F", // airplane
	"Activities":        "\u26BD",       // soccer ball
	"Objects":           "\U0001F4A1",   // light bulb
	"Symbols":           "\U0001F523",   // input symbols
	"Flags":             "\U0001F3C1",   // chequered flag
}

// barIcon returns the emoji the bar shows for s: its usual picture, or
// the section's first emoji when the fonts cannot draw the picture.
func (p *Picker) barIcon(s section) *emoji.Emoji {
	icon := recentIcon
	if s.group != nil {
		icon = groupIcons[s.group.Name()]
	}
	if e := emoji.Lookup(icon); e != nil && p.filter.ok(e) {
		return e
	}
	return s.items[0]
}

// paintEmoji draws e centred in r at em size px.
func paintEmoji(pt *widget.Painter, e *emoji.Emoji, r gfx.Rect, px float64) {
	f := pt.Theme.Face(widget.Regular, px)
	s := e.String()
	w := f.Advance(s)
	m := f.Metrics()
	pt.DrawText(f, s, r.X+(r.W-w)/2, r.Y+(r.H-m.LineHeight())/2, pt.Theme.Text)
}

// paintTile draws grid tile i: the emoji, on the cursor or hover colour.
func (p *Picker) paintTile(pt *widget.Painter, i int, r gfx.Rect, st widget.TileState) {
	if i < 0 || i >= len(p.items) {
		return
	}
	th := pt.Theme
	switch {
	case st.Cursor:
		pt.FillRound(r, th.Radius, th.Selection)
	case st.Hovered:
		pt.FillRound(r, th.Radius, th.Hover)
	}
	paintEmoji(pt, p.items[i], r, r.H*emojiScale)
}

// paintBarTile draws category i, underlined when its section is in
// view.
func (p *Picker) paintBarTile(pt *widget.Painter, i int, r gfx.Rect, st widget.TileState) {
	if i < 0 || i >= len(p.barIcons) {
		return
	}
	th := pt.Theme
	if st.Hovered {
		pt.FillRound(r, th.Radius, th.Hover)
	}
	paintEmoji(pt, p.barIcons[i], r, min(r.W, r.H)*0.7)
	if st.Selected {
		pt.Fill(gfx.Rect{X: r.X + 4, Y: r.Y + r.H - 2, W: max(0, r.W-8), H: 2}, th.Accent)
	}
}
