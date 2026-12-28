package effect

import (
	"image"
	"image/png"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/internal/shade"
)

// visuals are written as people write them, to see that such programs work.
var visuals = map[string][]Layer{
	"bars": {{Source: `
uniform sampler2D spectrum;
vec3 hue(float h) { return clamp(abs(mod(h * 6.0 + vec3(0.0, 4.0, 2.0), 6.0) - 3.0) - 1.0, 0.0, 1.0); }
void mainImage(out vec4 fragColor, in vec2 fragCoord) {
	const float bars = 32.0;
	vec2 uv = fragCoord / iResolution.xy;
	float n = floor(uv.x * bars);
	float level = texture(spectrum, vec2((n + 0.5) / bars, 0.5)).r;
	float inside = step(0.1, fract(uv.x * bars)) * step(uv.y, level) * step(0.2, fract(uv.y * 24.0));
	vec3 col = hue(0.6 - uv.y * 0.6) * inside;
	col += 0.06 * vec3(0.3, 0.4, 1.0) * (1.0 - uv.y);
	fragColor = vec4(col, 1.0);
}`}},
	"warp": {{Name: "trail", Float: true, Source: `
uniform sampler2D spectrum;
void mainImage(out vec4 c, in vec2 p) {
	vec2 uv = p / iResolution.xy - 0.5;
	float bass = texture(spectrum, vec2(0.05, 0.5)).r;
	float r = length(uv);
	float turn = 0.03 * sin(iTime * 0.7) + 0.02 * r;
	mat2 m = mat2(cos(turn), sin(turn), -sin(turn), cos(turn));
	vec3 old = texture(trail, m * uv * (0.985 - 0.02 * bass) + 0.5).rgb * 0.965;
	uv.x *= iResolution.x / iResolution.y;
	float a = atan(uv.y, uv.x);
	float wave = texture(spectrum, vec2(abs(a) / 3.14159, 0.5)).r;
	float ring = smoothstep(0.012, 0.0, abs(length(uv) - 0.18 - 0.16 * wave));
	vec3 ink = 0.5 + 0.5 * cos(iTime + a + vec3(0, 2, 4));
	c = vec4(old + ring * ink, 1.0);
}`}, {Source: `
void mainImage(out vec4 c, in vec2 p) {
	vec3 v = texture(trail, p / iResolution.xy).rgb;
	c = vec4(1.0 - exp(-v * 1.6), 1.0);
}`}},
	"tunnel": {{Source: `
#define PI 3.14159265
void mainImage(out vec4 fragColor, in vec2 fragCoord) {
	vec2 p = (2.0 * fragCoord - iResolution.xy) / iResolution.y;
	float r = pow(pow(abs(p.x), 4.0) + pow(abs(p.y), 4.0), 0.25);
	vec2 q = vec2(0.4 / r + iTime * 0.5, atan(p.y, p.x) / PI * 4.0);
	vec2 cell = fract(q * 2.0) - 0.5;
	float line = smoothstep(0.06, 0.0, abs(max(abs(cell.x), abs(cell.y)) - 0.44));
	vec3 col = mix(vec3(0.03, 0.05, 0.15), vec3(0.2, 0.9, 1.0), line);
	fragColor = vec4(col * min(r * 1.3, 1.0), 1.0);
}`}},
	"march": {{Source: `
mat2 rot(float a) { float s = sin(a), c = cos(a); return mat2(c, -s, s, c); }
float map(vec3 p) {
	p.xz *= rot(iTime * 0.6);
	p.xy *= rot(iTime * 0.4);
	vec3 q = abs(p) - 0.7;
	float box = length(max(q, 0.0)) + min(max(q.x, max(q.y, q.z)), 0.0) - 0.08;
	return max(box, 0.95 - length(p));
}
vec3 normal(vec3 p) {
	vec2 e = vec2(0.002, 0);
	return normalize(vec3(map(p + e.xyy) - map(p - e.xyy), map(p + e.yxy) - map(p - e.yxy), map(p + e.yyx) - map(p - e.yyx)));
}
void mainImage(out vec4 fragColor, in vec2 fragCoord) {
	vec2 uv = (fragCoord - 0.5 * iResolution.xy) / iResolution.y;
	vec3 ro = vec3(0, 0, -3), rd = normalize(vec3(uv, 1.1));
	float t = 0.0;
	int i;
	for (i = 0; i < 64; i++) {
		float d = map(ro + rd * t);
		if (d < 0.002 || t > 6.0) break;
		t += d;
	}
	vec3 col = mix(vec3(0.02, 0.02, 0.06), vec3(0.12, 0.05, 0.2), uv.y + 0.5);
	if (t < 6.0) {
		vec3 n = normal(ro + rd * t);
		float light = max(dot(n, normalize(vec3(0.6, 0.8, -0.7))), 0.0);
		col = (0.15 + 0.85 * light) * (0.55 + 0.45 * n);
		col += pow(max(dot(reflect(rd, n), normalize(vec3(0.6, 0.8, -0.7))), 0.0), 24.0);
	}
	fragColor = vec4(sqrt(col), 1.0);
}`}},
	"clouds": {{Source: `
float hash(vec2 p) { return fract(sin(dot(p, vec2(12.9898, 78.233))) * 43758.5453); }
float noise(vec2 p) {
	vec2 i = floor(p), f = fract(p);
	f = f * f * (3.0 - 2.0 * f);
	return mix(mix(hash(i), hash(i + vec2(1, 0)), f.x), mix(hash(i + vec2(0, 1)), hash(i + 1.0), f.x), f.y);
}
float fbm(vec2 p) {
	float v = 0.0, a = 0.5;
	for (int i = 0; i < 5; ++i, a *= 0.5) { v += a * noise(p); p = p * 2.03 + 17.0; }
	return v;
}
void mainImage(out vec4 fragColor, in vec2 fragCoord) {
	vec2 p = fragCoord / iResolution.y * 3.0;
	vec2 q = vec2(fbm(p + iTime * 0.1), fbm(p + 5.2));
	float f = fbm(p + 3.0 * q);
	fragColor = vec4(mix(mix(vec3(0.05, 0.1, 0.3), vec3(0.9, 0.5, 0.2), f), vec3(1.0, 0.95, 0.8), q.x * q.x), 1.0);
}`}},
	// The Game of Life, which goes wrong at the first pixel that is off.
	"life": {{Name: "cells", Repeat: true, Size: image.Pt(64, 64), Source: `
int alive(ivec2 p) { return texelFetch(cells, (p + 64) % 64, 0).r > 0.5 ? 1 : 0; }
void mainImage(out vec4 c, in vec2 at) {
	ivec2 p = ivec2(at);
	if (iFrame == 0) {
		const ivec2 glider[5] = ivec2[](ivec2(1, 0), ivec2(2, 1), ivec2(0, 2), ivec2(1, 2), ivec2(2, 2));
		c = vec4(0);
		for (int i = 0; i < glider.length(); i++) if (p == glider[i] + 10) c = vec4(1);
		return;
	}
	int n = -alive(p);
	for (int y = -1; y <= 1; y++) for (int x = -1; x <= 1; x++) n += alive(p + ivec2(x, y));
	c = vec4(n == 3 || (n == 2 && alive(p) == 1));
}`}, {Source: `
void mainImage(out vec4 c, in vec2 p) { c = texelFetch(cells, ivec2(p / iResolution.xy * 64.0), 0); }`}},
}

func play(t testing.TB, name string, w, h, frames int) *Effect {
	e := must(t, visuals[name]...)
	spectrum := make([]float32, 64)
	for i := range frames {
		for k := range spectrum {
			spectrum[k] = float32(math.Abs(math.Sin(float64(k)*0.4+float64(i)*0.13)) * (1 - float64(k)/90))
		}
		if e.uniforms["spectrum"].Name != "" {
			if err := e.SetData("spectrum", spectrum); err != nil {
				t.Fatal(err)
			}
		}
		e.Step(time.Second / 60)
		e.Render(w, h)
	}
	return e
}

// Each visual draws something, and the same again. With EFFECT_PICTURES set to
// a folder, the pictures go there to be looked at.
func TestVisuals(t *testing.T) {
	folder := os.Getenv("EFFECT_PICTURES")
	for name := range visuals {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w, h, frames := 96, 54, 12
			if folder != "" {
				w, h, frames = 640, 360, 90
			}
			s := play(t, name, w, h, frames).shown
			again := play(t, name, w, h, frames).shown
			seen := map[[4]byte]bool{}
			for y := range h {
				for x := range w {
					a, b := at(s, x, y), at(again, x, y)
					if a != b {
						t.Fatalf("%d,%d: %v, then %v", x, y, a, b)
					}
					seen[[4]byte{a.R, a.G, a.B, a.A}] = true
				}
			}
			if len(seen) < 2 {
				t.Error("one colour all over")
			}
			if folder == "" {
				return
			}
			m := image.NewRGBA(image.Rect(0, 0, w, h))
			for y := range h {
				for x := range w {
					m.SetRGBA(x, y, at(s, x, y))
				}
			}
			f, err := os.Create(filepath.Join(folder, name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := png.Encode(f, m); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestKeep saves the layers of the visuals for shade.Program.Keep.
func TestKeep(t *testing.T) {
	if os.Getenv("SHADE_CASES") == "" {
		t.Skip("SHADE_CASES isn't set")
	}
	for _, name := range slices.Sorted(maps.Keys(visuals)) {
		layers := visuals[name]
		e := play(t, name, 160, 90, 20)
		var names []string
		for _, l := range layers {
			if l.Name != "" {
				names = append(names, l.Name)
			}
		}
		for i, l := range e.layers {
			p, err := shade.Compile(layers[i].Source, names...)
			if err != nil {
				t.Fatal(err)
			}
			w, h := l.last.W, l.last.H
			e.value("iResolution", float64(w), float64(h), 1)
			picture := make([][4]float32, w*h)
			worker := l.code.Start(&e.set, w, h).Worker(nil)
			for y := 0; y < h; y += 2 {
				worker.Rows(y, func(x, y, n int, c *[4][]float32) {
					for i := range n {
						picture[y*w+x+i] = [4]float32{c[0][i], c[1][i], c[2][i], c[3][i]}
					}
				})
			}
			if err := p.Keep("// "+name+"\n"+l.Source, &e.set, w, h, picture); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// A glider moves by one cell in four frames.
func TestLife(t *testing.T) {
	s := play(t, "life", 64, 64, 1+4*7).shown
	n := 0
	for _, p := range []image.Point{{1, 0}, {2, 1}, {0, 2}, {1, 2}, {2, 2}} {
		if at(s, p.X+17, 63-(p.Y+17)).R != 255 {
			t.Errorf("%v isn't alive", p)
		}
	}
	for y := range 64 {
		for x := range 64 {
			if at(s, x, y).R != 0 {
				n++
			}
		}
	}
	if n != 5 {
		t.Errorf("%d cells are alive, not 5", n)
	}
}

func BenchmarkVisuals(b *testing.B) {
	for _, name := range []string{"bars", "warp", "tunnel", "clouds", "march"} {
		b.Run(name, func(b *testing.B) {
			e := play(b, name, 640, 360, 30)
			b.ReportAllocs()
			for b.Loop() {
				e.Step(time.Second / 60)
				e.Render(640, 360)
			}
		})
	}
}
