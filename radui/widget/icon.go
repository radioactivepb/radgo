package widget

import (
	"image"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget/internal/icons"
)

// An Icon draws a small picture filling r in colour c. Buttons, menu
// items, toolbars and search fields take one. Any function with this
// signature is an icon, so an app can draw its own with the Painter or
// straight on p.Canvas; package widget/icon has a ready-made line set,
// and ImageIcon wraps a bitmap.
type Icon func(p *Painter, r gfx.Rect, c gfx.Color)

// fromIcons adapts a canvas-level icon from the internal set.
func fromIcons(f icons.Func) Icon {
	return func(p *Painter, r gfx.Rect, c gfx.Color) { f(p.Canvas, r, c) }
}

var (
	searchIcon = fromIcons(icons.Search)
	closeIcon  = fromIcons(icons.Close)
	eyeIcon    = fromIcons(icons.Eye)
	moreIcon   = fromIcons(icons.More)
)

// ImageIcon returns an Icon that draws img scaled to fit r, keeping its
// aspect ratio and ignoring the colour: for app logos and file type
// pictures. The image is converted once, on first use.
func ImageIcon(img image.Image) Icon {
	var s *gfx.Surface
	return func(p *Painter, r gfx.Rect, _ gfx.Color) {
		if s == nil {
			if v, ok := img.(*gfx.Surface); ok {
				s = v
			} else {
				s = gfx.FromImage(img)
			}
		}
		w, h := float64(s.W), float64(s.H)
		if w == 0 || h == 0 {
			return
		}
		k := min(r.W/w, r.H/h)
		dw, dh := w*k, h*k
		p.Canvas.DrawImage(s, gfx.Rect{X: r.X + (r.W-dw)/2, Y: r.Y + (r.H-dh)/2, W: dw, H: dh})
	}
}

// TintIcon returns ic drawn in colour c whatever colour it is asked
// for, such as a red delete icon or a starred star.
func TintIcon(ic Icon, c gfx.Color) Icon {
	return func(p *Painter, r gfx.Rect, _ gfx.Color) { ic(p, r, c) }
}

// DirectionalIcon returns an Icon that draws ltr in a left-to-right
// widget and rtl in a right-to-left one (Painter.Direction), for icons
// that point along the reading direction: back and forward, undo and
// redo, indent. Other icons are never mirrored in a right-to-left
// layout. Package widget/icon has Back, Forward, Undo and Redo made
// this way. A nil ltr or rtl draws the other one in both directions.
func DirectionalIcon(ltr, rtl Icon) Icon {
	if ltr == nil {
		ltr = rtl
	}
	if rtl == nil {
		rtl = ltr
	}
	return func(p *Painter, r gfx.Rect, c gfx.Color) {
		if rtl == nil {
			return
		}
		if p.Direction() == DirRTL {
			rtl(p, r, c)
			return
		}
		ltr(p, r, c)
	}
}
