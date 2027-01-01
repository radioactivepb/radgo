package effect

import (
	"image"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/shade"
)

// sizeOf returns the size of a layer when the effect has size.
func (l *layer) sizeOf(size image.Point) image.Point {
	if l.Size != (image.Point{}) {
		return l.Size
	}
	part := func(n int) int { return max(1, int(math.Round(float64(n)*l.Scale))) }
	return image.Pt(part(size.X), part(size.Y))
}

// pixels returns how many pixels all layers have together.
func (e *Effect) pixels(size image.Point) int {
	n := 0
	for _, l := range e.layers {
		s := l.sizeOf(size)
		n += s.X * s.Y
	}
	return n
}

// render draws the next frame and returns how many pixels that were. If until
// isn't zero and comes before it is done, render reports false, and it is as if
// the frame had never been begun.
func (e *Effect) render(size image.Point, until time.Time) (pixels int, ok bool) {
	for _, l := range e.layers {
		// Before any is drawn, since each can read all others.
		l.resize(l.sizeOf(size))
		if l.Name != "" {
			e.set.Textures[l.Name] = l.last
		}
	}
	for n := range e.uniforms {
		if t := e.images[n]; t != nil {
			e.set.Textures[n] = &t.Texture
		} else {
			delete(e.set.Textures, n)
		}
	}
	e.setFrame()
	for i, l := range e.layers {
		e.setLayer(l.last.W, l.last.H)
		n, ok := l.draw(&e.set, until)
		if pixels += n; !ok {
			for _, l := range e.layers[:i] {
				l.last, l.spare = l.spare, l.last
			}
			return pixels, false
		}
		if l.Name != "" {
			e.set.Textures[l.Name] = l.last
		}
	}
	e.drawn()
	e.show(e.layers[len(e.layers)-1].last)
	return pixels, true
}

// setFrame gives the uniforms of ours their values for the next frame.
func (e *Effect) setFrame() {
	rate := 60.0
	if e.delta > 0 {
		rate = 1 / e.delta.Seconds()
	}
	e.value("iTime", e.time)
	e.value("iTimeDelta", e.delta.Seconds())
	e.value("iFrameRate", rate)
	e.set.Values["iFrame"] = append(e.set.Values["iFrame"][:0], uint32(int32(e.frame)))
}

// setLayer does so for those that depend on a layer's size.
func (e *Effect) setLayer(width, height int) {
	w, h := float64(width), float64(height)
	e.value("iResolution", w, h, 1)
	var m [4]float64
	if e.touched {
		m = [4]float64{e.mouse[0] * w, (1 - e.mouse[1]) * h, e.press[0] * w, (1 - e.press[1]) * h}
		if !e.down {
			m[2] = -m[2]
		}
		if !e.clicked {
			m[3] = -m[3]
		}
	}
	e.value("iMouse", m[:]...)
}

// drawn is the end of a frame.
func (e *Effect) drawn() {
	e.frame++
	e.delta, e.due, e.clicked = 0, false, false
}

func (e *Effect) value(name string, v ...float64) {
	b := e.set.Values[name][:0]
	for _, v := range v {
		b = append(b, math.Float32bits(float32(v)))
	}
	e.set.Values[name] = b
}

// newPicture returns a black one.
func (l *layer) newPicture(size image.Point) *shade.Texture {
	t := &shade.Texture{W: size.X, H: size.Y, Repeat: l.Repeat}
	if l.Float {
		t.Floats = make([]float32, 4*size.X*size.Y)
	} else {
		t.Bytes = make([]byte, 4*size.X*size.Y)
	}
	return t
}

// resize gives the layer another size. What it shows is scaled.
func (l *layer) resize(size image.Point) {
	old := l.last
	if old != nil && old.W == size.X && old.H == size.Y {
		return
	}
	l.last, l.spare = l.newPicture(size), l.newPicture(size)
	if old == nil {
		return
	}
	parallel(size.Y, func() func(y int) {
		return func(y int) {
			for x := range size.X {
				c := old.At((float32(x)+0.5)/float32(size.X), (float32(y)+0.5)/float32(size.Y))
				l.last.Put(x, y, c)
			}
		}
	})
}

// draw draws the layer anew. As with render, it can give up.
func (l *layer) draw(set *shade.Set, until time.Time) (pixels int, ok bool) {
	to := l.spare
	run := l.code.Start(set, to.W, to.H)
	run.Until = until
	var next atomic.Int32
	var done atomic.Int64
	n := (to.H + 1) / 2
	if len(l.workers) == 0 {
		l.workers = make([]*shade.Worker, max(procs, 1))
	}
	parallel(n, func() func(y int) {
		i := next.Add(1) - 1
		w := run.Worker(l.workers[i])
		l.workers[i] = w
		return func(y int) { done.Add(int64(w.Rows(2*y, to.PutRow) * min(2, to.H-2*y))) }
	})
	if pixels = int(done.Load()); pixels < to.W*to.H {
		return pixels, false
	}
	l.last, l.spare = to, l.last
	return pixels, true
}

// parallel calls what start returns for all numbers below n. Each goroutine
// calls start once; there are at most as many as procs.
func parallel(n int, start func() func(i int)) {
	const some = 4 // that a goroutine takes at a time
	workers := min(procs, (n+some-1)/some)
	var next atomic.Int64
	work := func() {
		f := start()
		for {
			from := int(next.Add(some)) - some
			if from >= n {
				return
			}
			for i := from; i < min(from+some, n); i++ {
				f(i)
			}
		}
	}
	if workers <= 1 {
		work()
		return
	}
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			work()
		}()
	}
	wg.Wait()
}

var procs = runtime.GOMAXPROCS(0)

// show copies a picture to the surface that Draw shows.
func (e *Effect) show(t *shade.Texture) {
	if e.shown == nil || e.shown.W != t.W || e.shown.H != t.H {
		e.shown = gfx.NewSurface(t.W, t.H)
	}
	s := e.shown
	parallel(t.H, func() func(y int) {
		return func(y int) { t.CopyRow(y, s.Pix[y*s.Stride:][:4*t.W]) }
	})
}

// pace chooses how many pixels are drawn, so that a frame takes no longer than
// shade.Budget.
type pace struct {
	step    int // of steps
	changed time.Time
}

// steps are the sizes, as parts of the full one. Those after usual are blurs,
// for programs that would bring the app, or the whole desktop, to a halt.
var steps = [...]float64{1, 3. / 4, 1. / 2, 3. / 8, 1. / 4, 3. / 16, 1. / 8, 1. / 16, 1. / 32, 1. / 64}

const usual = 6

// most is how long a frame may take at a step before a smaller one is taken.
func most(step int) time.Duration {
	if step < usual {
		return shade.Budget
	}
	return 6 * shade.Budget
}

func scaled(size image.Point, step int) image.Point {
	f := steps[step]
	return image.Pt(max(1, int(math.Ceil(float64(size.X)*f))), max(1, int(math.Ceil(float64(size.Y)*f))))
}

// size returns the size to draw at when full is shown. Pixels counts those of
// all layers, and takes says how long they take, or 0 if that isn't known.
func (p *pace) size(full image.Point, pixels func(image.Point) int, takes func(image.Point) time.Duration) image.Point {
	if takes(full) == 0 {
		// The first frame is a guess, on the safe side.
		p.step = usual
		for i := range usual {
			if pixels(scaled(full, i)) <= 1<<16 {
				p.step = i
				break
			}
		}
		return scaled(full, p.step)
	}
	want := p.step
	for want < len(steps)-1 && takes(scaled(full, want)) > most(want) {
		want++
	}
	// A larger one has to fit well, and not too soon, or the size would go to
	// and fro.
	if want == p.step && time.Since(p.changed) > time.Second {
		for want > 0 && takes(scaled(full, want-1)) < most(want-1)*7/10 {
			want--
		}
	}
	if want != p.step {
		p.step, p.changed = want, time.Now()
	}
	return scaled(full, p.step)
}

// cost is how many seconds a pixel takes, or 0 while that isn't known.
type cost float64

// took notes how long n pixels took.
func (c *cost) took(d time.Duration, n int) {
	if n == 0 {
		return
	}
	now := cost(max(d.Seconds()/float64(n), 1e-12))
	if *c == 0 {
		*c = now
		return
	}
	*c += (now - *c) / 8
}

// tooLong is as took, for what was given up after n pixels.
func (c *cost) tooLong(d time.Duration, n int) {
	*c = 0
	c.took(d, max(n, 64)) // it was at work on so many
}

// of returns how long n pixels take.
func (c cost) of(n int) time.Duration {
	return time.Duration(float64(c) * float64(n) * float64(time.Second))
}
