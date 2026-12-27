package vt

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"slices"
	"time"
)

// Kitty graphics animation: a=f adds or edits frames of an image, a=a
// starts, stops and paces the animation, a=c copies part of one frame
// into another. Frame 1 is the image as first sent. An image shows its
// current frame (Image.Pix); the front end asks Animate when the next
// frame is due, so nothing ticks unless an animation is on screen.

type animation struct {
	frames []*animFrame // frames[0] is frame 1, the image as sent
	cur    int          // index into frames of the frame shown
	state  int          // animStopped, animLoading or animRunning
	loops  int          // loops left; 0 for no end
	due    time.Time    // when to show the next frame
}

type animFrame struct {
	pix *image.RGBA
	gap int // ms until the next frame; < 0 skips the frame
}

// Animation states (a=a s=).
const (
	animStopped = 1
	animLoading = 2 // run, but wait at the last frame for more
	animRunning = 3
)

// defaultGap is a frame's gap when it doesn't say (kitty's default).
const defaultGap = 40

// maxFrames bounds the frames of one image.
const maxFrames = 1000

func (img *Image) anim() *animation {
	if img.animation == nil {
		img.animation = &animation{frames: []*animFrame{{pix: img.Pix, gap: defaultGap}}, state: animStopped}
	}
	return img.animation
}

// frame is frame number n (1-based), or nil.
func (a *animation) frame(n int) *animFrame {
	if n < 1 || n > len(a.frames) {
		return nil
	}
	return a.frames[n-1]
}

// kittyFrame handles a=f: data for a new frame, or for frame r. The new
// frame starts as a copy of frame c, or as colour Y; the data is drawn at
// x, y, over what is there unless X=1.
func (s *Screen) kittyFrame(c *kittyCmd, payload []byte) {
	finish := func(data *Image, err error) {
		if err == nil {
			err = s.drawFrame(c, data)
		}
		if err != nil {
			s.kittyReply(c, err.Error())
		} else {
			s.kittyReply(c, "OK")
		}
	}
	if err := s.checkFrame(c); err != nil {
		finish(nil, err)
	} else if len(payload) > 0 || c.medium != 'd' {
		s.kittyLoad(c, payload, finish)
	} else {
		finish(nil, nil)
	}
}

// checkFrame reports why there can't be the frame that c asks for.
func (s *Screen) checkFrame(c *kittyCmd) error {
	img := s.findImage(c)
	switch {
	case img == nil:
		return fmt.Errorf("ENOENT:no such image")
	case c.rows > 0:
		if img.anim().frame(c.rows) == nil {
			return fmt.Errorf("ENOENT:no frame %d", c.rows)
		}
	case len(img.anim().frames) >= maxFrames:
		return fmt.Errorf("ENOSPC:too many frames")
	case s.gfx.bytes+len(img.Pix.Pix) > s.maxImageBytes:
		return fmt.Errorf("ENOSPC:out of image memory")
	}
	return nil
}

// drawFrame makes or changes a frame with data, which is nil when the
// command brought none.
func (s *Screen) drawFrame(c *kittyCmd, data *Image) error {
	// Again: the front end may have changed something while data was decoded.
	if err := s.checkFrame(c); err != nil {
		return err
	}
	img := s.findImage(c)
	a := img.anim()
	b := img.Pix.Bounds()
	var dst *image.RGBA
	if c.rows > 0 { // r: edit an existing frame
		f := a.frame(c.rows)
		if data != nil { // otherwise only the gap changes
			if !s.chargeWork(int64(len(f.pix.Pix))) {
				return errImageBusy
			}
			s.editFrame(f)
		}
		dst = f.pix
	} else {
		if !s.chargeWork(int64(len(img.Pix.Pix))) {
			return errImageBusy
		}
		dst = image.NewRGBA(b)
		if base := a.frame(c.cols); base != nil { // c: the frame to start from
			copy(dst.Pix, base.pix.Pix)
		} else if c.cols == 0 && c.cy != 0 { // Y: a background colour, RGBA
			bg := premultiply(uint32(c.cy))
			draw.Draw(dst, b, image.NewUniform(bg), image.Point{}, draw.Src)
		}
	}
	if data != nil {
		op := draw.Over
		if c.cx == 1 { // X=1 replaces
			op = draw.Src
		}
		at := image.Pt(c.x, c.y)
		draw.Draw(dst, image.Rectangle{at, at.Add(data.Pix.Bounds().Size())}.Intersect(b), data.Pix, image.Point{}, op)
	}
	if c.rows > 0 {
		if f := a.frame(c.rows); f != nil && c.z != 0 {
			f.gap = int(c.z)
		}
		s.frameChanged(img)
		return nil
	}
	gap := defaultGap
	if c.z != 0 {
		gap = int(c.z)
	}
	a.frames = append(a.frames, &animFrame{pix: dst, gap: gap})
	s.gfx.bytes += len(dst.Pix)
	return nil
}

// kittyAnimate handles a=a: s= state, c= the frame to show, r= and z= a
// frame's gap, v= the number of loops (1 for no end, n for n-1).
func (s *Screen) kittyAnimate(c *kittyCmd, now time.Time) error {
	img := s.findImage(c)
	if img == nil {
		return fmt.Errorf("ENOENT:no such image")
	}
	a := img.anim()
	if c.rows > 0 && c.z != 0 {
		if f := a.frame(c.rows); f != nil {
			f.gap = int(c.z)
		}
	}
	if c.cols > 0 {
		if a.frame(c.cols) == nil {
			return fmt.Errorf("ENOENT:no frame %d", c.cols)
		}
		a.cur = c.cols - 1
		s.frameChanged(img)
	}
	if c.h > 0 { // v
		a.loops = c.h - 1
	}
	if c.w >= animStopped && c.w <= animRunning { // s
		if a.state == animStopped && c.w != animStopped {
			a.due = now.Add(a.gapOf(a.cur))
		}
		a.state = c.w
	}
	return nil
}

// kittyCompose handles a=c: the rectangle x, y, w, h of frame r is drawn
// at X, Y of frame c, over it unless C=1.
func (s *Screen) kittyCompose(c *kittyCmd) error {
	img := s.findImage(c)
	if img == nil {
		return fmt.Errorf("ENOENT:no such image")
	}
	a := img.anim()
	src, dst := a.frame(c.rows), a.frame(c.cols)
	if src == nil || dst == nil {
		return fmt.Errorf("ENOENT:no such frame")
	}
	b := img.Pix.Bounds()
	r := image.Rect(c.x, c.y, c.x+c.sw, c.y+c.sh)
	if c.sw <= 0 {
		r.Max.X = b.Max.X
	}
	if c.sh <= 0 {
		r.Max.Y = b.Max.Y
	}
	r = r.Intersect(b)
	at := image.Pt(c.cx, c.cy)
	target := image.Rectangle{at, at.Add(r.Size())}.Intersect(b)
	if r.Empty() || target.Empty() {
		return fmt.Errorf("EINVAL:empty rectangle")
	}
	op := draw.Over
	if c.stay { // C=1 replaces
		op = draw.Src
	}
	if !s.chargeWork(int64(len(dst.pix.Pix) + 4*target.Dx()*target.Dy())) {
		return errImageBusy
	}
	from := src.pix // read before dst is copied, so a frame onto itself doesn't overlap
	s.editFrame(dst)
	draw.Draw(dst.pix, target, from, r.Min, op)
	if dst == a.frames[a.cur] {
		s.frameChanged(img)
	}
	return nil
}

// editFrame gives a frame about to be edited pixels of its own. Frames are
// copied on write, never changed in place, so a renderer can cache what it made
// from one by its pointer.
func (s *Screen) editFrame(f *animFrame) {
	pix := *f.pix
	pix.Pix = slices.Clone(f.pix.Pix)
	s.gfx.dropped += int64(len(f.pix.Pix))
	f.pix = &pix
}

// gapOf is how long frame i shows.
func (a *animation) gapOf(i int) time.Duration {
	g := a.frames[i].gap
	if g <= 0 {
		g = defaultGap
	}
	return time.Duration(g) * time.Millisecond
}

// frameChanged shows img's current frame and marks where it is visible
// for redrawing.
func (s *Screen) frameChanged(img *Image) {
	if a := img.animation; a != nil {
		img.Pix = a.frames[a.cur].pix
	}
	if img.placed > 0 {
		s.markPlaced(func(p *Placement) bool { return p.Image == img })
	}
}

// markPlaced marks the rows of the placements on the screen that are
// asked for, in one pass however many cover the same rows.
func (s *Screen) markPlaced(want func(*Placement) bool) {
	from := make([]int, s.rows+1) // how many more cover this row than the one above
	mark := func(p *Placement) {
		if p.alt != s.modes.AltScreen || !want(p) {
			return
		}
		top := p.line - s.hist.total
		y0, y1 := max(top, 0), min(top+int64(p.Rows), int64(s.rows))
		if y0 < y1 {
			from[y0]++
			from[y1]--
		}
	}
	for _, p := range s.gfx.placements {
		mark(p)
	}
	for _, p := range s.gfx.relative {
		if p.shown {
			mark(p)
		}
	}
	n := 0
	for y := range s.rows {
		if n += from[y]; n > 0 {
			s.dirty[y] = true
		}
	}
}

// size is how many bytes img's pixels take, all its frames counted.
func (img *Image) size() int {
	a := img.animation
	if a == nil {
		return len(img.Pix.Pix)
	}
	n := 0
	for _, f := range a.frames {
		n += len(f.pix.Pix)
	}
	return n
}

// deleteFrames drops every frame but the first (d=f).
func (s *Screen) deleteFrames(img *Image) {
	a := img.animation
	if a == nil {
		return
	}
	all := img.size()
	img.animation = nil
	img.Pix = a.frames[0].pix
	gone := all - img.size()
	s.gfx.bytes -= gone
	s.gfx.dropped += int64(gone)
	s.frameChanged(img)
}

// Animate shows the frames that are due by now. It reports when the next
// one is due for an animation that is visible (the zero time if none is),
// and whether any frame changed. Visible is what the screen shows when it
// is not scrolled back, also through Unicode placeholders.
func (s *Screen) Animate(now time.Time) (next time.Time, changed bool) {
	seen := map[*Image]bool{} // the value says whether it changed
	visit := func(img *Image, onScreen bool) {
		a := img.animation
		if a == nil || !onScreen || a.state == animStopped || len(a.frames) < 2 {
			return
		}
		if _, ok := seen[img]; ok {
			return
		}
		if a.due.IsZero() {
			a.due = now.Add(a.gapOf(a.cur))
		}
		stepped := false
		// Less than once round: a front end that looks at it less often
		// than that takes would find it at the same frame every time.
		for steps := max(a.shown()-1, 1); !now.Before(a.due) && steps > 0; steps-- {
			if !a.step() {
				break
			}
			stepped = true
			a.due = a.due.Add(a.gapOf(a.cur))
		}
		if a.due.Before(now) {
			a.due = now.Add(a.gapOf(a.cur)) // far behind (hidden a while): don't race
		}
		seen[img] = stepped
		if stepped {
			img.Pix = a.frames[a.cur].pix
			changed = true
		}
		if a.state != animStopped && (next.IsZero() || a.due.Before(next)) {
			next = a.due
		}
	}
	s.settleRelative()
	for _, list := range [][]*Placement{s.gfx.placements, s.gfx.relative} {
		for _, p := range list {
			row := int(p.line - s.hist.total)
			visit(p.Image, p.alt == s.modes.AltScreen && p.hasPlace() && row+p.Rows > 0 && row < s.rows)
		}
	}
	if slices.ContainsFunc(s.gfx.virtual, func(p *Placement) bool { return p.Image.Animated() }) {
		for _, line := range s.buf.lines {
			for _, v := range s.Placeholders(line) {
				visit(v.P.Image, true)
			}
		}
	}
	if changed {
		s.markPlaced(func(p *Placement) bool { return seen[p.Image] })
	}
	return next, changed
}

// shown is how many frames are not skipped.
func (a *animation) shown() (n int) {
	for i := range a.frames {
		if a.frames[i].gap >= 0 {
			n++
		}
	}
	return n
}

// step moves to the next frame that isn't skipped. It reports false when
// the animation stays where it is: loading and at the last frame, or out
// of loops.
func (a *animation) step() bool {
	for range len(a.frames) {
		i := a.cur + 1
		if i == len(a.frames) {
			if a.state == animLoading {
				return false
			}
			if a.loops > 0 {
				a.loops--
				if a.loops == 0 {
					a.state = animStopped
					return false
				}
			}
			i = 0
		}
		a.cur = i
		if a.frames[i].gap >= 0 {
			return true
		}
	}
	return false
}

// premultiply turns an RGBA colour (0xRRGGBBAA) into a premultiplied one.
func premultiply(v uint32) color.RGBA {
	r, g, b, al := v>>24, v>>16&0xff, v>>8&0xff, v&0xff
	return color.RGBA{uint8(r * al / 255), uint8(g * al / 255), uint8(b * al / 255), uint8(al)}
}
