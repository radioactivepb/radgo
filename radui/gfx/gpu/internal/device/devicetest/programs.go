package devicetest

import (
	"image"
	"math"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/internal/shade"
)

// Program makes a program from the language that apps write, and waits for it.
// The test is skipped if the device has no programs.
func Program(t testing.TB, d device.Device, f device.Format, source string, textures ...string) (device.Program, *shade.Program) {
	t.Helper()
	if d.Info().Programs == device.NoPrograms {
		t.Skip("this device has no programs")
	}
	s, err := shade.Compile(source, textures...)
	if err != nil {
		t.Fatal(err)
	}
	code, err := s.Code(int(d.Info().Programs))
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.NewProgram(code, f)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.Done():
	case <-time.After(time.Minute):
		t.Fatal("the program isn't there after a minute")
	}
	if err := p.Err(); err != nil {
		t.Fatal(err)
	}
	return p, s
}

const (
	drawn = `
uniform vec2 shift;
void mainImage(out vec4 c, in vec2 p) {
	c = vec4(fract(p / iResolution.xy + shift), float(int(p.x) % 3) * 0.5, 1.0);
}`
	mixed = `
uniform sampler2D below;
uniform float bright;
void mainImage(out vec4 c, in vec2 p) {
	c = texture(below, p / iResolution.xy * 1.5 - 0.25) * bright + vec4(0.0, 0.0, dFdx(p.x) * 0.125, 0.0);
}`
)

// Each pixel takes a turn more than the one to its left. Loops with a whole
// number are counted in another way than those with a float, and a function can
// end in the middle of one.
var turning = map[string]string{
	"int": `
void mainImage(out vec4 c, in vec2 p) {
	float s = 0.0;
	for (int i = 5; i < 30000; i += 3) {
		if (i >= 5 + 3 * int(p.x)) break;
		s += 1.0 / 255.0;
	}
	c = vec4(s, 1.0, 1.0, 1.0);
}`,
	"float": `
void mainImage(out vec4 c, in vec2 p) {
	float s = 0.0;
	for (float i = 0.0; i < 10000.0; i++) {
		if (i >= floor(p.x)) break;
		s += 1.0 / 255.0;
	}
	c = vec4(s, 1.0, 1.0, 1.0);
}`,
	"function": `
float f(float x) {
	float s = 0.0;
	for (int i = 0; i < 10000; i++) {
		if (i >= int(x)) return s;
		s += 1.0 / 255.0;
	}
	return 1.0;
}
void mainImage(out vec4 c, in vec2 p) { c = vec4(f(p.x), 1.0, 1.0, 1.0); }`,
	"inside": `
void mainImage(out vec4 c, in vec2 p) {
	float s = 0.0;
	for (int i = 0; i < 100; i++) {
		if (i >= int(p.x)) break;
		float x = p.y;
		for (int k = 0; k < 1000; k++) x = fract(x * 1.37 + 0.11);
		s += x < 0.0 ? 1.0 : 1.0 / 255.0;
	}
	c = vec4(s, 1.0, 1.0, 1.0);
}`,
}

// Rations draws with a program that has a ration which is enough for some
// pixels only.
func Rations(t *testing.T, open func(testing.TB) device.Device) {
	d := open(t)
	for name, source := range turning {
		t.Run(name, func(t *testing.T) { rations(t, d, source, name == "inside") })
	}
	t.Run("all", func(t *testing.T) { allTurns(t, d) })
	t.Run("ends", func(t *testing.T) { ends(t, d) })
}

// ends compares loops that an if at their beginning ends with the processor's: the
// card's version has that in the loop's own condition where it can.
func ends(t *testing.T, d device.Device) {
	for _, source := range []string{
		"for (int i = 0; i < 20000; i++) { if (i >= n) break; s++; }",
		"for (int i = 3; i < 20000; i += 4) { if (i > n) break; s++; }",
		"for (int i = -5; i <= 20000; i += 2) { if (n * 2 - 9 <= i) break; s += 2; }",
		"for (int i = 0; i < 20000; i++) { if (n < i) break; s++; if (s > 7) break; }",
		"for (int i = 0; i < 20000; i++) { if (i >= n) break; s++; if (i == 2) n = 6; }",
		"int i; for (i = 2; i < 20000; i++) { if (i >= n) break; s++; } s += i * 20;",
		"for (int i = 0; i < 20000; i++) { if (i > n + 0x7ffffff0 && n > 4) break; s++; if (s > 30) break; }",
		"for (int i = 0; i < 20000; i++) { if (i > (n > 15 ? n : 0x7fffffff)) break; s++; if (s > 40) break; }",
		"n += 0x7fffffff - 30; for (int i = 0; i < 20000; i++) { if (i > n) break; s++; if (s > 9) break; }",
	} {
		source = "void mainImage(out vec4 c, in vec2 p) {\nint n = int(p.x) - 4, s = 0;\n" + source + "\nc = vec4(float(s & 255) / 255.0, float(s >> 8) / 255.0, 0.0, 1.0);\n}"
		p, code := Program(t, d, device.BGRA8, source)
		if !code.Work().Counted {
			t.Fatalf("loops aren't counted in %s", source)
		}
		const w, h = 40, 2
		target := Texture(t, d, device.BGRA8, w, h, true)
		set := &shade.Set{}
		block := code.Block(nil, set, w, h)
		ration := code.Work().Most
		shade.Limit(block, ration)
		f := Frame(t, d)
		f.Run(device.Run{Program: p, Target: target, Load: device.Clear, Ration: ration, Block: f.Block(block), Size: 4 * len(block)})
		Submit(t, d, f)
		got := make([]byte, 4*w*h)
		if err := d.Read(target, image.Rect(0, 0, w, h), got, 4*w); err != nil {
			t.Fatal(err)
		}
		want := onCPU(t, code, set, w, h, false).Bytes
		for i := 0; i < len(got); i += 4 {
			if got[i+2] != want[i] || got[i+1] != want[i+1] || got[i+3] != want[i+3] {
				t.Errorf("the pixel at %d is %v (BGRA), not %v (RGBA): %s", i/4%w, got[i:i+4], want[i:i+4], source)
				break
			}
		}
	}
}

// allTurns draws with a program whose loops run to their ends, for which a ration
// of the most that it can take is just enough.
func allTurns(t *testing.T, d device.Device) {
	for _, source := range []string{`
void mainImage(out vec4 c, in vec2 p) {
	float x = p.x * 0.01;
	for (int i = 0; i < 3000; i++) x = fract(x * 1.37 + 0.11);
	c = vec4(x < 0.0 ? 0.0 : 1.0);
}`, `
void mainImage(out vec4 c, in vec2 p) {
	float x = p.x * 0.01;
	for (float i = 0.0; i < 3000.0; i++) x = fract(x * 1.37 + 0.11);
	c = vec4(x < 0.0 ? 0.0 : 1.0);
}`, `
void mainImage(out vec4 c, in vec2 p) {
	float x = p.x * 0.01;
	for (int k = 0; k < 9; k++) for (int i = 0; i < 300; i++) x = fract(x * 1.37 + 0.11);
	c = vec4(x < 0.0 ? 0.0 : 1.0);
}`} {
		p, code := Program(t, d, device.BGRA8, source)
		const w, h = 16, 4
		target := Texture(t, d, device.BGRA8, w, h, true)
		block := code.Block(nil, &shade.Set{}, w, h)
		ration := code.Work().Most
		shade.Limit(block, ration)
		f := Frame(t, d)
		f.Run(device.Run{Program: p, Target: target, Load: device.Clear, Ration: ration, Block: f.Block(block), Size: 4 * len(block)})
		Submit(t, d, f)
		got := make([]byte, 4*w*h)
		if err := d.Read(target, image.Rect(0, 0, w, h), got, 4*w); err != nil {
			t.Fatal(err)
		}
		for i, b := range got {
			if b != 255 {
				t.Fatalf("byte %d is %d with all that the program can take, %d:%s", i, b, ration, source)
			}
		}
	}
}

func rations(t *testing.T, d device.Device, source string, inside bool) {
	p, code := Program(t, d, device.BGRA8, source)
	const w, h = 40, 6
	target := Texture(t, d, device.BGRA8, w, h, true)
	turn := code.Work().Most / 10000
	if inside {
		turn = code.Work().Most / 100
	}
	count := 0
	for _, c := range []struct {
		name string
		load device.Load
		left [4]byte
		half bool
	}{
		{"clear", device.Clear, [4]byte{}, true}, {"enough", device.Clear, [4]byte{}, false},
		{"keep", device.Keep, [4]byte{1, 2, 3, 4}, true},
	} {
		block := code.Block(nil, &shade.Set{}, w, h)
		ration := code.Work().Most + 1
		if c.half {
			ration = turn*20 + turn/2
		}
		shade.Limit(block, ration)
		draw := func() device.Ticket {
			f := Frame(t, d)
			f.Pass(target, device.Clear, [4]float32{3. / 255, 2. / 255, 1. / 255, 4. / 255})
			f.Run(device.Run{Program: p, Target: target, Load: c.load, Ration: ration, Block: f.Block(block), Size: 4 * len(block)})
			return Submit(t, d, f)
		}
		draw()
		got := make([]byte, 4*w*h)
		if err := d.Read(target, image.Rect(0, 0, w, h), got, 4*w); err != nil {
			t.Fatal(err)
		}
		short := 0
		for i := range w * h {
			want := [4]byte{255, 255, byte(i % w), 255}
			if [4]byte(got[4*i:]) != want {
				if want = c.left; c.half && i%w >= 20 {
					short++
				}
			}
			if [4]byte(got[4*i:]) != want {
				t.Fatalf("%s: the pixel at %d, %d is %v, not %v", c.name, i%w, i/w, got[4*i:][:4], want)
			}
		}
		if c.half && short < w*h/3 || !c.half && short != 0 {
			t.Errorf("%s: %d pixels are as before", c.name, short)
		}
		for until := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			// One with another ration is late, of the case before.
			if took := p.Took(); took.Count > count && took.Ration == ration {
				if count = took.Count; took.Short != short || took.Pixels != w*h {
					t.Errorf("%s: %+v, and %d pixels are as before", c.name, took, short)
				}
				break
			}
			if time.Now().After(until) {
				t.Fatal("nobody says how long it took")
			}
			// A card doesn't know the time of each: on virtual Macs one in
			// forty has none.
			draw().Wait(time.Minute)
		}
	}
	f := Frame(t, d)
	block := code.Block(nil, &shade.Set{}, w, h)
	f.Run(device.Run{Program: p, Target: target, Load: device.Discard, Ration: 5, Block: f.Block(block), Size: 4 * len(block)})
	if _, err := d.Submit(f); err == nil {
		t.Error("pixels may stay as they were, and nobody says how that is")
	}
}

func numbers(v ...float32) (b []uint32) {
	for _, v := range v {
		b = append(b, math.Float32bits(v))
	}
	return b
}

// onCPU draws a program as package shade does.
func onCPU(t testing.TB, p *shade.Program, s *shade.Set, w, h int, float bool) *shade.Texture {
	t.Helper()
	c, err := p.CPU()
	if err != nil {
		t.Fatal(err)
	}
	x := &shade.Texture{W: w, H: h}
	if float {
		x.Floats = make([]float32, 4*w*h)
	} else {
		x.Bytes = make([]byte, 4*w*h)
	}
	k := c.Start(s, w, h).Worker(nil)
	for y := 0; y < h; y += 2 {
		k.Rows(y, x.PutRow)
	}
	return x
}

// Programs draws with one program on a texture of floats and from that
// with another on one of bytes, and compares it with the CPU's.
func Programs(t *testing.T, open func(testing.TB) device.Device) {
	d := open(t)
	one, oneCode := Program(t, d, device.RGBA16F, drawn)
	two, twoCode := Program(t, d, device.BGRA8, mixed, "below")
	const w, h = 48, 30
	middle := Texture(t, d, device.RGBA16F, w, h, true)
	shown := Texture(t, d, device.BGRA8, w, h, true)
	for i, repeat := range []uint32{0, 1, 1} {
		set := &shade.Set{Values: map[string][]uint32{
			"iResolution": numbers(w, h, 1), "shift": numbers(0.25, float32(i)*0.125), "bright": numbers(0.75),
		}, Textures: map[string]*shade.Texture{}}
		f := Frame(t, d)
		device.Add(&f.Paints, uint32(1)) // so that the blocks have to look for their place
		for _, r := range []struct {
			by   device.Program
			code *shade.Program
			to   device.Texture
			from []device.Texture
		}{{one, oneCode, middle, nil}, {two, twoCode, shown, []device.Texture{middle}}} {
			words := r.code.Block(nil, set, w, h)
			f.Run(device.Run{Program: r.by, Target: r.to, Textures: r.from, Repeat: repeat, Block: f.Block(words), Size: 4 * len(words)})
		}
		Submit(t, d, f)
		x := onCPU(t, oneCode, set, w, h, true)
		x.Repeat = repeat != 0
		set.Textures["below"] = x
		want := onCPU(t, twoCode, set, w, h, false)
		got := make([]byte, 4*w*h)
		if err := d.Read(shown, image.Rect(0, 0, w, h), got, 4*w); err != nil {
			t.Fatal(err)
		}
		for i := range w * h {
			for k, j := range [4]int{2, 1, 0, 3} {
				if a, b := int(got[4*i+j]), int(want.Bytes[4*i+k]); a-b > 2 || b-a > 2 {
					t.Fatalf("repeat %d: channel %d at %d, %d is %d, not %d", repeat, k, i%w, i/w, a, b)
				}
			}
		}
	}
	// The times come with a later frame.
	for until := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if took := one.Took(); took.Time > 0 && took.Pixels == w*h {
			if took.Time > 10*time.Second || took.Short != 0 {
				t.Errorf("a small picture: %+v", took)
			}
			break
		}
		if time.Now().After(until) {
			t.Error("nobody says how long a program takes")
			break
		}
		Submit(t, d, Frame(t, d)).Wait(time.Minute)
	}

	// What makes no sense is refused, and the device goes on.
	words := oneCode.Block(nil, &shade.Set{}, w, h)
	other := Texture(t, d, device.RGBA16F, w, h, false)
	for name, change := range map[string]func(*device.Run){
		"no program":     func(r *device.Run) { r.Program = nil },
		"format":         func(r *device.Run) { r.Target = shown },
		"no target":      func(r *device.Run) { r.Target = other },
		"reads target":   func(r *device.Run) { r.Textures = []device.Texture{middle} },
		"no texture":     func(r *device.Run) { r.Textures = []device.Texture{nil} },
		"block":          func(r *device.Run) { r.Block = 1 << 20 },
		"negative block": func(r *device.Run) { r.Block = -256 },
		"no block":       func(r *device.Run) { r.Size = 0 },
		"large block":    func(r *device.Run) { r.Size = 1 << 20 },
		"many textures":  func(r *device.Run) { r.Textures = make([]device.Texture, 17) },
	} {
		f := Frame(t, d)
		r := device.Run{Program: one, Target: middle, Block: f.Block(words), Size: 4 * len(words)}
		change(&r)
		f.Run(r)
		if _, err := d.Submit(f); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	// Freed while the card may be at work with it.
	f := Frame(t, d)
	f.Run(device.Run{Program: one, Target: middle, Block: f.Block(words), Size: 4 * len(words)})
	Submit(t, d, f)
	one.Free()
	one.Free()
	f = Frame(t, d)
	f.Run(device.Run{Program: one, Target: middle, Block: f.Block(words), Size: 4 * len(words)})
	if _, err := d.Submit(f); err == nil {
		t.Error("a freed program is taken")
	}
	two.Free()
	if err := d.Err(); err != nil {
		t.Fatal(err)
	}
}
