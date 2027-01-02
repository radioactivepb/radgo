package shade

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What is always short, or compares neighbours, isn't counted; what can
// become long is, and nothing that it takes can be more than Most.
func TestRation(t *testing.T) {
	const head = "uniform float n; uniform int m;\n"
	for name, c := range map[string]struct {
		src  string
		work Work
	}{
		"no loop": {"void mainImage(out vec4 c, in vec2 p) { c = vec4(p.x * 2.0); }", Work{1, 1, 1, false}},
		"short":   {"void mainImage(out vec4 c, in vec2 p) { float s = 0.0; for (int i = 0; i < 4; i++) s += p.x; c = vec4(s); }", Work{36, 36, 36, false}},
		"long": {"void mainImage(out vec4 c, in vec2 p) { float s = 0.0; for (int i = 0; i < 10000; i++) { if (i >= m) break; s += p.x; } c = vec4(s); }",
			Work{7, 10, 100011, true}},
		"neighbours": {"void mainImage(out vec4 c, in vec2 p) { float s = 0.0; for (int i = 0; i < 500; i++) { if (i >= m) break; s += dFdx(p.x * s); } c = vec4(s); }",
			Work{7, 6000, 6000, false}},
		"harmless": {"void mainImage(out vec4 c, in vec2 p) { float s = 0.0; for (int i = 0; i < 1000; i++) { if (i >= m) break; s += p.x; } c = vec4(s); }",
			Work{7, 10000, 10000, false}},
		"with a float": {"void mainImage(out vec4 c, in vec2 p) { float s = 0.0; for (float i = 0.0; i < 10000.0; i++) { if (i >= n) break; s += p.x; } c = vec4(s); }",
			Work{7, 10, 100011, true}},
		"called": {`float f(float x) { for (int i = 0; i < 10000; i++) { if (x > n) break; x *= 2.0; } return x; }
			void mainImage(out vec4 c, in vec2 p) { float s = 0.0; for (int i = 0; i < 10; i++) s += f(p.x); c = vec4(s); }`,
			Work{160, 19, 1000310, true}},
	} {
		p, err := Compile(head + c.src)
		if err != nil {
			t.Fatal(name, err)
		}
		if p.Work() != c.work {
			t.Errorf("%s: %+v, want %+v", name, p.Work(), c.work)
		}
		spv, hlsl, metal := outputs(t, p, c.src)
		file := filepath.Join(t.TempDir(), "a.spv")
		if err := os.WriteFile(file, spv, 0o600); err != nil {
			t.Fatal(err)
		}
		validate(t, file)
		for _, s := range []string{hlsl, metal} {
			if name == "long" && strings.Count(s, "break;") != 1 {
				t.Errorf("the if at the beginning isn't in the loop's end:\n%s", s)
			}
			if strings.Contains(s, "discard") != c.work.Counted {
				t.Errorf("%s: the card's version doesn't fit:\n%s", name, s)
			}
		}
	}
}
