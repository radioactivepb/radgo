package videoview

import (
	"math"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radlib/media/subtitle"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
)

// Subtitler is implemented by a Source that has subtitles, as a *player.Player
// is. The View draws them over the picture.
type Subtitler interface {
	// Cues returns the subtitles to show now, and when to ask again: 0 for
	// not before Watch's fn is called.
	Cues() (cues []subtitle.Cue, stays time.Duration)
}

// PictureSubtitler is implemented by a Source that has subtitles which are
// pictures, as a *player.Player is. The View draws them over the picture.
type PictureSubtitler interface {
	// Pictures returns what to show now, or nil, and when to ask again, as
	// Cues does. What it has returned must not change.
	Pictures() (s *subtitle.Screen, stays time.Duration)
}

// textSize is the height of the letters, as em, for a picture of height 1.
const textSize = 0.052

// block is a cue ready to draw.
type block struct {
	l     *text.RichLayout
	edge  []text.ColorRange // all of it, in the colour of its outline
	width float64           // of the outline
	x, y  float64           // in the View
}

// texts is what the View has of the subtitles.
type texts struct {
	cues   []subtitle.Cue
	blocks []block
	// What blocks was laid out for.
	picture gfx.Rect
	bottom  float64
	scale   float64
	theme   *widget.Theme
}

// setCues takes the cues of the moment.
func (v *View) setCues(cues []subtitle.Cue) {
	if slices.EqualFunc(cues, v.texts.cues, func(a, b subtitle.Cue) bool {
		return a.Start == b.Start && a.End == b.End && a.Layer == b.Layer && a.Text == b.Text
	}) {
		return
	}
	v.texts.cues, v.texts.theme = cues, nil
	clear(v.texts.blocks)
	v.texts.blocks = v.texts.blocks[:0]
	v.Invalidate()
}

// ThemeChanged implements widget.ThemeChanger.
func (v *View) ThemeChanged() { v.texts.theme = nil }

func (v *View) paintTexts(p *widget.Painter, picture gfx.Rect) {
	x := &v.texts
	if len(x.cues) == 0 || picture.Empty() {
		return
	}
	scale := v.TextScale
	if scale <= 0 {
		scale = 1
	}
	bottom := v.Bounds().H - v.TextBottom
	if x.theme != p.Theme || x.picture != picture || x.bottom != bottom || x.scale != scale {
		x.theme, x.picture, x.bottom, x.scale = p.Theme, picture, bottom, scale
		v.layTexts()
	}
	for _, b := range x.blocks {
		if b.width > 0 {
			// The line around the letters: the text itself, moved
			// around in a circle.
			const n = 12
			for i := range n {
				s, c := math.Sincos(2 * math.Pi * float64(i) / n)
				p.Text.DrawRichColors(p.Canvas, b.l, b.x+c*b.width, b.y+s*b.width, gfx.Color{A: 255}, b.edge)
			}
		}
		p.Text.DrawRich(p.Canvas, b.l, b.x, b.y, gfx.Color{R: 255, G: 255, B: 255, A: 255})
	}
}

// layTexts lays the cues out: where they say, or else in stacks at the edge of
// the picture that they are aligned to.
func (v *View) layTexts() {
	x := &v.texts
	pic := x.picture
	x.blocks = x.blocks[:0]
	var stacks [3]float64 // how high each is: bottom, middle, top
	for _, c := range x.cues {
		align := c.Align
		if align < subtitle.BottomLeft || align > subtitle.TopRight {
			align = subtitle.Bottom
		}
		col, row := (align-1)%3, (align-1)/3
		margin := func(f, or float64) float64 {
			if f > 0 {
				return f
			}
			return or
		}
		left, right := margin(c.MarginLeft, 0.05)*pic.W, margin(c.MarginRight, 0.05)*pic.W
		room := pic.W - left - right
		if c.Position != nil {
			room = pic.W
		}
		b := x.lay(c, max(room, pic.W/4), pic.H)
		w, h := b.l.Width, b.l.Height
		if pt := c.Position; pt != nil {
			b.x = pic.X + pt.X*pic.W - w*float64(col)/2
			b.y = pic.Y + pt.Y*pic.H - h*float64(2-row)/2
		} else {
			b.x = pic.X + left + (pic.W-left-right-w)*float64(col)/2
			gap := margin(c.MarginVertical, 0.05) * pic.H
			at := stacks[row]
			stacks[row] += h
			switch row {
			case 0:
				b.y = min(pic.Y+pic.H-gap, x.bottom-pic.H*0.02) - at - h
			case 1:
				b.y = pic.Y + (pic.H-h)/2 + at
			default:
				b.y = pic.Y + gap + at
			}
		}
		x.blocks = append(x.blocks, b)
	}
}

func (x *texts) lay(c subtitle.Cue, room, height float64) block {
	runs := c.Runs
	if len(runs) == 0 {
		runs = []subtitle.Run{{Text: c.Text}}
	}
	var b block
	spans := make([]text.Span, 0, len(runs))
	at := 0
	for _, r := range runs {
		size := textSize
		if r.Size > 0 {
			size = min(max(r.Size*0.8, 0.02), 0.25) // a line is higher than an em
		}
		size = max(size*height*x.scale, 9)
		face := widget.Regular
		switch {
		case r.Bold && r.Italic:
			face = widget.BoldItalic
		case r.Bold:
			face = widget.Bold
		case r.Italic:
			face = widget.Italic
		}
		s := text.Style{Face: x.theme.Face(face, size), Underline: r.Underline, Strikethrough: r.Strike}
		if r.Color.A > 0 {
			s.Color = gfx.Color(r.Color)
		}
		edge := gfx.Color{A: 220}
		if r.Outline.A > 0 {
			edge = gfx.Color(r.Outline)
		} else if r.Back.A > 0 {
			s.Background = gfx.Color(r.Back) // a box, which no line is needed on
		}
		if s.Background.A == 0 {
			b.width = max(b.width, size*0.055)
		}
		spans = append(spans, text.Span{Text: r.Text, Style: s})
		b.edge = append(b.edge, text.ColorRange{Start: at, End: at + len(r.Text), Color: edge})
		at += len(r.Text)
	}
	o := text.Options{MaxWidth: room, Align: [...]text.Align{text.AlignLeft, text.AlignCenter, text.AlignRight}[(max(c.Align, 1)-1)%3]}
	b.l = text.LayoutRich(spans, o)
	if ink := width(b.l); ink > 0 && ink < room {
		// As wide as its longest line, so that it can be placed. A line
		// must still fit.
		o.MaxWidth = math.Ceil(ink) + 1
		b.l = text.LayoutRich(spans, o)
	}
	return b
}

// width returns the width of the longest line.
func width(l *text.RichLayout) float64 {
	w := 0.0
	for _, n := range l.Lines {
		w = max(w, n.Width)
	}
	return w
}
