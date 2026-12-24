package dwg

import (
	"bytes"
	"runtime"
	"testing"
	"time"
)

// longName gives the table entry h of the file of x a long name.
func (x *blockFile) longName(t *testing.T, h uint64, n int) {
	t.Helper()
	x.objs[h] = rebuild(t, x.b, h, nil, func(w *bitWriter, o *rdObj) {
		r := *o.main
		r.text()
		w.text(bytes.Repeat([]byte("n"), n))
		copyBits(w, r.b, r.p, o.end)
	}, nil)
}

// inModel puts the parts in model space, in place of the line.
func (x *blockFile) inModel(t *testing.T, ps []part) {
	t.Helper()
	f, err := parseFile(x.b, readLimits(nil), false)
	if err != nil {
		t.Fatal(err)
	}
	_, hard, err := f.control(f.hv("BLOCK_CONTROL"), typeBlockControl, 2)
	if err != nil {
		t.Fatal(err)
	}
	ms, err := f.modelSpace()
	if err != nil {
		t.Fatal(err)
	}
	var hs []uint64
	for _, p := range ps {
		h := x.alloc()
		x.entity(h, entityCommon{mode: entMspace}, p)
		hs = append(hs, h)
	}
	x.objs[hard[0]] = ownList(t, x.b, hard[0], int32(len(hs)), hs, ms.blk, ms.endblk, ms.layout)
}

func parts1(n int, p part) []part {
	ps := make([]part, n)
	for i := range ps {
		ps[i] = p
	}
	return ps
}

// expandCost reads the file of x with Expand and reports what it allocates
// for each byte that its pages decompress to, and how long it takes.
func expandCost(t *testing.T, x *blockFile) (perByte, seconds float64) {
	t.Helper()
	b := x.file(t)
	c, err := openContainer(b, 1<<30, false)
	if err != nil {
		t.Fatal(err)
	}
	var size int64
	for _, s := range []string{secHeader, secClasses, secHandles, secObjects} {
		size += int64(c.secs[s].size)
	}
	runtime.GC()
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	start := time.Now()
	d, _, err := expanding(b, ReadOptions{})
	seconds = time.Since(start).Seconds()
	runtime.ReadMemStats(&m1)
	n := 0
	if d != nil {
		n = len(d.Entities)
	}
	alloc := m1.TotalAlloc - m0.TotalAlloc
	perByte = float64(alloc) / float64(size)
	t.Logf("file %d bytes, sections %d, %d entities, allocated %d, %.1f a byte, %.2f s, %v", len(b), size, n, alloc, perByte, seconds, err)
	return perByte, seconds
}

// Expand looks layers and text styles up by name, in capitals, for each
// INSERT in model space, each MTEXT and each TEXT without a height. In a DWG
// file these name them by handle, so that one long name costs a small file
// much time and memory: these files of about 0.2 MB cost 0.7 GB in total, and
// it grows with the square of the file. expand counts such work as steps, but only in blocks
// that an INSERT places.
func TestFindingExpandLongNames(t *testing.T) {
	n := 20000
	if testing.Short() {
		n = 2000
	}
	for name, c := range map[string]func(x *blockFile) []part{
		"layer of INSERTs": func(x *blockFile) []part {
			x.longName(t, x.layer, 30000)
			return parts1(n, insertion{block: x.block("B", [3]float64{})}.part())
		},
		"style of MTEXTs": func(x *blockFile) []part {
			x.longName(t, x.style, 30000)
			return parts1(n, x.mtext(0, 0, "a"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			x := newBlockFile(t, R2004)
			x.inModel(t, c(x))
			if got, _ := expandCost(t, x); got > 40 {
				t.Errorf("%.0f bytes for each byte", got)
			}
		})
	}
}
