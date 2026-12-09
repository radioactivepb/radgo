package webp

import (
	"bytes"
	"encoding/binary"
	"image"
	"os"
	"runtime"
	"testing"
)

// chunkBytes is one RIFF chunk with its padding byte.
func chunkBytes(id string, payload []byte) []byte {
	var b bytes.Buffer
	b.WriteString(id)
	binary.Write(&b, binary.LittleEndian, uint32(len(payload)))
	b.Write(payload)
	if len(payload)&1 == 1 {
		b.WriteByte(0)
	}
	return b.Bytes()
}

// riffFile wraps chunks in a RIFF WEBP header.
func riffFile(chunks ...[]byte) []byte {
	body := bytes.Join(chunks, nil)
	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(4+len(body)))
	b.WriteString("WEBP")
	b.Write(body)
	return b.Bytes()
}

func put24(b []byte, v int) { b[0], b[1], b[2] = byte(v), byte(v>>8), byte(v>>16) }

// vp8xChunk is a VP8X chunk for a w x h canvas.
func vp8xChunk(flags byte, w, h int) []byte {
	x := make([]byte, 10)
	x[0] = flags
	put24(x[4:], w-1)
	put24(x[7:], h-1)
	return chunkBytes("VP8X", x)
}

// anmfChunk is an ANMF chunk at (x, y) holding the given sub-chunks.
func anmfChunk(x, y, w, h int, flags byte, sub ...[]byte) []byte {
	hd := make([]byte, 16)
	put24(hd[0:], x/2)
	put24(hd[3:], y/2)
	put24(hd[6:], w-1)
	put24(hd[9:], h-1)
	put24(hd[12:], 100)
	hd[15] = flags
	return chunkBytes("ANMF", append(hd, bytes.Join(sub, nil)...))
}

// vp8lSolid is a VP8L payload for a w x h image of one ARGB colour; it
// costs no bits per pixel, so any size takes a few bytes.
func vp8lSolid(w, h int, argb uint32) []byte {
	var bw bitWriter
	bw.put(0x2f, 8)
	bw.put(uint32(w-1), 14)
	bw.put(uint32(h-1), 14)
	bw.put(1, 1) // alpha used
	bw.put(0, 3)
	bw.put(0, 1) // no transform
	bw.put(0, 1) // no color cache
	bw.put(0, 1) // no meta prefix codes
	for _, v := range []uint32{argb >> 8 & 0xff, argb >> 16 & 0xff, argb & 0xff, argb >> 24, 0} {
		bw.put(1, 1) // simple code
		bw.put(0, 1) // one symbol
		bw.put(1, 1) // 8-bit symbol
		bw.put(v, 8)
	}
	return bw.bytes()
}

func TestVP8LSolidHelper(t *testing.T) {
	img, _, err := (&Decoder{}).DecodeImage(riffFile(chunkBytes("VP8L", vp8lSolid(3, 2, 0x80102030))))
	if err != nil {
		t.Fatal(err)
	}
	if img.Rect.Dx() != 3 || img.Rect.Dy() != 2 || !bytes.Equal(img.Pix[:4], []byte{0x10, 0x20, 0x30, 0x80}) {
		t.Fatalf("%v %v", img.Rect, img.Pix[:4])
	}
}

// A VP8X canvas of 2^24 x 2^24 is 2^48 pixels, which wraps to 0 in a
// 32-bit int; it must still be refused.
func TestCanvasAreaOverflow(t *testing.T) {
	data := riffFile(
		vp8xChunk(0x02, 1<<24, 1<<24),
		chunkBytes("ANIM", make([]byte, 6)),
		anmfChunk(0, 0, 1, 1, 0, chunkBytes("VP8L", vp8lSolid(1, 1, 0xff000000))),
	)
	d := &Decoder{}
	if _, err := d.Parse(data); err != errTooBig {
		t.Fatalf("Parse: %v, want errTooBig", err)
	}
	if _, _, err := d.DecodeImage(data); err != errTooBig {
		t.Fatalf("DecodeImage: %v, want errTooBig", err)
	}
	// 65536 x 65537 wraps to 65536 pixels in 32 bits.
	data = riffFile(
		vp8xChunk(0x02, 1<<16, 1<<16+1),
		chunkBytes("ANIM", make([]byte, 6)),
		anmfChunk(0, 0, 1, 1, 0, chunkBytes("VP8L", vp8lSolid(1, 1, 0xff000000))),
	)
	if _, _, err := d.DecodeImage(data); err != errTooBig {
		t.Fatalf("DecodeImage 65536x65537: %v, want errTooBig", err)
	}
}

// DecodeAll holds every frame, and a canvas-sized lossless frame of one
// colour takes a few bytes, so the frames together must stay within
// MaxPixels (as in image/apng), not only each frame.
func TestFrameAreaTotal(t *testing.T) {
	const side = 1024
	frame := anmfChunk(0, 0, side, side, 0, chunkBytes("VP8L", vp8lSolid(side, side, 0xff102030)))
	chunks := [][]byte{vp8xChunk(0x02, side, side), chunkBytes("ANIM", make([]byte, 6))}
	for i := 0; i < 3; i++ {
		chunks = append(chunks, frame)
	}
	data := riffFile(chunks...)
	d := &Decoder{MaxPixels: 2 * side * side}
	if _, _, err := d.DecodeAll(data); err != errTooBig {
		t.Fatalf("DecodeAll of 3 frames over a limit of 2: %v, want errTooBig", err)
	}
	// One frame is decoded for DecodeImage, so it still works.
	if _, _, err := d.DecodeImage(data); err != nil {
		t.Fatalf("DecodeImage: %v", err)
	}
	if a, _, err := (&Decoder{MaxPixels: 3 * side * side}).DecodeAll(data); err != nil || len(a.Frames) != 3 {
		t.Fatalf("DecodeAll within the limit: %v", err)
	}
}

// vp8Tiny is a VP8 key frame header for w x h with a first partition of
// part bytes and a token partition of 16 bytes, all zero.
func vp8Tiny(w, h, part int) []byte {
	b := make([]byte, 10+part+16)
	tag := uint32(part)<<5 | 1<<4 // key frame, version 0, shown
	b[0], b[1], b[2] = byte(tag), byte(tag>>8), byte(tag>>16)
	b[3], b[4], b[5] = 0x9d, 0x01, 0x2a
	binary.LittleEndian.PutUint16(b[6:], uint16(w))
	binary.LittleEndian.PutUint16(b[8:], uint16(h))
	return b
}

// Every macroblock costs more than a bit of the first partition (the
// i16/i4 and chroma mode flags are always coded), so a 16383 x 16383
// frame header with a 16-byte partition cannot decode and must be refused
// before the 400 MB of planes are allocated.
func TestVP8TinyPartition(t *testing.T) {
	data := riffFile(chunkBytes("VP8 ", vp8Tiny(16383, 16383, 16)))
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, _, err := (&Decoder{}).DecodeImage(data)
	runtime.ReadMemStats(&after)
	if err == nil {
		t.Fatal("decoded")
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 16<<20 {
		t.Fatalf("allocated %d MB for a %d-byte file", n>>20, len(data))
	}
}

// libwebp refuses an ALPH chunk whose pre-processing field (bits 4-5) is
// over 1, as it does reserved bits; Pillow 13 (libwebp 1.6.0) fails to
// decode such a file.
func TestAlphaPreprocessing(t *testing.T) {
	data, err := os.ReadFile("testdata/alpha_filter_1.webp")
	if err != nil {
		t.Fatal(err)
	}
	at := bytes.Index(data, []byte("ALPH")) + 8
	if at < 8 {
		t.Fatal("no ALPH chunk")
	}
	for pp := byte(0); pp < 4; pp++ {
		b := append([]byte(nil), data...)
		b[at] = b[at]&^0x30 | pp<<4
		_, _, err := (&Decoder{}).DecodeImage(b)
		if (err == nil) != (pp <= 1) {
			t.Errorf("pre-processing %d: err %v", pp, err)
		}
	}
}

// libwebp's demuxer (and so Chrome and Pillow) takes a frame's size from
// its bitstream, not from the ANMF header, and only checks that the frame
// fits the canvas. Pillow 13 (libwebp 1.6.0) shows the first three files
// with a 2x2 frame at the origin and refuses the last.
func TestFrameSizeFromBitstream(t *testing.T) {
	mk := func(fw, fh, bw, bh, x int) []byte {
		return riffFile(vp8xChunk(0x12, 4, 4), chunkBytes("ANIM", make([]byte, 6)),
			anmfChunk(x, 0, fw, fh, 0, chunkBytes("VP8L", vp8lSolid(bw, bh, 0xff112233))))
	}
	for _, c := range []struct {
		name              string
		fw, fh, bw, bh, x int
	}{
		{"ANMF larger", 4, 4, 2, 2, 0},
		{"ANMF smaller", 1, 1, 2, 2, 0},
		{"ANMF past the canvas", 1 << 20, 3, 2, 2, 0},
	} {
		a, _, err := (&Decoder{}).DecodeAll(mk(c.fw, c.fh, c.bw, c.bh, c.x))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if r := a.Frames[0].Image.Rect; r != image.Rect(0, 0, 2, 2) {
			t.Errorf("%s: frame %v, want (0,0)-(2,2)", c.name, r)
		}
	}
	// A 4x4 bitstream at x=2 leaves the 4x4 canvas, whatever ANMF says.
	if _, err := (&Decoder{}).Parse(mk(2, 2, 4, 4, 2)); err == nil {
		t.Error("frame outside the canvas accepted")
	}
}
