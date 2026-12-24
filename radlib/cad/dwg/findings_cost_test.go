package dwg

import (
	"bytes"
	"runtime"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// Files whose classes section is as costly as it can be for its bytes: every
// number used, and the shortest classes there are.
func TestFindingsCostClasses(t *testing.T) {
	secs := r2004Sections(t, mustWriteAs(t, &drawing.Drawing{}, R2004))
	for _, s := range secs {
		if s.name != secClasses {
			continue
		}
		w := &bitWriter{ver: R2004}
		w.bs(0)
		w.rc(0)
		w.rc(0)
		w.bit(true)
		for i := range 1 << 16 {
			w.bs(int16(i))
			w.bs(0)
			w.text(nil)
			w.text(nil)
			w.text([]byte("A"))
			w.bit(false)
			w.bs(0x1F3)
			for range 5 {
				w.bl(0)
			}
		}
		s.data = sizedSection(sentClassesStart, sentClassesEnd, w.bytes(), false)
	}
	if err := readCost(t, "classes", mustContainerAs(t, secs, R2004), 30); err != nil {
		t.Error(err)
	}
}

// What the maps of an R2007 container cost for the bytes of the file: many
// sections without pages, and many pages that no section has.
func TestFindingsCostMaps2007(t *testing.T) {
	n := 100000
	if testing.Short() {
		n = 5000
	}
	for name, secs := range map[string][]sec2007{
		"many sections": func() (s []sec2007) {
			for i := range n {
				s = append(s, sec2007{name: string([]rune{rune(0x4E00 + i%20000), rune(0x4E00 + i/20000)}), pageSize: 0x7400, encoding: 4})
			}
			return s
		}(),
		"many pages": {{name: secObjects, data: bytes.Repeat([]byte{1}, 128*n), pageSize: 128, encoding: 1}},
	} {
		b := build2007(secs)
		var m0, m1 runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m0)
		c, err := open2007(b, 1<<30)
		runtime.ReadMemStats(&m1)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		alloc := m1.TotalAlloc - m0.TotalAlloc
		t.Logf("%s: file %d bytes, %d sections, %d pages, allocated %d, %.1f a byte", name, len(b), len(c.secs), len(c.pages), alloc, float64(alloc)/float64(len(b)))
		if alloc > 30*uint64(len(b))+1<<20 {
			t.Errorf("%s: allocated %d bytes for a file of %d", name, alloc, len(b))
		}
	}
}
