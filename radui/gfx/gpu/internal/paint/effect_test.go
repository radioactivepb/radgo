package paint

import (
	"errors"
	"image"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/effect"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/internal/shade"
)

// The effects that these tests draw: one that needs its last picture, in
// floats and at half the size, and one that only needs the time.
var (
	feedback = []effect.Layer{
		{Name: "trail", Float: true, Repeat: true, Scale: 0.5, Source: `
uniform sampler2D wave, cover;
uniform float turn;
void mainImage(out vec4 c, in vec2 p) {
	vec2 uv = p / iResolution.xy;
	vec3 old = texture(trail, uv * 0.97 + vec2(turn, 0.01)).rgb * 0.9;
	float level = texture(wave, vec2(uv.x, 0.5)).r;
	old += smoothstep(0.1, 0.0, abs(uv.y - level)) * vec3(0.5, 0.3, 1.5);
	c = vec4(old + texture(cover, uv).rgb * 0.05, float(iFrame) / 100.0);
}`},
		{Source: `
uniform sampler2D none;
void mainImage(out vec4 c, in vec2 p) {
	vec4 v = texture(trail, p / iResolution.xy);
	c = vec4(v.rgb / (1.0 + v.rgb), 0.5) + texture(none, vec2(0.5)) + vec4(0.0, 0.0, v.a, 0.0);
}`},
	}
	timed = []effect.Layer{{Source: `
void mainImage(out vec4 c, in vec2 p) {
	vec2 uv = p / iResolution.xy;
	c = vec4(uv, fract(iTime), 1.0);
}`}}
)

// twin is an effect that a card draws and one that the processor does, which
// are given the same.
type twin struct {
	card, cpu *effect.Effect
	frames    int
}

func newTwin(t testing.TB, layers []effect.Layer) *twin {
	t.Helper()
	w := &twin{}
	for _, e := range []**effect.Effect{&w.card, &w.cpu} {
		x, err := effect.New(layers...)
		if err != nil {
			t.Fatal(err)
		}
		*e = x
	}
	return w
}

func (w *twin) step() {
	w.frames++
	wave := make([]float32, 31)
	for i := range wave {
		wave[i] = float32((i*w.frames)%17) / 17
	}
	cover := gfx.NewSurface(6, 5)
	for i := range cover.Pix {
		cover.Pix[i] = 255
		if i%4 != 3 {
			cover.Pix[i] = byte(i * 37)
		}
	}
	for _, e := range []*effect.Effect{w.card, w.cpu} {
		e.Step(time.Second / 50)
		_ = e.Set("turn", 0.003)
		_ = e.SetData("wave", wave)
		if w.frames%10 == 1 {
			_ = e.SetImage("cover", cover)
		}
	}
}

const ew, eh = 200, 120

// draw draws the card's effect in a frame of its own, and waits for it as
// windows do: a busy card would fall further and further behind otherwise.
func (w *twin) draw(t testing.TB, c *Canvas) {
	t.Helper()
	begin(t, c)
	w.card.Draw(c, gfx.Rect{X: 10, Y: 20, W: ew, H: eh})
	f, err := c.End(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !f.Wait(time.Minute) {
		t.Fatal("the card doesn't get done")
	}
}

// compare checks what the canvas shows against the processor's next frame.
func (w *twin) compare(t testing.TB, c *Canvas, limit int) {
	t.Helper()
	want := w.cpu.Render(ew, eh)
	if n, worst := difference(part(read(t, c), image.Rect(10, 20, 10+ew, 20+eh)), want, limit); n > 0 {
		t.Fatalf("frame %d: %d pixels differ, %s", w.frames, n, worst)
	}
}

// onCard waits until the card draws the effect. Both go on meanwhile.
func (w *twin) onCard(t testing.TB, c *Canvas) {
	t.Helper()
	for end := time.Now().Add(time.Minute); ; time.Sleep(time.Millisecond) {
		w.step()
		w.draw(t, c)
		w.cpu.Render(ew, eh)
		if plates(c.p) > 0 {
			return
		}
		if time.Now().After(end) {
			t.Fatal("the card doesn't draw the effect")
		}
	}
}

func plates(p *Painter) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.programs.plates)
}

// openPrograms opens a card that has programs. Effects have all the time they
// want with it, and so all their pixels.
func openPrograms(t testing.TB) device.Device {
	old := shade.Budget
	shade.Budget = time.Hour
	t.Cleanup(func() { shade.Budget = old })
	d := open(t)
	if d.Info().Programs == device.NoPrograms {
		t.Skip("this device has no programs")
	}
	return d
}

// A card draws what the processor does. It takes over in the middle, when its
// driver has made the programs, and nobody sees when.
func TestEffect(t *testing.T) {
	p := New(openPrograms(t), 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 300, 200)
	defer c.Close()
	for name, layers := range map[string][]effect.Layer{"feedback": feedback, "timed": timed} {
		w := newTwin(t, layers)
		w.step()
		w.draw(t, c)
		w.compare(t, c, 1)
		w.onCard(t, c)
		for range 30 {
			w.step()
			w.draw(t, c)
			// Cards mix neighbouring pixels in steps of 1/256, and the
			// trail adds that up.
			w.compare(t, c, 6)
		}
		// Without a step it is the same picture.
		before := read(t, c)
		w.draw(t, c)
		if n, worst := difference(read(t, c), before, 0); n > 0 {
			t.Errorf("%s: another picture without a step: %s", name, worst)
		}
		w.card.Release()
		if n := plates(p); n != 0 {
			t.Errorf("%s: %d pictures are left", name, n)
		}
	}
}

// What is drawn with the effect, and how, is as with a picture.
func TestEffectPlaced(t *testing.T) {
	p := New(openPrograms(t), 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 300, 200)
	defer c.Close()
	w := newTwin(t, timed)
	w.onCard(t, c)
	scene := func(c gfx.Canvas, show func(r gfx.Rect)) {
		c.Clear(gfx.RGB(30, 60, 90))
		c.Save()
		c.ClipRect(gfx.Rect{X: 50, Y: 10, W: 120, H: 130})
		c.SetAlpha(0.5)
		show(gfx.Rect{X: 10, Y: 20, W: ew, H: eh})
		c.Restore()
		c.FillRect(gfx.Rect{X: 60, Y: 60, W: 20, H: 20}, gfx.RGB(255, 0, 0))
	}
	w.step()
	begin(t, c)
	scene(c, func(r gfx.Rect) { w.card.Draw(c, r) })
	end(t, c)
	want := gfx.NewSurface(300, 200)
	picture := w.cpu.Render(ew, eh)
	scene(want, func(r gfx.Rect) { want.DrawImage(picture, r) })
	if n, worst := difference(read(t, c), want, 3); n > 0 {
		t.Errorf("%d pixels differ, %s", n, worst)
	}
}

// A frame that never came to the card costs an effect a picture, not its
// past.
func TestEffectDropped(t *testing.T) {
	p := New(openPrograms(t), 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 300, 200)
	defer c.Close()
	w := newTwin(t, []effect.Layer{{Name: "count", Float: true, Source: `
void mainImage(out vec4 c, in vec2 p) {
	c = texture(count, p / iResolution.xy) + 1.0 / 255.0;
}`}, {Source: `void mainImage(out vec4 c, in vec2 p) { c = texture(count, p / iResolution.xy); }`}})
	w.onCard(t, c)
	value := func() int { return int(read(t, c).Pix[100*4*300+4*100]) }
	before := value()
	// The card fails before the effect is drawn, or after.
	for _, after := range []bool{false, false, false, true, true} {
		w.step()
		begin(t, c)
		if !after {
			c.fail(errors.New("on purpose"))
		}
		w.card.Draw(c, gfx.Rect{X: 10, Y: 20, W: ew, H: eh})
		c.fail(errors.New("on purpose"))
		if _, err := c.End(nil); err == nil {
			t.Fatal("no error")
		}
	}
	w.draw(t, c)
	if n := value(); n != before+1 {
		t.Errorf("%d comes after %d", n, before)
	}
}

// A picture that was set while the card couldn't take it comes with the next
// frame, and one that was taken away gives its memory back.
func TestEffectImage(t *testing.T) {
	p := New(openPrograms(t), 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 300, 200)
	defer c.Close()
	w := newTwin(t, []effect.Layer{{Source: `
uniform sampler2D cover;
void mainImage(out vec4 c, in vec2 p) { c = vec4(texture(cover, vec2(0.5)).rgb, 1.0); }`}})
	show := func(level byte) {
		t.Helper()
		s := gfx.NewSurface(2, 2)
		for i := range s.Pix {
			s.Pix[i] = level
		}
		if err := w.card.SetImage("cover", s); err != nil {
			t.Fatal(err)
		}
	}
	value := func() byte { return read(t, c).Pix[100*4*300+4*100] }
	w.onCard(t, c)
	show(100)
	w.card.Step(time.Second / 50)
	if w.draw(t, c); value() != 100 {
		t.Errorf("%d, and 100 was set", value())
	}
	show(200)
	w.card.Step(time.Second / 50)
	begin(t, c)
	c.fail(errors.New("on purpose"))
	w.card.Draw(c, gfx.Rect{X: 10, Y: 20, W: ew, H: eh})
	if _, err := c.End(nil); err == nil {
		t.Fatal("no error")
	}
	if w.draw(t, c); value() != 200 {
		t.Errorf("%d, and 200 was set", value())
	}
	n := plates(p)
	if err := w.card.SetImage("cover", nil); err != nil {
		t.Fatal(err)
	}
	w.card.Step(time.Second / 50)
	if w.draw(t, c); value() != 0 || plates(p) != n { // one for black came
		t.Errorf("%d without a picture, and %d pictures after %d", value(), plates(p), n)
	}
}

// few is a card that has no more room for a while.
type few struct {
	device.Device
	full atomic.Bool
}

func (d *few) NewTexture(f device.Format, w, h int, target bool) (device.Texture, error) {
	if d.full.Load() && f == device.RGBA16F {
		return nil, errors.New("no memory")
	}
	return d.Device.NewTexture(f, w, h, target)
}

// If the card has no room when it is to take over, the processor goes on with
// its own pictures.
func TestEffectNoRoom(t *testing.T) {
	d := openPrograms(t).(*noRead)
	scarce := &few{Device: d.Device}
	scarce.full.Store(true)
	d.Device = scarce
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 300, 200)
	defer c.Close()
	w := newTwin(t, feedback)
	// Until well after the card could have begun.
	ready := func() bool {
		if !p.Ready() {
			return false
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		for m := range p.programs.all {
			if !m.done {
				return false
			}
		}
		return true
	}
	for left := 20; left > 0; {
		w.step()
		w.draw(t, c)
		w.compare(t, c, 1)
		if ready() {
			left--
		}
	}
	if n := plates(p); n != 0 {
		t.Errorf("%d pictures are left on the card", n)
	}
}

// A picture that is larger than the card takes is refused without giving up
// everything else for it.
func TestEffectTooLarge(t *testing.T) {
	d := openPrograms(t)
	p := New(d, 1<<20)
	defer p.Close()
	if _, err := p.NewPicture(d.Info().MaxTexture+1, 1, shade.Bytes); err == nil {
		t.Error("the card takes it")
	}
}

// The size changes as a window's does, and the picture is scaled.
func TestEffectResized(t *testing.T) {
	p := New(openPrograms(t), 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 300, 200)
	defer c.Close()
	// One that holds its first picture, so that only scaling changes it.
	w := newTwin(t, []effect.Layer{{Name: "first", Source: `
void mainImage(out vec4 c, in vec2 p) {
	vec2 uv = p / iResolution.xy;
	c = iFrame == 0 ? vec4(uv, 0.5, 1.0) : texture(first, uv);
}`}})
	w.onCard(t, c)
	for i, size := range []image.Point{{80, 50}, {201, 121}, {120, 180}, {250, 90}} {
		w.step()
		begin(t, c)
		w.card.Draw(c, gfx.Rect{W: float64(size.X), H: float64(size.Y)})
		end(t, c)
		got := read(t, c)
		for _, at := range []image.Point{{size.X / 4, size.Y / 4}, {size.X / 2, size.Y * 3 / 4}} {
			b := got.Pix[at.Y*got.Stride+at.X*4:]
			r, g := 255*at.X/size.X, 255-255*at.Y/size.Y
			if b[3] != 255 || abs(int(b[2])-r) > 6 || abs(int(b[1])-g) > 6 || abs(int(b[0])-128) > 2 {
				t.Errorf("size %d at %v: %v, want red %d and green %d", i, at, b[:4], r, g)
			}
		}
	}
	// Four sizes later the card has the memory of one.
	if n := plates(p); n > 3 {
		t.Errorf("%d pictures", n)
	}
}

func abs(v int) int { return max(v, -v) }

// On another canvas, as for a picture of the window, the processor draws the
// effect, and the card goes on with its own.
func TestEffectAside(t *testing.T) {
	p := New(openPrograms(t), 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 300, 200)
	defer c.Close()
	w := newTwin(t, timed)
	w.onCard(t, c)
	w.step()
	s := gfx.NewSurface(ew, eh)
	w.card.Draw(s, gfx.Rect{W: ew, H: eh})
	w.draw(t, c)
	want := w.cpu.Render(ew, eh)
	if n, worst := difference(s, want, 1); n > 0 {
		t.Errorf("aside: %s", worst)
	}
	if n, worst := difference(part(read(t, c), image.Rect(10, 20, 10+ew, 20+eh)), want, 3); n > 0 {
		t.Errorf("on the card: %s", worst)
	}
}

// When the card is lost the effect begins anew with the next one. A program
// that was at work both times isn't given to a card again.
func TestEffectLost(t *testing.T) {
	forget := func() {
		blameMu.Lock()
		defer blameMu.Unlock()
		clear(blamed)
	}
	forget()
	t.Cleanup(forget)
	w, good := newTwin(t, feedback), newTwin(t, timed)
	for range blameMost {
		d := openPrograms(t)
		p := New(d, 1<<20)
		c := newCanvas(t, p, 300, 200)
		good.onCard(t, c)
		good.card.Release()
		w.onCard(t, c)
		// The frame with its programs is the last one that the card gets.
		loser, ok := d.(*noRead).Device.(interface{ Lose(error) })
		if !ok {
			t.Skip("this device can't be lost")
		}
		w.step()
		begin(t, c)
		w.card.Draw(c, gfx.Rect{X: 10, Y: 20, W: ew, H: eh})
		loser.Lose(errors.New("on purpose"))
		if _, err := c.End(nil); err == nil {
			t.Fatal("no error")
		}
		p.Close()
		c.Close()
	}
	p := New(openPrograms(t), 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 300, 200)
	defer c.Close()
	good.onCard(t, c) // it wasn't to blame
	good.card.Release()
	for end := time.Now().Add(time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		w.step()
		w.draw(t, c)
	}
	if plates(p) != 0 {
		t.Error("the card draws a program that it was lost over twice")
	}
	// The processor does.
	w.card.Reset()
	w.cpu.Reset()
	w.step()
	w.draw(t, c)
	w.compare(t, c, 1)
}

// What nobody holds any more goes back to the card by itself.
func TestEffectCollected(t *testing.T) {
	p := New(openPrograms(t), 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 300, 200)
	defer c.Close()
	w := newTwin(t, feedback)
	w.onCard(t, c)
	programs := func() int { p.mu.Lock(); defer p.mu.Unlock(); return len(p.programs.all) }
	if n := programs(); n != 5 {
		t.Errorf("%d programs, want two and three of ours", n)
	}
	runtime.KeepAlive(w)
	w = nil
	for end := time.Now().Add(10 * time.Second); plates(p) > 0 || programs() > 3; time.Sleep(time.Millisecond) {
		if runtime.GC(); time.Now().After(end) {
			t.Fatalf("%d pictures and %d programs are left", plates(p), programs())
		}
	}
	begin(t, c)
	c.Clear(gfx.RGB(1, 2, 3))
	end(t, c)
}

// A frame in 4K, with all its pixels. The time has to be well below that of a
// frame of the display.
func BenchmarkEffect(b *testing.B) {
	p := New(openPrograms(b), 64<<20)
	defer p.Close()
	c := newCanvas(b, p, 3840, 2160)
	defer c.Close()
	e, err := effect.New(feedback...)
	if err != nil {
		b.Fatal(err)
	}
	draw := func() {
		e.Step(time.Second / 60)
		begin(b, c)
		e.Draw(c, gfx.Rect{W: 3840, H: 2160})
		f, err := c.End(nil)
		if err != nil {
			b.Fatal(err)
		}
		if !f.Wait(time.Minute) {
			b.Fatal("the card doesn't get done")
		}
	}
	for end := time.Now().Add(time.Minute); plates(p) == 0; draw() {
		if time.Now().After(end) {
			b.Fatal("the card doesn't draw the effect")
		}
	}
	for b.Loop() {
		draw()
	}
}
