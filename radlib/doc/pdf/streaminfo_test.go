package pdf

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"errors"
	"fmt"
	"math"
	"reflect"
	"testing"
)

func TestReadStreamInfo(t *testing.T) {
	r, _ := ccittPDF(t, []byte{0}, "/K -1", nil)
	plain := bytes.Repeat([]byte("0 0 m 10 10 l S\n"), 400)
	z := zlibBytes(plain)
	var raw bytes.Buffer
	fw, _ := flate.NewWriter(&raw, flate.BestCompression)
	fw.Write(plain)
	fw.Close()
	// Data that does not compress to almost nothing, so that half of it
	// still holds something.
	var varied bytes.Buffer
	for i := range 2000 {
		fmt.Fprintf(&varied, "%d %d m %d %d l S\n", i*7919%9973, i*104729%9967, i*12997%9949, i*15485%9941)
	}
	var rawBuf bytes.Buffer
	vw, _ := flate.NewWriter(&rawBuf, flate.BestCompression)
	vw.Write(varied.Bytes())
	vw.Close()
	rawVaried := rawBuf.Bytes()
	var flushed bytes.Buffer
	zw := zlib.NewWriter(&flushed)
	zw.Write(plain)
	zw.Flush()
	badSum := bytes.Clone(z)
	badSum[len(badSum)-1] ^= 1
	badHeader := bytes.Clone(z)
	badHeader[1] ^= 1

	for _, c := range []struct {
		name                 string
		filter               Name
		data                 []byte
		cut, damaged, badSum bool
		out                  int
	}{
		{"flate", "FlateDecode", z, false, false, false, len(plain)},
		{"flate abbreviated", "Fl", z, false, false, false, len(plain)},
		{"flate cut", "FlateDecode", z[:len(z)/2], true, false, false, -1},
		{"flate no checksum", "FlateDecode", z[:len(z)-4], false, false, false, len(plain)},
		{"flate wrong checksum", "FlateDecode", badSum, false, false, true, len(plain)},
		{"flate wrong header", "FlateDecode", badHeader, false, false, false, len(plain)},
		{"flate flushed, never closed", "FlateDecode", flushed.Bytes(), false, false, false, len(plain)},
		{"flate flushed, then a newline", "FlateDecode", append(bytes.Clone(flushed.Bytes()), '\n'), false, false, false, len(plain)},
		{"raw deflate", "FlateDecode", raw.Bytes(), false, false, false, len(plain)},
		{"raw deflate cut", "FlateDecode", rawVaried[:len(rawVaried)/2], true, false, false, -1},
		{"flate garbage", "FlateDecode", []byte{0x78, 0x9c, 0xff, 0xff, 0xff}, false, true, false, 0},
		{"flate empty", "FlateDecode", nil, false, false, false, 0},
		{"hex", "ASCIIHexDecode", []byte("41 42>"), false, false, false, 2},
		{"hex cut", "ASCIIHexDecode", []byte("41 4"), true, false, false, 2},
		{"hex bad byte", "ASCIIHexDecode", []byte("41x42>"), false, true, false, 2},
		{"85", "ASCII85Decode", []byte("<~87cURD]j7BEbo7~>"), false, false, false, 11},
		{"85 cut", "ASCII85Decode", []byte("87cURD]j7"), true, false, false, -1},
		{"85 bad byte", "ASCII85Decode", []byte("87cUR{~>"), false, true, false, 4},
		{"85 too big", "ASCII85Decode", []byte("uuuuu~>"), false, true, false, 4},
		{"85 lone character", "ASCII85Decode", []byte("87cUR8~>"), false, true, false, 4},
		{"85 zeros", "ASCII85Decode", []byte("z~>"), false, false, false, 4},
		{"run length", "RunLengthDecode", []byte{1, 'a', 'b', 128}, false, false, false, 2},
		{"run length no end", "RunLengthDecode", []byte{1, 'a', 'b'}, true, false, false, 2},
		{"run length cut run", "RunLengthDecode", []byte{4, 'a'}, true, false, false, 1},
		{"lzw", "LZWDecode", []byte{0x80, 0x10, 0x48, 0x50, 0x10}, false, false, false, 2},
		{"lzw cut", "LZWDecode", []byte{0x80, 0x10, 0x48}, true, false, false, 1},
	} {
		s := &Stream{Dict: Dict{"Filter": c.filter}, data: c.data}
		want, wantErr := r.ReadStream(s)
		data, info, err := r.ReadStreamInfo(s, nil)
		if !bytes.Equal(data, want) || (err == nil) != (wantErr == nil) {
			t.Errorf("%s: %d bytes, %v; ReadStream gives %d bytes, %v", c.name, len(data), err, len(want), wantErr)
		}
		if len(info.Stages) != 1 || info.Stored != int64(len(c.data)) {
			t.Errorf("%s: %d stages, %d bytes stored", c.name, len(info.Stages), info.Stored)
			continue
		}
		st := info.Stages[0]
		if st.In != int64(len(c.data)) || st.Cut != c.cut || st.Damaged != c.damaged || st.BadChecksum != c.badSum || c.out >= 0 && st.Out != int64(c.out) {
			t.Errorf("%s: %+v, want in %d, out %d, cut %v, damaged %v, bad checksum %v", c.name, st, len(c.data), c.out, c.cut, c.damaged, c.badSum)
		}
		if _, again, _ := r.ReadStreamInfo(s, nil); !reflect.DeepEqual(again, info) {
			t.Errorf("%s: the second read says %+v, the first %+v", c.name, again, info)
		}
	}
}

func TestReadStreamInfoChains(t *testing.T) {
	r, _ := ccittPDF(t, []byte{0}, "/K -1", &Options{MaxStreamSize: 1 << 16})
	z := zlibBytes(make([]byte, 1000))
	var hexed []byte
	for _, b := range z {
		hexed = append(hexed, "0123456789ABCDEF"[b>>4], "0123456789ABCDEF"[b&15])
	}
	hexed = append(hexed, '>')
	read := func(filter Object, data []byte) ([]FilterStage, error) {
		_, info, err := r.ReadStreamInfo(&Stream{Dict: Dict{"Filter": filter}, data: data}, nil)
		return info.Stages, err
	}
	two := Array{Name("ASCIIHexDecode"), Name("FlateDecode")}

	got, err := read(two, hexed)
	want := []FilterStage{
		{Filter: "ASCIIHexDecode", In: int64(len(hexed)), Out: int64(len(z))},
		{Filter: "FlateDecode", In: int64(len(z)), Out: 1000},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%+v, %v", got, err)
	}

	// The second filter fails: both are there.
	got, err = read(two, []byte("789CFFFFFF>"))
	if err == nil || len(got) != 2 || got[0].Out != 5 || got[0].Damaged || got[0].Cut || !got[1].Damaged || got[1].Cut {
		t.Errorf("failing second filter: %+v, %v", got, err)
	}

	// A filter past the limit counts what was decoded to find that out.
	got, err = read(Name("FlateDecode"), zlibBytes(make([]byte, 1<<20)))
	if !errors.Is(err, ErrTooLarge) || len(got) != 1 || got[0].Out != 1<<16+1 || got[0].Damaged || got[0].Cut {
		t.Errorf("past the limit: %+v, %v", got, err)
	}

	// An unknown filter is named, and a closing image filter is not run.
	got, err = read(Array{Name("ASCIIHexDecode"), Name("NoSuchDecode")}, []byte("4142>"))
	var uf *UnsupportedFilterError
	if !errors.As(err, &uf) || len(got) != 2 || got[1] != (FilterStage{Filter: "NoSuchDecode", In: 2}) {
		t.Errorf("unknown filter: %+v, %v", got, err)
	}
	got, err = read(Array{Name("ASCIIHexDecode"), Name("DCTDecode")}, []byte("4142>"))
	if !errors.Is(err, ErrImageFilter) || len(got) != 1 {
		t.Errorf("image filter: %+v, %v", got, err)
	}
	got, err = read(Array{}, []byte("abc"))
	if err != nil || len(got) != 0 {
		t.Errorf("no filter: %+v, %v", got, err)
	}
}

func TestImageStreamLimit(t *testing.T) {
	const w, h = 400, 400 // 160000 bytes unpacked, above the reader's limit
	for _, packed := range []bool{false, true} {
		entries, data := "/Width 400 /Height 400 /ColorSpace /DeviceGray /BitsPerComponent 8", make([]byte, w*h)
		if packed {
			entries, data = entries+" /Filter /FlateDecode", zlibBytes(data)
		}
		img := fmt.Sprintf("<< /Type /XObject /Subtype /Image %s /Length %d >>\nstream\n%s\nendstream", entries, len(data), data)
		r, s := imageReader(t, &Options{MaxStreamSize: 1 << 16}, img)
		for _, c := range []struct {
			max int64
			ok  bool
		}{{0, false}, {1000, false}, {w*h - 1, false}, {w * h, true}, {-1, true}} {
			img, err := r.DecodeImage(s, &ImageOptions{MaxStreamSize: c.max})
			if c.ok != (err == nil) || !c.ok && !errors.Is(err, ErrTooLarge) || c.ok && img.Bounds().Dx() != w {
				t.Errorf("packed %v, limit %d: %v", packed, c.max, err)
			}
		}
		// Other reads of the reader keep its limit.
		if _, err := r.ReadStream(s); !errors.Is(err, ErrTooLarge) {
			t.Errorf("packed %v: ReadStream after: %v", packed, err)
		}
	}
}

func TestReadStreamInfoFax(t *testing.T) {
	data := readVector(t, "g4_small.bin") // 61 x 40 pixels, with its end code
	const stride = (61 + 7) / 8
	for _, c := range []struct {
		name, entries string
		data          []byte
		cut           bool
	}{
		{"whole", "/DecodeParms << /K -1 /Columns 61 /Rows 40 >>", data, false},
		{"no rows given", "/DecodeParms << /K -1 /Columns 61 >>", data, false},
		{"Height less than the data", "/Height 10 /DecodeParms << /K -1 /Columns 61 /Rows 40 >>", data, false},
		{"Rows less than the data", "/Height 90 /DecodeParms << /K -1 /Columns 61 /Rows 10 >>", data, false},
		{"cut", "/DecodeParms << /K -1 /Columns 61 /Rows 40 >>", data[:len(data)/2], true},
		{"cut, no rows given", "/DecodeParms << /K -1 /Columns 61 >>", data[:len(data)/2], true},
		{"fewer rows than promised", "/DecodeParms << /K -1 /Columns 61 /Rows 50 >>", data, true},
		{"fewer rows than the Height", "/Height 50 /DecodeParms << /K -1 /Columns 61 >>", data, true},
	} {
		r, s := ccittPDFDict(t, c.data, c.entries, nil)
		out, info, err := r.ReadStreamInfo(s, nil)
		if err != nil || len(info.Stages) != 1 {
			t.Errorf("%s: %v, %+v", c.name, err, info)
			continue
		}
		if st := info.Stages[0]; st.Cut != c.cut || st.Damaged || st.Out != int64(len(out)) || st.In != int64(len(c.data)) {
			t.Errorf("%s: %+v, %d rows", c.name, st, len(out)/stride)
		}
	}
	for _, v := range []struct{ name, parms string }{
		{"g4_page", "<< /K -1 /Columns 400 >>"},
		{"g3_1d", "<< /Columns 400 /Rows 300 /EndOfLine true >>"},
		{"g3_2d", "<< /K 4 /Columns 400 /EndOfLine true >>"},
		{"mh_aligned", "<< /Columns 203 /Rows 90 /EncodedByteAlign true /EndOfBlock false >>"},
	} {
		r, s := ccittPDF(t, readVector(t, v.name+".bin"), v.parms, nil)
		if _, info, err := r.ReadStreamInfo(s, nil); err != nil || info.Stages[0].Damaged || info.Stages[0].Cut {
			t.Errorf("%s: %v, %+v", v.name, err, info)
		}
	}
	// Rows that are decoded and then thrown away for a bad one count.
	bad := append(bytes.Clone(data[:len(data)/2]), bytes.Repeat([]byte{0x55, 0}, 20)...)
	r, s := ccittPDF(t, bad, "<< /K -1 /Columns 61 /Rows 40 >>", nil)
	out, info, err := r.ReadStreamInfo(s, nil)
	if err == nil || out != nil || len(info.Stages) != 1 || !info.Stages[0].Damaged || info.Stages[0].Out < stride {
		t.Errorf("bad row: %d bytes, %v, %+v", len(out), err, info)
	}
}

// Bytes after the rows that a fax image shows are no cut row.
func TestReadStreamInfoFaxPadding(t *testing.T) {
	// 40 white rows of Group 4 data, a bit each, without an end-of-block
	// code, and a space after them that reads as the start of a row.
	data := append(bytes.Repeat([]byte{0xff}, 5), ' ')
	for _, c := range []struct {
		name, entries string
		cut           bool
	}{
		{"Rows above the Height", "/Height 40 /DecodeParms << /K -1 /Columns 61 /Rows 48 >>", false},
		{"Rows below the Height", "/Height 48 /DecodeParms << /K -1 /Columns 61 /Rows 40 >>", false},
		{"a row missing", "/Height 41 /DecodeParms << /K -1 /Columns 61 /Rows 48 >>", true},
	} {
		r, s := ccittPDFDict(t, data, c.entries, nil)
		out, info, err := r.ReadStreamInfo(s, nil)
		if err != nil || len(info.Stages) != 1 || info.Stages[0].Cut != c.cut || info.Stages[0].Damaged {
			t.Errorf("%s: %d rows, %v, %+v", c.name, len(out)/8, err, info)
		}
	}
}

// What fails after decoding still counts what it decoded.
func TestReadStreamInfoRefused(t *testing.T) {
	r, _ := ccittPDF(t, []byte{0}, "/K -1", nil)
	read := func(d Dict, data []byte) ([]FilterStage, error) {
		_, info, err := r.ReadStreamInfo(&Stream{Dict: d, data: data}, nil)
		return info.Stages, err
	}
	z := zlibBytes(make([]byte, 1000))
	got, err := read(Dict{"Filter": Name("FlateDecode"), "DecodeParms": Dict{"Predictor": int64(12), "Colors": int64(99)}}, z)
	if want := (FilterStage{Filter: "FlateDecode", In: int64(len(z)), Out: 1000, Damaged: true}); !errors.Is(err, ErrMalformed) || len(got) != 1 || got[0] != want {
		t.Errorf("bad predictor: %+v, %v", got, err)
	}

	// An image filter that does not close the chain fails, and is named
	// like any other filter that cannot be run.
	got, err = read(Dict{"Filter": Array{Name("AHx"), Name("DCT"), Name("Fl")}}, []byte("4142>"))
	var uf *UnsupportedFilterError
	if !errors.As(err, &uf) || len(got) != 2 || got[1] != (FilterStage{Filter: "DCTDecode", In: 2}) {
		t.Errorf("image filter in the middle: %+v, %v", got, err)
	}

	// A last group of fewer characters can be above 32 bits too.
	got, err = read(Dict{"Filter": Name("ASCII85Decode")}, []byte("uuuu~>"))
	if err != nil || len(got) != 1 || !got[0].Damaged {
		t.Errorf("short group above 32 bits: %+v, %v", got, err)
	}
	for _, s := range []string{"rr~>", "s8N~>", "s8W*~>"} { // 1 to 3 bytes of 0xff
		if got, err = read(Dict{"Filter": Name("ASCII85Decode")}, []byte(s)); err != nil || len(got) != 1 || got[0].Damaged {
			t.Errorf("%s: %+v, %v", s, got, err)
		}
	}
}

// The limit of one image reaches its mask, colour table and profile, and
// the image's own limit may be the lower one.
func TestImageStreamLimitParts(t *testing.T) {
	const reader = 1 << 10
	stream := func(entries string, n int) string {
		z := zlibBytes(make([]byte, n))
		return fmt.Sprintf("<< %s /Filter /FlateDecode /Length %d >>\nstream\n%s\nendstream", entries, len(z), z)
	}
	small := "/Type /XObject /Subtype /Image /Width 4 /Height 4 /BitsPerComponent 8 "
	mask := "/Type /XObject /Subtype /Image /Width 64 /Height 64 /BitsPerComponent 8 /ColorSpace /DeviceGray"
	for _, c := range []struct{ name, image, part string }{
		{"soft mask", small + "/ColorSpace /DeviceGray /SMask 5 0 R", stream(mask, 64*64)},
		{"colour table", small + "/ColorSpace [/Indexed /DeviceRGB 255 5 0 R]", stream("", 4096)},
		{"profile", small + "/ColorSpace [/ICCBased 5 0 R]", stream("/N 1", 4096)},
	} {
		r, s := imageReader(t, &Options{MaxStreamSize: reader}, stream(c.image, 16), c.part)
		for _, max := range []int64{0, 4095, 4096, -1} {
			opt := &ImageOptions{MaxStreamSize: max}
			_, err := r.DecodeImage(s, opt)
			if c.name == "profile" {
				_, err = r.ImageICC(s, opt)
			}
			if ok := max < 0 || max == 4096; ok != (err == nil) || !ok && !errors.Is(err, ErrTooLarge) {
				t.Errorf("%s, limit %d: %v", c.name, max, err)
			}
		}
		if _, err := r.ReadStream(r.Object(Ref{Num: 5}).(*Stream)); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: ReadStream after: %v", c.name, err)
		}
	}
}

// A caller can tell data that stops early from data that is wrong.
func TestReadStreamInfoCutAndDamaged(t *testing.T) {
	r, _ := ccittPDF(t, []byte{0}, "/K -1", nil)
	for _, c := range []struct {
		filter       Name
		data         string
		cut, damaged bool
	}{
		{"ASCIIHexDecode", "41x4", true, true},
		{"ASCII85Decode", "87cUR{", true, true},
		{"ASCII85Decode", "87cUR8", true, false}, // one character of a group
		{"ASCII85Decode", "uuuu", true, false},   // a short group above 32 bits
		{"FlateDecode", "\x78\x9c", true, false}, // nothing but the header
		{"FlateDecode", "\x78", true, false},
		{"FlateDecode", "\x78\x9c\xff\xff\xff", false, true},
	} {
		_, info, _ := r.ReadStreamInfo(&Stream{Dict: Dict{"Filter": c.filter}, data: []byte(c.data)}, nil)
		if len(info.Stages) != 1 || info.Stages[0].Cut != c.cut || info.Stages[0].Damaged != c.damaged {
			t.Errorf("%s %q: %+v, want cut %v, damaged %v", c.filter, c.data, info.Stages, c.cut, c.damaged)
		}
	}
}

func TestReadStreamInfoLimit(t *testing.T) {
	const size = 1 << 17
	r, _ := ccittPDF(t, []byte{0}, "/K -1", &Options{MaxStreamSize: 1 << 16})
	z := zlibBytes(make([]byte, size))
	packed := &Stream{Dict: Dict{"Filter": Name("FlateDecode")}, data: z}
	for _, c := range []struct {
		name string
		opt  *ReadOptions
		ok   bool
	}{
		{"nil", nil, false},
		{"zero", &ReadOptions{}, false},
		{"a byte short", &ReadOptions{MaxStreamSize: size - 1}, false},
		{"enough", &ReadOptions{MaxStreamSize: size}, true},
		{"none", &ReadOptions{MaxStreamSize: -1}, true},
		{"above any", &ReadOptions{MaxStreamSize: math.MaxInt64}, true},
	} {
		data, info, err := r.ReadStreamInfo(packed, c.opt)
		if c.ok != (err == nil) || !c.ok && !errors.Is(err, ErrTooLarge) || c.ok && len(data) != size {
			t.Errorf("%s: %d bytes, %v", c.name, len(data), err)
		}
		if len(info.Stages) != 1 || info.Stored != int64(len(z)) || info.Stages[0].Cut || info.Stages[0].Damaged {
			t.Errorf("%s: %+v", c.name, info)
		}
	}
	// A limit of one read may be the lower one, and reaches the stored data
	// of a file.
	obj := fmt.Sprintf("<< /Length %d /Filter /FlateDecode >>\nstream\n%s\nendstream", len(z), z)
	file, inFile := imageReader(t, nil, obj)
	got, info, err := file.ReadStreamInfo(inFile, &ReadOptions{MaxStreamSize: int64(len(z)) - 1})
	if !errors.Is(err, ErrTooLarge) || got != nil || info.Stored != 0 || len(info.Stages) != 0 {
		t.Errorf("below the stored data: %v, %+v", err, info)
	}
	// Other reads keep the reader's limit.
	if _, err := r.ReadStream(packed); !errors.Is(err, ErrTooLarge) {
		t.Errorf("ReadStream after: %v", err)
	}
}
