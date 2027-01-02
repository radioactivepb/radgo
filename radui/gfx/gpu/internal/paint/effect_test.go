package paint

import (
	"errors"
	"fmt"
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

// draw draws the card's effect in a frame of its own.
func (w *twin) draw(t testing.TB, c *Canvas) {
	t.Helper()
	begin(t, c)
	w.card.Draw(c, gfx.Rect{X: 10, Y: 20, W: ew, H: eh})
	end(t, c)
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
	n := len(p.programs.plates)
	if p.programs.speed.on != nil { // isn't an effect's
		n--
	}
	return n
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
	// The effect's pictures go when it is garbage, and they are counted
	// below.
	defer runtime.KeepAlive(w)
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
	defer runtime.KeepAlive(w) // or its pictures are collected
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

// An effect that suddenly asks for a thousand times as much doesn't hold up
// the card, let alone lose it. It stands still, in small, while others go on, and
// is back when it asks for less.
func TestEffectRunaway(t *testing.T) {
	d := open(t)
	if d.Info().Programs == device.NoPrograms {
		t.Skip("this device has no programs")
	}
	p := New(d, 1<<20)
	defer p.Close()
	const w, h = 1200, 800
	c := newCanvas(t, p, w, h)
	defer c.Close()
	heavy, err := effect.New(effect.Layer{Source: `
uniform int n;
void mainImage(out vec4 c, in vec2 p) {
	float x = p.x * 0.001;
	for (int i = 0; i < 30000; i++) {
		if (i >= n) break;
		x = fract(x * 1.37 + 0.11);
	}
	c = vec4(x * 0.01, fract(iTime), 0.0, 1.0);
}`})
	if err != nil {
		t.Fatal(err)
	}
	light, err := effect.New(timed...)
	if err != nil {
		t.Fatal(err)
	}
	var worst time.Duration
	// The time, as the heavy one shows it.
	shown := func() byte { return part(read(t, c), image.Rect(300, 400, 301, 401)).Pix[1] }
	play := func(n float64, long time.Duration) {
		t.Helper()
		worst = 0
		for end := time.Now().Add(long); time.Now().Before(end); {
			_ = heavy.Set("n", n)
			start := time.Now()
			begin(t, c)
			heavy.Step(time.Second / 600)
			light.Step(time.Second / 600)
			heavy.Draw(c, gfx.Rect{W: w / 2, H: h})
			light.Draw(c, gfx.Rect{X: w / 2, W: w / 2, H: h})
			if _, err := c.End(nil); err != nil {
				t.Fatal(err) // the card is lost
			}
			// As a window does, which the display holds back.
			for ok := false; !ok; time.Sleep(time.Millisecond) {
				if ok, err = d.Ready(t, nil); err != nil {
					t.Fatal(err)
				}
			}
			time.Sleep(time.Until(start.Add(time.Second / 60)))
			worst = max(worst, time.Since(start))
		}
	}
	for end := time.Now().Add(time.Minute); plates(p) < 4; play(1, 50*time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the card doesn't draw the effects")
		}
	}
	play(1, 6*time.Second)
	play(30000, 4*time.Second)
	t.Logf("it held up a frame for %v", worst)
	if worst > 3*time.Second {
		t.Errorf("it held up a frame for %v", worst)
	}
	if n := plates(p); n < 4 {
		t.Errorf("%d pictures on the card: an effect isn't there any more", n)
	}
	play(30000, time.Second)
	t.Logf("afterwards for %v", worst)
	stands := shown()
	for end := time.Now().Add(20 * time.Second); ; {
		play(1, 200*time.Millisecond)
		if shown() != stands {
			break
		}
		if time.Now().After(end) {
			t.Fatal("it stands still for good")
		}
	}
	runtime.KeepAlive(heavy)
	runtime.KeepAlive(light)
}

// longLoop has a ration, as its loop could take many turns. It takes few, or
// the processor would be at it for seconds.
var longLoop = []effect.Layer{{Source: `
uniform int more;
void mainImage(out vec4 c, in vec2 p) {
	float x = 0.0;
	for (int i = 0; i < 3000; i++) {
		if (i >= 20 + more) break;
		x += 1.0;
	}
	c = vec4(x / 20.0, fract(iTime), 0.0, 1.0);
}`}}

// The card only gets an effect with long loops once its speed is known. Until
// then the ration would be for the slowest of cards, and a good one would leave
// out pixels that it has the time for.
func TestEffectWaitsForSpeed(t *testing.T) {
	p := New(openPrograms(t), 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 300, 200)
	defer c.Close()
	w := newTwin(t, longLoop)
	w.onCard(t, c)
	p.mu.Lock()
	known, unit, size, by := p.programs.speed.known, p.programs.speed.unit, p.programs.speed.size, p.programs.speed.by
	p.mu.Unlock()
	if took := by.Took().Time; size < speedLarge && took < speedLong {
		t.Errorf("the last measurement took %v, with a picture of %d", took, size)
	}
	if known < speedRuns || unit <= 0 {
		t.Fatalf("the card has the effect after %d of %d measurements, with a speed of %v", known, speedRuns, unit)
	}
	for range 5 {
		w.step()
		w.draw(t, c)
		w.compare(t, c, 2)
	}
	if n := left(p); n > 0 {
		t.Errorf("%d pixels were left out", n)
	}
}

// clocked is a card that says something else of how long its programs took.
type clocked struct {
	device.Device
	says func(shade.Took) shade.Took
}

type clockedProgram struct {
	device.Program
	d *clocked
}

func (p clockedProgram) Took() shade.Took { return p.d.says(p.Program.Took()) }

func (d *clocked) NewProgram(code []byte, f device.Format) (device.Program, error) {
	x, err := d.Device.NewProgram(code, f)
	if err != nil {
		return nil, err
	}
	return clockedProgram{x, d}, nil
}

func (d *clocked) Submit(f *device.Frame) (device.Ticket, error) {
	for _, o := range f.Ops {
		if o.Run != nil {
			o.Run.Program = o.Run.Program.(clockedProgram).Program
		}
	}
	return d.Device.Submit(f)
}

// A card whose speed can't be found out gets the effect all the same, after
// some tries.
func TestEffectNoSpeed(t *testing.T) {
	d := openPrograms(t).(*noRead)
	d.Device = &clocked{d.Device, func(shade.Took) shade.Took { return shade.Took{} }}
	p := New(d, 1<<20)
	defer p.Close()
	p.programs.speed.runs = speedMost - 10 // a second is enough to wait
	c := newCanvas(t, p, 300, 200)
	defer c.Close()
	w := newTwin(t, longLoop)
	w.onCard(t, c)
	p.mu.Lock()
	s := p.programs.speed
	p.mu.Unlock()
	if s.known != 0 || s.runs != speedMost {
		t.Errorf("the card has the effect after %d runs, and has said the time of %d", s.runs, s.known)
	}
	w.step()
	w.draw(t, c)
	w.compare(t, c, 2)
}

// seem has the card look as if a unit of work took it so long.
func seem(p *Painter, unit float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.programs.speed.unit = unit
}

// left returns how many pixels were left out of effects when that was last
// counted.
func left(p *Painter) (n int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for x := range p.programs.all {
		if x.program != nil {
			n += x.program.Took().Short
		}
	}
	return n
}

// uneven takes 20 turns, and once it is on so many for four pixels. That is a
// lot for the processor, so it is only on when the card has the effect.
func uneven(turns int) []effect.Layer {
	return []effect.Layer{{Source: fmt.Sprintf(`
uniform float on;
void mainImage(out vec4 c, in vec2 p) {
	bool inside = on > 0.5 && distance(p, iResolution.xy * 0.5) < 1.0;
	float x = 0.0;
	for (int i = 0; i < %[1]d; i++) {
		if (i >= 20 && !inside) break;
		x += 1.0;
	}
	c = vec4(x / %[1]d.0, fract(iTime), 0.0, 1.0);
}`, turns)}}
}

// A few pixels may need a lot. They get it, though it takes some frames until
// it is clear that they don't take too long.
func TestEffectUneven(t *testing.T) {
	p := New(openPrograms(t), 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 300, 200)
	defer c.Close()
	w := newTwin(t, uneven(30000))
	w.onCard(t, c)
	// On a slower card that begins with it, the ration is too small for them.
	w.card.Release()
	w.cpu.Reset()
	seem(p, 1e-10)
	w.onCard(t, c)
	_, _ = w.card.Set("on", 1), w.cpu.Set("on", 1)
	frames, good := 0, 0
	for ; good < 5; frames++ { // once they are there, they stay
		w.step()
		w.draw(t, c)
		want := w.cpu.Render(ew, eh)
		n, worst := difference(part(read(t, c), image.Rect(10, 20, 10+ew, 20+eh)), want, 2)
		switch {
		case n == 0:
			good++
		case good > 0 || n > 4 || frames > 30:
			t.Fatalf("frame %d: %d pixels differ, %s", frames, n, worst)
		}
	}
	if t.Logf("after %d frames", frames-good); frames == good {
		t.Error("no pixel was short")
	}
}

// Something else kept the card busy when its speed was found out, so an effect
// has fewer pixels than it could. That is put right later on.
func TestEffectDisturbed(t *testing.T) {
	// Once it is measured, the card is as fast as a good one.
	var fast atomic.Bool
	d := openPrograms(t).(*noRead)
	d.Device = &clocked{d.Device, func(t shade.Took) shade.Took {
		if fast.Load() {
			t.Time = max(t.Time/100, 1)
		}
		return t
	}}
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 300, 200)
	defer c.Close()
	w := newTwin(t, uneven(50000))
	w.onCard(t, c)
	short := func() int {
		w.card.Step(time.Second / 50)
		w.draw(t, c)
		return left(p)
	}
	// The effect begins anew, or it would know better.
	w.card.Release()
	const slow = 1e-10 // no card is thought to be slower
	seem(p, slow)
	fast.Store(true)
	w.onCard(t, c)
	_ = w.card.Set("on", 1)
	for end := time.Now().Add(time.Minute); short() == 0; {
		if time.Now().After(end) {
			t.Fatal("no pixel is short on a card that seems slow")
		}
	}
	p.mu.Lock()
	p.programs.speed.began = time.Now().Add(-speedAgain)
	p.mu.Unlock()
	for end := time.Now().Add(time.Minute); short() > 0; {
		if time.Now().After(end) {
			t.Fatal("pixels are still short")
		}
		if plates(p) == 0 {
			t.Fatal("the processor draws the effect")
		}
	}
	if unit := p.Speed(); unit > slow*0.7 {
		t.Errorf("a unit still takes %v, after %v", unit, slow)
	}
	runtime.KeepAlive(w)
}

// forget clears what is held against programs.
func forget(t *testing.T) {
	f := func() {
		blameMu.Lock()
		defer blameMu.Unlock()
		clear(blamed)
		onTrial = nil
	}
	f()
	t.Cleanup(f)
}

// When the card is lost the effect begins anew with the next one. A program
// that was at work both times isn't given to a card again.
func TestEffectLost(t *testing.T) {
	forget(t)
	w, good := newTwin(t, feedback), newTwin(t, timed)
	for range 2 {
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

// Two effects were on the card when it was lost, and one of them did it. They
// draw in turns afterwards, so that the other one isn't held to account.
func TestEffectSuspects(t *testing.T) {
	forget(t)
	ws := []*twin{newTwin(t, feedback), newTwin(t, timed)}
	on := func(c *Canvas) (on [2]bool) {
		begin(t, c)
		for i, w := range ws {
			w.step()
			n := len(c.ran)
			w.card.Draw(c, gfx.Rect{X: 10, Y: 20, W: ew, H: eh})
			on[i] = len(c.ran) > n
		}
		return on
	}
	// with opens a card and draws until so many of them are on it, for a
	// while and never more. It returns which.
	with := func(want int, lose bool) [2]bool {
		t.Helper()
		d := openPrograms(t)
		loser, ok := d.(*noRead).Device.(interface{ Lose(error) })
		if !ok {
			t.Skip("this device can't be lost")
		}
		p := New(d, 1<<20)
		defer p.Close()
		c := newCanvas(t, p, 300, 200)
		defer c.Close()
		good := time.Time{}
		var first [2]bool
		for start := time.Now(); ; {
			now := on(c)
			n := 0
			for _, on := range now {
				if on {
					n++
				}
			}
			switch {
			case n > want || !good.IsZero() && now != first:
				t.Fatalf("on the card: %v after %v, and %d should be", now, first, want)
			case n == want && good.IsZero():
				good, first = time.Now(), now
			}
			enough := !good.IsZero() && time.Since(good) > 300*time.Millisecond
			if enough && lose {
				loser.Lose(errors.New("on purpose"))
				if _, err := c.End(nil); err == nil {
					t.Fatal("no error")
				}
				return first
			}
			if f, err := c.End(nil); err != nil || !f.Wait(time.Minute) {
				t.Fatal(err)
			}
			if enough {
				return first
			}
			if time.Since(start) > time.Minute {
				t.Fatalf("on the card: %v, and %d should be", now, want)
			}
		}
	}
	with(2, true)
	guilty := with(1, true)
	if left := with(1, false); left == guilty {
		t.Error("the card draws the one that it was lost over twice")
	}
	runtime.KeepAlive(ws)
}

// An effect that rests is no reason for the others to wait, whether its picture
// is the processor's or the card's.
func TestEffectRestsOnTrial(t *testing.T) {
	forget(t)
	rest, play := newTwin(t, feedback), newTwin(t, timed)
	begun := func() (*Painter, *Canvas) {
		p := New(openPrograms(t), 1<<20)
		return p, newCanvas(t, p, 300, 200)
	}
	p, c := begun()
	defer func() { c.Close(); p.Close() }()
	loser, ok := p.dev.(*noRead).Device.(interface{ Lose(error) })
	if !ok {
		t.Skip("this device can't be lost")
	}
	// draw draws both, and returns which of them the card has drawn anew. The
	// frame stays open until the next one.
	open := false
	draw := func() (on [2]bool) {
		t.Helper()
		if open {
			end(t, c)
		}
		begin(t, c)
		open = true
		for i, w := range []*twin{rest, play} {
			n := len(c.ran)
			w.card.Draw(c, gfx.Rect{X: 10, Y: 20, W: ew, H: eh})
			on[i] = len(c.ran) > n
		}
		return on
	}
	until := func(what string, good func() bool) {
		t.Helper()
		for start := time.Now(); !good(); time.Sleep(5 * time.Millisecond) {
			if time.Since(start) > 20*time.Second {
				t.Fatalf("%s: the card never draws it", what)
			}
		}
	}
	both := func() bool {
		rest.step()
		play.step()
		return draw() == [2]bool{true, true}
	}
	until("at first", both)
	loser.Lose(errors.New("on purpose"))
	if _, err := c.End(nil); err == nil {
		t.Fatal("no error")
	}
	c.Close()
	p.Close()
	p, c = begun()
	open = false
	playing := func() bool { play.step(); return draw()[1] }

	rest.step()
	until("beside one of the processor", playing)
	play.card.Release() // isn't seen for a moment
	until("the other one", func() bool { rest.step(); return draw()[0] })
	until("beside one of the card", playing)
	end(t, c)
}

// A loss long after the last one, or after an effect has shown that it is good,
// counts for less than one while it is on trial.
func TestBlame(t *testing.T) {
	now := time.Now()
	card := func() device.Device { return &noRead{} }
	for name, c := range map[string]struct {
		losses []time.Duration
		good   bool // it passes its trial after each
		bad    bool
	}{
		"once":       {[]time.Duration{0}, false, false},
		"on trial":   {[]time.Duration{0, time.Minute}, false, true},
		"unrelated":  {[]time.Duration{0, time.Minute}, true, false},
		"too often":  {[]time.Duration{0, time.Minute, 2 * time.Minute}, true, true},
		"long after": {[]time.Duration{0, time.Hour, 2 * time.Hour}, false, false},
	} {
		forget(t)
		for _, at := range c.losses {
			at := now.Add(at)
			d := card()
			accused(7, d, at)
			accused(7, d, at) // by the Painter of another window
			e := &party{}     // each card makes the programs anew
			if e.has(7); !e.mayDraw() {
				t.Fatalf("%s: nobody else is on trial", name)
			}
			if e.drew(at); c.good {
				e.drew(at.Add(trialTime))
			}
			if e.suspect() == c.good {
				t.Errorf("%s: suspect after the trial: %v", name, !c.good)
			}
		}
		if bad(7) != c.bad {
			t.Errorf("%s: it may draw: %v", name, c.bad)
		}
	}
	// Those on trial take turns, and one that isn't seen any more doesn't keep
	// the others waiting.
	forget(t)
	a, b, c := &party{}, &party{}, &party{}
	a.has(1)
	b.has(2)
	c.has(3)
	d := card()
	accused(1, d, now)
	accused(2, d, now)
	if !a.mayDraw() || b.mayDraw() || !a.mayDraw() || !c.mayDraw() {
		t.Error("the suspects don't take turns")
	}
	a.asked = a.asked.Add(-2 * trialRest)
	if !b.mayDraw() || a.mayDraw() {
		t.Error("the second one has no turn")
	}
	b.drew(now)
	b.drew(now.Add(trialTime))
	if !a.mayDraw() || !b.mayDraw() {
		t.Error("the trial doesn't end")
	}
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
	if n := programs(); n != 6 {
		t.Errorf("%d programs, want two and four of ours", n)
	}
	runtime.KeepAlive(w)
	w = nil
	for end := time.Now().Add(10 * time.Second); plates(p) > 0 || programs() > 4; time.Sleep(time.Millisecond) {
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
