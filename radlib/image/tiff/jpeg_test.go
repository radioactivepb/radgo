package tiff

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"testing"
	"time"
)

// recodeFile is a file of jpegrecode's testdata.
func recodeFile(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../../internal/jpegrecode/testdata/" + name + ".jpg")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// splitTables moves the tables before a JPEG's first scan into a JPEGTables
// value, as TIFF writers do.
func splitTables(data []byte) (stream, tables []byte) {
	stream, tables = []byte{0xff, 0xd8}, []byte{0xff, 0xd8}
	i := 2
	for data[i+1] != 0xda {
		n := 2 + int(binary.BigEndian.Uint16(data[i+2:]))
		if m := data[i+1]; m == 0xdb || m == 0xc4 {
			tables = append(tables, data[i:i+n]...)
		} else {
			stream = append(stream, data[i:i+n]...)
		}
		i += n
	}
	return append(stream, data[i:]...), append(tables, 0xff, 0xd9)
}

// jpegTiles is a page of w x h with one row of w x h tiles that all hold
// stream. Tables may be nil.
func jpegTiles(stream, tables []byte, w, h, n int) []byte {
	data := bytes.Clone(stream)
	tab := 8 + len(data)
	data = append(data, tables...)
	data = append(data, make([]byte, len(data)&1)...)
	offs := 8 + len(data)
	for range n {
		data = binary.LittleEndian.AppendUint32(data, 8)
	}
	cnts := 8 + len(data)
	for range n {
		data = binary.LittleEndian.AppendUint32(data, uint32(len(stream)))
	}
	if n == 1 { // the values stand in the entries
		offs, cnts = 8, len(stream)
	}
	ifd := [][4]uint32{
		{256, 4, 1, uint32(w * n)}, {257, 4, 1, uint32(h)}, {258, 3, 1, 8}, {259, 3, 1, 7},
		{262, 3, 1, 6}, {277, 3, 1, 3}, {322, 4, 1, uint32(w)}, {323, 4, 1, uint32(h)},
		{324, 4, uint32(n), uint32(offs)}, {325, 4, uint32(n), uint32(cnts)},
	}
	if tables != nil {
		ifd = append(ifd, [4]uint32{347, 7, uint32(len(tables)), uint32(tab)})
	}
	return build(data, ifd)
}

func decodePage(t testing.TB, d *Decoder, file []byte) (image.Image, error) {
	t.Helper()
	f, err := d.Open(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	return f.Decode(0)
}

// withRestart puts a restart interval before the first frame of a JPEG and
// changes nothing else.
func withRestart(data []byte, ri byte) []byte {
	return append([]byte{0xff, 0xd8, 0xff, 0xdd, 0, 4, 0, ri}, data[2:]...)
}

// #144: strips and tiles that image/jpeg fails on although they are valid.
func TestJPEGRestartSubsampled(t *testing.T) {
	const w, h = 37, 29
	for _, tc := range []struct {
		name, same string // files with the same coefficients
		w, h       int
	}{
		{"prog420_restart", "prog420", w, h},
		{"prog422_restart", "prog422", w, h},
		{"seq420_restart", "seq420", w, h},
		{"seq421_scans", "seq421", 16, 16},
	} {
		want, err := jpeg.Decode(bytes.NewReader(recodeFile(t, tc.same)))
		if err != nil {
			t.Fatal(tc.same, err)
		}
		data := recodeFile(t, tc.name)
		stream, tables := splitTables(data)
		for _, file := range [][]byte{
			jpegTiles(data, nil, tc.w, tc.h, 1),
			jpegTiles(stream, tables, tc.w, tc.h, 3),
		} {
			got, err := decodePage(t, new(Decoder), file)
			if err != nil {
				t.Fatal(tc.name, err)
			}
			for y := range got.Bounds().Dy() {
				for x := range got.Bounds().Dx() {
					r, g, b, _ := got.At(x, y).RGBA()
					wr, wg, wb, _ := want.At(x%tc.w, y).RGBA()
					if r>>8 != wr>>8 || g>>8 != wg>>8 || b>>8 != wb>>8 {
						t.Fatalf("%s: pixel %d, %d is %v, want %v", tc.name, x, y, got.At(x, y), want.At(x%tc.w, y))
					}
				}
			}
		}
		// Cut short anywhere, before its end marker too, it is damaged.
		for n := range len(data) - 1 {
			f, err := new(Decoder).Open(bytes.NewReader(jpegTiles(data[:n], nil, tc.w, tc.h, 1)), 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.Decode(0); !errors.Is(err, ErrFormat) {
				t.Fatalf("%s cut to %d of %d bytes: %v", tc.name, n, len(data), err)
			}
		}
	}
}

// What image/jpeg decodes is not rewritten: here only the luma has a scan, and
// a rewrite would give the missing chroma another value.
func TestJPEGDecodedAsIs(t *testing.T) {
	data := recodeFile(t, "seq420_restart")
	first := bytes.Index(data, []byte{0xff, 0xda})
	second := first + 2 + bytes.Index(data[first+2:], []byte{0xff, 0xda})
	luma := append(bytes.Clone(data[:second]), 0xff, 0xd9)
	// 8 x 29: the image is an MCU wide with one luma column, so image/jpeg
	// counts the restarts right. 4 blocks, the first of them kept.
	sof := bytes.Index(luma, []byte{0xff, 0xc0})
	luma[sof+7], luma[sof+8] = 0, 8
	luma[sof+11] = 0x21 // 4:2:2
	want, err := jpeg.Decode(bytes.NewReader(luma))
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodePage(t, new(Decoder), jpegTiles(luma, nil, 8, 29, 1))
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, _ := want.At(3, 3).RGBA()
	if c := got.At(3, 3); c != (color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), 255}) {
		t.Errorf("pixel is %v, want %v", c, want.At(3, 3))
	}
}

// A stream whose restart interval is counted in the image's MCUs is not
// valid, but image/jpeg decodes it, so it has to stay readable.
func TestJPEGRestartCountedInMCUs(t *testing.T) {
	plain := recodeFile(t, "prog420") // 3 x 2 MCUs, 5 x 4 luma blocks
	want, err := decodePage(t, new(Decoder), jpegTiles(plain, nil, 37, 29, 1))
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodePage(t, new(Decoder), jpegTiles(withRestart(plain, 6), nil, 37, 29, 1))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.(*image.RGBA).Pix, want.(*image.RGBA).Pix) {
		t.Error("other pixels than without the interval")
	}
}

// Scans of a few bytes that each cover the whole tile are charged to the
// page's work bound.
func TestJPEGScanWorkBound(t *testing.T) {
	const side = 2048
	one := eobRunJPEG(side, side)
	sos := bytes.Index(one, []byte{0xff, 0xda})
	scan := one[sos : len(one)-2]
	page := func(scans int) []byte {
		data := bytes.Clone(one[:sos])
		for range scans {
			data = append(data, scan...)
		}
		data = append(data, 0xff, 0xd9)
		n := len(data)
		return tiny(data,
			[4]uint32{256, 4, 1, side}, [4]uint32{257, 4, 1, side}, [4]uint32{258, 3, 1, 8},
			[4]uint32{259, 3, 1, 7}, [4]uint32{262, 3, 1, 1}, [4]uint32{273, 4, 1, 8},
			[4]uint32{277, 3, 1, 1}, [4]uint32{278, 4, 1, side}, [4]uint32{279, 4, 1, uint32(n)})
	}
	d := &Decoder{MaxPixels: side * side}
	// The bound is 4 pages and 1 MiB. The samples take one page, so three
	// scans over the 16 free ones fit and four do not.
	for scans, want := range map[int]error{16: nil, 19: nil, 20: ErrTooLarge} {
		if _, err := decodePage(t, d, page(scans)); !errors.Is(err, want) {
			t.Errorf("%d scans: %v, want %v", scans, err, want)
		}
	}
	start := time.Now()
	if _, err := decodePage(t, d, page(100000)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("100000 scans: %v", err)
	}
	if el := time.Since(start); el > 5*time.Second {
		t.Errorf("100000 scans took %v", el)
	}
}

// A rewrite is charged as a second pass over a tile's bytes and samples.
func TestJPEGRewriteWorkBound(t *testing.T) {
	// A row of 37 x 29 tiles on a page one pixel high, so that the tiles and
	// not the page set the work: 5031 bytes a tile, or 9396 when rewritten.
	// The bound is 1 MiB and 12 bytes for each of 7400 pixels.
	d := &Decoder{MaxPixels: 37 * 200}
	for _, tc := range []struct {
		name  string
		tiles int
		want  error
	}{
		{"prog420", 200, nil},
		{"prog420_restart", 100, nil},
		{"prog420_restart", 200, ErrTooLarge},
	} {
		file := jpegTiles(recodeFile(t, tc.name), nil, 37, 29, tc.tiles)
		height := bytes.Index(file, []byte{1, 1, 4, 0, 1, 0, 0, 0, 29, 0, 0, 0}) // ImageLength
		file[height+8] = 1
		if _, err := decodePage(t, d, file); !errors.Is(err, tc.want) {
			t.Errorf("%d tiles of %s: %v, want %v", tc.tiles, tc.name, err, tc.want)
		}
	}
}
