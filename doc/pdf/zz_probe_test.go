package pdf

import (
	"bytes"
	"runtime"
	"testing"
	"time"
)

func probeOpen(t *testing.T, data []byte) {
	r, err := Open(bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	p, err := r.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	p.Text()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	t.Logf("took %v, heapsys %dMB", time.Since(t0), ms.HeapSys>>20)
}

func TestProbeICC(t *testing.T) {
	probeOpen(t, minimalPDF("/CS0 cs 0 0 m 1 1 l S"))
	d := minimalPDF("/CS0 cs 0 0 m 1 1 l S")
	d = bytes.Replace(d, []byte("/Font<<"), []byte("/ColorSpace<</CS0[/ICCBased]>>/Font<<"), 1)
	probeOpen(t, d)
}

func TestProbeStray(t *testing.T) {
	probeOpen(t, minimalPDF(string(bytes.Repeat([]byte(")"), 40<<20))))
}

func TestProbeSegs(t *testing.T) {
	probeOpen(t, minimalPDF(string(bytes.Repeat([]byte("0 0 m\n"), 20<<20))))
}
