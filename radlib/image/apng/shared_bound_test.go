package apng

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"runtime"
	"testing"
)

// #410: each frame is rebuilt with the shared chunks, so only what
// image/png reads (PLTE and tRNS, at most two of each) may be shared;
// colour-space chunks of any size must not be copied per frame.
func TestSharedChunksBounded(t *testing.T) {
	const frames = 50
	var b bytes.Buffer
	b.Write(signature)
	writeChunk(&b, "IHDR", []byte{0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0})
	actl := make([]byte, 8)
	binary.BigEndian.PutUint32(actl, frames)
	writeChunk(&b, "acTL", actl)
	for range 8 {
		writeChunk(&b, "iCCP", make([]byte, 64<<10))
		writeChunk(&b, "sBIT", make([]byte, 64<<10))
		writeChunk(&b, "cHRM", make([]byte, 64<<10))
		writeChunk(&b, "gAMA", []byte{0, 0, 0xb1, 0x8f})
		writeChunk(&b, "sRGB", []byte{0})
	}
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	zw.Write([]byte{0, 1, 2, 3, 4})
	zw.Close()
	seq := uint32(0)
	for i := range frames {
		f := make([]byte, 26)
		binary.BigEndian.PutUint32(f, seq)
		seq++
		binary.BigEndian.PutUint32(f[4:], 1)
		binary.BigEndian.PutUint32(f[8:], 1)
		writeChunk(&b, "fcTL", f)
		if i == 0 {
			writeChunk(&b, "IDAT", z.Bytes())
			continue
		}
		d := binary.BigEndian.AppendUint32(nil, seq)
		seq++
		writeChunk(&b, "fdAT", append(d, z.Bytes()...))
	}
	writeChunk(&b, "IEND", nil)

	cs, err := readChunks(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	var info Info
	shared, _, ok := parse(cs, &info)
	if !ok || len(shared) != 0 {
		t.Fatalf("parse: ok=%v, %d shared chunks; want ok and none", ok, len(shared))
	}
	if info.Gamma != 0xb18f || info.SRGB != 0 {
		t.Errorf("metadata lost: gamma %d, sRGB %d", info.Gamma, info.SRGB)
	}
	a, _, err := (&Decoder{}).DecodeAll(b.Bytes())
	if err != nil || len(a.Frames) != frames {
		t.Fatalf("DecodeAll: %v", err)
	}
}

// #414: Parse reads only the first iCCP chunk, even when it does not
// decode, so later ones are not inflated (up to 64 MiB each) too.
func TestICCPReadOnce(t *testing.T) {
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	zw.Write(make([]byte, 4<<20))
	zw.Close()
	bad := append([]byte("x\x00\x00"), z.Bytes()...)
	bad[len(bad)-1] ^= 0xff // wrong Adler-32: refused after inflating
	const n = 16
	var b bytes.Buffer
	b.Write(signature)
	writeChunk(&b, "IHDR", []byte{0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0})
	for range n {
		writeChunk(&b, "iCCP", bad)
	}
	writeChunk(&b, "IEND", nil)
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	info, err := (&Decoder{}).Parse(b.Bytes())
	runtime.ReadMemStats(&m1)
	if err != nil || info.ICC != nil {
		t.Fatalf("Parse: %v, ICC %d bytes", err, len(info.ICC))
	}
	// One inflation is about 8 MiB with io.ReadAll's growth; sixteen
	// would be over 100 MiB.
	if mb := (m1.TotalAlloc - m0.TotalAlloc) >> 20; mb > 32 {
		t.Errorf("Parse allocated %d MiB; want one profile's worth", mb)
	}
}
