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
	if first := kid(root, 0).first; first.next != nil || len(first.text) != 100_000 {
		t.Errorf("more than one item, or one of %d bytes", len(first.text))
	}
}
