package paint

import (
	"errors"
	"image"
	"math"

	"git.radon.win/radon/radgo/internal/yuv"
	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// Canvas is a gfx.Canvas whose pixels are in a texture. They stay there
// from frame to frame, so a frame need draw only what changed. Drawing
// goes between Begin and End, and does nothing after an error, which Begin
// or End returns. The texture then has the pixels of the last frame, or
// some of this one: the next frame should draw all of it.
type Canvas struct {
	// Opaque says that what the canvas is shown on can't be seen through,
	// such as a window without a translucent background, and that it is
	// painted all over with opaque colours. LCD text is then drawn in
	// colour everywhere, and else only on solid opaque colours.
	Opaque bool

	p     *Painter
	base  target
	saved bool // base.filled after the last frame that was sent off
	size  image.Point
	f     *device.Frame // nil outside of frames
	pass  *device.Pass  // the open one, or nil
	err   error
	st    state
	stack []state

	layers []layer

	opaque opaqueArea // of the canvas, unless it is Opaque

	light *Light // of a wide canvas, or nil
	film  bool   // this frame has drawn HDR video on the canvas itself

	backdrop       device.Texture // see SaveBackdrop
	backdropUsed   bool           // by this frame
	backdropOpaque opaqueArea

	cut       []cutPart      // see Cut
	kept      device.Texture // their pixels
	cutOpaque opaqueArea

	tables   map[uint64]uint32      // where the frame has gradients' tables
	uploaded map[*picture]bool      // again, see Painter.picture
	lights   map[*yuv.Tables]uint32 // where the frame has the tables of a video
	films    map[*film]bool         // the same, see Painter.film
	lent     []*video.Frame         // whose own memory the frame draws with
	filmed   []*film                // added by this frame
	added    []maskKey              // to the atlas, by this frame
	pictured []pictureKey           // added by this frame
	plates   []*plate               // drawn on by this frame
	ran      []*made                // by this frame
	draws    int                    // in the device's frame
	holds    *picture               // that is being drawn: see sendOff
	solid    bool                   // the last draw has only solid colours, source-over

	// For use again.
	ras          gfx.Rasterizer
	shape, inner shape
	rest         shape
	build        builder
	mean         gfx.Mask // an LCD mask that is drawn in grey, or partly so
	mixed        []uint8  // its coverages in the second case
	path         gfx.Path
	words        []uint32
}

var _ gfx.Canvas = (*Canvas)(nil)

// state is what Save keeps.
type state struct {
	xf      gfx.Affine
	clip    image.Rectangle
	path    *clip // clip path inside clip, or nil
	fade    uint8 // 255 minus the opacity
	mode    gfx.BlendMode
	aliased bool
}

// target is a texture to draw on.
type target struct {
	texture device.Texture  // a layer has none until something is drawn
	box     image.Rectangle // device pixels; the first is the texture's
	filled  bool            // it holds something, so it isn't to be cleared
	drawn   image.Rectangle // around what has been drawn on it
}

type layer struct {
	target
	fade  uint8
	mode  gfx.BlendMode
	path  *clip           // what it is put on the canvas through
	out   image.Rectangle // the part that is put there
	steps []gfx.FilterStep
	grown int // how far this filter layer and those around it reach on a Surface
	depth int // of the stack after its Save
}

// NewCanvas returns a canvas of w x h transparent pixels.
func (p *Painter) NewCanvas(w, h int) (*Canvas, error) {
	c := &Canvas{p: p, tables: map[uint64]uint32{}, uploaded: map[*picture]bool{}, films: map[*film]bool{}, lights: map[*yuv.Tables]uint32{}}
	if err := c.Resize(w, h); err != nil {
		return nil, err
	}
	return c, nil
}

// Resize gives the canvas another size and clears it.
func (c *Canvas) Resize(w, h int) error {
	if c.f != nil {
		return errors.New("gpu: a canvas can't change its size while it is drawn on")
	}
	if old := c.base.texture; old == nil || old.Format() != c.Format() || w > old.Size().X || h > old.Size().Y || area(old) > 2*max(w*h, 1<<18) {
		// While a window's edge is dragged each frame has another size, and
		// new textures take their time: one that grows gets some room.
		tw, th := w, h
		if old != nil {
			most := c.p.dev.Info().MaxTexture
			tw, th = max(w, min(w+w/8, most)), max(h, min(h+h/8, most))
		}
		c.p.mu.Lock()
		t, err := c.p.newTexture(c.Format(), tw, th, true)
		c.p.mu.Unlock()
		if err != nil {
			return err
		}
		c.Close()
		c.base.texture = t
	} else if c.size != image.Pt(w, h) {
		c.backdropUsed = false
		c.dropBackdrop()
	}
	c.size = image.Pt(w, h)
	c.base.box = image.Rect(0, 0, w, h)
	c.base.filled, c.saved = false, false
	c.opaque.reset()
	c.resetState()
	return nil
}

// Close frees the canvas's textures.
func (c *Canvas) Close() {
	c.backdropUsed = false
	c.dropBackdrop()
	if c.kept != nil {
		c.kept.Free()
		c.kept = nil
	}
	if c.base.texture != nil {
		c.base.texture.Free()
		c.base.texture = nil
	}
}

// Texture returns the texture with the pixels. It can be larger than the
// canvas.
func (c *Canvas) Texture() device.Texture { return c.base.texture }

// Begin starts a frame. The canvas keeps its pixels; the state is reset.
func (c *Canvas) Begin() error {
	if c.f != nil {
		return errors.New("gpu: the last frame wasn't ended")
	}
	c.f, c.err = c.p.dev.NewFrame()
	if c.err != nil {
		c.f = nil
		return c.err
	}
	c.p.begin(c)
	c.forget()
	c.resetState()
	c.film = false
	return nil
}

// End sends the frame off. finish, if not nil, can add to it.
func (c *Canvas) End(finish func(f *device.Frame)) (device.Ticket, error) {
	if c.f == nil {
		return nil, errors.New("gpu: no frame was begun")
	}
	c.resetState()
	c.pass = nil
	if c.err == nil && !c.base.filled {
		c.open(&c.base)
		c.pass = nil
	}
	var t device.Ticket
	if c.err != nil {
		if c.f != nil {
			c.p.dev.Drop(c.f)
		}
	} else {
		if finish != nil {
			finish(c.f)
		}
		c.uncut()
		t, c.err = c.p.dev.Submit(c.f)
	}
	c.f, c.cut = nil, c.cut[:0]
	c.settle()
	c.dropBackdrop()
	c.p.lend(c, t, c.err)
	c.p.watch(c, t)
	c.p.end(c, c.err == nil)
	return t, c.err
}

// settle notes whether what was drawn is on its way.
func (c *Canvas) settle() {
	if c.err == nil {
		c.saved = c.base.filled
	} else {
		c.base.filled = c.saved
		c.opaque.reset()
	}
}

// forget drops what belongs to one device.Frame.
func (c *Canvas) forget() {
	c.pass, c.draws = nil, 0
	clear(c.tables)
	clear(c.uploaded)
	clear(c.films)
	clear(c.lights)
}

// flush sends off what is drawn so far and goes on in a new frame.
func (c *Canvas) flush() {
	if c.err != nil {
		return
	}
	t, err := c.p.dev.Submit(c.f)
	c.p.lend(c, t, err)
	c.p.watch(c, t)
	c.p.flushed(c, err == nil)
	c.forget()
	var f *device.Frame
	if err == nil {
		f, err = c.p.dev.NewFrame()
	}
	c.fail(err)
	c.settle()
	if c.f = f; f == nil {
		c.f = &device.Frame{} // End only looks at the error
	}
}

// sendOff is for when the card has no memory for a texture that the frame
// needs: it sends off what is drawn so far, so that what that used can go.
// It reports whether to try again. Nothing that is in the frame only for
// what comes next, such as a paint, is of use after that. A texture of the
// painter's that is drawn later on must be found after it, or be in holds.
func (c *Canvas) sendOff() bool {
	if c.err != nil || c.p.dev.Err() != nil {
		return false
	}
	c.flush()
	return c.err == nil
}

// borrow is Painter.borrow for a texture that the frame needs.
func (c *Canvas) borrow(w, h int) (device.Texture, error) {
	return c.borrowAs(device.BGRA8, w, h)
}

// borrowAs is borrow for a texture of a format, such as one for a copy from
// another.
func (c *Canvas) borrowAs(f device.Format, w, h int) (device.Texture, error) {
	t, err := c.p.borrow(c, f, w, h)
	if err != nil && c.sendOff() {
		t, err = c.p.borrow(c, f, w, h)
	}
	return t, err
}

func (c *Canvas) fail(err error) {
	if c.err == nil {
		c.err = err
	}
}

// ready reports whether something can be drawn. A frame that has grown
// large is sent off before more is added to it.
func (c *Canvas) ready() bool {
	if c.f == nil {
		return false // before or after a frame, as on a closed window's framebuffer
	}
	// The software driver maps memory for every draw, and a process has no
	// more than some 65,000 mappings.
	const most, mostDraws = 32 << 20, 16000
	if c.f.Paints.Len() > most || c.f.Instances.Len() > most || c.f.Texels.Len() > 4*most || c.draws > mostDraws {
		c.flush()
	}
	return c.err == nil
}

func (c *Canvas) resetState() {
	for i := range c.layers {
		c.release(&c.layers[i].target)
	}
	clear(c.layers)
	c.layers = c.layers[:0]
	clear(c.stack)
	c.stack = c.stack[:0]
	c.st = state{xf: gfx.Identity, clip: c.base.box}
}

func (c *Canvas) release(t *target) {
	if t.texture != nil {
		c.p.giveBack(c, t.texture)
		t.texture = nil
	}
}

// target returns what is drawn on: the innermost layer or the canvas.
func (c *Canvas) target() *target {
	if n := len(c.layers); n > 0 {
		return &c.layers[n-1].target
	}
	return &c.base
}

// Size implements gfx.Canvas, as do the methods below.
func (c *Canvas) Size() (w, h int) { return c.size.X, c.size.Y }

func (c *Canvas) Save() { c.stack = append(c.stack, c.st) }

func (c *Canvas) Restore() {
	n := len(c.stack)
	if n == 0 {
		return
	}
	if k := len(c.layers); k > 0 && c.layers[k-1].depth == n {
		l := c.layers[k-1]
		c.layers[k-1] = layer{}
		c.layers = c.layers[:k-1]
		c.putLayer(&l)
		c.release(&l.target)
	}
	c.st = c.stack[n-1]
	c.stack[n-1] = state{}
	c.stack = c.stack[:n-1]
}

func (c *Canvas) SaveLayer(alpha float64, mode gfx.BlendMode) {
	c.SaveFilterLayer(alpha, mode, nil)
}

func (c *Canvas) SaveFilterLayer(alpha float64, mode gfx.BlendMode, f gfx.Filter) {
	c.Save()
	if mode > gfx.Luminosity {
		mode = gfx.SrcOver
	}
	l := layer{fade: fade(alpha), mode: mode, path: c.st.path, out: c.st.clip, depth: len(c.stack)}
	l.box = l.out
	c.st.path, c.st.fade, c.st.mode = nil, 0, gfx.SrcOver
	if n := len(c.layers); n > 0 {
		l.grown = c.layers[n-1].grown
	}
	if steps, reach := f.Steps(); len(steps) > 0 && !l.box.Empty() {
		l.steps = steps
		l.grown += reach
		// Content as far out as the steps read can show in the clip,
		// but no farther outside of the canvas than a Surface goes, which
		// has a cap. On a canvas as large as textures can be, there isn't
		// room for all of it, and content farther out is then missing.
		l.box = cut(l.out.Inset(-farthest(steps)).Intersect(c.base.box.Inset(-l.grown)), l.out, c.p.dev.Info().MaxTexture)
		c.st.clip = l.box
	}
	c.layers = append(c.layers, l)
}

// putLayer draws a finished layer on what is below it.
func (c *Canvas) putLayer(l *layer) {
	if l.out.Empty() || c.f == nil || !c.ready() {
		return
	}
	if len(l.steps) > 0 && !unbounded(l.mode) {
		// Filters cost by the pixel, so run them only where they can make
		// something of what was drawn.
		if r, ok := reached(l.steps, l.drawn); ok {
			if l.out = l.out.Intersect(r); l.out.Empty() {
				return
			}
		}
	}
	if !l.filled && len(l.steps) == 0 && !unbounded(l.mode) {
		return // it is transparent
	}
	c.open(&l.target)
	if c.err != nil {
		return
	}
	if len(l.steps) > 0 {
		c.filterLayer(l)
	}
	c.composite(&l.target, l.out, l.fade, l.mode, l.path)
}

func fade(alpha float64) uint8 {
	if !(alpha >= 0) {
		alpha = 0
	}
	return 255 - uint8(math.Round(min(alpha, 1)*255))
}

func (c *Canvas) SetAlpha(a float64) { c.st.fade = fade(a) }

func (c *Canvas) SetBlendMode(m gfx.BlendMode) {
	if m > gfx.Luminosity {
		m = gfx.SrcOver
	}
	c.st.mode = m
}

// SetAntialias turns the smoothing of edges on or off, as for a Surface.
func (c *Canvas) SetAntialias(on bool) { c.st.aliased = !on }

func (c *Canvas) Transform() gfx.Affine     { return c.st.xf }
func (c *Canvas) SetTransform(m gfx.Affine) { c.st.xf = m }
func (c *Canvas) Concat(m gfx.Affine)       { c.st.xf = m.Then(c.st.xf) }
func (c *Canvas) Translate(x, y float64)    { c.Concat(gfx.Translate(x, y)) }
func (c *Canvas) Scale(sx, sy float64)      { c.Concat(gfx.Scale(sx, sy)) }
func (c *Canvas) Rotate(rad float64)        { c.Concat(gfx.Rotate(rad)) }

// Clip returns the bounds of the clip in device pixels, as for a Surface.
// Widgets that draw many cells leave out those outside of it.
func (c *Canvas) Clip() image.Rectangle { return c.st.clip }

func (c *Canvas) ResetClip() { c.st.clip, c.st.path = c.target().box, nil }

func (c *Canvas) ClipRect(r gfx.Rect) {
	m := c.st.xf
	a, b := m.Apply(gfx.Pt(r.X, r.Y)), m.Apply(gfx.Pt(r.X+r.W, r.Y+r.H))
	d, e := m.Apply(gfx.Pt(r.X+r.W, r.Y)), m.Apply(gfx.Pt(r.X, r.Y+r.H))
	c.st.clip = c.st.clip.Intersect(image.Rect(
		whole(math.Min(math.Min(a.X, d.X), math.Min(e.X, b.X))), whole(math.Min(math.Min(a.Y, d.Y), math.Min(e.Y, b.Y))),
		whole(math.Max(math.Max(a.X, d.X), math.Max(e.X, b.X))), whole(math.Max(math.Max(a.Y, d.Y), math.Max(e.Y, b.Y)))))
}

// whole rounds v, and keeps it to where sums can't overflow.
func whole(v float64) int {
	const most = 1 << 30
	switch {
	case math.IsNaN(v):
		return 0
	case v > most:
		return most
	case v < -most:
		return -most
	}
	return int(math.Round(v))
}

func (c *Canvas) ClipPath(p *gfx.Path) {
	s := &c.shape
	s.reset()
	c.ras.Runs(p, c.st.xf, gfx.DefaultTolerance, c.base.box, c.st.clip, s.add)
	if c.st.path != nil {
		c.inner.cut(s, c.st.path)
		s = &c.inner
	}
	c.st.clip, c.st.path = s.box, nil
	if len(s.runs) > 0 {
		c.st.path = newClip(s)
	}
}

func (c *Canvas) Clear(col gfx.Color) {
	if !c.ready() || c.st.clip.Empty() {
		return
	}
	t, word := c.target(), premultiplied(col)
	s := &c.shape
	s.setRect(c.st.clip)
	if c.st.path == nil {
		if s.box == t.box {
			c.clear(t, word)
			return
		}
		c.draw(t, s, brush{word: word}, device.Paint, device.Replace)
		return
	}
	// What was there and the colour, each times its part of the pixel and
	// rounded, are added up.
	c.inner.cut(s, c.st.path)
	c.draw(t, &c.inner, brush{word: 0xff000000}, device.Paint, device.Blend{Src: device.Zero, Dst: device.OneMinusSrcAlpha})
	c.draw(t, &c.inner, brush{word: word}, device.Paint, device.Blend{Src: device.One, Dst: device.One})
}

func (c *Canvas) FillRect(r gfx.Rect, paint gfx.Paint) {
	if r.Empty() || !c.ready() {
		return
	}
	c.path.Reset()
	p := c.path.Rect(r)
	if box, ok := pixels(r, c.st.xf); ok {
		box = box.Intersect(c.st.clip)
		if _, ok := paint.(gfx.Color); !ok {
			box = box.Intersect(c.base.box) // as for a path
		} else if box.Empty() {
			return // also in modes that clear, as on a Surface
		}
		c.shape.setRect(box)
		c.fill(&c.shape, paint)
		return
	}
	c.Fill(p, paint)
}

// pixels returns the device pixels of r if it covers whole ones.
func pixels(r gfx.Rect, m gfx.Affine) (image.Rectangle, bool) {
	if m.B != 0 || m.C != 0 || !(m.A > 0 && m.D > 0) {
		return image.Rectangle{}, false
	}
	a, b := m.Apply(gfx.Pt(r.X, r.Y)), m.Apply(r.Max())
	for _, v := range [4]float64{a.X, a.Y, b.X, b.Y} {
		if v != math.Trunc(v) {
			return image.Rectangle{}, false
		}
	}
	return image.Rect(whole(a.X), whole(a.Y), whole(b.X), whole(b.Y)), true
}

func (c *Canvas) Fill(p *gfx.Path, paint gfx.Paint) {
	if p == nil || p.Empty() || !c.ready() {
		return
	}
	c.shape.reset()
	if c.ras.Runs(p, c.st.xf, gfx.DefaultTolerance, c.base.box, c.st.clip, c.adder()) {
		c.fill(&c.shape, paint)
	}
}

func (c *Canvas) Stroke(p *gfx.Path, st gfx.StrokeStyle, paint gfx.Paint) {
	if p == nil || p.Empty() || paint == nil || !c.ready() {
		return
	}
	c.shape.reset()
	if c.ras.StrokeRuns(p, st, c.st.xf, gfx.DefaultTolerance, c.base.box, c.st.clip, c.adder()) {
		c.fill(&c.shape, paint)
	}
}

// adder returns what adds runs to c.shape.
func (c *Canvas) adder() func(y, x0, x1 int, cov []uint8) {
	if !c.st.aliased {
		return c.shape.add
	}
	return func(y, x0, x1 int, cov []uint8) {
		if cov == nil {
			c.shape.add(y, x0, x1, nil)
			return
		}
		for i := 0; i < len(cov); i++ {
			j := i
			for j < len(cov) && cov[j] >= 128 {
				j++
			}
			if j > i {
				c.shape.add(y, x0+i, x0+j, nil)
				i = j
			}
		}
	}
}

func (c *Canvas) DrawImage(src *gfx.Surface, dst gfx.Rect) {
	if src == nil || src.W == 0 || src.H == 0 || dst.Empty() || !c.ready() {
		return
	}
	c.drawPicture(image.Pt(src.W, src.H), dst, func(m gfx.Affine, t *target, box image.Rectangle) (brush, bool) {
		if b, ok := c.imageBrush(src, m, clampEdges, t, box); ok {
			return b, true
		}
		// The edges of the box have their coverage twice then, which
		// nobody sees at such scales.
		return c.byCPU(t, box, func(s *gfx.Surface, at image.Point) {
			s.SetTransform(c.st.xf.Then(gfx.Translate(-float64(at.X), -float64(at.Y))))
			s.DrawImage(src, dst)
		})
	})
}

// drawPicture draws a picture of the size into dst. The brush gets the
// transform from device to its pixels.
func (c *Canvas) drawPicture(size image.Point, dst gfx.Rect, brushOf func(m gfx.Affine, t *target, box image.Rectangle) (brush, bool)) {
	inv, ok := c.st.xf.Invert()
	if !ok || !c.imageShape(dst, size) {
		return
	}
	m := inv.Then(gfx.Translate(-dst.X, -dst.Y)).Then(gfx.Scale(float64(size.X)/dst.W, float64(size.Y)/dst.H))
	c.compose(&c.shape, func(t *target, box image.Rectangle) (brush, bool) { return brushOf(m, t, box) })
}

// imageShape sets c.shape to what a picture of the size that is drawn into dst
// covers. It reports false if that is nothing.
func (c *Canvas) imageShape(dst gfx.Rect, size image.Point) bool {
	if box, ok := pixels(dst, c.st.xf); ok {
		copied := box.Size() == size && c.st.path == nil && c.st.fade == 0 && c.st.mode == gfx.SrcOver
		if box = box.Intersect(c.st.clip); !copied {
			// A Surface cuts only shapes, not copies, to its size. It can
			// be seen in layers with a blur, which are larger.
			box = box.Intersect(c.base.box)
		}
		c.shape.setRect(box)
		return true
	}
	c.path.Reset()
	c.shape.reset()
	return c.ras.Runs(c.path.Rect(dst), c.st.xf, gfx.DefaultTolerance, c.base.box, c.st.clip, c.adder())
}

func (c *Canvas) DrawMask(m *gfx.Mask, x, y int, paint gfx.Paint) {
	if m == nil || m.W <= 0 || m.H <= 0 || !c.ready() {
		return
	}
	c.shape.reset()
	// In 64 bits, as x+m.X can overflow an int on 32-bit systems.
	const most = 1 << 30
	x0, y0 := int64(x)+int64(m.X), int64(y)+int64(m.Y)
	x1, y1 := min(x0+int64(m.W), most), min(y0+int64(m.H), most)
	if x0 >= -most && y0 >= -most && x0 < x1 && y0 < y1 {
		o := image.Rect(int(x0), int(y0), int(x1), int(y1))
		if b := o.Intersect(c.st.clip); !b.Empty() {
			if col, ok := paint.(gfx.Color); ok && m.LCD {
				all, some := c.colourText(b)
				if all {
					c.drawLCD(m, o.Min, b, col, false)
					return
				}
				if some {
					c.drawLCD(c.greyOutside(m, o.Min, b), b.Min, b, col, true)
					return
				}
			}
			s, from := &c.shape, b.Min.Sub(o.Min)
			if m.LCD {
				// The mean of the three coverages, as a Surface takes it
				// where it can't have colour. The atlas needs all of it.
				r := image.Rect(0, 0, m.W, m.H)
				if m.W > maxMask || m.H > maxMask {
					r, from = b.Sub(o.Min), image.Point{}
				}
				s.cov = grey(s.cov, m, r)
				c.mean = gfx.Mask{Pix: s.cov, Stride: r.Dx(), W: r.Dx(), H: r.Dy()}
				m = &c.mean
			}
			s.form, s.box, s.stride = tableForm, b, m.Stride
			s.pix = m.Pix[from.Y*m.Stride+from.X:]
			if c.st.path == nil {
				s.mask, s.from = m, from
			}
		}
	}
	c.fill(&c.shape, paint)
	c.shape.pix, c.shape.mask = nil, nil // they are the caller's
}

// grey returns the part r of an LCD mask as an ordinary one, in dst if it
// is large enough.
func grey(dst []uint8, m *gfx.Mask, r image.Rectangle) []uint8 {
	dst = dst[:0]
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := m.Pix[y*m.Stride+3*r.Min.X:][:3*r.Dx()]
		for ; len(row) > 0; row = row[3:] {
			dst = append(dst, uint8((uint(row[0])+uint(row[1])+uint(row[2])+1)/3))
		}
	}
	return dst
}

// fill paints s in the current mode.
func (c *Canvas) fill(s *shape, paint gfx.Paint) {
	c.compose(s, func(t *target, box image.Rectangle) (brush, bool) { return c.brushFor(paint, t, box) })
}

// compose draws s, which lies in the clip rectangle, in the current mode
// through the clip path. brush is called at most once.
func (c *Canvas) compose(s *shape, brush func(t *target, box image.Rectangle) (brush, bool)) {
	mode, path := c.st.mode, c.st.path
	flags := uint32(c.st.fade) << 8
	blend, blended := device.Over, mode == gfx.SrcOver
	if !blended && path == nil && !unbounded(mode) {
		blend, blended = c.blends(mode)
		flags |= device.Layered
	}
	if blended {
		if path != nil {
			c.inner.cut(s, path)
			s = &c.inner
		}
		if s.box.Empty() {
			return
		}
		t := c.target()
		// Its texture comes first: making it can send off the frame, and
		// with it what the brush has put there.
		c.alloc(t)
		b, ok := brush(t, s.box)
		if !ok || c.err != nil {
			return
		}
		b.flags |= flags
		c.draw(t, s, b, b.shader, blend)
		c.done(b)
		return
	}
	// The shape goes on a layer of its own first.
	box := s.box
	if unbounded(mode) {
		box = c.st.clip
	}
	if box.Empty() {
		return
	}
	l := target{box: box}
	defer c.release(&l)
	if !s.box.Empty() {
		c.alloc(&l) // first, as above
		if b, ok := brush(&l, s.box); ok && c.err == nil {
			c.draw(&l, s, b, b.shader, device.Over)
			c.done(b)
		}
	}
	if !l.filled && !unbounded(mode) {
		return
	}
	c.open(&l)
	c.composite(&l, box, c.st.fade, mode, path)
}

func (c *Canvas) done(b brush) {
	if b.spare != nil {
		c.p.giveBack(c, b.spare)
	}
}

// unbounded modes clear what the shape doesn't touch, so the whole clip
// takes part.
func unbounded(m gfx.BlendMode) bool {
	switch m {
	case gfx.Src, gfx.SrcIn, gfx.SrcOut, gfx.DstIn, gfx.DstAtop:
		return true
	}
	return false
}

// blends returns how the card blends in mode m, if it can.
func blends(m gfx.BlendMode) (device.Blend, bool) {
	const none, src, dst = device.Zero, device.SrcAlpha, device.DstAlpha
	const one, noSrc, noDst = device.One, device.OneMinusSrcAlpha, device.OneMinusDstAlpha
	switch m {
	case gfx.SrcOver:
		return device.Over, true
	case gfx.Src:
		return device.Replace, true
	case gfx.SrcIn:
		return device.Blend{Src: dst, Dst: none}, true
	case gfx.SrcOut:
		return device.Blend{Src: noDst, Dst: none}, true
	case gfx.SrcAtop:
		return device.Blend{Src: dst, Dst: noSrc}, true
	case gfx.DstOver:
		return device.Blend{Src: noDst, Dst: one}, true
	case gfx.DstIn:
		return device.Blend{Src: none, Dst: src}, true
	case gfx.DstOut:
		return device.Blend{Src: none, Dst: noSrc}, true
	case gfx.DstAtop:
		return device.Blend{Src: noDst, Dst: src}, true
	case gfx.Xor:
		return device.Blend{Src: noDst, Dst: noSrc}, true
	case gfx.Plus:
		return device.Blend{Src: one, Dst: one}, true
	}
	return device.Blend{}, false
}

// blends is the function blends for the current target. Numbers on a wide
// canvas don't end at 1, so that a sum there would be brighter than white.
func (c *Canvas) blends(m gfx.BlendMode) (device.Blend, bool) {
	if m == gfx.Plus && c.light != nil && len(c.layers) == 0 {
		return device.Blend{}, false
	}
	return blends(m)
}

// composite puts box, a part of l, on the current target through path.
func (c *Canvas) composite(l *target, box image.Rectangle, fade uint8, mode gfx.BlendMode, path *clip) {
	t, s := c.target(), &c.rest
	s.setRect(box)
	if path != nil {
		c.inner.cut(s, path)
		s = &c.inner
	}
	if s.box.Empty() || c.err != nil {
		return
	}
	b := brush{flags: device.Blit | uint32(fade)<<8, image: l.texture, at: t.box.Min.Sub(l.box.Min)}
	if mode == gfx.SrcOver {
		c.draw(t, s, b, device.Paint, device.Over)
		return
	}
	if blend, ok := c.blends(mode); ok && path == nil {
		b.flags |= device.Layered
		c.draw(t, s, b, device.Paint, blend)
		return
	}
	c.open(t) // so that there is something to copy
	below, err := c.borrowAs(t.texture.Format(), box.Dx(), box.Dy())
	if err != nil {
		c.fail(err)
		return
	}
	defer c.p.giveBack(c, below)
	c.pass = nil
	from := box.Sub(t.box.Min)
	c.f.Copy(below, image.Point{}, t.texture, from)
	b.flags |= uint32(mode) << 16
	b.below, b.belowAt = below, image.Point{}.Sub(from.Min)
	c.draw(t, s, b, device.Composite, device.Replace)
}

// alloc gets a texture for a layer that has none.
func (c *Canvas) alloc(t *target) {
	if t.texture != nil || c.err != nil {
		return
	}
	x, err := c.borrow(t.box.Dx(), t.box.Dy())
	if err != nil {
		c.fail(err)
		return
	}
	t.texture = x
}

// open makes sure that a pass on t is open.
func (c *Canvas) open(t *target) {
	if c.alloc(t); c.err != nil || c.pass != nil && c.pass.Target == t.texture {
		return
	}
	load := device.Keep
	if !t.filled {
		load = device.Clear
	}
	c.pass = c.f.Pass(t.texture, load, [4]float32{})
	t.filled = true
}

// clear fills all of t with a premultiplied colour.
func (c *Canvas) clear(t *target, col uint32) {
	if c.open(t); c.err != nil {
		return
	}
	if t.drawn = t.box; col == 0 {
		t.drawn = image.Rectangle{}
	}
	if t == &c.base {
		c.opaque.reset()
		if col>>24 == 255 && !c.Opaque {
			c.opaque.add(t.box, c.size)
		}
	}
	clear(c.pass.Draws)
	c.pass.Draws = c.pass.Draws[:0]
	c.pass.Load = device.Clear
	for i, shift := range [4]int{16, 8, 0, 24} {
		c.pass.Color[i] = float32(col>>shift&255) / 255
	}
}
