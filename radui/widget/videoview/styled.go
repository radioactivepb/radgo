package videoview

import (
	"math"
	"slices"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/media/subtitle"
	"git.radon.win/radon/radgo/radlib/media/subtitle/ass"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
)

// StyledSubtitler is implemented by a Source whose subtitles can come from an
// ASS script, as those of a *player.Player can. The View draws them with all
// of their styling. Without these methods it does that too, from Cues, but may
// be a picture late and lacks the fonts.
//
// Experimental: new in 1.5.
type StyledSubtitler interface {
	Subtitler
	// CuesAt returns the subtitles of a moment near to now.
	CuesAt(t time.Duration) []subtitle.Cue
	// SubtitleFonts returns the fonts that come with the subtitles. It is
	// called once, on a goroutine of its own, and may wait.
	SubtitleFonts() []subtitle.Font
}

// scene is a picture of styled subtitles to draw.
type scene struct {
	view ass.View
	at   time.Duration
	cues []subtitle.Cue
}

func (s *scene) same(o *scene) bool {
	return s.view == o.view && slices.EqualFunc(s.cues, o.cues, func(a, b subtitle.Cue) bool { return a.ASS == b.ASS })
}

// painted is one that is done.
type painted struct {
	scene
	frame ass.Frame
}

// shows reports whether p is the picture of s too.
func (p *painted) shows(s *scene) bool {
	return p.same(s) && (p.at == s.at || s.at > p.at && s.at < p.frame.Until)
}

// styled draws the styled subtitles, on a goroutine beside the UI: there are
// scripts that take longer than a frame lasts.
type styled struct {
	// UI goroutine.
	want  scene // its view is set by Paint
	moves bool  // what was painted last changes with every frame

	mu    sync.Mutex
	next  *scene // to draw after the current one
	busy  bool
	done  *painted
	ready chan struct{} // closed when done is for the latest next
	post  func()        // tells the UI of one that Paint has not waited for

	// Of the goroutine.
	fonts func() []subtitle.Font
	r     *ass.Renderer
}

func newStyled(src Source) *styled {
	s := &styled{}
	if f, ok := src.(StyledSubtitler); ok {
		s.fonts = f.SubtitleFonts
	}
	return s
}

// patience is how long Paint waits for the subtitles of a frame. Nearly all are
// there in a fraction of it. Others come with the next one.
const patience = 8 * time.Millisecond

// splitStyled takes the cues that come from an ASS script out of cues.
func splitStyled(cues []subtitle.Cue) (plain, styled []subtitle.Cue) {
	i := slices.IndexFunc(cues, func(c subtitle.Cue) bool { return c.ASS != nil })
	if i < 0 {
		return cues, nil
	}
	if !slices.ContainsFunc(cues, func(c subtitle.Cue) bool { return c.ASS == nil }) {
		return nil, cues
	}
	for _, c := range cues {
		if c.ASS != nil {
			styled = append(styled, c)
		} else {
			plain = append(plain, c)
		}
	}
	return plain, styled
}

// longFrame is how long a frame stays until the clock counts.
const longFrame = 100 * time.Millisecond

// moment is the time that the subtitles are drawn for, and whether that goes
// on without another frame.
func (v *View) moment() (at time.Duration, clock bool) {
	// Signs are made for single frames, so that is what counts, and not the
	// clock. But a frame can stay for long.
	at = -1
	if v.frame != nil {
		at = v.frame.Time
	}
	if p, ok := v.src.(interface{ Position() time.Duration }); ok {
		if now := p.Position(); at < 0 || now-at > longFrame {
			return now, true
		}
	}
	return max(at, 0), false
}

// setStyled takes the styled cues of the moment, and returns when to ask again
// if no new frame comes before: 0 for not at all.
func (v *View) setStyled(cues []subtitle.Cue) time.Duration {
	s := v.styled
	if len(cues) == 0 && len(s.want.cues) == 0 {
		return 0
	}
	at, clock := v.moment()
	if src, ok := v.src.(StyledSubtitler); ok {
		if _, c := splitStyled(src.CuesAt(at)); len(c) > 0 || len(cues) > 0 {
			cues = c
		}
	}
	s.want.cues, s.want.at = cues, at
	if len(cues) == 0 {
		s.moves = false
		v.Invalidate()
		return 0
	}
	done := s.ask(v)
	pending := done == nil || !done.shows(&s.want)
	if pending {
		v.Invalidate()
	}
	switch {
	case !clock:
		return longFrame
	case pending || s.moves:
		return time.Second / 60
	}
	return done.frame.Until - at
}

// ask has the wanted scene drawn if it isn't, and returns the latest one.
func (s *styled) ask(v *View) *painted {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.want
	if w.view.Width <= 0 || w.view.Height <= 0 || len(w.cues) == 0 {
		return s.done
	}
	if s.next == nil && s.done != nil && s.done.shows(&w) {
		return s.done
	}
	if s.next != nil && s.next.at == w.at && s.next.same(&w) {
		return s.done
	}
	s.next = &w
	if s.ready == nil {
		s.ready = make(chan struct{})
	}
	if r := v.Root(); r != nil {
		s.post = func() {
			r.Post(func() {
				if v.Root() == r {
					v.Invalidate()
				}
			})
		}
	}
	if !s.busy {
		s.busy = true
		go s.run()
	}
	return s.done
}

func (s *styled) run() {
	for {
		s.mu.Lock()
		n := s.next
		if n == nil {
			s.busy = false
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
		if s.r == nil {
			o := &ass.Options{}
			if s.fonts != nil {
				o.Fonts = s.fonts()
			}
			s.r = ass.New(o)
		}
		d := &painted{scene: *n, frame: s.r.Render(n.view, n.at, n.cues)}
		s.mu.Lock()
		s.done = d
		var post func()
		if s.next == n {
			s.next = nil
			close(s.ready)
			s.ready = nil
			post = s.post
		}
		s.mu.Unlock()
		if post != nil {
			post()
		}
	}
}

// wait returns the wanted scene, or what there is instead once it takes too
// long.
func (s *styled) wait(v *View) *painted {
	d := s.ask(v)
	s.mu.Lock()
	ready := s.ready
	s.mu.Unlock()
	if ready == nil {
		return d
	}
	t := time.NewTimer(patience)
	defer t.Stop()
	select {
	case <-ready:
	case <-t.C:
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.done
}

// paintStyled draws the styled subtitles over the picture.
func (v *View) paintStyled(p *widget.Painter, picture gfx.Rect) {
	s := v.styled
	m := p.Canvas.Transform()
	// Masks know no turned canvas.
	if s == nil || len(s.want.cues) == 0 || picture.Empty() || m.B != 0 || m.C != 0 || m.A <= 0 || m.D <= 0 {
		return
	}
	x, y := int(math.Round(m.A*picture.X+m.E)), int(math.Round(m.D*picture.Y+m.F))
	view := ass.View{
		Width: int(math.Round(m.A * picture.W)), Height: int(math.Round(m.D * picture.H)),
		VideoWidth: int(v.size.W), VideoHeight: int(v.size.H),
		Scale: v.TextScale,
	}
	if f := v.frame; f != nil {
		view.VideoWidth, view.VideoHeight = f.Width, f.Height
		if v.turn == 90 || v.turn == 270 {
			view.VideoWidth, view.VideoHeight = f.Height, f.Width
		}
	}
	if !(view.Scale > 0) {
		view.Scale = 1
	}
	if over := picture.Y + picture.H - (v.Bounds().H - v.TextBottom); v.TextBottom > 0 && over > 0 {
		view.Lift = math.Round(m.D * over)
	}
	s.want.view = view
	d := s.wait(v)
	if d == nil || d.view.Width != view.Width || d.view.Height != view.Height {
		return
	}
	s.moves = d.frame.Until <= d.at
	for _, l := range d.frame.Layers {
		p.Canvas.DrawMask(l.Mask, x+l.X, y+l.Y, gfx.Color(l.Color))
	}
}
