package outlinetext

import (
	"bytes"
	"strings"
	"sync"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// TestDebugWriterRace checks that Options.Debug, a plain bytes.Buffer
// that is not safe for concurrent use, gets whole lines when Recognize
// reads several lines on worker goroutines and when several Recognize
// calls share one Recognizer. Run with -race.
func TestDebugWriterRace(t *testing.T) {
	var polys []Poly
	for i, s := range []string{"TB6-L1 F1-2", "THERMOSTAT SET", "1.2K 20W", "SOV12 AB", "MOTOR 3PH", "PUMP P-101"} {
		for _, p := range outline(t, s, 5, 0, drawing.Point{X: 100, Y: 50 + 40*float64(i)}) {
			p.Tag = len(polys)
			polys = append(polys, p)
		}
	}
	var buf bytes.Buffer
	rz, err := New(&Options{MaxCapH: 40, MinCapH: 1, TouchEps: 0.03, NoSystemFonts: true, Debug: &buf})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := rz.Recognize(polys); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	out := strings.TrimSuffix(buf.String(), "\n")
	if out == "" {
		t.Fatal("no debug output")
	}
	lines := strings.Split(out, "\n")
	for i, l := range lines {
		if !strings.HasPrefix(l, "outlinetext a=") {
			t.Fatalf("line %d of %d is not whole: %q", i, len(lines), l)
		}
	}
}
