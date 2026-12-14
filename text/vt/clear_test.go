package vt

import "testing"

// Clearing the screen reuses its lines (P4): TUIs clear often.
func TestClearAllocates(t *testing.T) {
	s := NewScreen(200, 60, nil)
	s.Write([]byte("\x1b[2J\x1b[H"))
	seq := []byte("\x1b[41mx\x1b[2J\x1b[1J\x1b[0J")
	if n := testing.AllocsPerRun(20, func() { s.Write(seq) }); n != 0 {
		t.Errorf("%v allocations per clear, want 0", n)
	}
}

func BenchmarkClear(b *testing.B) {
	s := NewScreen(200, 60, nil)
	clear := []byte("\x1b[2J")
	b.ReportAllocs()
	for b.Loop() {
		s.Write(clear)
	}
}
