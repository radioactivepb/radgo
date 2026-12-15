package avif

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

// Regression test for #267: iloc offset/length sizes of 0 with 65535
// extents per item must not amplify a 3 KB file into GBs.
func TestIlocAmplification(t *testing.T) {
	items := 300
	il := []byte{2, 0, 0, 0, 0x00, 0x00}
	il = binary.BigEndian.AppendUint32(il, uint32(items))
	for i := 0; i < items; i++ {
		il = binary.BigEndian.AppendUint32(il, uint32(i+1))
		il = append(il, 0, 0, 0, 0, 0xFF, 0xFF)
	}
	hdlr := append([]byte{0, 0, 0, 0, 0, 0, 0, 0}, "pict"...)
	hdlr = append(hdlr, make([]byte, 13)...)
	file := ilocTestBox("ftyp", []byte("avif\x00\x00\x00\x00avif"))
	file = append(file, ilocTestBox("meta", []byte{0, 0, 0, 0}, ilocTestBox("hdlr", hdlr), ilocTestBox("iloc", il))...)
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	_, err := new(Decoder).Parse(file)
	runtime.ReadMemStats(&b)
	t.Logf("err=%v input=%d allocated=%d MiB", err, len(file), (b.TotalAlloc-a.TotalAlloc)>>20)
	if b.TotalAlloc-a.TotalAlloc > 100<<20 {
		t.Fatal("amplification")
	}
}
