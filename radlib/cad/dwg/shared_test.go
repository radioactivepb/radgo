package dwg_test

import (
	"io"
	"runtime"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/dwg"
)

// The entities of a drawing that a reader made can share one long name, which
// Write must not go through again for each of them.
func TestWriteSharedLongNames(t *testing.T) {
	name := "<" + strings.Repeat("L", 30000)
	d := &drawing.Drawing{
		Layers:     []drawing.Layer{{Name: name}},
		Linetypes:  []drawing.Linetype{{Name: name, Pattern: []float64{1, -1}}},
		TextStyles: []drawing.TextStyle{{Name: name}},
	}
	st := drawing.Style{Layer: name, Linetype: name}
	for range 1000 {
		d.Entities = append(d.Entities, &drawing.Text{Style: st, TextStyle: name, Height: 1, Value: "a"})
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if err := dwg.Write(io.Discard, d, nil); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	// Three names of 30 KB, 1,000 times each, are 90 MB.
	if n := after.TotalAlloc - before.TotalAlloc; n > 20<<20 {
		t.Errorf("Write allocated %d bytes", n)
	}
}
