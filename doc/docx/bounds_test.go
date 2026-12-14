package docx

import (
	"runtime"
	"strings"
	"testing"
)

// Character data split by comments must not be concatenated quadratically
// (bughunt2 M2).
func TestTextConcatLinear(t *testing.T) {
	s := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>` + strings.Repeat("x<!---->", 100_000) + `</w:t></w:r></w:p></w:body></w:document>`
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	root, err := parseTree(strings.NewReader(s), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&m1)
	if a := m1.TotalAlloc - m0.TotalAlloc; a > 200<<20 {
		t.Errorf("allocated %d MiB for 100 KB of text", a>>20)
	}
	var find func(*elem) *elem
	find = func(e *elem) *elem {
		if e.name == "t" {
			return e
		}
		for _, k := range e.kids {
			if r := find(k); r != nil {
				return r
			}
		}
		return nil
	}
	if e := find(root); e == nil || len(e.text) != 100_000 {
		t.Errorf("text not preserved: %v", e)
	}
}
