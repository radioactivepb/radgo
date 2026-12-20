package apng

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"hash/crc32"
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
// 2048 x 2048 (2.5 GiB as NRGBA) are refused before any pixel is decoded.
// Issue #58: over the budget is ErrTooLarge, not a silent fallback to the
// default image, so a caller can tell it from a still PNG.
func TestDefaultBudgetBoundsBomb(t *testing.T) {
	const side, frames = 2048, 160
	data := bombFile(t, frames, side)
	if len(data) > 256<<10 {
		t.Fatalf("bomb is %d bytes", len(data))
	}
	n := allocated(func() {
		a, info, err := (&Decoder{}).DecodeAll(data)
		if !errors.Is(err, ErrTooLarge) || a != nil || info != nil {
			t.Errorf("DecodeAll over the budget: %v, want ErrTooLarge", err)
		}
	})
	// Refused from the frame headers: not even the default image (16 MiB)
	// is decoded.
	if n > 1<<20 {
		t.Fatalf("DecodeAll allocated %d KiB", n>>10)
	}

	// The budget is decoded bytes: 3 frames of 64 x 64 are 48 KiB.
	small := bombFile(t, 3, 64)
	if _, _, err := (&Decoder{MaxTotalBytes: 3*4*64*64 - 1}).DecodeAll(small); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("over MaxTotalBytes: %v, want ErrTooLarge", err)
	}
	if a, info, err := (&Decoder{MaxTotalBytes: 3 * 4 * 64 * 64}).DecodeAll(small); err != nil || !info.Animated || len(a.Frames) != 3 {
		t.Fatalf("within MaxTotalBytes: %v", err)
	}
	// MaxPixels alone keeps its old meaning for the total.
	if _, _, err := (&Decoder{MaxPixels: 3*64*64 - 1}).DecodeAll(small); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("MaxPixels no longer bounds the frames' total area: %v", err)
	}
	if a, _, err := (&Decoder{MaxPixels: 3 * 64 * 64}).DecodeAll(small); err != nil || len(a.Frames) != 3 {
		t.Fatalf("MaxPixels at the frames' total area: %v", err)
	}
}

// Malformed animation chunks still fall back to the default image (the
// APNG specification asks for it), even when the frames would be over
// the budget: the distinction from ErrTooLarge is deliberate.
func TestMalformedStillFallsBack(t *testing.T) {
	data := bombFile(t, 3, 64)
	// Make acTL claim 4 frames: the animation is malformed.
	i := bytes.Index(data, []byte("acTL"))
	binary.BigEndian.PutUint32(data[i+4:], 4)
	fixCRC(data, i)
	for _, d := range []*Decoder{{}, {MaxTotalBytes: 1}} {
		a, info, err := d.DecodeAll(data)
		if err != nil || info.Animated || len(a.Frames) != 1 {
			t.Fatalf("MaxTotalBytes %d: %v, want the default image", d.MaxTotalBytes, err)
		}
	}
}

// fixCRC recomputes the CRC of the chunk whose type starts at data[i].
func fixCRC(data []byte, i int) {
	n := int(binary.BigEndian.Uint32(data[i-4:]))
	binary.BigEndian.PutUint32(data[i+4+n:], crc32.ChecksumIEEE(data[i:i+4+n]))
}

// Issue #58: Decode returns the first frame and decodes only that frame,
// so its cost does not grow with the number of frames.
func TestDecodeFirstFrameOnly(t *testing.T) {
	const side = 512 // 1 MiB per frame as NRGBA
	one, many := bombFile(t, 1, side), bombFile(t, 100, side)
	var err1, err2 error
	n1 := allocated(func() { _, err1 = Decode(bytes.NewReader(one)) })
	n100 := allocated(func() { _, err2 = Decode(bytes.NewReader(many)) })
	if err1 != nil || err2 != nil {
		t.Fatalf("Decode: %v, %v", err1, err2)
	}
	// Decoding all 100 frames would allocate over 100 MiB more; allow the
	// larger input buffer and chunk list.
	if n100 > n1+4<<20 {
		t.Fatalf("Decode of 100 frames allocated %d KiB, of 1 frame %d KiB", n100>>10, n1>>10)
	}
	// Over the DecodeAll budget, Decode still returns the first frame.
	if _, err := Decode(bytes.NewReader(bombFile(t, 160, 2048))); err != nil {
		t.Fatalf("Decode of an animation over MaxTotalBytes: %v", err)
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

// Issue #108 (DECISIONS.md, 2026-12-09): zero means the default and a
// negative value means no limit, for MaxPixels and MaxTotalBytes.
func TestNegativeLimitsUnlimited(t *testing.T) {
	big := bombFile(t, 1, 8192)
	binary.BigEndian.PutUint32(big[len(signature)+8+4:], 8193) // IHDR height; CRC is not checked here
	if _, err := (&Decoder{MaxPixels: 0}).Parse(big); err != ErrTooLarge {
		t.Fatalf("MaxPixels 0, 8192 x 8193: %v, want ErrTooLarge", err)
	}
	if _, err := (&Decoder{MaxPixels: -1}).Parse(big); err != nil {
		t.Fatalf("MaxPixels -1, 8192 x 8193: %v", err)
	}
	if _, err := (&Decoder{MaxTotalBytes: -1}).Parse(big); err != ErrTooLarge {
		t.Fatalf("MaxTotalBytes -1, 8192 x 8193: %v, want ErrTooLarge", err)
	}
	// Three 64 x 64 frames: over 4*MaxPixels, the total MaxPixels alone
	// sets, but not over a negative MaxTotalBytes.
	small := bombFile(t, 3, 64)
	if _, _, err := (&Decoder{MaxPixels: 64 * 64}).DecodeAll(small); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("MaxPixels 64*64: %v, want ErrTooLarge", err)
	}
	for _, d := range []*Decoder{{MaxPixels: 64 * 64, MaxTotalBytes: -1}, {MaxPixels: -1}, {MaxPixels: -1, MaxTotalBytes: -1}} {
		if a, info, err := d.DecodeAll(small); err != nil || !info.Animated || len(a.Frames) != 3 {
			t.Fatalf("%+v: %v", *d, err)
		}
	}
}
