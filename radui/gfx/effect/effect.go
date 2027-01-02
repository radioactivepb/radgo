package effect

import (
	"fmt"
	"image"
	"math"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/shade"
)

// Layer is one picture of an [Effect], and the program that draws it.
type Layer struct {
	// Name is what the programs of all layers call this one's picture: they
	// read it with texture(name, place). It can be empty if none does.
	Name string
	// Source is the program, in the language that the package
	// documentation describes.
	Source string
	// Float keeps numbers below 0 and above 1, and fine steps. A layer that
	// slowly fades its own last picture needs it: with 8 bits the last
	// steps round to nothing, and a grey haze stays.
	Float bool
	// Repeat has the picture go on from the other side beyond its edges.
	// Otherwise the pixels at the edge go on.
	Repeat bool
	// Scale is the size of the layer as a part of the effect's, from 1/16 to
	// 1. Zero means 1. A soft or blurred layer looks the same at 0.5 and
	// costs a quarter.
	Scale float64
	// Size is a fixed size in pixels, instead of Scale. The last layer can't
	// have one.
	Size image.Point
}

// Error is a mistake in the program of a [Layer].
type Error struct {
	Layer     string // its name, or its number from 1 on
	Line, Col int    // from 1 on
	Msg       string
}

func (e *Error) Error() string {
	return fmt.Sprintf("effect: %s:%d:%d: %s", e.Layer, e.Line, e.Col, e.Msg)
}

// The most that a picture, or a row of data, can have on a side.
const maxSide = 8192

// Effect is a picture that programs draw anew for each frame. It belongs to one
// goroutine, and to one window, since it keeps its last pictures.
type Effect struct {
	layers   []*layer
	uniforms map[string]shade.Uniform
	set      shade.Set
	images   map[string]*picture // set by the app, without the layers
	repeat   map[string]bool

	time    float64       // of the frame to draw, in seconds
	delta   time.Duration // since the last one drawn
	frame   int           // how many have been drawn
	due     bool          // a frame is to be drawn
	mouse   [2]float64    // parts of the size, from the top left corner
	press   [2]float64    // where the button went down
	down    bool
	clicked bool // it went down since the last frame
	touched bool // it has ever been down
	pace    pace
	cost    cost      // of the processor
	again   time.Time // not before this does the processor try another frame

	patience time.Duration // see there; 0 at first
	shown    *gfx.Surface  // the last layer's picture
	changes  int           // of the images, counted
	card     *card         // nil on a canvas without one
}

// picture is one that the app has set.
type picture struct {
	shade.Texture
	change int // the number of the change that set its pixels
}

type layer struct {
	Layer
	program *shade.Program
	reads   []string // the textures of its program
	past    bool     // a program reads its picture before it is drawn
	code    *shade.Code
	workers []*shade.Worker
	last    *shade.Texture // its picture
	spare   *shade.Texture // to draw the next one on
}

// New reads the programs of the layers. They are drawn in their order, and the
// last one is what the effect shows. A mistake in a program is an [*Error].
func New(layers ...Layer) (*Effect, error) {
	if len(layers) == 0 {
		return nil, fmt.Errorf("effect: there are no layers")
	}
	e := &Effect{uniforms: map[string]shade.Uniform{}, images: map[string]*picture{}, repeat: map[string]bool{}}
	e.set.Values = map[string][]uint32{}
	e.set.Textures = map[string]*shade.Texture{}
	var names []string
	for i, l := range layers {
		if l.Name != "" {
			if !shade.ValidName(l.Name) {
				return nil, fmt.Errorf("effect: %q can't be the name of a layer", l.Name)
			}
			for _, n := range names {
				if n == l.Name {
					return nil, fmt.Errorf("effect: two layers have the name %s", n)
				}
			}
			names = append(names, l.Name)
		}
		if l.Scale == 0 {
			l.Scale = 1
		}
		if !(l.Scale >= 1.0/16 && l.Scale <= 1) {
			return nil, fmt.Errorf("effect: the scale of a layer is %v, and has to be from 1/16 to 1", l.Scale)
		}
		if s := l.Size; s != (image.Point{}) {
			if s.X <= 0 || s.Y <= 0 || s.X > maxSide || s.Y > maxSide {
				return nil, fmt.Errorf("effect: a layer can't have the size %v", s)
			}
			if i == len(layers)-1 {
				return nil, fmt.Errorf("effect: the last layer can't have a fixed size")
			}
		}
		e.layers = append(e.layers, &layer{Layer: l})
	}
	for i, l := range e.layers {
		p, err := shade.Compile(l.Source, names...)
		if err == nil {
			l.program, l.reads = p, p.Samplers()
			l.code, err = p.CPU()
		}
		if m, ok := err.(*shade.Error); ok {
			name := l.Name
			if name == "" {
				name = fmt.Sprint("layer ", i+1)
			}
			return nil, &Error{name, m.Line, m.Col, m.Msg}
		}
		if err != nil {
			return nil, err
		}
		for _, u := range p.Uniforms() {
			if o, ok := e.uniforms[u.Name]; ok && o != u {
				return nil, fmt.Errorf("effect: %s is a %s in one layer and a %s in another", u.Name, o.Type, u.Type)
			}
			e.uniforms[u.Name] = u
		}
	}
	for i, l := range e.layers {
		l.past = slices.ContainsFunc(e.layers[:i+1], func(o *layer) bool { return slices.Contains(o.reads, l.Name) })
	}
	for n := range e.uniforms {
		if !shade.ValidName(n) {
			delete(e.uniforms, n) // it has its value from us
		}
	}
	for _, n := range names {
		delete(e.uniforms, n)
	}
	return e, nil
}

func (e *Effect) uniform(name string, texture bool) (shade.Uniform, error) {
	u, ok := e.uniforms[name]
	if !ok {
		return u, fmt.Errorf("effect: no layer uses a uniform %s", name)
	}
	if texture != (u.Size == 0) {
		return u, fmt.Errorf("effect: %s is a %s", name, u.Type)
	}
	return u, nil
}

// Set gives a uniform its value: as many numbers as its type has, a matrix's
// column by column. For a bool all but 0 is true. An error says that no layer
// uses a uniform of that name or that the count is wrong, and changes nothing.
func (e *Effect) Set(name string, v ...float64) error {
	u, err := e.uniform(name, false)
	if err != nil {
		return err
	}
	if len(v) != u.Size {
		return fmt.Errorf("effect: %s is a %s, which has %d numbers, not %d", name, u.Type, u.Size, len(v))
	}
	b := e.set.Values[name]
	if b == nil {
		b = make([]uint32, len(v))
		e.set.Values[name] = b
	}
	for i, v := range v {
		switch u.Kind {
		case shade.Float:
			b[i] = math.Float32bits(float32(v))
		case shade.Bool:
			b[i] = 0
			if v != 0 {
				b[i] = math.MaxUint32
			}
		case shade.Int:
			b[i] = uint32(int32(within(v, math.MinInt32, math.MaxInt32)))
		case shade.Uint:
			b[i] = uint32(within(v, 0, math.MaxUint32))
		}
	}
	return nil
}

func within(v, lo, hi float64) float64 {
	if v != v {
		return 0
	}
	return math.Trunc(max(lo, min(v, hi)))
}

// SetData gives a sampler2D a row of numbers, such as a spectrum or the wave
// of a sound: texture(name, vec2(x, 0.5)).r is the number at x, from 0 to 1,
// and what is between two numbers is mixed from them. The numbers are copied.
// There can be up to 8192.
func (e *Effect) SetData(name string, data []float32) error {
	if _, err := e.uniform(name, true); err != nil {
		return err
	}
	if len(data) > maxSide {
		return fmt.Errorf("effect: %d numbers for %s, and %d are the most", len(data), name, maxSide)
	}
	if len(data) == 0 {
		delete(e.images, name)
		return nil
	}
	t := e.images[name]
	if t == nil || !t.One {
		t = &picture{Texture: shade.Texture{H: 1, One: true, Repeat: e.repeat[name]}}
		e.images[name] = t
	}
	e.changes++
	t.change = e.changes
	t.Floats = append(t.Floats[:0], data...)
	t.W = len(data)
	return nil
}

// SetImage gives a sampler2D a picture, such as the cover of an album. It is
// copied, so this is not for each frame. Nil takes it away. A side can have
// up to 8192 pixels. The colours that a program reads are multiplied by their
// alpha, as those of a Surface are.
func (e *Effect) SetImage(name string, s *gfx.Surface) error {
	if _, err := e.uniform(name, true); err != nil {
		return err
	}
	if s == nil || s.W <= 0 || s.H <= 0 {
		delete(e.images, name)
		return nil
	}
	if s.W > maxSide || s.H > maxSide {
		return fmt.Errorf("effect: %s is %d by %d pixels, and %d are the most on a side", name, s.W, s.H, maxSide)
	}
	e.changes++
	t := &picture{Texture: shade.Texture{W: s.W, H: s.H, Bytes: make([]byte, 4*s.W*s.H), Repeat: e.repeat[name]}, change: e.changes}
	for y := range s.H {
		from, to := s.Pix[y*s.Stride:][:4*s.W], t.Bytes[4*y*s.W:][:4*s.W]
		for x := 0; x < len(from); x += 4 {
			to[x], to[x+1], to[x+2], to[x+3] = from[x+2], from[x+1], from[x], from[x+3]
		}
	}
	e.images[name] = t
	return nil
}

// SetRepeat has a picture or row of data go on from the other side beyond its
// edges, as Layer.Repeat does for a layer.
func (e *Effect) SetRepeat(name string, on bool) error {
	if _, err := e.uniform(name, true); err != nil {
		return err
	}
	e.repeat[name] = on
	if t := e.images[name]; t != nil {
		t.Repeat = on
	}
	return nil
}

// SetMouse says where the pointer is, for iMouse: x and y are parts of the
// effect's size, 0 and 0 being its top left corner. Down is whether the button
// is held.
func (e *Effect) SetMouse(x, y float64, down bool) {
	if down {
		e.mouse = [2]float64{x, y}
		if !e.down {
			e.press, e.clicked, e.touched = e.mouse, true, true
		}
	}
	e.down = down
}

// Step says that a time has passed, and that the effect is to be drawn anew
// the next time it is shown. Without it the picture stays as it is, however
// often a window is painted.
func (e *Effect) Step(d time.Duration) {
	d = max(d, 0)
	if e.frame > 0 || e.due {
		e.time += d.Seconds()
		e.delta += d
	}
	e.due = true
}

// Reset begins anew: the layers are black, and iTime and iFrame are 0. What
// was set stays.
func (e *Effect) Reset() {
	e.time, e.delta, e.frame, e.due = 0, 0, 0, true
	for _, l := range e.layers {
		l.last = nil
	}
	if e.card != nil {
		e.card.restart()
	}
}

// Release gives back the memory that the pictures take, which are large ones on
// a graphics card. The effect can be drawn again, and begins anew then. Without
// it the garbage collector does this some time after the effect was last used.
func (e *Effect) Release() {
	if e.card != nil {
		e.card.free()
		e.card = nil
	}
	e.Reset()
	for _, l := range e.layers {
		l.spare, l.workers = nil, nil
	}
	clear(e.set.Textures)
	e.shown = nil
}

// Draw shows the effect in a rectangle. After a [Effect.Step] it draws the next
// frame first. On the canvas of a window with a gpu renderer the graphics card
// does that, elsewhere the processor: in fewer pixels than the rectangle has,
// if they would take too long, and scaled up. A program can be too much even
// then. The effect then stands still, and tries again every few seconds.
// If only some pixels are too much for the graphics card, those stay as they
// were.
//
// An effect that is drawn in another window begins anew there.
func (e *Effect) Draw(c gfx.Canvas, dst gfx.Rect) {
	t := c.Transform()
	size := image.Pt(
		int(math.Ceil(dst.W*math.Hypot(t.A, t.B)-1e-6)),
		int(math.Ceil(dst.H*math.Hypot(t.C, t.D)-1e-6)),
	)
	if size.X <= 0 || size.Y <= 0 || dst.W <= 0 || dst.H <= 0 {
		return
	}
	size.X, size.Y = min(size.X, maxSide), min(size.Y, maxSide)
	s, ok := c.(shade.Stage)
	switch {
	case ok && e.drawByCard(s, size, dst):
		return
	case !ok && e.card != nil && e.card.on:
		e.drawAside(c, size, dst)
		return
	}
	if (e.due || e.shown == nil) && !time.Now().Before(e.again) {
		e.renderAtPace(size)
	}
	if e.shown != nil {
		c.DrawImage(e.shown, dst)
	}
}

// The processor works on a frame for so many times shade.Budget before it gives
// that up: the app stands still meanwhile, and what a program costs can change
// from one frame to the next, from nothing to a minute. Each time that there is
// no smaller size to try, the next frame gets twice as long, up to the most.
const (
	patience     = 32
	patienceMost = 4 * patience
)

// renderAtPace draws the next frame, or leaves all as it is if that takes too
// long.
func (e *Effect) renderAtPace(size image.Point) {
	var last image.Point
	e.patience = max(e.patience, patience)
	for {
		small := e.pace.size(size, e.pixels, func(s image.Point) time.Duration { return e.cost.of(e.pixels(s)) })
		start := time.Now()
		if small == last {
			e.again = start.Add(10 * e.patience * shade.Budget)
			e.patience = min(2*e.patience, patienceMost)
			return
		}
		n, ok := e.render(small, start.Add(e.patience*shade.Budget))
		if ok {
			d := time.Since(start)
			if e.cost.took(d, n); e.pace.step > usual {
				e.again = start.Add(2 * d) // the app has other work too
			}
			return
		}
		e.cost.tooLong(time.Since(start), n)
		last = small
	}
}

// Render draws the next frame in exactly w by h pixels, however long that
// takes, and returns it: for a picture to save, or a video. The surface is
// the effect's own, and the next frame changes it. It returns nil for a size
// that a picture can't have; a side can have up to 8192 pixels.
func (e *Effect) Render(w, h int) *gfx.Surface {
	if w <= 0 || h <= 0 || w > maxSide || h > maxSide {
		return nil
	}
	e.leaveCard()
	e.render(image.Pt(w, h), time.Time{})
	return e.shown
}
