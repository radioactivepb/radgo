package pdf

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"errors"
	"fmt"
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
	var flushed bytes.Buffer
	zw := zlib.NewWriter(&flushed)
	zw.Write(plain)
	zw.Flush()
	badSum := bytes.Clone(z)
	badSum[len(badSum)-1] ^= 1
	badHeader := bytes.Clone(z)
	badHeader[1] ^= 1

	for _, c := range []struct {
		name            string
		filter          Name
		data            []byte
		damaged, badSum bool
		out             int
	}{
		{"flate", "FlateDecode", z, false, false, len(plain)},
		{"flate abbreviated", "Fl", z, false, false, len(plain)},
		{"flate cut", "FlateDecode", z[:len(z)/2], true, false, -1},
		{"flate no checksum", "FlateDecode", z[:len(z)-4], false, false, len(plain)},
		{"flate wrong checksum", "FlateDecode", badSum, false, true, len(plain)},
		{"flate wrong header", "FlateDecode", badHeader, false, false, len(plain)},
		{"flate flushed, never closed", "FlateDecode", flushed.Bytes(), false, false, len(plain)},
		{"flate flushed, then a newline", "FlateDecode", append(bytes.Clone(flushed.Bytes()), '\n'), false, false, len(plain)},
		{"raw deflate", "FlateDecode", raw.Bytes(), false, false, len(plain)},
		{"raw deflate cut", "FlateDecode", raw.Bytes()[:raw.Len()/2], true, false, -1},
		{"flate garbage", "FlateDecode", []byte{0x78, 0x9c, 0xff, 0xff, 0xff}, true, false, 0},
		{"flate empty", "FlateDecode", nil, false, false, 0},
		{"hex", "ASCIIHexDecode", []byte("41 42>"), false, false, 2},
		{"hex cut", "ASCIIHexDecode", []byte("41 4"), true, false, 2},
		{"hex bad byte", "ASCIIHexDecode", []byte("41x42>"), true, false, 2},
		{"85", "ASCII85Decode", []byte("<~87cURD]j7BEbo7~>"), false, false, 11},
		{"85 cut", "ASCII85Decode", []byte("87cURD]j7"), true, false, -1},
		{"85 bad byte", "ASCII85Decode", []byte("87cUR{~>"), true, false, 4},
		{"85 too big", "ASCII85Decode", []byte("uuuuu~>"), true, false, 4},
		{"85 lone character", "ASCII85Decode", []byte("87cUR8~>"), true, false, 4},
		{"85 zeros", "ASCII85Decode", []byte("z~>"), false, false, 4},
		{"run length", "RunLengthDecode", []byte{1, 'a', 'b', 128}, false, false, 2},
		{"run length no end", "RunLengthDecode", []byte{1, 'a', 'b'}, true, false, 2},
		{"run length cut run", "RunLengthDecode", []byte{4, 'a'}, true, false, 1},
		{"lzw", "LZWDecode", []byte{0x80, 0x10, 0x48, 0x50, 0x10}, false, false, 2},
		{"lzw cut", "LZWDecode", []byte{0x80, 0x10, 0x48}, true, false, 1},
	} {
		s := &Stream{Dict: Dict{"Filter": c.filter}, data: c.data}
		want, wantErr := r.ReadStream(s)
		data, info, err := r.ReadStreamInfo(s)
		if !bytes.Equal(data, want) || (err == nil) != (wantErr == nil) {
			t.Errorf("%s: %d bytes, %v; ReadStream gives %d bytes, %v", c.name, len(data), err, len(want), wantErr)
		}
		if len(info.Stages) != 1 {
			t.Errorf("%s: %d stages", c.name, len(info.Stages))
			continue
		}
		st := info.Stages[0]
		if st.In != int64(len(c.data)) || st.Damaged != c.damaged || st.BadChecksum != c.badSum || c.out >= 0 && st.Out != int64(c.out) {
			t.Errorf("%s: %+v, want in %d, out %d, damaged %v, bad checksum %v", c.name, st, len(c.data), c.out, c.damaged, c.badSum)
		}
		if _, again, _ := r.ReadStreamInfo(s); !reflect.DeepEqual(again, info) {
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
		_, info, err := r.ReadStreamInfo(&Stream{Dict: Dict{"Filter": filter}, data: data})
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
	if err == nil || len(got) != 2 || got[0].Out != 5 || got[0].Damaged || !got[1].Damaged {
		t.Errorf("failing second filter: %+v, %v", got, err)
	}

	// A filter past the limit counts what was decoded to find that out.
	got, err = read(Name("FlateDecode"), zlibBytes(make([]byte, 1<<20)))
	if !errors.Is(err, ErrTooLarge) || len(got) != 1 || got[0].Out != 1<<16+1 || got[0].Damaged {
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
		damaged       bool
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
		out, info, err := r.ReadStreamInfo(s)
		if err != nil || len(info.Stages) != 1 {
			t.Errorf("%s: %v, %+v", c.name, err, info)
			continue
		}
		if st := info.Stages[0]; st.Damaged != c.damaged || st.Out != int64(len(out)) || st.In != int64(len(c.data)) {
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
		if _, info, err := r.ReadStreamInfo(s); err != nil || info.Stages[0].Damaged {
			t.Errorf("%s: %v, %+v", v.name, err, info)
		}
	}
	// Rows that are decoded and then thrown away for a bad one count.
	bad := append(bytes.Clone(data[:len(data)/2]), bytes.Repeat([]byte{0x55, 0}, 20)...)
	r, s := ccittPDF(t, bad, "<< /K -1 /Columns 61 /Rows 40 >>", nil)
	out, info, err := r.ReadStreamInfo(s)
	if err == nil || out != nil || len(info.Stages) != 1 || !info.Stages[0].Damaged || info.Stages[0].Out < stride {
		t.Errorf("bad row: %d bytes, %v, %+v", len(out), err, info)
	}
}
