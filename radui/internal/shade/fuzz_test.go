package shade

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

// FuzzCompile tries any text. It must give a program or an error with a place,
// and what is accepted must run to its end.
func FuzzCompile(f *testing.F) {
	for _, s := range []string{
		"", "void mainImage(out vec4 c, in vec2 p) { c = vec4(p, 0, 1); }",
		"#define A(x) x*x\nvoid mainImage(out vec4 c, in vec2 p) { for (int i = 0; i < 3; i++) c += A(p.x); }",
		"uniform sampler2D s;\nstruct S { vec2 a[2]; int b; };\nfloat f(inout S s) { s.b++; return s.a[s.b & 1].x; }\nvoid mainImage(out vec4 c, in vec2 p) { S s; s.a[1] = p; c = texture(s, p) * f(s); }",
		"void mainImage(out vec4 c, in vec2 p) { mat3 m = mat3(1.0); do { m *= 2.0; if (m[0][0] > 9.0) break; } while (true); c = vec4(m[1], dFdx(p.x)); switch(1){} }",
		"#if 1\n#ifdef GL_ES\nprecision highp float;\n#endif\n#else\n#endif\nconst int n = 1 << 3; int a[n];\nvoid mainImage(out vec4 c, in vec2 p) { a[int(p.x)] = 2 / int(p.y); c.wzyx = vec4(a[3] % 0); return; }",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) { try(t, src) })
}

func try(t *testing.T, src string) bool {
	p, err := Compile(src, "last")
	if err == nil {
		var c *Code
		if c, err = p.CPU(); err == nil {
			w := c.Start(&Set{}, 5, 3).Worker(nil)
			w.Rows(0, func(x, y, n int, c *[4][]float32) {})
			w.Rows(2, func(x, y, n int, c *[4][]float32) {})
			return true
		}
	}
	e, ok := err.(*Error)
	if !ok {
		t.Fatalf("not an *Error: %v\n%s", err, src)
	}
	if e.Line < 1 || e.Col < 1 || e.Msg == "" {
		t.Fatalf("no place: %+v\n%s", e, src)
	}
	return false
}

// maker writes programs that are right by their types, but mean nothing.
type maker struct {
	*rand.Rand
	b     strings.Builder
	vars  map[string][]string // by type
	n     int
	depth int
}

var makes = []string{"float", "vec2", "vec3", "vec4", "int", "ivec2", "uint", "bool", "mat2", "mat3"}

func (m *maker) pick(s ...string) string { return s[m.IntN(len(s))] }

func (m *maker) expr(t string, deep int) string {
	if vs := m.vars[t]; len(vs) > 0 && (deep <= 0 || m.IntN(4) == 0) {
		return m.pick(vs...)
	}
	e := func(t string) string { return m.expr(t, deep-1) }
	if deep > 0 && t != "bool" && m.IntN(12) == 0 {
		return "(- " + e(t) + ")"
	}
	if deep > 0 && m.IntN(8) == 0 {
		return "(" + e("bool") + " ? " + e(t) + " : " + e(t) + ")"
	}
	if deep <= 0 {
		switch t {
		case "float":
			return m.pick("0.5", "-1.0", "3.25", "1e9", "0.0")
		case "int":
			return m.pick("0", "1", "-7", "31", "2147483647")
		case "uint":
			return m.pick("0u", "5u", "4294967295u")
		case "bool":
			return m.pick("true", "false")
		}
		return t + "(" + m.pick("0", "1", "2.5") + ")"
	}
	switch t {
	case "float":
		switch m.IntN(11) {
		case 7:
			return m.place()
		case 0:
			return m.pick("sin", "exp", "sqrt", "fract", "abs", "log", "atan", "floor", "tan") + "(" + e(t) + ")"
		case 1:
			return "length(" + e(m.pick("vec2", "vec3", "vec4")) + ")"
		case 2:
			return m.pick("pow", "mod", "atan", "min", "max") + "(" + e(t) + ", " + e(t) + ")"
		case 3:
			return e(m.pick("vec2", "vec3", "vec4")) + "." + m.pick("x", "y", "r", "t")
		case 4:
			return "float(" + e(m.pick("int", "uint", "bool")) + ")"
		case 5:
			return e("vec4") + "[" + "clamp(" + e("int") + ", 0, 3)]"
		case 6:
			v := m.pick("vec2", "vec3")
			return "dot(" + e(v) + ", " + e(v) + ")"
		}
	case "vec2", "vec3", "vec4":
		n := int(t[3] - '0')
		switch m.IntN(8) {
		case 0:
			return m.pick("normalize", "cos", "fract", "abs", "sign", "dFdy", "fwidth") + "(" + e(t) + ")"
		case 1:
			return e(m.pick("vec2", "vec3", "vec4")) + "." + strings.Repeat(m.pick("x", "y"), n)
		case 2:
			return "mix(" + e(t) + ", " + e(t) + ", " + e(m.pick("float", t)) + ")"
		case 3:
			if n < 4 {
				return "(" + e(fmt.Sprint("mat", n)) + " * " + e(t) + ")"
			}
			return "texture(last, " + e("vec2") + ")"
		case 4:
			if n > 2 {
				return t + "(" + e(fmt.Sprint("vec", n-1)) + ", " + e("float") + ")"
			}
			return t + "(" + e("ivec2") + ")"
		}
	case "int", "uint", "ivec2":
		if m.IntN(3) == 0 {
			if t == "ivec2" {
				return "ivec2(" + e("vec2") + ")"
			}
			return t + "(" + e("float") + ")"
		}
		return "(" + e(t) + m.pick(" + ", " - ", " * ", " / ", " % ", " & ", " ^ ", " << ", " >> ") + e(t) + ")"
	case "bool":
		if m.IntN(2) == 0 {
			return "(" + e(t) + m.pick(" && ", " || ", " ^^ ") + e(t) + ")"
		}
		k := m.pick("float", "int")
		return "(" + e(k) + m.pick(" < ", " >= ", " == ", " != ") + e(k) + ")"
	case "mat2", "mat3":
		if m.IntN(2) == 0 {
			return m.pick("transpose", "inverse") + "(" + e(t) + ")"
		}
	}
	return "(" + e(t) + m.pick(" + ", " - ", " * ", " / ") + e(t) + ")"
}

// place returns a float in an array, a struct or both.
func (m *maker) place() string {
	at := func(n int) string { return fmt.Sprintf("[clamp(%s, 0, %d)]", m.expr("int", 1), n-1) }
	switch m.IntN(4) {
	case 0:
		return "q" + at(4)
	case 1:
		return "s" + at(2) + ".a" + at(3) + m.pick(".x", ".y", at(2))
	case 2:
		return "s" + at(2) + ".m" + at(2) + m.pick(".x", at(2))
	}
	return "g.a" + at(3) + ".y"
}

func (m *maker) block(deep int) {
	saved := map[string][]string{}
	for t, v := range m.vars {
		saved[t] = v[:len(v):len(v)]
	}
	for range 1 + m.IntN(4) {
		t := m.pick(makes...)
		switch k := m.IntN(9); {
		case k == 7:
			fmt.Fprintf(&m.b, "%s %s %s;\n", m.place(), m.pick("=", "+="), m.expr("float", 2))
		case k == 8:
			m.b.WriteString(m.pick("s[1] = g;\n", "g = s["+"clamp("+m.expr("int", 1)+", 0, 1)];\n", "g.a = s[0].a;\n", "g = change(g, q);\n",
				"if (g == s[0]) g.n++;\n", "s[0] = "+m.expr("bool", 1)+" ? g : s[1];\n"))
		case k < 2 || len(m.vars[t]) == 0:
			m.n++
			v := fmt.Sprint("v", m.n)
			fmt.Fprintf(&m.b, "%s %s = %s;\n", t, v, m.expr(t, 3))
			m.vars[t] = append(m.vars[t], v)
		case k < 5 || deep == 0:
			fmt.Fprintf(&m.b, "%s = %s;\n", m.pick(m.vars[t]...), m.expr(t, 3))
		case k == 5:
			fmt.Fprintf(&m.b, "if (%s) {\n", m.expr("bool", 2))
			m.block(deep - 1)
			if m.IntN(2) == 0 {
				m.b.WriteString("} else {\n")
				m.block(deep - 1)
			}
			m.b.WriteString("}\n")
		default:
			m.n++
			fmt.Fprintf(&m.b, "for (int i%d = 0; i%d < %d; i%d++) {\n", m.n, m.n, 1+m.IntN(5), m.n)
			m.block(deep - 1)
			if m.IntN(2) == 0 {
				fmt.Fprintf(&m.b, "if (%s) %s;\n", m.expr("bool", 1), m.pick("break", "continue", "return"))
			}
			m.b.WriteString("}\n")
		}
	}
	m.vars = saved
}

func (m *maker) program() string {
	m.b.Reset()
	m.vars = map[string][]string{"vec2": {"p"}, "vec4": {"c"}, "float": {"t"}}
	m.b.WriteString(`struct S { vec2 a[3]; mat2 m; int n; };
S g;
S change(S s, inout float q[4]) { s.a[1] = vec2(q[s.n & 3]); q[1] += 1.0; return s; }
void mainImage(out vec4 c, in vec2 p) {
c = vec4(0);
float t = iTime + p.x, q[4];
S s[2];
`)
	m.block(3)
	m.block(2)
	fmt.Fprintf(&m.b, "c += %s;\n}", m.expr("vec4", 4))
	return m.b.String()
}

func made(seed uint64) string {
	m := &maker{Rand: rand.New(rand.NewPCG(seed, 709))}
	return m.program()
}

// TestMade compiles and runs programs made at random. All are right, so an
// error is a mistake of ours, or says that the program is too large.
func TestMade(t *testing.T) {
	n := 600
	if testing.Short() {
		n = 100
	}
	refused := 0
	for seed := range n {
		src := made(uint64(seed))
		if p, err := Compile(src, "last"); err != nil {
			t.Fatalf("seed %d: %v\n%s", seed, err, src)
		} else if _, err := p.CPU(); err != nil {
			refused++
			continue
		}
		try(t, src)
	}
	if refused > n/10 {
		t.Errorf("%d of %d were too large", refused, n)
	}
}

// TestBroken takes pieces out of such programs, and puts others in.
func TestBroken(t *testing.T) {
	n := 4000
	if testing.Short() {
		n = 500
	}
	for seed := range n {
		m := &maker{Rand: rand.New(rand.NewPCG(uint64(seed), 7))}
		src := m.program()
		for range 1 + m.IntN(3) {
			a, b := m.IntN(len(src)), m.IntN(len(src))
			l := m.IntN(12)
			src = src[:a] + src[b:min(b+l, len(src))] + src[min(a+m.IntN(12), len(src)):]
		}
		try(t, src)
	}
}
