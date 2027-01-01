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
		took, pixels := one.Took()
		if took > 0 && pixels == w*h {
			if took > 10*time.Second {
				t.Errorf("a small picture took %v", took)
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
