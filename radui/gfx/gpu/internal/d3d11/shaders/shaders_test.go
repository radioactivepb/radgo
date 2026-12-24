package shaders

import (
	_ "embed"
	"strings"
	"testing"
	"testing/fstest"
)

//go:embed sources.sum
var recorded string

// TestSums fails when a source was changed and not compiled again.
func TestSums(t *testing.T) {
	var want strings.Builder
	for _, name := range Names {
		if _, err := Source(name); err != nil {
			t.Fatal(err)
		}
		want.WriteString(Sum(name) + "  " + name + "\n")
		b, err := Compiled(name)
		if err != nil {
			t.Error(err)
		} else if !strings.HasPrefix(string(b), "DXBC") {
			t.Errorf("%s.dxbc is no compiled shader", name)
		}
	}
	if got := strings.ReplaceAll(recorded, "\r\n", "\n"); got != want.String() {
		t.Errorf("the sources are not those that were compiled: run go run ./radui/gfx/gpu/internal/d3d11/compile on Windows\nsources.sum:\n%swant:\n%s", got, want.String())
	}
}

func TestAssemble(t *testing.T) {
	got, err := Assemble(fstest.MapFS{
		"a.frag.hlsl": {Data: []byte("#include \"b.hlsl\"\r\nx\r\n")},
		"b.hlsl":      {Data: []byte("y\r\n")},
	}, "a.frag")
	if want := "#line 1 \"b.hlsl\"\ny\n#line 2 \"a.frag.hlsl\"\nx\n"; err != nil || got != want {
		t.Errorf("Assemble = %q, %v; want %q", got, err, want)
	}
}
