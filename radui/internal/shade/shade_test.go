package shade

import (
	"math"
	"strings"
	"testing"
)

// draw returns the colours of a picture, the top row first.
func draw(t testing.TB, src string, w, h int, s *Set) [][4]float32 {
	t.Helper()
	var names []string
	if s == nil {
		s = &Set{}
	}
	for n := range s.Textures {
		names = append(names, n)
	}
	p, err := Compile(src, names...)
	if err != nil {
		t.Fatalf("%v\n%s", err, src)
	}
	c, err := p.CPU()
	if err != nil {
		t.Fatalf("%v\n%s", err, src)
	}
	out := make([][4]float32, w*h)
	wk := c.Start(s, w, h).Worker(nil)
	for y := 0; y < h; y += 2 {
		wk.Rows(y, func(x, y, n int, c *[4][]float32) {
			for i := range n {
				out[y*w+x+i] = [4]float32{c[0][i], c[1][i], c[2][i], c[3][i]}
			}
		})
	}
	outputs(t, p, src)
	if err := p.Keep(src, s, w, h, out); err != nil {
		t.Fatal(err)
	}
	return out
}

// Values of expressions. x is 3.0, n is 3, and both are only known when the
// effect runs, so that nothing is worked out before. Each expression is also
// tried with the numbers in their place.
func TestValues(t *testing.T) {
	const pi = math.Pi
	for _, c := range []struct {
		expr string
		want []float64
	}{
		{"x + 1.0", []float64{4}},
		{"x + 1", []float64{4}},
		{"1 - x * 2.0", []float64{-5}},
		{"n / 2", []float64{1}},
		{"-n / 2", []float64{-1}},
		{"-n % 2", []float64{-1}},
		{"n / (n - 3)", []float64{0}},
		{"n << 2 | 1", []float64{13}},
		{"~n", []float64{-4}},
		{"uint(n) - 4u > 5u ? 1 : 2", []float64{1}},
		{"int(-x - 0.7)", []float64{-3}},
		{"int(x * 1e20)", []float64{math.MaxInt32}},
		{"uint(-x)", []float64{0}},
		{"float(n == 3 && x < 4.0)", []float64{1}},
		{"float(n == 3 ^^ x < 4.0)", []float64{0}},
		{"mod(-x, 5.0)", []float64{2}},
		{"mod(vec2(x, -1.0), 2.0)", []float64{1, 1}},
		{"vec3(x, 1, 2).zyx", []float64{2, 1, 3}},
		{"vec4(vec2(x), 1.0, 2.0).wzxx", []float64{2, 1, 3, 3}},
		{"vec2(vec3(x, 4, 5))", []float64{3, 4}},
		{"x.xx * vec2(1, 2)", []float64{3, 6}},
		{"mat2(1, 2, x, 4) * vec2(1, 10)", []float64{31, 42}},
		{"vec2(1, 10) * mat2(1, 2, x, 4)", []float64{21, 43}},
		{"(mat2(1, 2, x, 4) * mat2(5, 6, 7, 8))[1]", []float64{31, 46}},
		{"mat2(1, 2, x, 4)[n - 2]", []float64{3, 4}},
		{"mat3(x)[1]", []float64{0, 3, 0}},
		{"mat3(mat2(1, 2, x, 4))[2]", []float64{0, 0, 1}},
		{"transpose(mat2(1, 2, x, 4))[0]", []float64{1, 3}},
		{"inverse(mat2(1, 2, x, 4)) * (mat2(1, 2, x, 4) * vec2(5, 6))", []float64{5, 6}},
		{"inverse(mat3(1, 2, x, 0, 1, 4, 5, 6, 0)) * (mat3(1, 2, x, 0, 1, 4, 5, 6, 0) * vec3(5, 6, 7))", []float64{5, 6, 7}},
		{"inverse(mat4(1,2,x,4, 0,1,4,2, 5,6,0,1, 2,2,1,3)) * (mat4(1,2,x,4, 0,1,4,2, 5,6,0,1, 2,2,1,3) * vec4(5, 6, 7, 8))", []float64{5, 6, 7, 8}},
		{"determinant(mat3(1, 2, x, 0, 1, 4, 5, 6, 0))", []float64{1}},
		{"determinant(mat4(2,0,0,0, 0,x,0,0, 0,0,5,0, 1,2,3,7))", []float64{210}},
		{"outerProduct(vec2(1, 2), vec2(x, 4))[1]", []float64{4, 8}},
		{"sin(x)", []float64{math.Sin(3)}},
		{"cos(x)", []float64{math.Cos(3)}},
		{"tan(x)", []float64{math.Tan(3)}},
		{"asin(x / 4.0)", []float64{math.Asin(.75)}},
		{"acos(-x / 4.0)", []float64{math.Acos(-.75)}},
		{"atan(x)", []float64{math.Atan(3)}},
		{"atan(vec4(x, -x, x, -x), vec4(1, 1, -1, -1))", []float64{math.Atan2(3, 1), math.Atan2(-3, 1), math.Atan2(3, -1), math.Atan2(-3, -1)}},
		{"atan(x - 3.0, -1.0)", []float64{pi}},
		{"sinh(x)", []float64{math.Sinh(3)}},
		{"cosh(x)", []float64{math.Cosh(3)}},
		{"tanh(vec2(x, x - 3.0))", []float64{math.Tanh(3), 0}},
		{"asinh(x)", []float64{math.Asinh(3)}},
		{"acosh(x)", []float64{math.Acosh(3)}},
		{"atanh(x / 4.0)", []float64{math.Atanh(.75)}},
		{"exp(x)", []float64{math.Exp(3)}},
		{"log(x)", []float64{math.Log(3)}},
		{"exp2(x)", []float64{8}},
		{"log2(x)", []float64{math.Log2(3)}},
		{"pow(x, 2.5)", []float64{math.Pow(3, 2.5)}},
		{"sqrt(x)", []float64{math.Sqrt(3)}},
		{"inversesqrt(x)", []float64{1 / math.Sqrt(3)}},
		{"sign(vec3(-x, x, x - 3.0))", []float64{-1, 1, 0}},
		{"abs(-n)", []float64{3}},
		{"floor(-x / 2.0)", []float64{-2}},
		{"ceil(-x / 2.0)", []float64{-1}},
		{"trunc(-x / 2.0)", []float64{-1}},
		{"round(x / 2.0 + 0.2)", []float64{2}},
		{"fract(-x / 2.0)", []float64{.5}},
		{"min(vec2(x, 1.0), 2.0)", []float64{2, 1}},
		{"max(n, 5)", []float64{5}},
		{"clamp(n, 0, 2)", []float64{2}},
		{"clamp(x, 0.0, 1.0)", []float64{1}},
		{"mix(x, 5.0, 0.25)", []float64{3.5}},
		{"mix(vec2(x), vec2(5.0), bvec2(true, false))", []float64{5, 3}},
		{"step(vec2(x), vec2(2.0, 3.0))", []float64{0, 1}},
		{"smoothstep(2.0, 6.0, x)", []float64{.15625}},
		{"length(vec2(x, 4.0))", []float64{5}},
		{"distance(vec2(x, 4.0), vec2(0.0))", []float64{5}},
		{"dot(vec3(x, 1, 2), vec3(1, 2, 3))", []float64{11}},
		{"cross(vec3(x, 1, 2), vec3(4, 5, 6))", []float64{-4, -10, 11}},
		{"normalize(vec2(x, 4.0))", []float64{.6, .8}},
		{"reflect(vec2(x, -1.0), vec2(0.0, 1.0))", []float64{3, 1}},
		{"refract(vec2(0.0, -x / 3.0), vec2(0.0, 1.0), 0.5)", []float64{0, -1}},
		{"faceforward(vec2(x), vec2(1.0), vec2(1.0))", []float64{-3, -3}},
		{"degrees(radians(x))", []float64{3}},
		{"float(all(lessThan(vec2(x, 1.0), vec2(4.0))))", []float64{1}},
		{"float(any(greaterThan(vec2(x, 1.0), vec2(4.0))))", []float64{0}},
		{"vec2(not(equal(vec2(x, 1.0), vec2(3.0))))", []float64{0, 1}},
		{"float(vec2(x, 1.0) == vec2(3.0, 1.0))", []float64{1}},
		{"float(vec2(x, 1.0) != vec2(3.0, 1.0))", []float64{0}},
		{"float(isnan(sqrt(-x)))", []float64{1}},
		{"float(isinf(x / 0.0))", []float64{1}},
		{"float(floatBitsToUint(x) >> 23)", []float64{128}},
		{"intBitsToFloat(floatBitsToInt(x))", []float64{3}},
		{"float[](1.0, 2.0, x)[n - 1]", []float64{3}},
		{"float[](1.0, 2.0, x)[n + 10]", []float64{3}},
		{"vec3(1.0, 2.0, x)[n - 5]", []float64{1}},
		{"x > 2.0 ? vec2(1, 2) : vec2(3, 4)", []float64{1, 2}},
		{"float(0x1Fu + 010u)", []float64{39}},
	} {
		for _, constant := range []bool{false, true} {
			if constant && strings.Contains(c.expr, "[n") {
				continue // there it is a mistake to leave the array
			}
			head := "uniform float x; uniform int n;\n"
			if constant {
				head = "const float x = 3.0; const int n = 3;\n"
			}
			src := head + "void mainImage(out vec4 c, in vec2 p) { c = vec4(" + []string{1: "", 2: "", 3: "", 4: ""}[len(c.want)] + "VALUE); }"
			pad := []string{1: ", 0, 0, 0", 2: ", 0, 0", 3: ", 0", 4: ""}[len(c.want)]
			src = strings.Replace(src, "VALUE", c.expr+pad, 1)
			got := draw(t, src, 1, 1, &Set{Values: map[string][]uint32{"x": {bits(3)}, "n": {3}}})[0]
			for i, w := range c.want {
				if d := math.Abs(float64(got[i]) - w); !(d <= 1e-6*max(1, math.Abs(w))*3) {
					t.Errorf("%s (constant: %v) = %v, want %v", c.expr, constant, got[:len(c.want)], c.want)
					break
				}
			}
		}
	}
}

// Programs whose result is red, for the pixels 0 to 7 of a row.
func TestPrograms(t *testing.T) {
	for _, c := range []struct {
		name, src string
		want      func(x int) float64
	}{
		{"if", `float f(float x) { float r = 1.0; if (x > 3.0) r = 2.0; else if (x > 1.0) { r = 3.0; } return r; }`,
			func(x int) float64 { return []float64{1, 1, 3, 3, 2, 2, 2, 2}[x] }},
		{"early return", `float f(float x) { if (x < 2.0) return 5.0; if (x < 4.0) { return 6.0; } x += 1.0; return x; }`,
			func(x int) float64 { return []float64{5, 5, 6, 6, 5, 6, 7, 8}[x] }},
		{"no return at the end", `float f(float x) { if (x < 2.0) return 5.0; }`,
			func(x int) float64 { return []float64{5, 5, 0, 0, 0, 0, 0, 0}[x] }},
		{"break", `float f(float x) { float s = 0.0; for (int i = 0; i < 10; i++) { if (float(i) >= x) break; s += 1.0; } return s; }`,
			func(x int) float64 { return float64(x) }},
		{"second condition", `float f(float x) { float s = 0.0; for (int i = 0; i < 10 && float(i) < x; i++) s++; return s; }`,
			func(x int) float64 { return float64(x) }},
		{"continue", `float f(float x) { float s = 0.0; for (int i = 0; i < 8; ++i) { if (i == int(x)) continue; s += float(i); } return s; }`,
			func(x int) float64 { return float64(28 - x) }},
		{"return in a loop", `float f(float x) { for (float i = 0.0; i < 9.0; i += 1.0) { for (int k = 0; k < 2; k++) if (i > x) return i * 10.0; } return -1.0; }`,
			func(x int) float64 { return float64(x+1) * 10 }},
		{"even loop in a branch", `float f(float x) { float s = 0.0; if (x > 2.0) { for (int i = 0; i < 4; i++) { s += x; } } return s; }`,
			func(x int) float64 {
				if x > 2 {
					return float64(4 * x)
				}
				return 0
			}},
		{"loop with a started variable", `float f(float x) { int i; float s = 0.0; if (x > 2.0) for (i = 0; i < 4; i++) { s += x; } return s + float(i); }`,
			func(x int) float64 {
				if x > 2 {
					return float64(4*x + 4)
				}
				return 0
			}},
		{"nested loops with break", `float f(float x) { float s = 0.0; for (int i = 0; i < 4; i++) { for (int j = 0; j < 4; j++) { if (j > i) break; if (float(i) > x) break; s += 1.0; } } return s; }`,
			func(x int) float64 { return []float64{1, 3, 6, 10, 10, 10, 10, 10}[x] }},
		{"parameters given back", `void g(inout float a, out float b) { a += 1.0; b = a * 2.0; } float f(float x) { float y; g(x, y); return x + y; }`,
			func(x int) float64 { return float64(3 * (x + 1)) }},
		{"given back in a branch", `void g(inout float a) { a += 1.0; } float f(float x) { if (x > 3.0) g(x); return x; }`,
			func(x int) float64 {
				if x > 3 {
					return float64(x + 1)
				}
				return float64(x)
			}},
		{"given back to a part", `void g(out float a) { a = 7.0; } float f(float x) { vec2 v = vec2(x); g(v.y); float a[3]; g(a[int(x) % 3]); return v.x + v.y + a[0]; }`,
			func(x int) float64 {
				if x%3 == 0 {
					return float64(x + 14)
				}
				return float64(x + 7)
			}},
		{"global variable", `float g = 1.0; void h() { g += 2.0; } float f(float x) { h(); if (x > 3.0) h(); return g + x; }`,
			func(x int) float64 {
				if x > 3 {
					return float64(x + 5)
				}
				return float64(x + 3)
			}},
		{"order of effects", `float g = 1.0; float h() { g *= 2.0; return g; } float f(float x) { return g + h() * 10.0 + g * 100.0 + x; }`,
			func(x int) float64 { return float64(1 + 20 + 200 + x) }},
		{"++ inside", `float f(float x) { int i = 2; int a = i++ * 10 + i; int b = --i; return float(a * 10 + b) + x; }`,
			func(x int) float64 { return float64(232 + x) }},
		{"assignment inside", `float f(float x) { float a, b; a = b = x + 1.0; return a + (b = 3.0) + b; }`,
			func(x int) float64 { return float64(x + 7) }},
		{"&& leaves out", `float g = 0.0; bool h() { g = 1.0; return true; } float f(float x) { bool b = x > 3.0 && h(); return g + (b ? 10.0 : 0.0); }`,
			func(x int) float64 {
				if x > 3 {
					return 11
				}
				return 0
			}},
		{"|| leaves out", `float g = 0.0; bool h() { g = 1.0; return true; } float f(float x) { bool b = x > 3.0 || h(); return g + (b ? 10.0 : 0.0); }`,
			func(x int) float64 {
				if x > 3 {
					return 10
				}
				return 11
			}},
		{"? leaves out", `float f(float x) { int i = 0; float r = x > 3.0 ? float(++i) : 5.0; return r + float(i); }`,
			func(x int) float64 {
				if x > 3 {
					return 2
				}
				return 5
			}},
		{"swap", `float f(float x) { vec2 v = vec2(x, 2.0); v = v.yx; v.xy = v.yx; v.xy = v.yx; return v.x * 10.0 + v.y; }`,
			func(x int) float64 { return float64(20 + x) }},
		{"part", `float f(float x) { vec3 v = vec3(0.0); v.zx = vec2(x, 1.0); v.y -= 2.0; return v.x * 100.0 + v.y * 10.0 + v.z; }`,
			func(x int) float64 { return float64(80 + x) }},
		{"array", `float f(float x) { float a[4]; for (int i = 0; i < 4; i++) a[i] = float(i * i); a[int(x) % 4] += 100.0; return a[0] + a[3] + a[int(x) / 2]; }`,
			func(x int) float64 {
				a := [4]float64{0, 1, 4, 9}
				a[x%4] += 100
				return a[0] + a[3] + a[x/2]
			}},
		{"array of structs", `struct S { vec2 p; float q[2]; }; float f(float x) { S s[2]; int i = int(x); s[i % 2].q[i / 4] = 5.0; s[i % 2].p.y = 3.0; S t = s[1]; return t.p.y + t.q[1] * 10.0; }`,
			func(x int) float64 {
				r := 0.0
				if x%2 == 1 {
					r += 3
					if x >= 4 {
						r += 50
					}
				}
				return r
			}},
		{"struct", `struct S { float a; vec2 b; }; S g(float x) { S s = S(x, vec2(1.0, 2.0)); s.b.x = 5.0; return s; } float f(float x) { S s = g(x), t = s; t.a = 9.0; return s.a + s.b.x + (s == t ? 100.0 : 0.0); }`,
			func(x int) float64 { return float64(x + 5) }},
		{"constant array", `const float a[3] = float[3](1.0, 2.0, 3.0); float f(float x) { return a[int(x) % 3] + a[1]; }`,
			func(x int) float64 { return float64(x%3 + 3) }},
		{"column", `float f(float x) { mat2 m = mat2(0.0); m[int(x) % 2] = vec2(x, 1.0); m[1][0] += 10.0; return m[0].x + m[1].x; }`,
			func(x int) float64 { return float64(x + 10) }},
		{"overloads", `float g(float a) { return 1.0; } float g(vec2 a) { return 2.0; } float g(int a) { return 3.0; } float f(float x) { return g(x) * 100.0 + g(vec2(x)) * 10.0 + g(1); }`,
			func(x int) float64 { return 123 }},
		{"announced", `float g(float a); float f(float x) { return g(x); } float g(float b) { return b * 2.0; }`,
			func(x int) float64 { return float64(2 * x) }},
		{"call in a call", `float g(float a) { a += 1.0; return a; } float f(float x) { return g(g(g(x))); }`,
			func(x int) float64 { return float64(x + 3) }},
		{"shadowed", `float f(float x) { float y = 1.0; { float y = 2.0; y += x; } for (int y = 0; y < 2; y++) {} return y; }`,
			func(x int) float64 { return 1 }},
		{"macros", "#define A(x, y) ((x) * B + y)\n#define B 2.0\n#define C A(x, \\\n 1.0)\n#ifdef GL_ES\n#if B2 == 0 && defined(B)\nfloat f(float x) { return A(A(1.0, 1.0), x); }\n#else\nfoo\n#endif\n#endif",
			func(x int) float64 { return float64(6 + x) }},
		{"commas", `float f(float x) { float a = 1.0, b = (a += 1.0, a * 3.0); for (int i = 0; i < 3; i++, b += 1.0) {} return b + x; }`,
			func(x int) float64 { return float64(9 + x) }},
		{"dFdx", `float f(float x) { return dFdx(x * x) + dFdy(gl_FragCoord.y * 100.0) + fwidth(x); }`,
			func(x int) float64 { return float64(x/2*4+1) + 101 }},
		{"places found at run time", `float f(float x) { int i = int(x); mat3 m = mat3(1.0); vec4 v = vec4(0.0); v[i % 4] = 2.0; m[i % 3][i / 3] = 7.0; m[i % 3].zx = vec2(x, 3.0); mat2 a[2]; a[i % 2][i / 4].y = v[i % 4]; return m[i % 3].z * 100.0 + m[i % 3][0] + a[i % 2][i / 4][1] * 10.0; }`,
			func(x int) float64 { return float64(100*x + 23) }},
		{"arrays as values", `float[3] g(float a[3], int i) { a[i] = 9.0; return a; } float f(float x) { float a[3] = float[](x, 1.0, 2.0), b[3]; b = g(a, 0); float c[3] = x > 3.0 ? a : b; return c[0] + (a == g(a, 0) ? 100.0 : 0.0) + (a != b ? 1000.0 : 0.0); }`,
			func(x int) float64 {
				if x > 3 {
					return float64(x + 1000)
				}
				return 1009
			}},
		{"structs as values", `struct A { int n; bvec2 b; }; struct B { A a[2]; mat2 m; }; float f(float x) { B b = B(A[2](A(1, bvec2(true)), A(int(x), bvec2(false, true))), mat2(x)); B c = x > 3.0 ? b : B(b.a, mat2(3.0)); return (b == c ? 1.0 : 0.0) + float(c.a[1].n) * 10.0 + c.m[1].y * 100.0; }`,
			func(x int) float64 {
				if x > 3 {
					return float64(1 + 110*x)
				}
				if x == 3 {
					return 331
				}
				return float64(10*x + 300)
			}},
		{"matrices part by part", `float f(float x) { mat2 a = mat2(1, 2, 3, x), b = a + 1.0; b = 2.0 / b - a * 2.0; b *= 0.5; mat2 c = matrixCompMult(a, a) / a; return -(b[1][1]) + (c == a ? 100.0 : 0.0) + (-a)[0].y; }`,
			func(x int) float64 {
				r := float64(x) - 1/float64(x+1) - 2
				if x != 0 {
					r += 100
				}
				return r
			}},
		{"whole numbers at their ends", `float f(float x) { int i = int(x), low = -2147483647 - 1, m = i - 1; int a = low / m, b = low % m; uint u = 4294967295u; return (i == 0 && a == low && b == 0 ? 1.0 : 0.0) + (i == 1 && a == 0 && b == 0 ? 2.0 : 0.0) + (abs(low) == low ? 4.0 : 0.0) + (u + uint(i) == 1u ? 8.0 : 0.0) + (2147483647 + i == low ? 16.0 : 0.0) + (low >> (31 + i) == -1 ? 32.0 : 0.0) + (1 << (i + 32) == 2 ? 64.0 : 0.0); }`,
			func(x int) float64 { return []float64{37, 86, 12, 4, 4, 4, 4, 4}[x] }},
		{"a float counts", `float f(float x) { float n = 0.0; for (float a = 0.0; a < 1.0; a += 0.25) { if (a * 8.0 > x) continue; n += 1.0; } return n; }`,
			func(x int) float64 { return float64(min(x/2+1, 4)) }},
		{"continue with more behind", `float g = 0.0; float h(int i) { g += 1.0; return float(i); } float f(float x) { float s = 0.0; for (int i = 0; i < 4; s += h(i), i++) { if (i == int(x)) continue; for (int k = 0; k < 2; k++) { if (k == 1) continue; s += 10.0; } } return s + g * 100.0; }`,
			func(x int) float64 {
				if x < 4 {
					return 436
				}
				return 446
			}},
		{"dFdx in a loop", `float f(float x) { float s = 0.0; for (int i = 0; i < 3; i++) { s += dFdx(x * float(i)); } return s; }`,
			func(x int) float64 { return 3 }},
		{"numbers that are none", `float f(float x) { float n = sqrt(-1.0 - x); return (isnan(n) ? 1.0 : 0.0) + (n == n ? 2.0 : 0.0) + (n != n ? 4.0 : 0.0) + min(n, 8.0) + max(16.0, n) + float(int(n)) + sign(n) + (n < 0.0 ? 32.0 : 0.0); }`,
			func(x int) float64 { return 29 }},
		{"after all have left", `float f(float x) { for (int i = 0; i < 2; i++) { if (x > 3.0) { return 1.0; } else { return 2.0; } } return 3.0; }`,
			func(x int) float64 {
				if x > 3 {
					return 1
				}
				return 2
			}},
		{"compare in a branch", `float f(float x) { float r = 0.0; if (x > 1.0) { float q = 1.0; if (x > 3.0) q = 2.0; r = q; } return r; }`,
			func(x int) float64 { return []float64{0, 0, 1, 1, 2, 2, 2, 2}[x] }},
		{"changed in a loop in a branch", `float f(float x) { float r = 0.0; for (int i = 0; i < 3; i++) { float q = x; if (q > 4.0) { q = 0.0; if (i == 1) break; } r += q + 1.0; } return r; }`,
			func(x int) float64 {
				if x > 4 {
					return 1
				}
				return float64(3 * (x + 1))
			}},
	} {
		src := c.src + "\nvoid mainImage(out vec4 c, in vec2 p) { c = vec4(f(floor(p.x))); }"
		got := draw(t, src, 8, 2, nil)
		for x := range 8 {
			if w := c.want(x); math.Abs(float64(got[x][0])-w) > 1e-4 {
				t.Errorf("%s: pixel %d is %v, want %v", c.name, x, got[x][0], w)
			}
		}
	}
}

func TestErrors(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{"float x = ;", `1:11: ";" doesn't belong here`},
		{"@", "1:1: '@' doesn't belong here"},
		{"float f() { return 1.0 }", `1:23: ";" is missing before "}"`},
		{"void mainImage(out vec4 c, in vec2 p) {\n  c = p; }", "2:7: there should be a vec4, and this is a vec2."},
		{"void mainImage(out vec4 c, in vec2 p) { int i = p.x; }", "1:49: there should be a int, and this is a float. Write int(...) to convert it."},
		{"float f() { return y; }", "1:20: there is no y"},
		{"float f() { return g(1.0); }", "1:20: there is no function g"},
		{"float f() { return lerp(1.0, 2.0, 0.5); }", "1:20: that is HLSL: write mix"},
		{"float f() { return inverse4(1.0); }", "1:20: there is no function inverse4"},
		{"float f() { return sin(true); }", "1:20: there is no sin for (bool)"},
		{"float f() { return f(); } void mainImage(out vec4 c, in vec2 p) { c = vec4(f()); }", "1:7: f calls itself"},
		{"float f() { while (true) {} }", "1:13: while isn't there"},
		{"float f() { for (;;) {} }", "1:13: nothing says how often this loop runs at most"},
		{"float f(int n) { for (int i = 0; i < n; i++) {} return 1.0; }", "its condition has to compare a variable with a constant"},
		{"float f() { for (int i = 0; i < 5; i++) { i = 0; } return 1.0; }", "i is changed inside the loop"},
		{"float f() { for (int i = 0; i < 100000; i++) {} return 1.0; }", "runs more than 65536 times"},
		{"float f() { for (int i = 0; i < 5; i += 0) {} return 1.0; }", "runs more than 65536 times"},
		{"uniform float x; void mainImage(out vec4 c, in vec2 p) { x = 1.0; }", "x comes from outside and can't be changed"},
		{"void mainImage(out vec4 c, in vec2 p) { const float x = 1.0; x = 2.0; }", "1:62: this can't be assigned to"},
		{"void mainImage(out vec4 c, in vec2 p) { c.xx = p; }", "the same part can't be assigned to twice"},
		{"void mainImage(out vec4 c, in vec2 p) { c.q.y = 1.0; }", "a float has no part y"},
		{"void mainImage(out vec4 c, in vec2 p) { float a[3]; a[3] = 1.0; }", "there is no element 3"},
		{"void mainImage(vec4 c, vec2 p) { }", "mainImage has to be"},
		{"float a;", "there is no function: void mainImage"},
		{"#if 1\n", "1:1: this #if has no #endif"},
		{"#define F(x) x\nfloat a = F(1.0, 2.0);", "2:11: F takes 1 argument, not 2"},
		{"#define A A B\n#define B A A\nfloat x = A;", "3:11: there is no A"},
		{"void mainImage(out vec4 c, in vec2 p) { float s = 0.0; for (int i = 0; i < 1000; i++) for (int j = 0; j < 2000; j++) s += p.x; c = vec4(s); }", "the effect is too much work: its loops run too often"},
	} {
		p, err := Compile(c.src)
		if err == nil {
			_, err = p.CPU()
		}
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s\n got %v\nwant %s", c.src, err, c.want)
		}
	}
}

// What would grow without end is refused, and soon.
func TestTooMuch(t *testing.T) {
	var calls strings.Builder
	calls.WriteString("float f0(float x) { return x * x + 1.0; }\n")
	for i := 1; i < 60; i++ {
		d := func(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, "N", itoa(i)), "M", itoa(i-1)) }
		calls.WriteString(d("float fN(float x) { return fM(x) + fM(x + 1.0); }\n"))
	}
	calls.WriteString("void mainImage(out vec4 c, in vec2 p) { c = vec4(f59(p.x)); }")
	var macros strings.Builder
	macros.WriteString("#define M0 x x x x\n")
	for i := 1; i < 60; i++ {
		macros.WriteString("#define M" + itoa(i) + strings.Repeat(" M"+itoa(i-1), 4) + "\n")
	}
	macros.WriteString("M59")
	for name, src := range map[string]string{
		"calls": calls.String(), "macros": macros.String(),
		"brackets": strings.Repeat("(", 100000), "minus": "float x = " + strings.Repeat("-", 100000) + "1.0;",
		"not":     "#if " + strings.Repeat("!", 100000) + "1\n#endif",
		"blocks":  "void f() " + strings.Repeat("{", 100000),
		"nested":  "#define F(x) x\nfloat a = " + strings.Repeat("F(", 50000) + "1" + strings.Repeat(")", 50000) + ";",
		"choices": "float x = " + strings.Repeat("true ? 1.0 : ", 50000) + "1.0;",
	} {
		p, err := Compile(src)
		if err == nil {
			_, err = p.CPU()
		}
		if err == nil {
			t.Errorf("%s: no error", name)
		} else if len(err.Error()) > 300 {
			t.Errorf("%s: a long error", name)
		}
	}
}

func itoa(i int) string { return string(rune('0'+i/10)) + string(rune('0'+i%10)) }

func TestTextures(t *testing.T) {
	// Two by two, the top row first: red, green; blue, white.
	pix := []byte{255, 0, 0, 255, 0, 255, 0, 255, 0, 0, 255, 255, 255, 255, 255, 255}
	at := func(tex Texture, expr string) [4]float32 {
		t.Helper()
		s := &Set{Textures: map[string]*Texture{"pic": &tex}}
		return draw(t, "void mainImage(out vec4 c, in vec2 p) { c = "+expr+"; }", 1, 1, s)[0]
	}
	two := Texture{W: 2, H: 2, Bytes: pix}
	again := two
	again.Repeat = true
	row := Texture{W: 4, H: 1, Floats: []float32{1, 2, 3, 4}, One: true}
	for _, c := range []struct {
		tex  Texture
		expr string
		want [4]float32
	}{
		{two, "texture(pic, vec2(0.25, 0.75))", [4]float32{1, 0, 0, 1}},
		{two, "texture(pic, vec2(0.25, 0.25))", [4]float32{0, 0, 1, 1}},
		{two, "texture(pic, vec2(0.5, 0.75))", [4]float32{.5, .5, 0, 1}},
		{two, "texture(pic, vec2(-5.0, 9.0))", [4]float32{1, 0, 0, 1}},
		{two, "texture(pic, vec2(0.0 / 0.0, 1.0 / 0.0))", [4]float32{1, 0, 0, 1}},
		{again, "texture(pic, vec2(0.0, 0.75))", [4]float32{.5, .5, 0, 1}},
		{again, "texture(pic, vec2(-3.75, 7.75))", [4]float32{1, 0, 0, 1}},
		{two, "texelFetch(pic, ivec2(1, 0), 0)", [4]float32{1, 1, 1, 1}},
		{two, "texelFetch(pic, ivec2(-9, 9), 0)", [4]float32{1, 0, 0, 1}},
		{row, "texture(pic, vec2(0.5, 0.5))", [4]float32{2.5, 0, 0, 1}},
		{row, "vec4(textureSize(pic, 0), 0, 0)", [4]float32{4, 1, 0, 0}},
	} {
		if got := at(c.tex, c.expr); got != c.want {
			t.Errorf("%s = %v, want %v", c.expr, got, c.want)
		}
	}
	// Given to a function, and that to another.
	got := draw(t, `vec4 g(vec2 p, sampler2D b) { return texture(b, p) + texelFetch(b, ivec2(p), 0); }
		vec4 f(sampler2D a, vec2 p, sampler2D b) { return g(p, a) + 10.0 * g(p, b); }
		void mainImage(out vec4 c, in vec2 p) { c = f(pic, vec2(0.75), other); }`, 1, 1,
		&Set{Textures: map[string]*Texture{"pic": &two, "other": &row}})[0]
	if want := [4]float32{0 + 0 + 10*(3.5+1), 1, 1, 22}; got != want {
		t.Errorf("as a parameter: %v, want %v", got, want)
	}
}

// The first pixel of a picture is the top left one, and GLSL counts from
// the bottom.
func TestPlace(t *testing.T) {
	got := draw(t, "void mainImage(out vec4 c, in vec2 p) { c = vec4(p, iResolution.x, 0); }", 35, 3, nil)
	if got[0] != [4]float32{.5, 2.5, 0, 0} || got[35*2+34] != [4]float32{34.5, .5, 0, 0} {
		t.Error(got[0], got[35*2+34])
	}
}
