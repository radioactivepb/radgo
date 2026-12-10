package apng

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"math"
	"runtime"
	"testing"
)

// allocated returns the bytes f allocates on the heap.
func allocated(f func()) uint64 {
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	f()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}

// bombFile builds an APNG of frames full-canvas frames of side x side,
// 1-bit grey, all zero: each frame compresses to a few hundred bytes.
func bombFile(t *testing.T, frames, side int) []byte {
	var raw bytes.Buffer
	row := make([]byte, 1+(side+7)/8)
	for y := 0; y < side; y++ {
		raw.Write(row)
	}
	var z bytes.Buffer
	zw, _ := zlib.NewWriterLevel(&z, zlib.BestCompression)
	zw.Write(raw.Bytes())
	zw.Close()
	idat := z.Bytes()

	var b bytes.Buffer
	b.Write(signature)
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr, uint32(side))
	binary.BigEndian.PutUint32(ihdr[4:], uint32(side))
	ihdr[8] = 1 // bit depth; colour type 0 (grey)
	writeChunk(&b, "IHDR", ihdr)
	actl := make([]byte, 8)
	binary.BigEndian.PutUint32(actl, uint32(frames))
	writeChunk(&b, "acTL", actl)
	seq := uint32(0)
	for i := 0; i < frames; i++ {
		fctl := make([]byte, 26)
		binary.BigEndian.PutUint32(fctl, seq)
		binary.BigEndian.PutUint32(fctl[4:], uint32(side))
		binary.BigEndian.PutUint32(fctl[8:], uint32(side))
		binary.BigEndian.PutUint16(fctl[20:], 1)
		binary.BigEndian.PutUint16(fctl[22:], 10)
		writeChunk(&b, "fcTL", fctl)
		seq++
		if i == 0 {
			writeChunk(&b, "IDAT", idat)
			continue
		}
		fd := make([]byte, 4, 4+len(idat))
		binary.BigEndian.PutUint32(fd, seq)
		writeChunk(&b, "fdAT", append(fd, idat...))
		seq++
	}
	writeChunk(&b, "IEND", nil)
	return b.Bytes()
}

// Issue #30 (security F2/F5): frames that compress to a few hundred bytes
// each could hold up to 2^28 pixels (1 GiB) under the old default. Now the
// frames together are held to DefaultMaxTotalBytes: 160 frames of
// 2048 x 2048 (2.5 GiB as NRGBA) give only the default image.
func TestDefaultBudgetBoundsBomb(t *testing.T) {
	const side, frames = 2048, 160
	data := bombFile(t, frames, side)
	if len(data) > 256<<10 {
		t.Fatalf("bomb is %d bytes", len(data))
	}
	var nf int
	n := allocated(func() {
		a, info, err := (&Decoder{}).DecodeAll(data)
		if err != nil {
			t.Errorf("DecodeAll: %v", err)
			return
		}
		if info.Animated {
			t.Errorf("animation over the budget was decoded")
		}
		nf = len(a.Frames)
	})
	if nf != 1 {
		t.Fatalf("%d frames, want the default image only", nf)
	}
	// The default image costs about 2 x 16 MiB (decode and NRGBA copy);
	// all frames would be 160 x 16 MiB.
	if n > 64<<20 {
		t.Fatalf("DecodeAll allocated %d MiB", n>>20)
	}

	// The budget is decoded bytes: 3 frames of 64 x 64 are 48 KiB.
	small := bombFile(t, 3, 64)
	if _, info, err := (&Decoder{MaxTotalBytes: 3*4*64*64 - 1}).DecodeAll(small); err != nil || info.Animated {
		t.Fatalf("over MaxTotalBytes: animated %v, %v", info != nil && info.Animated, err)
	}
	if a, info, err := (&Decoder{MaxTotalBytes: 3 * 4 * 64 * 64}).DecodeAll(small); err != nil || !info.Animated || len(a.Frames) != 3 {
		t.Fatalf("within MaxTotalBytes: %v", err)
	}
	// MaxPixels alone keeps its old meaning for the total.
	if _, info, _ := (&Decoder{MaxPixels: 3*64*64 - 1}).DecodeAll(small); info.Animated {
		t.Fatal("MaxPixels no longer bounds the frames' total area")
	}
}

func TestDefaultMaxPixels(t *testing.T) {
	if _, err := (&Decoder{}).Parse(bombFile(t, 1, 8192)); err != nil {
		t.Fatalf("8192 x 8192: %v", err)
	}
	b := bombFile(t, 1, 8192)
	binary.BigEndian.PutUint32(b[len(signature)+8+4:], 8193) // IHDR height; CRC is not checked here
	if _, err := (&Decoder{}).Parse(b); err != ErrTooLarge {
		t.Fatalf("8192 x 8193: %v, want ErrTooLarge", err)
	}
}

// MaxPixels: math.MaxInt (no limit) must not overflow the derived total.
func TestMaxPixelsNoLimit(t *testing.T) {
	a, info, err := (&Decoder{MaxPixels: math.MaxInt}).DecodeAll(bombFile(t, 3, 64))
	if err != nil || !info.Animated || len(a.Frames) != 3 {
		t.Fatalf("MaxPixels math.MaxInt: animated %v, %v", info != nil && info.Animated, err)
	}
}
