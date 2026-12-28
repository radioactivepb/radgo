package pdf

import (
	"bytes"
	"image"
	"os"
	"path/filepath"
	"testing"
)

func FuzzOpen(f *testing.F) {
	f.Add(minimalPDF("BT /F1 12 Tf (Hi) Tj ET"))
	for _, dir := range []string{"testdata/enc", "testdata/text"} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.pdf"))
		for _, name := range files {
			if b, err := os.ReadFile(name); err == nil && len(b) < 64<<10 {
				f.Add(b)
			}
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		r, err := Open(bytes.NewReader(b), int64(len(b)), &Options{MaxStreamSize: 8 << 20})
		if err != nil {
			return
		}
		for i, p := range r.Pages() {
			if i >= 4 {
				break
			}
			p.Text()
		}
	})
}

func FuzzContent(f *testing.F) {
	f.Add([]byte("BT /F1 12 Tf (Hi) Tj ET q 1 0 0 1 0 0 cm 0 0 m 10 10 l S Q BI /W 1 /H 1 /BPC 8 /CS /G ID \x00 EI"))
	f.Fuzz(func(t *testing.T, b []byte) {
		doc := minimalPDF(string(b))
		r, err := Open(bytes.NewReader(doc), int64(len(doc)), nil)
		if err != nil {
			return
		}
		if p, err := r.Page(0); err == nil {
			p.Text()
		}
	})
}

func FuzzCMap(f *testing.F) {
	f.Add([]byte("1 begincodespacerange <00> <FF> endcodespacerange 2 beginbfrange <20> <7e> <0020> <80> <81> [<00410042> <0043>] endbfrange 1 begincidrange <0000> <ffff> 0 endcidrange"))
	f.Fuzz(func(t *testing.T, b []byte) {
		c := parseCMap(b, nil)
		s := b
		for len(s) > 0 {
			code, n := c.next(s)
			if n <= 0 || n > len(s) {
				t.Fatalf("next returned %d for %d bytes", n, len(s))
			}
			c.lookupUni(code, n)
			c.lookupCID(code, n)
			s = s[n:]
		}
	})
}

// FuzzFilter decodes arbitrary data with every filter and predictor
// setting, with a small output cap.
func FuzzFilter(f *testing.F) {
	f.Add([]byte("\x78\x9c\x4b\x4c\x4a\x06\x00\x02\x4d\x01\x27"), byte(0), byte(15), byte(3), byte(8), byte(1))
	f.Add([]byte("87cURD]i,\"Ebo80~>"), byte(1), byte(2), byte(3), byte(16), byte(32))
	f.Add([]byte("\x80\x0b\x60\x50\x22\x0c\x0c\x85\x01"), byte(2), byte(12), byte(4), byte(4), byte(100))
	names := []Name{"FlateDecode", "LZWDecode", "ASCIIHexDecode", "ASCII85Decode", "RunLengthDecode", "CCITTFaxDecode"}
	f.Fuzz(func(t *testing.T, data []byte, which, pred, colors, bpc, cols byte) {
		d := Dict{
			"Predictor":        int64(pred),
			"Colors":           int64(colors),
			"BitsPerComponent": int64(bpc),
			"Columns":          int64(cols) * 100003,
			"EarlyChange":      int64(which & 1),
		}
		out, err := applyFilter(names[int(which)%len(names)], d, data, 1<<20, &FilterStage{})
		if err == nil && int64(len(out)) > 1<<20+4096 {
			t.Fatalf("%d bytes past the 1 MB limit", len(out))
		}
	})
}

// FuzzObject parses arbitrary bytes as objects and content streams and
// formats what comes back.
func FuzzObject(f *testing.F) {
	f.Add([]byte("<</A [1 2 0 R (x\\)y) <4142> /N#41me] /B <</C null>>>> 3 0 R true"))
	f.Add([]byte("BI /W 2 /H 2 /BPC 8 /CS /G ID abcd EI q Q"))
	f.Fuzz(func(t *testing.T, b []byte) {
		l := newMemLexer(b)
		for i := 0; i < 1000; i++ {
			o, err := l.object(0)
			if err != nil && o == nil {
				break
			}
			Format(o)
		}
		for _, op := range ParseContent(b) {
			for _, a := range op.Args {
				Format(a)
			}
		}
	})
}

// FuzzDecodeImage decodes an image from fuzzed dictionary entries and data.
func FuzzDecodeImage(f *testing.F) {
	f.Add([]byte("/Width 3 /Height 2 /BitsPerComponent 8 /ColorSpace /DeviceRGB /Mask [0 9 0 9 0 9]"), []byte("abcdefghijklmnopqr"))
	f.Add([]byte("/W 9 /H 2 /BPC 4 /CS [/I /RGB 3 <000102030405060708090a0b>] /SMask 5 0 R /D [3 0]"), []byte("abcdefghij"))
	f.Add([]byte("/Width 9 /Height 2 /ImageMask true /Decode [1 0]"), []byte("abcd"))
	f.Add([]byte("/Width 9 /Height 2 /BitsPerComponent 16 /ColorSpace [/CalRGB << /Gamma [2 2 2] /Matrix [1 0 0 0 1 0 0 0 1] >>] /SMask 6 0 R"), []byte("abcd"))
	f.Add([]byte("/Width 9 /Height 2 /BitsPerComponent 2 /ColorSpace [/ICCBased 5 0 R] /Mask 6 0 R"), []byte("abcd"))
	f.Add([]byte("/Width 4 /Height 4 /BitsPerComponent 8 /ColorSpace /DeviceGray /Filter /DCTDecode /DecodeParms << /ColorTransform 0 >>"), jpegBytes(f, 4, 4))
	for _, name := range []string{"prog420_restart", "seq421_scans"} {
		b, err := os.ReadFile("../../internal/jpegrecode/testdata/" + name + ".jpg")
		if err != nil {
			f.Fatal(err)
		}
		f.Add([]byte("/Width 37 /Height 29 /BitsPerComponent 8 /ColorSpace /DeviceRGB /Filter /DCTDecode"), b)
	}
	for _, name := range []string{"levels.jp2", "alpha.jp2"} {
		b := jpxFile(f, name)
		f.Add([]byte("/Width 117 /Height 83 /Filter /JPXDecode /SMaskInData 1 /Mask [0 9 0 9 0 9]"), b)
		f.Add([]byte("/Width 117 /Height 83 /Filter /JPXDecode /SMaskInData 2 /ColorSpace /DeviceRGB"), b)
		f.Add([]byte("/Width 117 /Height 83 /Filter /JPXDecode /ColorSpace [/I /RGB 3 <000102030405060708090a0b>]"), b)
	}
	f.Add([]byte("/Width 16 /Height 4 /ColorSpace /DeviceGray /Filter /CCITTFaxDecode /DecodeParms << /K -1 /Columns 16 >>"), []byte{0x26, 0xa0, 0x10, 0x01})
	f.Fuzz(func(t *testing.T, dict, data []byte) {
		if len(dict) > 4<<10 || len(data) > 64<<10 {
			return
		}
		doc := budgetPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 10 10] >>",
			dataStream(string(dict), data),
			dataStream("/N 1 /Width 5 /Height 3 /BitsPerComponent 8 /ColorSpace /DeviceGray /Matte [.5 .5 .5]", data),
			dataStream("/Width 20 /Height 1 /ImageMask true", data),
		)
		r, err := Open(bytes.NewReader(doc), int64(len(doc)), &Options{MaxStreamSize: 4 << 20})
		if err != nil {
			return
		}
		s, _ := r.Object(Ref{Num: 4}).(*Stream)
		if s == nil {
			return
		}
		const limit = 1 << 16
		for _, opt := range []*ImageOptions{{MaxPixels: limit}, {MaxPixels: limit, NoMask: true}} {
			m, err := r.DecodeImage(s, opt)
			if (m == nil) != (err != nil) {
				t.Fatalf("image %v with error %v", m, err)
			}
			if err != nil {
				continue
			}
			b := m.Bounds()
			if b.Min != (image.Point{}) || b.Empty() || b.Dx()*b.Dy() > limit {
				t.Fatalf("bounds %v", b)
			}
			m.At(b.Max.X-1, b.Max.Y-1)
		}
		r.ImageICC(s, nil)
	})
}
