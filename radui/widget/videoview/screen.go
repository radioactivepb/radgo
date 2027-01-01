package videoview

import (
	"git.radon.win/radon/radgo/radlib/media/subtitle"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
)

// screen is what the View has of subtitles that are pictures.
type screen struct {
	of       *subtitle.Screen
	surfaces []*gfx.Surface // of its pictures
}

// setScreen takes the screen of the moment, or nil.
func (v *View) setScreen(s *subtitle.Screen) {
	if s == v.screen.of {
		return
	}
	v.screen = screen{of: s}
	if s != nil && s.Width > 0 && s.Height > 0 {
		for _, p := range s.Pictures {
			v.screen.surfaces = append(v.screen.surfaces, gfx.FromImage(p.Image))
		}
	}
	v.Invalidate()
}

func (v *View) paintScreen(p *widget.Painter, picture gfx.Rect) {
	if len(v.screen.surfaces) == 0 || picture.Empty() {
		return
	}
	for i, r := range v.layScreen(picture) {
		p.Canvas.DrawImage(v.screen.surfaces[i], r)
	}
}

// layScreen returns where the pictures of the screen go.
func (v *View) layScreen(picture gfx.Rect) []gfx.Rect {
	s := v.screen.of
	w, h := float64(s.Width), float64(s.Height)
	// The size of the video's picture in its own pixels, which aren't always
	// square.
	pw, ph := v.size.W, v.size.H
	if f := v.frame; f != nil {
		pw, ph = float64(f.Width), float64(f.Height)
		if v.turn == 90 || v.turn == 270 {
			pw, ph = ph, pw
		}
	}
	kx, ky := pw/w, ph/h
	if w > 720 || pw == w {
		// The disc's picture is often cut to what is in it, without the bars
		// above and below or at the sides, but its subtitles were made for all
		// of it: they keep their shape, around the same middle.
		kx = max(kx, ky)
		ky = kx
	} // Else a DVD's picture was made larger, and its pixels square.
	kx, ky = kx*picture.W/pw, ky*picture.H/ph
	left, top := picture.X+(picture.W-w*kx)/2, picture.Y+(picture.H-h*ky)/2
	rs := make([]gfx.Rect, len(s.Pictures))
	// One that lies outside, or behind the controls, is moved in; those in the
	// same half of the picture go along, so that they stay in line.
	area := v.Bounds()
	area.X, area.Y = 0, 0
	area.H -= v.TextBottom
	var down, up float64
	low := func(r gfx.Rect) bool { return r.Y+r.H/2 > picture.Y+picture.H/2 }
	for i, p := range s.Pictures {
		b := p.Image.Rect
		r := gfx.Rect{X: left + float64(p.X)*kx, Y: top + float64(p.Y)*ky, W: float64(b.Dx()) * kx, H: float64(b.Dy()) * ky}
		r.X = max(min(r.X, area.W-r.W), 0)
		if low(r) {
			up = max(up, r.Y+r.H-area.H)
		} else {
			down = max(down, -r.Y)
		}
		rs[i] = r
	}
	for i, r := range rs {
		if low(r) {
			rs[i].Y = max(r.Y-up, min(r.Y, 0))
		} else {
			rs[i].Y += down
		}
	}
	return rs
}
