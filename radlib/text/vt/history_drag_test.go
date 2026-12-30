package vt

import (
	"strings"
	"testing"
)

func TestHistoryFirstSlab(t *testing.T) {
	var h history
	first := h.store([]byte("old"), []byte(" prompt"))
	if cap(h.slab) >= slabSize {
		t.Fatal("a short line reserved a full history slab")
	}
	// Grow past the first slab. A string already handed out must
	// still refer to the original bytes.
	line := strings.Repeat("x", slabSize/4)
	if h.store([]byte(line)) != line || cap(h.slab) != slabSize {
		t.Fatal("expected regular storage after the first slab")
	}
	if first != "old prompt" {
		t.Fatalf("old line changed to %q", first)
	}
}

// One operation is a corner drag and back while the shell is still
// editing. The front end delays the pty notification until it settles.
// Compare with -benchmem -count=5 -cpu=1 on the same host and Go version.
func BenchmarkPromptDrag(b *testing.B) {
	for _, tc := range []struct{ name, word string }{
		{"ASCII", "path/"},
		{"Wide", "a界b"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			s := NewScreen(80, 24, &Options{Scrollback: 1000})
			s.SetShell(ShellBash)
			s.SetShellEditing(true)
			s.PtySized(80)
			feed(s, "old\r\n\x1b]133;A\auser@home\r\n# "+strings.Repeat(tc.word, 30)+"\x1b[?2004h")
			want := allText(s)
			b.ReportAllocs()
			for b.Loop() {
				s.Resize(48, 12)
				s.Resize(16, 2)
				s.Resize(48, 12)
				s.Resize(80, 24)
			}
			if allText(s) != want {
				b.Fatal("drag changed the prompt or input")
			}
		})
	}
}
