package meta

import (
	"encoding/binary"
	"runtime"
	"testing"
)

func ilocTestBox(typ string, payload ...[]byte) []byte {
	n := 8
	for _, p := range payload {
		n += len(p)
	}
	b := binary.BigEndian.AppendUint32(nil, uint32(n))
	b = append(b, typ...)
	for _, p := range payload {
		b = append(b, p...)
	}
	return b
}

// Regression test for #266: iloc v2 with offset/length size 0 and 65535 extents per item: 10 bytes of
// input make parseIloc append 65535 extents (1 MiB).
func TestHeifIlocAmplification(t *testing.T) {
	items := 300
	il := []byte{2, 0, 0, 0, 0x00, 0x00} // version 2, flags, offSize=lenSize=0, base=idx=0
	il = binary.BigEndian.AppendUint32(il, uint32(items))
	for i := 0; i < items; i++ {
		il = binary.BigEndian.AppendUint32(il, uint32(i+1)) // id
		il = append(il, 0, 0)                               // construction method
		il = append(il, 0, 0)                               // data ref
		il = append(il, 0xFF, 0xFF)                         // extent count 65535
	}
	file := ilocTestBox("ftyp", []byte("heic\x00\x00\x00\x00"))
	file = append(file, ilocTestBox("meta", []byte{0, 0, 0, 0}, ilocTestBox("iloc", il))...)
	t.Logf("input bytes: %d", len(file))
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	if _, err := ReadBytes(file); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&b)
	t.Logf("allocated: %d MiB", (b.TotalAlloc-a.TotalAlloc)>>20)
	if b.TotalAlloc-a.TotalAlloc > 100<<20 {
		t.Fatalf("%d-byte file made Read allocate %d MiB", len(file), (b.TotalAlloc-a.TotalAlloc)>>20)
	}
}
