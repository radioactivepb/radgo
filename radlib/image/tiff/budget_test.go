package tiff

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"runtime"
	"testing"
	"time"
)

// build writes a little-endian TIFF: data at offset 8, then one IFD per
// element of ifds, chained in order. Entries are {tag, type, count,
// value or offset}.
func build(data []byte, ifds ...[][4]uint32) []byte {
	b := []byte{'I', 'I', 42, 0, 0, 0, 0, 0}
	b = append(b, data...)
	if len(b)&1 == 1 {
		b = append(b, 0)
	}
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)))
	for i, ifd := range ifds {
		b = binary.LittleEndian.AppendUint16(b, uint16(len(ifd)))
		for _, e := range ifd {
			b = binary.LittleEndian.AppendUint16(b, uint16(e[0]))
			b = binary.LittleEndian.AppendUint16(b, uint16(e[1]))
			b = binary.LittleEndian.AppendUint32(b, e[2])
			b = binary.LittleEndian.AppendUint32(b, e[3])
		}
		next := uint32(0)
		if i < len(ifds)-1 {
			next = uint32(len(b) + 4)
		}
		b = binary.LittleEndian.AppendUint32(b, next)
	}
	return b
}

// allocated runs fn and returns the bytes it allocated.
func allocated(fn func()) uint64 {
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	fn()
	runtime.ReadMemStats(&m1)
	return m1.TotalAlloc - m0.TotalAlloc
}

// Review 1 PoC: 1024 tiny IFDs whose ICC, XMP and JPEGTables all point
// at one 1 MiB blob made DecodeConfig allocate and keep 3 GiB. Open now
// records only where the blobs are.
func TestSharedMetadataNotEager(t *testing.T) {
	const blob = 1 << 20
	data := make([]byte, blob+1)
	data[blob] = 0 // the one strip's pixel
	ifd := [][4]uint32{
		{256, 4, 1, 1}, {257, 4, 1, 1}, {258, 3, 1, 8}, {259, 3, 1, 1}, {262, 3, 1, 1},
		{273, 4, 1, 8 + blob}, {279, 4, 1, 1},
		{347, 7, blob, 8}, {700, 1, blob, 8}, {34675, 7, blob, 8},
	}
	ifds := make([][][4]uint32, DefaultMaxPages)
	for i := range ifds {
		ifds[i] = ifd
	}
	file := build(data, ifds...)
	var f *File
	var err error
	n := allocated(func() {
		if _, err = DecodeConfig(bytes.NewReader(file)); err != nil {
			return
		}
		f, err = new(Decoder).Open(bytes.NewReader(file), int64(len(file)))
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Pages) != DefaultMaxPages {
		t.Fatalf("%d pages", len(f.Pages))
	}
	if n > 32<<20 {
		t.Errorf("DecodeConfig and Open allocated %d MiB", n>>20)
	}
	// The blobs are still there when asked for, one at a time.
	icc, err := f.ICC(1023)
	if err != nil || len(icc) != blob {
		t.Errorf("ICC: %d bytes, %v", len(icc), err)
	}
	if xmp, err := f.XMP(0); err != nil || len(xmp) != blob {
		t.Errorf("XMP: %d bytes, %v", len(xmp), err)
	}
	if _, err := f.ICC(DefaultMaxPages); err == nil {
		t.Error("ICC past the last page: no error")
	}
}

// A metadata value over 16 MiB is ErrTooLarge when asked for.
func TestMetadataTooLarge(t *testing.T) {
	file := build([]byte{0},
		[][4]uint32{{256, 4, 1, 1}, {257, 4, 1, 1}, {258, 3, 1, 8}, {259, 3, 1, 1}, {262, 3, 1, 1},
			{273, 4, 1, 8}, {279, 4, 1, 1}, {34675, 7, maxMetaBytes + 1, 8}})
	f, err := new(Decoder).Open(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ICC(0); !errors.Is(err, ErrTooLarge) {
		t.Errorf("ICC over the limit: %v", err)
	}
	if b, err := f.XMP(0); b != nil || err != nil {
		t.Errorf("absent XMP: %v %v", b, err)
	}
}

// tinyJPEG is an 8x8 baseline JPEG without its tables (abbreviated, as
// TIFF strips are) and its tables (SOI, DQT, DHT, EOI).
func tinyJPEG(t testing.TB) (stream, tables []byte) {
	var buf bytes.Buffer
	m := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for i := range m.Pix {
		m.Pix[i] = uint8(i * 7)
	}
	if err := jpeg.Encode(&buf, m, nil); err != nil {
		t.Fatal(err)
	}
	full := buf.Bytes()
	tables = []byte{0xff, 0xd8}
	stream = []byte{0xff, 0xd8}
	i := 2
	for ; i+4 <= len(full); i += 2 + int(binary.BigEndian.Uint16(full[i+2:])) {
		mk, n := full[i+1], int(binary.BigEndian.Uint16(full[i+2:]))
		if mk == 0xda {
			break
		}
		if mk == 0xdb || mk == 0xc4 {
			tables = append(tables, full[i:i+2+n]...)
		} else {
			stream = append(stream, full[i:i+2+n]...)
		}
	}
	return append(stream, full[i:]...), append(tables, 0xff, 0xd9)
}

// pad puts COM segments of filler after the SOI of tables until it is
// about size bytes.
func pad(tables []byte, size int) []byte {
	out := []byte{0xff, 0xd8}
	for len(out)+len(tables) < size {
		n := min(65533, size-len(out)-len(tables))
		out = append(out, 0xff, 0xfe, byte((n+2)>>8), byte(n+2))
		out = append(out, make([]byte, n)...)
	}
	return append(out, tables[2:]...)
}

// jpegStrips is a page of 8x8 JPEG strips, each a copy of stream, or
// all pointing at one copy when shared.
func jpegStrips(stream, tables []byte, strips int, shared bool) []byte {
	data := bytes.Clone(tables)
	copies := strips
	if shared {
		copies = 1
	}
	at := len(data)
	for range copies {
		data = append(data, stream...)
	}
	data = append(data, make([]byte, len(data)&1)...)
	soff := 8 + len(data)
	for i := range strips {
		if !shared {
			at = len(tables) + i*len(stream)
		}
		data = binary.LittleEndian.AppendUint32(data, uint32(8+at))
	}
	coff := 8 + len(data)
	for range strips {
		data = binary.LittleEndian.AppendUint32(data, uint32(len(stream)))
	}
	return build(data, [][4]uint32{
		{256, 4, 1, 8}, {257, 4, 1, uint32(8 * strips)}, {258, 3, 1, 8}, {259, 3, 1, 7}, {262, 3, 1, 6},
		{273, 4, uint32(strips), uint32(soff)}, {277, 3, 1, 3}, {278, 4, 1, 8},
		{279, 4, uint32(strips), uint32(coff)}, {347, 7, uint32(len(tables)), 8},
	})
}

// Review 1 PoC: JPEGTables padded to 1 MiB with COM segments, and 2048
// strips that point at one 8x8 JPEG. Each strip cloned and parsed the
// whole value. Tables over 64 KiB are now refused, and the rest are
// reduced to their DQT and DHT segments once per page.
func TestJPEGTablesBounded(t *testing.T) {
	stream, tables := tinyJPEG(t)
	file := jpegStrips(stream, pad(tables, 1<<20), 2048, false)
	f, err := new(Decoder).Open(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Decode(0); !errors.Is(err, ErrTooLarge) {
		t.Errorf("1 MiB JPEGTables: %v", err)
	}

	file = jpegStrips(stream, pad(tables, 60<<10), 2048, false)
	f, err = new(Decoder).Open(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	var m image.Image
	start := time.Now()
	n := allocated(func() { m, err = f.Decode(0) })
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("2048 strips took %v", d)
	}
	// The padding costs nothing per strip (before the fix: a 60 KiB
	// clone each, 120 MiB).
	plain := jpegStrips(stream, tables, 2048, false)
	fp, err := new(Decoder).Open(bytes.NewReader(plain), int64(len(plain)))
	if err != nil {
		t.Fatal(err)
	}
	base := allocated(func() { fp.Decode(0) })
	if n > base+4<<20 {
		t.Errorf("padded tables: decode allocated %d MiB, %d MiB without padding", n>>20, base>>20)
	}
	// Strips that share one stream (padded to 4 KiB) read past the
	// page's read budget.
	padded := append([]byte{0xff, 0xd8, 0xff, 0xfe, 0x10, 0x00}, make([]byte, 4094)...)
	file = jpegStrips(append(padded, stream[2:]...), tables, 1<<14, true)
	f, err = new(Decoder).Open(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Decode(0); !errors.Is(err, ErrTooLarge) {
		t.Errorf("shared JPEG strips: %v", err)
	}
	want, _ := jpeg.Decode(bytes.NewReader(append(tables[:len(tables)-2], stream[2:]...)))
	if c, w := m.At(3, 8*2047+5), want.At(3, 5); color.RGBAModel.Convert(c) != color.RGBAModel.Convert(w) {
		t.Errorf("last strip pixel %v, want %v", c, w)
	}
}

// Review 1 PoC: 2^16 64-byte strips that all point at one 64 KiB region
// read the region once per strip (4 GiB) through the per-strip slack.
// The per-page read budget now stops that.
func TestSharedStripsReadBudget(t *testing.T) {
	const strips = 1 << 16
	region := make([]byte, 64<<10)
	data := bytes.Clone(region)
	soff := 8 + len(data)
	for range strips {
		data = binary.LittleEndian.AppendUint32(data, 8)
	}
	coff := 8 + len(data)
	for range strips {
		data = binary.LittleEndian.AppendUint32(data, uint32(len(region)))
	}
	file := build(data, [][4]uint32{
		{256, 4, 1, 8}, {257, 4, 1, 8 * strips}, {258, 3, 1, 8}, {259, 3, 1, 32773}, {262, 3, 1, 1},
		{273, 4, strips, uint32(soff)}, {278, 4, 1, 8}, {279, 4, strips, uint32(coff)},
	})
	f, err := new(Decoder).Open(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	var m image.Image
	start := time.Now()
	n := allocated(func() { m, err = f.Decode(0) })
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("%d strips took %v", strips, d)
	}
	// 2 * 4 MiB of pixels + the file: about 9 MiB may be read; the image
	// itself is 4 MiB.
	if n > 64<<20 {
		t.Errorf("decode allocated %d MiB", n>>20)
	}
	if err != nil {
		// Each strip reads 64 + 4096 bytes, under the budget; either
		// outcome is fine as long as it is bounded.
		if !errors.Is(err, ErrTooLarge) {
			t.Errorf("err %v", err)
		}
	} else if m.Bounds().Dy() != 8*strips {
		t.Errorf("bounds %v", m.Bounds())
	}
}
