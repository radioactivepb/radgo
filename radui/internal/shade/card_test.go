package shade

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func outputs(t testing.TB, p *Program, src string) (spv []byte, hlsl, metal string) {
	t.Helper()
	spv, err := p.SPIRV()
	if err != nil {
		t.Fatalf("SPIR-V: %v\n%s", err, src)
	}
	hlsl, err = p.HLSL()
	if err != nil {
		t.Fatalf("HLSL: %v\n%s", err, src)
	}
	metal, err = p.Metal()
	if err != nil {
		t.Fatalf("Metal: %v\n%s", err, src)
	}
	compiled(t, hlsl, metal, src)
	return
}

// The outputs for programs made at random.
func TestCards(t *testing.T) {
	dir := t.TempDir()
	n := 200
	if testing.Short() {
		n = 40
	}
	var files []string
	for seed := range n {
		src := made(uint64(seed))
		p, err := Compile(src, "last")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.CPU(); err != nil {
			continue
		}
		draw(t, src, 6, 4, &Set{Values: map[string][]uint32{"iTime": {bits(1.25)}}, Textures: map[string]*Texture{"last": black}})
		spv, _, _ := outputs(t, p, src)
		name := filepath.Join(dir, fmt.Sprint(seed, ".spv"))
		if err := os.WriteFile(name, spv, 0o600); err != nil {
			t.Fatal(err)
		}
		files = append(files, name)
	}
	validate(t, files...)
}

// validate has Khronos' checker look at SPIR-V, where it is installed.
func validate(t *testing.T, files ...string) {
	t.Helper()
	val, err := exec.LookPath("spirv-val")
	if err != nil {
		t.Log("without spirv-val")
		return
	}
	for _, f := range files {
		if out, err := exec.Command(val, "--target-env", "vulkan1.0", f).CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", filepath.Base(f), err, out)
		}
	}
}

func TestBlock(t *testing.T) {
	p, err := Compile(`uniform mat3 m; uniform sampler2D pic; uniform float f; uniform bvec2 b;
		void mainImage(out vec4 c, in vec2 p) { c = texture(pic, m[1].xy) * f * float(b.y); }`)
	if err != nil {
		t.Fatal(err)
	}
	got := p.Block(nil, &Set{Values: map[string][]uint32{"m": {1, 2, 3, 4, 5, 6, 7, 8, 9}, "f": {10}, "b": {0, yes}}}, 7, 5)
	want := []uint32{bits(7), bits(5), Enough, 0, 1, 2, 3, 0, 4, 5, 6, 0, 7, 8, 9, 0, 10, 0, 0, 0, 0, yes, 0, 0}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if s := p.Samplers(); len(s) != 1 || s[0] != "pic" {
		t.Errorf("samplers: %v", s)
	}
}

// No name of the text may get into what a driver reads.
func TestNames(t *testing.T) {
	src := `uniform float strange_a; struct strange_s { float strange_f; };
		float strange_g = 1.0; float strange_h(strange_s strange_p) { return strange_p.strange_f + strange_g; }
		void mainImage(out vec4 strange_c, in vec2 p) { strange_s v = strange_s(strange_a); strange_c = vec4(strange_h(v)); }`
	p, err := Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	spv, hlsl, metal := outputs(t, p, src)
	for i, s := range []string{string(spv), hlsl, metal} {
		if strings.Contains(s, "strange") {
			t.Errorf("output %d has a name of the text", i)
		}
	}
}

func TestTooManyTextures(t *testing.T) {
	var src, sum strings.Builder
	for i := range maxSamplers + 1 {
		fmt.Fprintf(&src, "uniform sampler2D s%d;\n", i)
		fmt.Fprintf(&sum, " + texture(s%d, p)", i)
	}
	p, err := Compile(src.String() + "void mainImage(out vec4 c, in vec2 p) { c = vec4(0)" + sum.String() + "; }")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.SPIRV(); err == nil {
		t.Error("SPIR-V: no error")
	}
	if _, err := p.HLSL(); err == nil {
		t.Error("HLSL: no error")
	}
	if _, err := p.Metal(); err == nil {
		t.Error("Metal: no error")
	}
}

// Brackets don't go deeper than what Metal's compiler takes.
func TestDeep(t *testing.T) {
	src := "void mainImage(out vec4 c, in vec2 p) { c = vec4(p.x" + strings.Repeat(" + p.y", 5000) + "); }"
	p, err := Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	_, hlsl, metal := outputs(t, p, "long sum")
	for _, s := range []string{hlsl, metal} {
		depth, most := 0, 0
		for _, c := range s {
			switch c {
			case '(', '{', '[':
				depth++
				most = max(most, depth)
			case ')', '}', ']':
				depth--
			}
		}
		if depth != 0 || most > 100 {
			t.Errorf("brackets: %d open at the end, %d deep", depth, most)
		}
	}
}
