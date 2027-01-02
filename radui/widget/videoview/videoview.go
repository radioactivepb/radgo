// Package videoview shows video in a radui window.
//
//	p, err := player.OpenFile("film.mkv", nil)
//	if err != nil { ... }
//	view := videoview.New(p)
//	p.Play()
//
// A View asks the player (radlib/media/player) for the picture that belongs to
// the moment, at the pace of the display, and draws it where the graphics card
// can turn it into colours and scale it, if the window has a renderer of
// gfx/gpu (window.Options.Renderer). Without one the processor does that:
// for 60 pictures of 1080p a second it takes about a quarter of a core, and for
// HDR video up to a whole core. With one, HDR video has its full light on
// screens that can show it: gfx/gpu says where.
// Nothing runs while the player is paused or the View can't be seen. While it
// plays the screen stays on.
//
// Subtitles of the player show over the picture, in the theme's font. Those of
// ASS scripts look as the script says: package media/subtitle/ass draws them.
//
// The View has no controls. Put them over it or below it, and have OnPointer
// tell when to show them.
//
// A program with pictures of its own, such as one that decodes in another
// process, passes them to Show, or implements Source.
//
// # Status
//
// Experimental: new in 1.3.
package videoview

import (
	"context"
	"math"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/power"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
)

// Source is where a View gets its pictures. A *player.Player is one. The
// methods are called on the UI goroutine and must not wait.
type Source interface {
	// Frame returns the picture to show now, or nil. The View releases it.
	Frame() *video.Frame
	// NextFrame returns when to call Frame again, or false if there is no
	// need to until Watch's fn is called.
	NextFrame() (time.Duration, bool)
	// Watch has fn called, on any goroutine, when there may be another
	// picture although NextFrame said false. stop ends it.
	Watch(fn func()) (stop func())
}

// View shows the pictures of a Source. Its natural size is that of the picture
// in logical pixels, shrunk to the space it is given.
//
// Its accessible name is Base.Label. Set it to say what the video is, and
// screen readers find a picture with that name.
type View struct {
	widget.Base

	// Fit says how the picture fills the View: widget.FitContain, the zero
	// value, shows all of it, with bars at two sides.
	Fit widget.Fit
	// Place, if not nil, says instead where the picture goes, in the View's
	// coordinates. The size is that of the picture, upright.
	Place func(picture widget.Size) gfx.Rect
	// Background is the colour of the bars; the zero value is black.
	Background gfx.Color
	// AllowSleep lets the screen go dark while a video plays.
	AllowSleep bool

	// TextScale makes subtitles larger or smaller; 0 is the same as 1. Those
	// that are pictures keep their size, and so do the signs of an ASS script.
	TextScale float64
	// TextBottom is how much of the View's lower edge subtitles keep free,
	// for controls that lie there.
	TextBottom float64

	// OnPointer, if not nil, gets the pointer's events over the picture and
	// reports whether it has handled them.
	OnPointer func(*widget.PointerEvent) bool
	// OnPixels, if not nil, is called when the picture gets another size on
	// the screen, in device pixels: for a source that can scale it itself.
	OnPixels func(w, h int)

	src     Source
	stop    func()       // of src.Watch
	turn    int          // degrees clockwise
	frame   *video.Frame // what is shown, or
	image   *gfx.Surface // from Show
	size    widget.Size  // of it, upright
	pixels  [2]int
	painted bool   // since the last new picture
	paces   bool   // Animate runs
	timer   func() // cancels the next look
	awake   awake

	cache    *gfx.Surface // frame in the size it has on the screen, for the CPU
	cacheOf  *video.Frame
	drawn    int  // how often the CPU has drawn frame
	again    bool // it drew the last one more than once
	inFlight latest
	texts    texts
	styled   *styled
	screen   screen
}

// New returns a View of src, which may be nil.
func New(src Source) *View {
	v := &View{}
	v.SetSource(src)
	return v
}

// SetSource shows another source, or none for nil. The last picture goes. The
// View doesn't close a source.
func (v *View) SetSource(src Source) {
	v.rest()
	if v.stop != nil {
		v.stop()
		v.stop = nil
	}
	v.src = src
	v.show(nil, nil)
	v.setCues(nil)
	v.styled = newStyled(src)
	v.setScreen(nil)
	if v.Root() != nil {
		v.Attached()
	}
}

// Source returns the source, or nil.
func (v *View) Source() Source { return v.src }

// Show shows a picture that the program has made, in place of what a Source
// gives. It may be called from any goroutine once the View is in a window; of
// pictures that come faster than they can be drawn the last one counts. The
// surface must not change until after another one was shown: use at least three
// in turn.
func (v *View) Show(s *gfx.Surface) {
	v.inFlight.mu.Lock()
	first := !v.inFlight.set
	v.inFlight.s, v.inFlight.set = s, true
	r := v.inFlight.root
	v.inFlight.mu.Unlock()
	if first && r != nil {
		r.Post(v.take)
	}
}

// latest is what Show was given and the View hasn't taken yet.
type latest struct {
	mu   sync.Mutex
	s    *gfx.Surface
	set  bool
	root *widget.Root
}

func (v *View) take() {
	v.inFlight.mu.Lock()
	s, set := v.inFlight.s, v.inFlight.set
	v.inFlight.s, v.inFlight.set = nil, false
	v.inFlight.mu.Unlock()
	if set {
		v.show(nil, s)
	}
}

// Attached implements widget.Attacher.
func (v *View) Attached() {
	r := v.Root()
	v.inFlight.mu.Lock()
	v.inFlight.root = r
	v.inFlight.mu.Unlock()
	v.take()
	if v.src == nil || r == nil {
		return
	}
	if v.stop == nil {
		src := v.src
		v.stop = src.Watch(func() {
			r.Post(func() {
				if v.src == src && v.Root() == r {
					v.look()
				}
			})
		})
	}
	v.look()
}

// Detached implements widget.Detacher.
func (v *View) Detached() {
	v.inFlight.mu.Lock()
	v.inFlight.root = nil
	v.inFlight.mu.Unlock()
	v.rest()
	if v.stop != nil {
		v.stop()
		v.stop = nil
	}
}

// rest stops looking for pictures.
func (v *View) rest() {
	if v.timer != nil {
		v.timer()
		v.timer = nil
	}
	v.paces = false
	v.awake.set(false)
}

// show takes over a frame, with its reference, or an image.
func (v *View) show(f *video.Frame, s *gfx.Surface) {
	size, turn := widget.Size{}, 0
	switch {
	case f != nil:
		if t, ok := v.src.(interface{ Rotation() int }); ok {
			turn = t.Rotation()
		}
		w, h := f.DisplaySize()
		if turn == 90 || turn == 270 {
			w, h = h, w
		}
		size = widget.Size{W: float64(w), H: float64(h)}
	case s != nil:
		size = widget.Size{W: float64(s.W), H: float64(s.H)}
	}
	if v.frame != nil {
		v.frame.Release()
	}
	if v.cacheOf != f {
		v.cacheOf = nil
	}
	if v.frame != f {
		v.again, v.drawn = v.drawn > 1, 0
	}
	v.frame, v.image, v.turn = f, s, turn
	v.painted = false
	if size != v.size {
		v.size = size
		v.Relayout()
	}
	v.Invalidate()
}

// look asks for the picture of the moment, and plans when to look again.
func (v *View) look() {
	r := v.Root()
	if v.src == nil || r == nil {
		return
	}
	if v.timer != nil {
		v.timer()
		v.timer = nil
	}
	if f := v.src.Frame(); f == nil {
		if v.frame != nil {
			v.show(nil, nil)
		}
	} else if f == v.frame {
		f.Release()
	} else {
		v.show(f, nil)
	}
	d, ok := v.src.NextFrame()
	if t, has := v.src.(Subtitler); has {
		cues, stays := t.Cues()
		plain, styled := splitStyled(cues)
		v.setCues(plain)
		if change := v.setStyled(styled); change > 0 && stays > 0 {
			stays = min(stays, change)
		}
		if stays > 0 && (!ok || stays < d) {
			d, ok = stays, true
		}
	}
	if t, has := v.src.(PictureSubtitler); has {
		s, stays := t.Pictures()
		v.setScreen(s)
		if stays > 0 && (!ok || stays < d) {
			d, ok = stays, true
		}
	}
	if !ok {
		v.rest()
		return
	}
	v.awake.set(!v.AllowSleep)
	const (
		slow  = 25 * time.Millisecond // between pictures: a timer will do
		early = 2 * time.Millisecond  // the player counts it as in time
	)
	if d > slow {
		v.paces = false
		v.timer = r.After(d-early, v.tick)
	} else if !v.paces {
		// Close to the display's own rate, only that keeps time.
		v.paces = true
		r.Animate(func(time.Time) bool {
			if v.paces && v.Root() == r {
				v.tick()
			}
			return v.paces && v.Root() == r
		})
	}
}

// tick looks for the next picture if the last one was painted. If it wasn't,
// the View can't be seen, and Paint goes on when it can.
func (v *View) tick() {
	v.timer = nil
	if !v.painted {
		v.rest()
		return
	}
	v.look()
}

// Access implements widget.Accessible.
func (v *View) Access(c *widget.AccessContext) {
	if v.Label != "" {
		// A group with nothing in it is passed over by Narrator.
		c.Node.Role = a11y.RoleImage
	}
}

// Measure implements widget.Widget.
func (v *View) Measure(c widget.Constraints) widget.Size {
	n := v.size
	if n.W <= 0 || n.H <= 0 {
		return c.Clamp(widget.Size{})
	}
	k := min(1, c.MaxW/n.W, c.MaxH/n.H)
	return c.Clamp(widget.Size{W: n.W * k, H: n.H * k})
}

// Event implements widget.Widget.
func (v *View) Event(e widget.Event) bool {
	if p, ok := e.(*widget.PointerEvent); ok && v.OnPointer != nil {
		return v.OnPointer(p)
	}
	return false
}

// PictureRect returns where the picture is, in the View's coordinates.
func (v *View) PictureRect() gfx.Rect {
	b := v.Bounds()
	n := v.size
	if n.W <= 0 || n.H <= 0 {
		return gfx.Rect{}
	}
	if v.Place != nil {
		return v.Place(n)
	}
	w, h := b.W, b.H
	switch v.Fit {
	case widget.FitFill:
	case widget.FitNone:
		w, h = n.W, n.H
	default:
		k := min(b.W/n.W, b.H/n.H)
		if v.Fit == widget.FitCover {
			k = max(b.W/n.W, b.H/n.H)
		}
		w, h = n.W*k, n.H*k
	}
	return gfx.Rect{X: (b.W - w) / 2, Y: (b.H - h) / 2, W: w, H: h}
}

// Paint implements widget.Widget.
func (v *View) Paint(p *widget.Painter) {
	b := v.Bounds()
	back := v.Background
	if back == (gfx.Color{}) {
		back = gfx.Color{A: 255}
	}
	if v.frame == nil && v.image == nil {
		p.Fill(b, back)
		v.painted = true
		return
	}
	// On whole pixels, a picture in its own size stays sharp, and no seam
	// shows between it and the bars.
	to := v.PictureRect()
	m := p.Canvas.Transform()
	if m.B == 0 && m.C == 0 && m.A > 0 && m.D > 0 {
		x0, y0 := math.Round(m.A*to.X+m.E), math.Round(m.D*to.Y+m.F)
		x1, y1 := math.Round(m.A*(to.X+to.W)+m.E), math.Round(m.D*(to.Y+to.H)+m.F)
		to = gfx.Rect{X: (x0 - m.E) / m.A, Y: (y0 - m.F) / m.D, W: (x1 - x0) / m.A, H: (y1 - y0) / m.D}
		if px := [2]int{int(x1 - x0), int(y1 - y0)}; px != v.pixels {
			v.pixels = px
			if v.OnPixels != nil {
				if r := v.Root(); r != nil {
					r.Post(func() {
						if v.OnPixels != nil && v.pixels == px {
							v.OnPixels(px[0], px[1])
						}
					})
				}
			}
		}
	}
	p.Save()
	p.Clip(b)
	for _, bar := range [...]gfx.Rect{
		{W: b.W, H: to.Y},
		{Y: to.Y + to.H, W: b.W, H: b.H - to.Y - to.H},
		{Y: to.Y, W: to.X, H: to.H},
		{X: to.X + to.W, Y: to.Y, W: b.W - to.X - to.W, H: to.H},
	} {
		if !bar.Empty() {
			p.Fill(bar, back)
		}
	}
	if v.image != nil {
		p.Canvas.DrawImage(v.image, to)
	} else {
		v.draw(p.Canvas, to)
	}
	v.paintScreen(p, to)
	v.paintTexts(p, to)
	v.paintStyled(p, to)
	p.Restore()
	hidden := !v.painted
	v.painted = true
	if hidden && !v.paces && v.timer == nil && v.src != nil {
		if r := v.Root(); r != nil {
			v.timer = r.After(0, v.tick) // it was out of sight
		}
	}
}

// draw draws the frame, turned upright, into to.
func (v *View) draw(c gfx.Canvas, to gfx.Rect) {
	if v.turn != 0 {
		c.Translate(to.X+to.W/2, to.Y+to.H/2)
		c.Rotate(float64(v.turn) * math.Pi / 180)
		w, h := to.W, to.H
		if v.turn != 180 {
			w, h = h, w
		}
		v.frame.Draw(c, gfx.Rect{X: -w / 2, Y: -h / 2, W: w, H: h})
		return
	}
	s, ok := c.(*gfx.Surface)
	m := c.Transform()
	w, h := int(math.Round(m.A*to.W)), int(math.Round(m.D*to.H))
	if sw, sh := c.Size(); !ok || m.B != 0 || m.C != 0 || w <= 0 || h <= 0 || w > sw || h > sh {
		v.frame.Draw(c, to)
		return
	}
	// The CPU draws, straight to where the picture is shown. What lies over
	// it, such as controls, can have it painted several times for each frame:
	// then it is converted once and kept.
	v.drawn = min(v.drawn+1, 2)
	if v.drawn == 1 && !v.again {
		v.frame.Draw(c, to)
		return
	}
	if v.cache == nil || v.cache.W != w || v.cache.H != h {
		v.cache, v.cacheOf = gfx.NewSurface(w, h), nil
	}
	if v.cacheOf != v.frame {
		v.frame.DrawTo(v.cache)
		v.cacheOf = v.frame
	}
	s.DrawImage(v.cache, to)
}

// awake keeps the screen on. The calls to the system can take a while, so they
// run beside the UI.
type awake struct {
	on   bool // UI goroutine
	mu   sync.Mutex
	want bool
	busy bool
}

func (a *awake) set(on bool) {
	if on == a.on {
		return
	}
	a.on = on
	a.mu.Lock()
	defer a.mu.Unlock()
	a.want = on
	if on && !a.busy {
		a.busy = true
		go a.run()
	}
}

func (a *awake) run() {
	const linger = 3 * time.Second // a pause as short as a seek changes nothing
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	release, err := power.Inhibit(ctx, power.InhibitIdle, "Playing a video")
	cancel()
	for off := time.Duration(0); ; {
		time.Sleep(linger / 3)
		a.mu.Lock()
		if a.want {
			off = 0
		} else if off += linger / 3; off >= linger {
			a.busy = false
			a.mu.Unlock()
			break
		}
		a.mu.Unlock()
	}
	if err == nil {
		release()
	}
}

var _ interface {
	widget.Widget
	widget.Attacher
	widget.Detacher
} = (*View)(nil)
