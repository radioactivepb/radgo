package shade

import "testing"

const plasma = `void mainImage(out vec4 c, in vec2 p) { vec2 uv = p / iResolution.xy; vec3 col = 0.5 + 0.5 * cos(iTime + uv.xyx + vec3(0, 2, 4)); c = vec4(col, 1.0); }`
const warp = `uniform float bass;
void mainImage(out vec4 color, in vec2 pos) {
 vec2 uv = pos / iResolution.xy; vec2 q = uv - 0.5;
 float a = 0.02 * sin(iTime) + 0.05 * length(q); mat2 r = mat2(cos(a), sin(a), -sin(a), cos(a));
 vec2 z = r * q * (0.985 - 0.02 * bass) + 0.5;
 z += 0.003 * vec2(sin(uv.y * 20.0 + iTime), cos(uv.x * 17.0 - iTime));
 vec3 old = texture(canvas, z).rgb * 0.97;
 float y = 0.5 + 0.3 * texture(wave, vec2(uv.x, 0.5)).r;
 float line = smoothstep(0.01, 0.0, abs(uv.y - y));
 color = vec4(old + line * (0.5 + 0.5 * cos(iTime + vec3(0, 2, 4))), 1.0);
}`
const clouds = `float hash(vec2 p) { return fract(sin(dot(p, vec2(127.1, 311.7))) * 43758.5453); }
float noise(vec2 p) { vec2 i = floor(p), f = fract(p); f = f * f * (3.0 - 2.0 * f);
 return mix(mix(hash(i), hash(i + vec2(1, 0)), f.x), mix(hash(i + vec2(0, 1)), hash(i + vec2(1, 1)), f.x), f.y); }
float fbm(vec2 p) { float s = 0.0, a = 0.5; for (int i = 0; i < 5; i++) { s += a * noise(p); p = p * 2.03 + 1.7; a *= 0.5; } return s; }
void mainImage(out vec4 c, in vec2 p) { vec2 uv = p / iResolution.y * 3.0; float a = fbm(uv + iTime * 0.1), b = fbm(uv + a * 2.0); c = vec4(mix(vec3(0.1, 0.2, 0.4), vec3(1.0), b), 1.0); }`
const march = `float map(vec3 p) { vec3 q = mod(p + 2.0, 4.0) - 2.0; return min(length(q) - 1.0, p.y + 1.5); }
vec3 normal(vec3 p) { vec2 e = vec2(0.001, 0); return normalize(vec3(map(p + e.xyy) - map(p - e.xyy), map(p + e.yxy) - map(p - e.yxy), map(p + e.yyx) - map(p - e.yyx))); }
void mainImage(out vec4 c, in vec2 p) { vec2 uv = (2.0 * p - iResolution.xy) / iResolution.y; vec3 o = vec3(0, 1, iTime), d = normalize(vec3(uv, 1.5)); float t = 0.0; bool hit = false;
 for (int i = 0; i < 80; i++) { float h = map(o + d * t); if (h < 0.001 * t) { hit = true; break; } t += h; if (t > 40.0) break; }
 vec3 col = vec3(0.6, 0.7, 0.9); if (hit) { vec3 q = o + d * t, n = normal(q); col = mix(vec3(0.9, 0.5, 0.3) * max(dot(n, normalize(vec3(1, 2, -1))), 0.1), col, 1.0 - exp(-0.002 * t * t)); } c = vec4(sqrt(col), 1.0); }`

func bench(b *testing.B, src string) {
	const w, h = 320, 180
	set := &Set{Values: map[string][]uint32{"iResolution": {bits(w), bits(h), bits(1)}, "iTime": {bits(1)}},
		Textures: map[string]*Texture{"canvas": {W: w, H: h, Floats: make([]float32, 4*w*h)}, "wave": {W: 512, H: 1, Floats: make([]float32, 512), One: true}}}
	p, err := Compile(src, "canvas", "wave")
	if err != nil {
		b.Fatal(err)
	}
	c, err := p.CPU()
	if err != nil {
		b.Fatal(err)
	}
	wk := c.Start(set, w, h).Worker(nil)
	for b.Loop() {
		for y := 0; y < h; y += 2 {
			wk.Rows(y, func(int, int, int, *[4][]float32) {})
		}
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/(w*h), "ns/pixel")
	b.ReportMetric(float64(len(c.code)), "instr")
	b.ReportMetric(float64(c.Cost), "cost")
	b.ReportMetric(float64(c.regs), "regs")
}
func BenchmarkPlasma(b *testing.B) { bench(b, plasma) }
func BenchmarkWarp(b *testing.B)   { bench(b, warp) }
func BenchmarkClouds(b *testing.B) { bench(b, clouds) }
func BenchmarkMarch(b *testing.B)  { bench(b, march) }
func BenchmarkCompile(b *testing.B) {
	for b.Loop() {
		p, _ := Compile(march)
		p.CPU()
	}
}
