package svg

import (
	"runtime"
	"strings"
	"testing"
)

// Text split by comments must not be concatenated quadratically
// (bughunt2 M4).
func TestTextConcatLinear(t *testing.T) {
	s := `<svg xmlns="http://www.w3.org/2000/svg"><text>` + strings.Repeat("x<!---->", 100_000) + `</text></svg>`
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	root, err := ParseElement(strings.NewReader(s))
	if err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&m1)
	if a := m1.TotalAlloc - m0.TotalAlloc; a > 200<<20 {
		t.Errorf("allocated %d MiB for 100 KB of text", a>>20)
	}
	if n := len(root.children[0].content); n != 1 || len(root.children[0].content[0].Text) != 100_000 {
		t.Errorf("content = %d items", n)
	}
}
