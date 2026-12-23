package tiff

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"io"
	"math"
	"sync/atomic"
	"testing"
	"time"
)

// wideTilePage is a 1x1 RGB page with 16 samples of 16 bits and one
// side x side tile (#557).
func wideTilePage(side uint32) []byte {
	var bps []byte
	for range 16 {
		bps = binary.LittleEndian.AppendUint16(bps, 16)
	}
	return tiny(bps,
		[4]uint32{256, 4, 1, 1}, [4]uint32{257, 4, 1, 1}, [4]uint32{258, 3, 16, 8},
		[4]uint32{259, 3, 1, 1}, [4]uint32{262, 3, 1, 2}, [4]uint32{277, 3, 1, 16},
		[4]uint32{322, 4, 1, side}, [4]uint32{323, 4, 1, side},
		[4]uint32{324, 4, 1, 8}, [4]uint32{325, 4, 1, 1})
}

// #557: one strip or tile buffer could be 32 bytes per MaxPixels pixel.
func TestChunkBufferBound(t *testing.T) {
	file := wideTilePage(1024)
	f, err := (&Decoder{MaxPixels: 1 << 20}).Open(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	n := allocated(func() { _, err = f.Decode(0) })
	if n > 9<<20 {
		t.Errorf("allocated %d MiB, more than 8 bytes per MaxPixels pixel (err %v)", n>>20, err)
	}
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("err = %v, want ErrTooLarge", err)
	}
	// At the default limit the same page asked for a 2 GiB buffer: a
	// panic on 32-bit.
	file = wideTilePage(8192)
	n = allocated(func() { _, err = Decode(struct{ *bytes.Reader }{bytes.NewReader(file)}) })
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("default limit: err = %v, want ErrTooLarge", err)
	}
	if n > 64<<20 {
		t.Errorf("default limit: allocated %d MiB", n>>20)
	}
}

// #557: on 32-bit, a MaxPixels whose image bytes do not fit an int is
// clamped, so the destination image cannot panic.
func TestHugeMaxPixels32(t *testing.T) {
	if math.MaxInt > math.MaxInt32 {
		t.Skip("allocates 1.5 GiB on 64-bit; run with GOARCH=386")
	}
	file := tiny([]byte{8, 0, 8, 0, 8, 0},
		[4]uint32{256, 4, 1, 32768}, [4]uint32{257, 4, 1, 16384}, [4]uint32{258, 3, 3, 8},
		[4]uint32{259, 3, 1, 1}, [4]uint32{262, 3, 1, 2}, [4]uint32{277, 3, 1, 3},
		[4]uint32{273, 4, 1, 8}, [4]uint32{279, 4, 1, 6})
	for _, mp := range []int{1 << 29, math.MaxInt, -1} {
		f, err := (&Decoder{MaxPixels: mp}).Open(bytes.NewReader(file), int64(len(file)))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Decode(0); !errors.Is(err, ErrTooLarge) {
			t.Errorf("MaxPixels %d: err = %v, want ErrTooLarge", mp, err)
		}
	}
}

// eobRunJPEG is a grey progressive JPEG of w x h whose only scan is an AC
// scan made of end-of-band runs: 125 bytes for 8192x8192 (#558).
func eobRunJPEG(w, h int) []byte {
	b := []byte{0xff, 0xd8,
		0xff, 0xc4, 0, 20, 0x10, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xe0, // DHT: AC 0, code "0" = EOB run of 2^14 + 14 bits
		0xff, 0xc2, 0, 11, 8, byte(h >> 8), byte(h), byte(w >> 8), byte(w), 1, 1, 0x11, 0, // SOF2
		0xff, 0xda, 0, 8, 1, 1, 0x00, 1, 63, 0} // SOS: Ss 1, Se 63
	var acc uint32
	nb := 0
	for done := 0; done < ((w+7)/8)*((h+7)/8); done += 16384 + 0x2aaa {
		acc, nb = acc<<15|0x2aaa, nb+15
		for ; nb >= 8; nb -= 8 {
			b = append(b, byte(acc>>(nb-8)))
		}
	}
	return append(b, byte(acc<<(8-nb)), 0, 0, 0xff, 0xd9)
}

// jpegTilePage is a 1 x (side*tiles) grey JPEG page whose tiles all
// point at one side x side JPEG.
func jpegTilePage(side, tiles int, bps uint32) []byte {
	data := eobRunJPEG(side, side)
	jlen := len(data)
	data = append(data, 0) // even
	offs := 8 + len(data)
	for range tiles {
		data = binary.LittleEndian.AppendUint32(data, 8)
	}
	cnts := 8 + len(data)
	for range tiles {
		data = binary.LittleEndian.AppendUint32(data, uint32(jlen))
	}
	return tiny(data,
		[4]uint32{256, 4, 1, 1}, [4]uint32{257, 4, 1, uint32(side * tiles)},
		[4]uint32{258, 3, 1, bps},
		[4]uint32{259, 3, 1, 7}, [4]uint32{262, 3, 1, 1}, [4]uint32{277, 3, 1, 1},
		[4]uint32{322, 4, 1, uint32(side)}, [4]uint32{323, 4, 1, uint32(side)},
		[4]uint32{324, 4, uint32(tiles), uint32(offs)}, [4]uint32{325, 4, uint32(tiles), uint32(cnts)})
}

// #558: JPEG tiles escaped the work bound when BitsPerSample was 0 or 1,
// and the bound counted stored bytes, not decoded pixels.
func TestJPEGTileWorkBound(t *testing.T) {
	for _, tc := range []struct {
		bps   uint32
		tiles int
		want  error
	}{
		{0, 3, ErrUnsupported},
		{1, 3, ErrUnsupported},
		// BitsPerSample 8: the work bound is 4 pages at the limit, so
		// the fifth tile at the pixel limit is
		// refused.
		{8, 5, ErrTooLarge},
	} {
		file := jpegTilePage(1024, tc.tiles, tc.bps)
		f, err := (&Decoder{MaxPixels: 1 << 20}).Open(bytes.NewReader(file), int64(len(file)))
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		n := allocated(func() { _, err = f.Decode(0) })
		if !errors.Is(err, tc.want) {
			t.Errorf("BitsPerSample %d: err = %v, want %v", tc.bps, err, tc.want)
		}
		// Four 1 MiB tiles decode at most: about 5 MiB each.
		if n > 64<<20 || time.Since(start) > 10*time.Second {
			t.Errorf("BitsPerSample %d: %d MiB allocated, %v", tc.bps, n>>20, time.Since(start))
		}
	}
	// The same tiles inside the bound still decode.
	file := jpegTilePage(512, 2, 8)
	f, err := new(Decoder).Open(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	if m, err := f.Decode(0); err != nil || m.Bounds() != image.Rect(0, 0, 1, 1024) {
		t.Errorf("in bound: %v", err)
	}
}

// #559: a very large or negative MaxPixels means no limit and must not
// wrap the bounds derived from it.
func TestMaxPixelsNoLimit(t *testing.T) {
	var buf bytes.Buffer
	if err := Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1024, 1024)), nil); err != nil {
		t.Fatal(err)
	}
	for _, mp := range []int{math.MaxInt / 1024, math.MaxInt / 2, math.MaxInt, -1, math.MinInt} {
		f, err := (&Decoder{MaxPixels: mp}).Open(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Decode(0); err != nil {
			t.Errorf("MaxPixels %d refuses a 1024x1024 image: %v", mp, err)
		}
		// The stream bound saturates too.
		if _, err := (&Decoder{MaxPixels: mp}).open(bytes.NewBuffer(buf.Bytes())); err != nil {
			t.Errorf("MaxPixels %d: stream: %v", mp, err)
		}
	}
	// Zero is the default; negative is no limit.
	big := tiny([]byte{0},
		[4]uint32{256, 4, 1, 1 << 14}, [4]uint32{257, 4, 1, 1<<12 + 1}, [4]uint32{258, 3, 1, 8},
		[4]uint32{259, 3, 1, 1}, [4]uint32{262, 3, 1, 1},
		[4]uint32{273, 4, 1, 8}, [4]uint32{278, 4, 1, 1}, [4]uint32{279, 4, 1, 1})
	f, err := new(Decoder).Open(bytes.NewReader(big), int64(len(big)))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Pages[0].check(f.d.maxPixels()); !errors.Is(err, ErrTooLarge) {
		t.Errorf("zero MaxPixels: %v, want the default limit", err)
	}
	f.d.MaxPixels = -1
	if err := f.Pages[0].check(f.d.maxPixels()); err != nil {
		t.Errorf("negative MaxPixels: %v", err)
	}
	// MaxPages: negative is no limit.
	pages := mustRead(t, "im-pages.tif")
	if f, err := (&Decoder{MaxPages: -1}).Open(bytes.NewReader(pages), int64(len(pages))); err != nil || len(f.Pages) < 2 {
		t.Errorf("MaxPages -1: %v", err)
	}
}

// grayStrips is a w x h 8-bit grey page in strips of rows rows, every
// strip pointing at the same count bytes at offset 8.
func grayStrips(w, h, rows uint32, data []byte, count uint32) []byte {
	n := (h + rows - 1) / rows
	pad := append(bytes.Clone(data), make([]byte, len(data)&1)...)
	offs := 8 + len(pad)
	for range n {
		pad = binary.LittleEndian.AppendUint32(pad, 8)
	}
	cnts := 8 + len(pad)
	for range n {
		pad = binary.LittleEndian.AppendUint32(pad, count)
	}
	if n == 1 { // one value is stored in the entry itself
		offs, cnts = 8, int(count)
	}
	return tiny(pad,
		[4]uint32{256, 4, 1, w}, [4]uint32{257, 4, 1, h}, [4]uint32{258, 3, 1, 8},
		[4]uint32{259, 3, 1, 1}, [4]uint32{262, 3, 1, 1},
		[4]uint32{273, 4, n, uint32(offs)}, [4]uint32{278, 4, 1, rows}, [4]uint32{279, 4, n, uint32(cnts)})
}

// grayTiles is a w x h 8-bit grey page of tw x th tiles, every tile
// pointing at the same count bytes at offset 8.
func grayTiles(w, h, tw, th uint32, data []byte, count uint32) []byte {
	n := ((w + tw - 1) / tw) * ((h + th - 1) / th)
	pad := append(bytes.Clone(data), make([]byte, len(data)&1)...)
	offs := 8 + len(pad)
	for range n {
		pad = binary.LittleEndian.AppendUint32(pad, 8)
	}
	cnts := 8 + len(pad)
	for range n {
		pad = binary.LittleEndian.AppendUint32(pad, count)
	}
	if n == 1 { // one value is stored in the entry itself
		offs, cnts = 8, int(count)
	}
	return tiny(pad,
		[4]uint32{256, 4, 1, w}, [4]uint32{257, 4, 1, h}, [4]uint32{258, 3, 1, 8},
		[4]uint32{259, 3, 1, 1}, [4]uint32{262, 3, 1, 1},
		[4]uint32{322, 4, 1, tw}, [4]uint32{323, 4, 1, th},
		[4]uint32{324, 4, n, uint32(offs)}, [4]uint32{325, 4, n, uint32(cnts)})
}

func decodeErr(t *testing.T, d *Decoder, file []byte) error {
	t.Helper()
	f, err := d.Open(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.Decode(0)
	return err
}

// #560: each hostile-input limit has a test that fails without it.
func TestLimitsEach(t *testing.T) {
	d := &Decoder{MaxPixels: 1 << 16}
	// Page over MaxPixels in 1-row strips (each strip is within it).
	if err := decodeErr(t, d, grayStrips(256, 257, 1, make([]byte, 256), 256)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("page over MaxPixels: %v", err)
	}
	// One tile over MaxPixels on a 1x1 page.
	if err := decodeErr(t, d, grayTiles(1, 1, 512, 512, []byte{1}, 1)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("tile over MaxPixels: %v", err)
	}
	// Overhanging tiles, each within MaxPixels, whose total passes the
	// work bound (4 pages at the limit + 1 MiB): 21 tiles of 64 KiB on
	// a 1 x 5376 page.
	var err error
	file := grayTiles(1, 256*21, 256, 256, []byte{1}, 1)
	n := allocated(func() { err = decodeErr(t, d, file) })
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("work bound: %v", err)
	}
	if n > 1<<20 {
		t.Errorf("work bound: %d KiB allocated", n>>10)
	}
	// More than 2^20 strips.
	if err := decodeErr(t, new(Decoder), grayStrips(1, 1<<20+1, 1, []byte{1}, 1)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("maxChunks: %v", err)
	}
}

// countingReaderAt counts the bytes read through it.
type countingReaderAt struct {
	r io.ReaderAt
	n atomic.Int64
}

func (c *countingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.r.ReadAt(p, off)
	c.n.Add(int64(n))
	return n, err
}

// #560: a strip whose byte count is far over twice its decoded size
// reads at most that plus 4 KiB.
func TestStripReadLimit(t *testing.T) {
	file := grayStrips(4, 4, 4, make([]byte, 1<<20), 1<<20)
	r := &countingReaderAt{r: bytes.NewReader(file)}
	f, err := new(Decoder).Open(r, int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	before := r.n.Load()
	if _, err := f.Decode(0); err != nil {
		t.Fatal(err)
	}
	if got := r.n.Load() - before; got > 2*16+chunkSlack+64 {
		t.Errorf("a 16-byte strip read %d bytes", got)
	}
}

// #560: an IFD of more than 4096 entries is refused.
func TestMaxIFDEntries(t *testing.T) {
	entries := [][4]uint32{
		{256, 4, 1, 1}, {257, 4, 1, 1}, {258, 3, 1, 8}, {259, 3, 1, 1}, {262, 3, 1, 1},
		{273, 4, 1, 8}, {279, 4, 1, 1},
	}
	for len(entries) <= maxIFDEntries {
		entries = append(entries, [4]uint32{65000, 3, 1, 0})
	}
	file := tiny([]byte{0}, entries...)
	if _, err := new(Decoder).Open(bytes.NewReader(file), int64(len(file))); !errors.Is(err, ErrFormat) {
		t.Errorf("%d entries: %v", len(entries), err)
	}
	file = tiny([]byte{0}, entries[:maxIFDEntries]...)
	if _, err := new(Decoder).Open(bytes.NewReader(file), int64(len(file))); err != nil {
		t.Errorf("%d entries: %v", maxIFDEntries, err)
	}
}

// frev-L LOW: a palette with a transparent colour keeps its alpha.
func TestEncodeTransparentPalette(t *testing.T) {
	m := image.NewPaletted(image.Rect(0, 0, 2, 1), color.Palette{color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 0, 255, 0}})
	m.Pix[1] = 1
	var buf bytes.Buffer
	if err := Encode(&buf, m, nil); err != nil {
		t.Fatal(err)
	}
	got, err := Decode(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, a := got.At(1, 0).RGBA(); a != 0 {
		t.Errorf("transparent pixel decodes with alpha %d", a)
	}
	if r, _, _, a := got.At(0, 0).RGBA(); r != 0xffff || a != 0xffff {
		t.Errorf("opaque pixel %v", got.At(0, 0))
	}
}

// shortReaderAt is shorter than the size Open is given.
type shortReaderAt struct{ b []byte }

func (s shortReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off >= int64(len(s.b)) {
		return 0, io.EOF
	}
	n := copy(p, s.b[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// frev-L LOW: a short read is an error, not zero-filled data.
func TestShortReaderAt(t *testing.T) {
	file := grayStrips(4, 4, 4, make([]byte, 16), 16)
	f, err := new(Decoder).Open(shortReaderAt{file}, int64(len(file))+64)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.readAt(int64(len(file))-4, 32); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("short read: %v", err)
	}
	if b, err := f.readAt(0, int64(len(file))); err != nil || len(b) != len(file) {
		t.Errorf("full read: %v", err)
	}
}

// #557 review: with no pixel limit a tile's byte count must not wrap. A
// 1x1 page of 16 16-bit samples in one 2^30 x 2^29 tile has 2^64 bytes,
// which wrapped to 0 and indexed past the tile buffer.
func TestChunkBytesWrap(t *testing.T) {
	file := tiny([]byte{0},
		[4]uint32{256, 4, 1, 1}, [4]uint32{257, 4, 1, 1}, [4]uint32{258, 3, 1, 16},
		[4]uint32{259, 3, 1, 1}, [4]uint32{262, 3, 1, 2}, [4]uint32{277, 3, 1, 16},
		[4]uint32{322, 4, 1, 1 << 30}, [4]uint32{323, 4, 1, 1 << 29},
		[4]uint32{324, 4, 1, 8}, [4]uint32{325, 4, 1, 1})
	var u uint64 = 1 << 62
	big := int(u) // 0 (the default) on 32-bit platforms
	for _, mp := range []int{-1, big} {
		if err := decodeErr(t, &Decoder{MaxPixels: mp}, file); !errors.Is(err, ErrTooLarge) {
			t.Errorf("MaxPixels %d: %v, want ErrTooLarge", mp, err)
		}
	}
}

// tinyChunks is a page of n tiny strips or tiles that share one stream:
// 8x8 tiles of 8-bit grey, or 8x8 JPEG strips.
func tinyChunks(t testing.TB, compression, n uint32) []byte {
	var stream []byte
	switch compression {
	case 7:
		s, tables := tinyJPEG(t)
		return jpegStrips(s, tables, int(n), true)
	case 8:
		var b bytes.Buffer
		z := zlib.NewWriter(&b)
		z.Write(bytes.Repeat([]byte{100}, 64))
		z.Close()
		stream = b.Bytes()
	default:
		stream = lzwEncode(bytes.Repeat([]byte{100}, 64))
	}
	file := grayTiles(8, 8*n, 8, 8, stream, uint32(len(stream)))
	i := bytes.Index(file, []byte{3, 1, 3, 0, 1, 0, 0, 0}) // Compression
	file[i+8] = byte(compression)
	return file
}

// TestChunkFixedCost checks that the cost each strip or tile has whatever
// its size is bounded: a page of a million is refused before any is
// decoded, and Deflate tiles share one decoder.
func TestChunkFixedCost(t *testing.T) {
	for _, c := range []uint32{5, 7, 8} {
		file := tinyChunks(t, c, 1<<20)
		f, err := new(Decoder).Open(bytes.NewReader(file), int64(len(file)))
		if err != nil {
			t.Fatal(err)
		}
		n := allocated(func() { _, err = f.Decode(0) })
		if !errors.Is(err, ErrTooLarge) || n > 1<<20 {
			t.Errorf("compression %d, 2^20 tiles: %v, %d KiB allocated", c, err, n>>10)
		}
	}
	const tiles = 1 << 14
	file := tinyChunks(t, 8, tiles)
	f, err := new(Decoder).Open(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	var m image.Image
	n := allocated(func() { m, err = f.Decode(0) })
	if err != nil {
		t.Fatal(err)
	}
	if n > 16<<20 { // 40 KiB a tile with a decoder for each: 640 MiB
		t.Errorf("%d Deflate tiles allocated %d MiB", tiles, n>>20)
	}
	if g := m.(*image.Gray); g.Pix[0] != 100 || g.Pix[len(g.Pix)-1] != 100 {
		t.Error("wrong pixels")
	}
	// A page of ordinary small tiles passes with a small MaxPixels too.
	for _, c := range []uint32{5, 7, 8} {
		file := tinyChunks(t, c, 1<<12)
		if err := decodeErr(t, &Decoder{MaxPixels: 1 << 20}, file); err != nil {
			t.Errorf("compression %d, 4096 tiles: %v", c, err)
		}
	}
}
