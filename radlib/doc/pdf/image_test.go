package pdf

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/jpegrecode"
)

// pageImage returns the only image that page p draws.
func pageImage(t testing.TB, r *Reader, p *Page) *Stream {
	t.Helper()
	xobjs, _ := r.Resolve(p.Resources["XObject"]).(Dict)
	if s, ok := r.Resolve(xobjs["I"]).(*Stream); ok {
		return s
	}
	data, err := p.Contents()
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range ParseContent(data) {
		if s, ok := first(op.Args).(*Stream); ok {
			return s
		}
	}
	t.Fatal("page without an image")
	return nil
}

func first(a []Object) Object {
	if len(a) == 0 {
		return nil
	}
	return a[0]
}

// paint draws m over a white page of its size, a stencil mask in black, as
// a PDF page does.
func paint(m image.Image) *image.RGBA {
	out := image.NewRGBA(m.Bounds())
	draw.Draw(out, out.Rect, image.White, image.Point{}, draw.Src)
	if a, ok := m.(*image.Alpha); ok {
		draw.DrawMask(out, out.Rect, image.Black, image.Point{}, a, image.Point{}, draw.Over)
	} else {
		draw.Draw(out, out.Rect, m, image.Point{}, draw.Over)
	}
	return out
}

// TestDecodeImagePoppler compares each image of testdata/images/images.pdf
// with poppler's rendering of its page.
func TestDecodeImagePoppler(t *testing.T) {
	r, err := OpenFile("testdata/images/images.pdf", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	f, err := os.Open("testdata/images/poppler.png")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sheet, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	strip := map[Name]int{}
	for i, p := range r.Pages() {
		strip[p.Dict["Case"].(Name)] = i
	}
	if len(strip) < 90 {
		t.Fatalf("%d cases", len(strip))
	}
	for i, p := range r.Pages() {
		name := p.Dict["Case"].(Name)
		if like, ok := p.Dict["Like"].(Name); ok {
			i = strip[like]
		}
		t.Run(string(name), func(t *testing.T) {
			m, err := r.DecodeImage(pageImage(t, r, p), &ImageOptions{Resources: p.Resources})
			if err != nil {
				t.Fatal(err)
			}
			b := m.Bounds()
			if b != image.Rect(0, 0, 29, 23) {
				t.Fatalf("bounds %v", b)
			}
			tol, _ := Int(p.Dict["Tol"])
			if s, ok := r.Resolve(p.Dict["Raw"]).(*Stream); ok {
				want, err := r.ReadStream(s)
				got := m.(*image.CMYK).Pix
				if err != nil || len(want) != len(got) {
					t.Fatal(err, len(want))
				}
				for j := range got {
					if d := int64(got[j]) - int64(want[j]); d > tol || d < -tol {
						t.Fatalf("CMYK sample %d is %d, want %d", j, got[j], want[j])
					}
				}
				return
			}
			got := paint(m)
			worst, at := 0, image.Point{}
			for y := range b.Dy() {
				for x := range b.Dx() {
					g := got.RGBAAt(x, y)
					w := color.RGBAModel.Convert(sheet.At(x, i*b.Dy()+y)).(color.RGBA)
					for _, d := range []int{int(g.R) - int(w.R), int(g.G) - int(w.G), int(g.B) - int(w.B)} {
						if max(d, -d) > worst {
							worst, at = max(d, -d), image.Pt(x, y)
						}
					}
				}
			}
			if worst > int(tol) {
				t.Errorf("%T: pixel %v is %v, poppler has %v (off by %d, tolerance %d)", m, at,
					got.RGBAAt(at.X, at.Y), sheet.At(at.X, i*b.Dy()+at.Y), worst, tol)
			}
		})
	}
}

// dataStream is a stream object's text.
func dataStream(dict string, data []byte) string {
	return fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dict, len(data), data)
}

// imageReader opens a file whose object 4 is the image and whose objects 5
// and up are extra.
func imageReader(t testing.TB, opt *Options, img string, extra ...string) (*Reader, *Stream) {
	t.Helper()
	data := budgetPDF(append([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 10 10] >>",
		img,
	}, extra...)...)
	r, err := Open(bytes.NewReader(data), int64(len(data)), opt)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := r.Object(Ref{Num: 4}).(*Stream)
	if s == nil {
		t.Fatal("no image")
	}
	return r, s
}

// jpegBytes is a grey JPEG of w x h pixels.
func jpegBytes(t testing.TB, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// jbig2Page is a JBIG2 page of 8 x 3 pixels, in two parts: the page itself,
// and a region that makes its last row black.
func jbig2Page() (page, region []byte) {
	segment := func(n, kind byte, data ...byte) []byte {
		return append([]byte{0, 0, 0, n, kind, 0, 1, 0, 0, 0, byte(len(data))}, data...)
	}
	size := []byte{0, 0, 0, 8, 0, 0, 0, 3}
	page = segment(0, 48, slices.Concat(size, make([]byte, 11))...)
	// MMR: V0, V0, then a horizontal code with runs of 0 white and 8 black.
	region = segment(1, 39, slices.Concat(size, make([]byte, 9), []byte{1, 0b11001001, 0b10101000, 0b10100000})...)
	return page, region
}

func TestDecodeImageJBIG2(t *testing.T) {
	page, region := jbig2Page()
	whole := slices.Concat(page, region)
	const dim = "/Subtype /Image /Width 8 /Height 3 /BitsPerComponent 1 /Filter /JBIG2Decode "
	black, white := color.Gray{}, color.Gray{Y: 255}
	red, blue := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}
	for _, c := range []struct {
		name string
		img  string
		more []string
		rows [2]color.Color // the first and the last
	}{
		{"grey", dataStream(dim+"/ColorSpace /DeviceGray", whole), nil, [2]color.Color{white, black}},
		{"no colour space", dataStream(dim, whole), nil, [2]color.Color{white, black}},
		{"decode", dataStream(dim+"/ColorSpace /DeviceGray /Decode [1 0]", whole), nil, [2]color.Color{black, white}},
		{"indexed", dataStream(dim+"/ColorSpace [/Indexed /DeviceRGB 1 <FF00000000FF>]", whole), nil, [2]color.Color{blue, red}},
		{"stencil", dataStream(dim+"/ImageMask true", whole), nil, [2]color.Color{color.Alpha{}, color.Alpha{A: 255}}},
		{"globals", dataStream(dim+"/ColorSpace /DeviceGray /DecodeParms << /JBIG2Globals 5 0 R >>", region), []string{dataStream("", page)}, [2]color.Color{white, black}},
		{"filters", dataStream("/Subtype /Image /Width 8 /Height 3 /BitsPerComponent 1 /ColorSpace /DeviceGray /Filter [/FlateDecode /JBIG2Decode] /DecodeParms [null << /JBIG2Globals 5 0 R >>]", zlibBytes(region)),
			[]string{dataStream("/Filter /FlateDecode", zlibBytes(page))}, [2]color.Color{white, black}},
	} {
		r, s := imageReader(t, nil, c.img, c.more...)
		img, err := r.DecodeImage(s, nil)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if img.Bounds() != image.Rect(0, 0, 8, 3) {
			t.Errorf("%s: %v", c.name, img.Bounds())
		}
		for x := range 8 {
			for i, y := range []int{0, 2} {
				if got, want := color.RGBA64Model.Convert(img.At(x, y)), color.RGBA64Model.Convert(c.rows[i]); got != want {
					t.Errorf("%s: %d, %d: %v, want %v", c.name, x, y, got, want)
				}
			}
		}
	}
	// A damaged image is an error, and its pixels count.
	r, s := imageReader(t, nil, dataStream(dim+"/ColorSpace /DeviceGray", whole[:len(whole)-3]))
	if _, err := r.DecodeImage(s, nil); !errors.Is(err, ErrMalformed) {
		t.Errorf("cut short: %v", err)
	}
	big := dataStream("/Subtype /Image /Width 8000 /Height 8000 /ColorSpace /DeviceGray /BitsPerComponent 1 /Filter /JBIG2Decode", whole)
	r, s = imageReader(t, &Options{MaxDecodeTotal: 60e6}, big)
	if _, err := r.DecodeImage(s, nil); !errors.Is(err, ErrDecodeBudget) {
		t.Errorf("64 million pixels: %v", err)
	}
}

func TestDecodeImageErrors(t *testing.T) {
	const dim = "/Subtype /Image /Width 2 /Height 2 "
	const rgb = dim + "/BitsPerComponent 8 /ColorSpace /DeviceRGB "
	px := bytes.Repeat([]byte{1}, 64)
	deep := strings.Repeat("[/Indexed ", 20) + "/DeviceRGB" + strings.Repeat(" 0 <00>]", 20)
	for _, c := range []struct {
		name string
		img  string
		want error
		more []string
	}{
		{"jpx", dataStream(rgb+"/Filter /JPXDecode", px), errors.ErrUnsupported, nil},
		{"jbig2", dataStream(rgb+"/Filter /JBIG2Decode", px), ErrMalformed, nil},
		{"jbig2 file", dataStream(rgb+"/Filter /JBIG2Decode", []byte("\x97JB2\r\n\x1a\n\x01")), ErrUnsupportedImage, nil},
		{"unknown filter", dataStream(rgb+"/Filter /Nope", px), errors.ErrUnsupported, nil},
		{"separation", dataStream(dim+"/BitsPerComponent 8 /ColorSpace [/Separation /X /DeviceRGB 5 0 R]", px), ErrUnsupportedImage, nil},
		{"devicen", dataStream(dim+"/BitsPerComponent 8 /ColorSpace [/DeviceN [/X] /DeviceRGB 5 0 R]", px), ErrUnsupportedImage, nil},
		{"lab", dataStream(dim+"/BitsPerComponent 8 /ColorSpace [/Lab << >>]", px), ErrUnsupportedImage, nil},
		{"icc lab", dataStream(dim+"/BitsPerComponent 8 /ColorSpace [/ICCBased 5 0 R]", px), ErrUnsupportedImage, []string{dataStream("/N 3 /Alternate [/Lab << >>]", nil)}},
		{"form", dataStream("/Subtype /Form", px), ErrMalformed, nil},
		{"no colour space", dataStream(dim+"/BitsPerComponent 8", px), ErrMalformed, nil},
		{"unknown colour space", dataStream(dim+"/BitsPerComponent 8 /ColorSpace /Nope", px), ErrMalformed, nil},
		{"bits", dataStream(dim+"/BitsPerComponent 3 /ColorSpace /DeviceRGB", px), ErrMalformed, nil},
		{"no bits", dataStream(dim+"/ColorSpace /DeviceRGB", px), ErrMalformed, nil},
		{"no size", dataStream("/Subtype /Image /BitsPerComponent 8 /ColorSpace /DeviceRGB", px), ErrMalformed, nil},
		{"negative size", dataStream("/Width -2 /Height -2 /BitsPerComponent 8 /ColorSpace /DeviceRGB", px), ErrMalformed, nil},
		{"no data", dataStream(rgb, nil), ErrMalformed, nil},
		{"not flate", dataStream(rgb+"/Filter /FlateDecode", px), ErrMalformed, nil},
		{"broken flate", dataStream(rgb+"/Filter /FlateDecode", []byte{0x78, 0x9c, 0xff, 0xff, 0xff}), ErrMalformed, nil},
		{"predictor colors", dataStream(rgb+"/Filter /FlateDecode /DecodeParms << /Predictor 15 /Colors 99999 >>", zlibBytes(px)), ErrMalformed, nil},
		{"predictor bits", dataStream(rgb+"/Filter /FlateDecode /DecodeParms << /Predictor 15 /BitsPerComponent 3 >>", zlibBytes(px)), ErrMalformed, nil},
		{"bad jpeg", dataStream(rgb+"/Filter /DCTDecode", px), ErrMalformed, nil},
		{"stencil jpeg", dataStream(dim+"/ImageMask true /Filter /DCTDecode", jpegBytes(t, 2, 2)), ErrMalformed, nil},
		{"nested indexed", dataStream(dim+"/BitsPerComponent 8 /ColorSpace [/Indexed [/Indexed /DeviceRGB 0 <000000>] 0 <00>]", px), ErrMalformed, nil},
		{"deep space", dataStream(dim+"/BitsPerComponent 8 /ColorSpace "+deep, px), ErrMalformed, nil},
		{"circular space", dataStream(dim+"/BitsPerComponent 8 /ColorSpace [/ICCBased 5 0 R]", px), ErrMalformed, []string{dataStream("/Alternate [/ICCBased 5 0 R]", nil)}},
		{"indexed 16 bits", dataStream(dim+"/BitsPerComponent 16 /ColorSpace [/Indexed /DeviceRGB 0 <000000>]", px), ErrMalformed, nil},
		{"huge", dataStream("/Width 2000000000 /Height 2000000000 /BitsPerComponent 1 /ColorSpace /DeviceGray", px), ErrTooLarge, nil},
		{"huge soft mask", dataStream(rgb+"/SMask 5 0 R", px), ErrTooLarge, []string{dataStream("/Width 100000 /Height 100000 /BitsPerComponent 1 /ColorSpace /DeviceGray", px)}},
		{"rgb soft mask", dataStream(rgb+"/SMask 5 0 R", px), ErrMalformed, []string{dataStream(rgb, px)}},
		{"jpx soft mask", dataStream(rgb+"/SMask 5 0 R", px), errors.ErrUnsupported, []string{dataStream(dim+"/Filter /JPXDecode", px)}},
		{"grey stencil", dataStream(rgb+"/Mask 5 0 R", px), ErrMalformed, []string{dataStream(dim+"/BitsPerComponent 8 /ColorSpace /DeviceGray", px)}},
		// Each has fewer pixels than the limit, the result has more.
		{"tall and wide", dataStream("/Width 20000 /Height 1 /BitsPerComponent 1 /ColorSpace /DeviceGray /Mask 5 0 R", px), ErrTooLarge, []string{dataStream("/Width 1 /Height 20000 /ImageMask true", px)}},
	} {
		r, s := imageReader(t, nil, c.img, c.more...)
		m, err := r.DecodeImage(s, nil)
		if !errors.Is(err, c.want) || m != nil {
			t.Errorf("%s: image %v, error %v, want %v", c.name, m != nil, err, c.want)
		}
	}
	// The reason is the data's, not "<nil>".
	if _, err := inflate([]byte{0x78, 0x9c, 0xff, 0xff, 0xff}, 1<<20); err == nil || strings.Contains(err.Error(), "<nil>") {
		t.Errorf("broken flate: %v", err)
	}
	if !errors.Is(ErrUnsupportedImage, errors.ErrUnsupported) {
		t.Error("ErrUnsupportedImage is not errors.ErrUnsupported")
	}
	r, s := imageReader(t, nil, dataStream(rgb+"/Filter /JPXDecode", px))
	var fe *UnsupportedFilterError
	if _, err := r.DecodeImage(s, nil); !errors.As(err, &fe) || fe.Filter != "JPXDecode" {
		t.Errorf("JPXDecode: %v", err)
	}
}

func TestDecodeImageLimits(t *testing.T) {
	gray := func(w, h int, more string) string {
		return dataStream(fmt.Sprintf("/Width %d /Height %d /BitsPerComponent 8 /ColorSpace /DeviceGray %s", w, h, more), []byte{1})
	}
	decode := func(opt *Options, max int, img string, extra ...string) error {
		t.Helper()
		r, s := imageReader(t, opt, img, extra...)
		_, err := r.DecodeImage(s, &ImageOptions{MaxPixels: max})
		return err
	}
	if err := decode(nil, 100, gray(10, 10, "")); err != nil {
		t.Errorf("at the limit: %v", err)
	}
	if err := decode(nil, 99, gray(10, 10, "")); !errors.Is(err, ErrTooLarge) {
		t.Errorf("above the limit: %v", err)
	}
	if err := decode(nil, -1, gray(1<<14, 1<<13, "")); err != nil {
		t.Errorf("no limit: %v", err)
	}
	// The JPEG's size counts, not the dictionary's.
	big := jpegBytes(t, 64, 64)
	img := dataStream("/Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray /Filter /DCTDecode", big)
	if err := decode(nil, 4096, img); err != nil {
		t.Errorf("JPEG at the limit: %v", err)
	}
	if err := decode(nil, 4095, img); !errors.Is(err, ErrTooLarge) {
		t.Errorf("JPEG above the limit: %v", err)
	}
	if err := decode(nil, -1, img); err != nil {
		t.Errorf("JPEG without a limit: %v", err)
	}
	// Its samples are decoded data.
	if err := decode(&Options{MaxStreamSize: 4095}, 0, img); !errors.Is(err, ErrTooLarge) || errors.Is(err, ErrDecodeBudget) {
		t.Errorf("JPEG above MaxStreamSize: %v", err)
	}
	if err := decode(&Options{MaxDecodeTotal: 4095}, 0, img); !errors.Is(err, ErrDecodeBudget) {
		t.Errorf("JPEG above MaxDecodeTotal: %v", err)
	}
	// A JPEG of many scans: the work is the scans times the pixels.
	scans := append(append([]byte{}, big...), bytes.Repeat([]byte{0xff, 0xda, 0, 8, 1, 1, 0, 0, 63, 0}, jpegScanWork)...)
	img = dataStream("/Width 64 /Height 64 /BitsPerComponent 8 /ColorSpace /DeviceGray /Filter /DCTDecode", scans)
	if err := decode(nil, 4096, img); !errors.Is(err, ErrTooLarge) {
		t.Errorf("JPEG with many scans: %v", err)
	}
	if err := decode(nil, 8192, img); errors.Is(err, ErrTooLarge) {
		t.Errorf("JPEG with twice the scans allowed: %v", err)
	}
}

// Decoding an image again costs the document's budget nothing more.
func TestDecodeImageBudget(t *testing.T) {
	r, s := imageReader(t, &Options{MaxDecodeTotal: 1<<20 + 5000},
		dataStream("/Width 40 /Height 40 /BitsPerComponent 8 /ColorSpace /DeviceGray /Filter /DCTDecode", jpegBytes(t, 40, 40)))
	for range 3 {
		if _, err := r.DecodeImage(s, nil); err != nil {
			t.Fatal(err)
		}
	}
	before := r.decoded
	for range 20 {
		if _, err := r.DecodeImage(s, nil); err != nil {
			t.Fatal(err)
		}
	}
	if r.decoded != before || before < 1600 {
		t.Errorf("charged %d bytes, then %d", before, r.decoded)
	}
}

// decodeImage decodes an image that must decode.
func decodeImage(t *testing.T, opt *ImageOptions, img string, extra ...string) image.Image {
	t.Helper()
	r, s := imageReader(t, nil, img, extra...)
	m, err := r.DecodeImage(s, opt)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestDecodeImageMaskSizes(t *testing.T) {
	const gray = "/BitsPerComponent 8 /ColorSpace /DeviceGray "
	smask := dataStream("/Width 4 /Height 1 "+gray, []byte{0, 85, 170, 255})
	// The mask is wider, the image taller: 4 x 2 pixels.
	img := dataStream("/Width 2 /Height 2 /SMask 5 0 R "+gray, []byte{10, 20, 30, 40})
	want := &image.NRGBA{Stride: 16, Rect: image.Rect(0, 0, 4, 2)}
	for _, row := range [][]byte{{10, 10, 20, 20}, {30, 30, 40, 40}} {
		for x, v := range row {
			want.Pix = append(want.Pix, v, v, v, byte(85*x))
		}
	}
	if m := decodeImage(t, nil, img, smask); !reflect.DeepEqual(m, want) {
		t.Errorf("got %v", m)
	}
	// Without the mask.
	if m := decodeImage(t, &ImageOptions{NoMask: true}, img, smask); !reflect.DeepEqual(m, &image.Gray{Pix: []byte{10, 20, 30, 40}, Stride: 2, Rect: image.Rect(0, 0, 2, 2)}) {
		t.Errorf("NoMask: got %v", m)
	}
	// SMask counts before Mask.
	both := dataStream("/Width 4 /Height 1 /SMask 5 0 R /Mask [0 255] "+gray, []byte{1, 2, 3, 4})
	if m := decodeImage(t, nil, both, smask).(*image.NRGBA); m.Pix[15] != 255 {
		t.Errorf("SMask and Mask: got %v", m)
	}
	// A mask that is no image, or a colour key that is too short: ignored.
	for _, mask := range []string{"/SMask /None", "/SMask null", "/Mask [3]", "/Mask [/A /B]"} {
		if m := decodeImage(t, nil, dataStream("/Width 1 /Height 1 "+mask+" "+gray, []byte{3})); !reflect.DeepEqual(m, &image.Gray{Pix: []byte{3}, Stride: 1, Rect: image.Rect(0, 0, 1, 1)}) {
			t.Errorf("%s: got %v", mask, m)
		}
	}
}

func TestDecodeImageTypes(t *testing.T) {
	one := func(cs string, bpc int, more string, data ...byte) color.Color {
		t.Helper()
		m := decodeImage(t, nil, dataStream(fmt.Sprintf("/Width 1 /Height 1 /BitsPerComponent %d /ColorSpace %s %s", bpc, cs, more), data))
		return m.At(0, 0)
	}
	for _, c := range []struct {
		name string
		got  color.Color
		want color.Color
	}{
		{"gray 1", one("/DeviceGray", 1, "", 0x80), color.Gray{255}},
		{"gray 2", one("/DeviceGray", 2, "", 0x40), color.Gray{85}},
		{"gray 4", one("/G", 4, "", 0xa0), color.Gray{170}},
		{"gray 16", one("/DeviceGray", 16, "", 0x12, 0x34), color.Gray16{0x1234}},
		{"gray 16 inverted", one("/DeviceGray", 16, "/Decode [1 0]", 0x12, 0x34), color.Gray16{0xffff - 0x1234}},
		{"gray decode half", one("/DeviceGray", 8, "/Decode [0 .5]", 255), color.Gray{128}},
		{"gray decode outside", one("/DeviceGray", 8, "/Decode [-1 3]", 255), color.Gray{255}},
		{"rgb", one("/DeviceRGB", 8, "", 1, 2, 3), color.RGBA{1, 2, 3, 255}},
		{"rgb 16", one("/DeviceRGB", 16, "", 1, 2, 3, 4, 5, 6), color.RGBA64{0x102, 0x304, 0x506, 0xffff}},
		{"rgb 16 key", one("/DeviceRGB", 16, "/Mask [258 258 772 772 0 65535]", 1, 2, 3, 4, 5, 6), color.NRGBA64{0x102, 0x304, 0x506, 0}},
		{"rgb short", one("/DeviceRGB", 8, "", 1), color.RGBA{1, 255, 255, 255}},
		{"cmyk", one("/DeviceCMYK", 8, "", 1, 2, 3, 4), color.CMYK{1, 2, 3, 4}},
		{"cmyk 16", one("/DeviceCMYK", 16, "", 1, 1, 2, 2, 3, 3, 4, 4), color.CMYK{1, 2, 3, 4}},
		{"indexed", one("[/Indexed /DeviceRGB 1 <010203040506>]", 1, "", 0x80), color.RGBA{4, 5, 6, 255}},
		{"indexed above hival", one("[/Indexed /DeviceRGB 1 <010203040506>]", 8, "", 200), color.RGBA{4, 5, 6, 255}},
		{"indexed short table", one("[/Indexed /DeviceRGB 1 <010203>]", 8, "", 1), color.RGBA{0, 0, 0, 255}},
		{"indexed inverted", one("[/Indexed /DeviceRGB 1 <010203040506>]", 1, "/Decode [1 0]", 0x80), color.RGBA{1, 2, 3, 255}},
		// (128/255)^2.2 is 0.2195 of linear light, 0.506 in sRGB.
		{"calgray", one("[/CalGray << /WhitePoint [.9505 1 1.089] /Gamma 2.2 >>]", 8, "", 128), color.Gray{129}},
		{"calgray white", one("[/CalGray << /WhitePoint [.9642 1 .8249] /Gamma 1.8 >>]", 8, "", 255), color.Gray{255}},
		{"calgray linear", one("[/CalGray << /WhitePoint [.9505 1 1.089] >>]", 8, "", 128), color.Gray{188}},
		{"calrgb white", one("[/CalRGB << /WhitePoint [.9642 1 .8249] /Gamma [1.8 1.8 1.8] /Matrix [.7977 .2880 0 .1352 .7119 0 .0313 .0001 .8249] >>]", 8, "", 255, 255, 255), color.RGBA{255, 255, 255, 255}},
	} {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s: got %#v, want %#v", c.name, c.got, c.want)
		}
	}
}

// A profile with a wrong N gives way to its Alternate, and ImageICC finds
// the profile of a plain and of an Indexed space.
func TestImageICC(t *testing.T) {
	const dim = "/Width 1 /Height 1 /BitsPerComponent 8 "
	for _, c := range []struct{ cs, want string }{
		{"[/ICCBased 5 0 R]", "PROFILE"},
		{"[/Indexed [/ICCBased 5 0 R] 0 <010203>]", "PROFILE"},
		{"[/ICCBased 6 0 R]", ""},
		{"/DeviceRGB", ""},
	} {
		r, s := imageReader(t, nil, dataStream(dim+"/ColorSpace "+c.cs, []byte{0, 2, 3}),
			dataStream("/N 3", []byte("PROFILE")), dataStream("/N 2 /Alternate /DeviceRGB", []byte("OTHER")))
		b, err := r.ImageICC(s, nil)
		if err != nil || string(b) != c.want {
			t.Errorf("%s: profile %q, %v", c.cs, b, err)
		}
		if _, err := r.DecodeImage(s, nil); err != nil {
			t.Errorf("%s: %v", c.cs, err)
		}
	}
	// The JPEG is grey, the profile RGB: DecodeImage does not use it.
	r, s := imageReader(t, nil, dataStream(dim+"/ColorSpace [/ICCBased 5 0 R] /Filter /DCTDecode", jpegBytes(t, 1, 1)), dataStream("/N 3", []byte("RGB")))
	if b, err := r.ImageICC(s, nil); b != nil || err != nil {
		t.Errorf("grey JPEG with an RGB profile: %q, %v", b, err)
	}
	r, s = imageReader(t, nil, dataStream(dim+"/ColorSpace [/ICCBased 5 0 R] /Filter /DCTDecode", jpegBytes(t, 1, 1)), dataStream("/N 1", []byte("GRAY")))
	if b, err := r.ImageICC(s, nil); string(b) != "GRAY" || err != nil {
		t.Errorf("grey JPEG with a grey profile: %q, %v", b, err)
	}
	r, s = imageReader(t, nil, dataStream(dim+"/ImageMask true", []byte{0}))
	if b, err := r.ImageICC(s, nil); b != nil || err != nil {
		t.Errorf("stencil mask: %q, %v", b, err)
	}
}

// The data of a stream and the Reader's cached objects stay as they are.
func TestDecodeImageKeepsInput(t *testing.T) {
	data := []byte{1, 2, 3, 4}
	r, _ := imageReader(t, nil, dataStream("", nil))
	ops := ParseContent(append([]byte("BI /W 2 /H 2 /CS /G /BPC 8 /D [1 0] ID "), append(data, "\nEI"...)...))
	s := ops[0].Args[0].(*Stream)
	for range 2 {
		m, err := r.DecodeImage(s, nil)
		if err != nil || !bytes.Equal(m.(*image.Gray).Pix, []byte{254, 253, 252, 251}) {
			t.Fatal(m, err)
		}
		m.(*image.Gray).Pix[0] = 0
	}
	if raw, err := r.RawStream(s); err != nil || !bytes.HasPrefix(raw, data) {
		t.Fatal(raw, err)
	}
}

// Pixels cost their budget whether the file has data for them or not, and
// a mask or colour table costs it again for each image that uses it.
func TestDecodeImageWorkCharged(t *testing.T) {
	const kb = 1 << 10
	stencil := dataStream("/Width 256 /Height 256 /ImageMask true", []byte{1})
	table := flateStream("", make([]byte, 40*kb))
	for _, c := range []struct {
		name string
		img  string
		more string
		min  int64
	}{
		{"short rgb", dataStream("/Width 256 /Height 256 /BitsPerComponent 8 /ColorSpace /DeviceRGB", []byte{1}), "", 192 * kb},
		{"1 bit", dataStream("/Width 256 /Height 256 /BitsPerComponent 1 /ColorSpace /DeviceGray", make([]byte, 8*kb)), "", 32 * kb},
		{"mask", dataStream("/Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray /Mask 5 0 R", []byte{1}), stencil, 32 * kb},
		{"wide and tall", dataStream("/Width 256 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray /Mask 5 0 R", []byte{1}),
			dataStream("/Width 1 /Height 256 /ImageMask true", []byte{1}), 32 * kb},
		{"colour table", dataStream("/Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace [/Indexed /DeviceRGB 255 5 0 R]", []byte{1}), table, 40 * kb},
	} {
		r, s := imageReader(t, nil, c.img, c.more)
		if o, ok := r.Object(Ref{Num: 5}).(*Stream); ok {
			r.ReadStream(o) // must not make the image cheaper
		}
		before := r.decoded
		if _, err := r.DecodeImage(s, nil); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		if n := r.decoded - before; n < c.min || n > c.min+c.min/4 {
			t.Errorf("%s: charged %d bytes, want about %d", c.name, n, c.min)
		}
		r, s = imageReader(t, &Options{MaxDecodeTotal: c.min - 1}, c.img, c.more)
		if _, err := r.DecodeImage(s, nil); !errors.Is(err, ErrDecodeBudget) {
			t.Errorf("%s: over the budget: %v", c.name, err)
		}
	}
	// The unpacked samples are held to MaxStreamSize.
	r, s := imageReader(t, &Options{MaxStreamSize: 1000}, dataStream("/Width 1001 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray", []byte{1}))
	if _, err := r.DecodeImage(s, nil); !errors.Is(err, ErrTooLarge) || errors.Is(err, ErrDecodeBudget) {
		t.Errorf("over MaxStreamSize: %v", err)
	}
}

// Once the budget is spent, a part of a colour space that cannot be loaded
// is reported as that, not as a malformed file.
func TestDecodeImageBudgetError(t *testing.T) {
	refused := Ref{Num: 4}
	for _, cs := range []Object{Array{Name("Indexed"), Name("DeviceRGB"), int64(0), refused}, Array{Name("ICCBased"), refused}, refused} {
		r := budgetObjStmPDF(t, 4096, &Options{MaxDecodeTotal: 1000})
		big, _ := r.Object(Ref{Num: 6}).(*Stream)
		if _, err := r.ReadStream(big); !errors.Is(err, ErrDecodeBudget) {
			t.Fatal(err)
		}
		s := &Stream{Dict: Dict{"Width": int64(1), "Height": int64(1), "BitsPerComponent": int64(8), "ColorSpace": cs}}
		if _, err := r.DecodeImage(s, nil); !errors.Is(err, ErrDecodeBudget) {
			t.Errorf("DecodeImage %s: %v", cs, err)
		}
		if _, err := r.ImageICC(s, nil); !errors.Is(err, ErrDecodeBudget) {
			t.Errorf("ImageICC %s: %v", cs, err)
		}
	}
}

func TestDecodeImageJPEGEnd(t *testing.T) {
	whole := jpegBytes(t, 64, 64)
	const dict = "/Width 64 /Height 64 /BitsPerComponent 8 /ColorSpace /DeviceGray /Filter /DCTDecode"
	want := decodeImage(t, nil, dataStream(dict, whole))
	// Without the end marker, and with a line break in its place.
	for _, end := range []string{"", "\r\n", "\xff"} {
		cut := append(whole[:len(whole)-2:len(whole)-2], end...)
		if m := decodeImage(t, nil, dataStream(dict, cut)); !reflect.DeepEqual(m, want) {
			t.Errorf("end %q: another image", end)
		}
	}
	r, s := imageReader(t, nil, dataStream(dict, whole[:len(whole)-10]))
	if _, err := r.DecodeImage(s, nil); !errors.Is(err, ErrMalformed) {
		t.Errorf("cut short: %v", err)
	}

	// A scan for each component: without all of them the colours would be
	// wrong all over.
	scans := threeScanJPEG()
	const rgb = "/Width 8 /Height 8 /BitsPerComponent 8 /ColorSpace /DeviceRGB /Filter /DCTDecode"
	last := bytes.LastIndex(scans, []byte{0xff, 0xda})
	if m := decodeImage(t, nil, dataStream(rgb, append(scans[:last:last], 0xff, 0xd9, '\n'))); m == nil {
		t.Error("end marker after two scans") // as image/jpeg has it
	}
	if m := decodeImage(t, nil, dataStream(rgb, scans[:len(scans)-2])); m.At(3, 3) != (color.RGBA{128, 128, 128, 255}) {
		t.Errorf("three scans: %v", m.At(3, 3))
	}
	r, s = imageReader(t, nil, dataStream(rgb, scans[:last]))
	if m, err := r.DecodeImage(s, nil); !errors.Is(err, ErrMalformed) {
		t.Errorf("two scans of three: %v, %v", m, err)
	}
}

// A JPEG with a scan of one subsampled component that image/jpeg cannot
// decode gives the pixels of the same coefficients in a file that it can
// (#144). The files are those of internal/jpegrecode (testdata/gen.py).
func TestDecodeImageJPEGRecode(t *testing.T) {
	read := func(name string) []byte {
		data, err := os.ReadFile("../../internal/jpegrecode/testdata/" + name + ".jpg")
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for _, c := range []struct {
		plain, hard string
		w, h        int
	}{
		{"prog420", "prog420_restart", 37, 29},
		{"prog422", "prog422_restart", 37, 29},
		{"seq420", "seq420_restart", 37, 29},
		{"seq421", "seq421_scans", 16, 16},
	} {
		img := fmt.Sprintf("/Width %d /Height %d /BitsPerComponent 8 /ColorSpace /DeviceRGB /Filter /DCTDecode", c.w, c.h)
		want := decodeImage(t, nil, dataStream(img, read(c.plain)))
		data := read(c.hard)
		r, s := imageReader(t, nil, dataStream(img, data))
		got, err := r.DecodeImage(s, nil)
		if err != nil {
			t.Errorf("%s: %v", c.hard, err)
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: not the pixels of %s", c.hard, c.plain)
		}
		// The coefficients count against the total too.
		if least := int64(2 * 3 * c.w * c.h); r.decoded < least {
			t.Errorf("%s: charged %d bytes, want at least %d", c.hard, r.decoded, least)
		}
		// Such a file cut off in its first scan is damaged.
		i := bytes.Index(data, []byte{0xff, 0xda})
		r, s = imageReader(t, nil, dataStream(img, data[:i+16]))
		if _, err := r.DecodeImage(s, nil); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s cut short: %v", c.hard, err)
		}
	}
}

// Which JPEGs are rewritten, and a damaged one that is not.
func TestDecodeImageJPEGNeedsRecode(t *testing.T) {
	// 16 x 16, 4:2:0, progressive, a restart marker after every MCU
	// (Pillow 13 with libjpeg-turbo).
	data, err := base64.StdEncoding.DecodeString("/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDABsSFBcUERsXFhceHBsgKEIrKCUlKFE6PTBCYFVlZF9VXVtqeJmBanGQc1tdhbWGkJ6jq62rZ4C8ybqmx5moq6T/2wBDARweHigjKE4rK06kbl1upKSkpKSkpKSkpKSkpKSkpKSkpKSkpKSkpKSkpKSkpKSkpKSkpKSkpKSkpKSkpKSkpKT/wgARCAAQABADASIAAhEBAxEB/8QAFQABAQAAAAAAAAAAAAAAAAAAAwT/xAAUAQEAAAAAAAAAAAAAAAAAAAAA/90ABAAB/9oADAMBAAIQAxAAAAGVlY//xAAWEAADAAAAAAAAAAAAAAAAAAAAAQL/2gAIAQEAAQUCUn//0FJ//9FSf//SUn//xAAVEQEBAAAAAAAAAAAAAAAAAAADAP/aAAgBAwEBPwEkv//EABYRAAMAAAAAAAAAAAAAAAAAAAABAv/aAAgBAgEBPwF2f//EABQQAQAAAAAAAAAAAAAAAAAAAAD/2gAIAQEABj8Cf//Qf//Rf//Sf//EABQQAQAAAAAAAAAAAAAAAAAAAAD/2gAIAQEAAT8hH//QH//RH//SH//aAAwDAQACAAMAAAAQu//EABQRAQAAAAAAAAAAAAAAAAAAAAD/2gAIAQMBAT8QH//EABQRAQAAAAAAAAAAAAAAAAAAAAD/2gAIAQIBAT8QX//EABUQAQEAAAAAAAAAAAAAAAAAAABh/9oACAEBAAE/EJv/0Jv/0Zv/0pv/2Q==")
	if err != nil {
		t.Fatal(err)
	}
	const img = "/Width 16 /Height 16 /BitsPerComponent 8 /ColorSpace /DeviceRGB /Filter /DCTDecode"
	decodeImage(t, nil, dataStream(img, data))

	// The same failure of image/jpeg in a file that it can decode when
	// whole is damage: here the file is baseline with one scan, with a
	// stray marker in its coded data.
	base, err := base64.StdEncoding.DecodeString("/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDABsSFBcUERsXFhceHBsgKEIrKCUlKFE6PTBCYFVlZF9VXVtqeJmBanGQc1tdhbWGkJ6jq62rZ4C8ybqmx5moq6T/2wBDARweHigjKE4rK06kbl1upKSkpKSkpKSkpKSkpKSkpKSkpKSkpKSkpKSkpKSkpKSkpKSkpKSkpKSkpKSkpKSkpKT/wAARCAAQABADASIAAhEBAxEB/8QAHwAAAQUBAQEBAQEAAAAAAAAAAAECAwQFBgcICQoL/8QAtRAAAgEDAwIEAwUFBAQAAAF9AQIDAAQRBRIhMUEGE1FhByJxFDKBkaEII0KxwRVS0fAkM2JyggkKFhcYGRolJicoKSo0NTY3ODk6Q0RFRkdISUpTVFVWV1hZWmNkZWZnaGlqc3R1dnd4eXqDhIWGh4iJipKTlJWWl5iZmqKjpKWmp6ipqrKztLW2t7i5usLDxMXGx8jJytLT1NXW19jZ2uHi4+Tl5ufo6erx8vP09fb3+Pn6/8QAHwEAAwEBAQEBAQEBAQAAAAAAAAECAwQFBgcICQoL/8QAtREAAgECBAQDBAcFBAQAAQJ3AAECAxEEBSExBhJBUQdhcRMiMoEIFEKRobHBCSMzUvAVYnLRChYkNOEl8RcYGRomJygpKjU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVmZ2hpanN0dXZ3eHl6goOEhYaHiImKkpOUlZaXmJmaoqOkpaanqKmqsrO0tba3uLm6wsPExcbHyMnK0tPU1dbX2Nna4uPk5ebn6Onq8vP09fb3+Pn6/90ABAAB/9oADAMBAAIRAxEAPwDMitvarcVt7VbitvarkVt7U51gwuIP/9k=")
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(base, []byte{0xff, 0xda})
	i += 2 + int(base[i+2])<<8 + int(base[i+3]) // the first coded byte
	bad := slices.Concat(base[:i], []byte{0xff, 0x01}, base[i:])
	r, s := imageReader(t, nil, dataStream(img, bad))
	_, err = r.DecodeImage(s, nil)
	if !errors.Is(err, ErrMalformed) || errors.Is(err, errors.ErrUnsupported) || !strings.Contains(err.Error(), "missing 0xff00") {
		t.Errorf("damaged baseline JPEG: err = %v, want ErrMalformed for a missing 0xff00", err)
	}

	// The restart interval has to end inside a scan of one such component:
	// the luma has 4 blocks here.
	i = bytes.Index(data, []byte{0xff, 0xdd})
	for ri, want := range map[byte]bool{0: false, 1: true, 3: true, 4: false} {
		d := bytes.Clone(data)
		for j := i; j >= 0; {
			d[j+5] = ri
			k := bytes.Index(d[j+2:], []byte{0xff, 0xdd})
			if k < 0 {
				break
			}
			j += 2 + k
		}
		if got := jpegrecode.Needed(d); got != want {
			t.Errorf("restart interval %d: %v, want %v", ri, got, want)
		}
	}
}

// Baseline and extended JPEGs with a scan for each component and restart
// markers decode (#144).
func TestDecodeImageSequentialRestart(t *testing.T) {
	for _, sof := range []byte{0xc0, 0xc1} {
		m := decodeImage(t, nil, dataStream("/Width 16 /Height 16 /BitsPerComponent 8 /ColorSpace /DeviceRGB /Filter /DCTDecode", restartScanJPEG(sof)))
		if got := m.At(15, 15); got != (color.RGBA{128, 128, 128, 255}) {
			t.Errorf("SOF %#x: %v", sof, got)
		}
	}
}

// restartScanJPEG is a valid grey 16 x 16 JPEG, 4:2:0, with a scan for each
// component and a restart marker after every block. Its Huffman tables are
// those of threeScanJPEG.
func restartScanJPEG(sof byte) []byte {
	out := []byte{0xff, 0xd8, 0xff, 0xdb, 0, 67, 0}
	out = append(out, bytes.Repeat([]byte{1}, 64)...)
	out = append(out, 0xff, sof, 0, 17, 8, 0, 16, 0, 16, 3, 1, 0x22, 0, 2, 0x11, 0, 3, 0x11, 0)
	for _, class := range []byte{0x00, 0x10} {
		out = append(out, 0xff, 0xc4, 0, 20, class, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	}
	out = append(out, 0xff, 0xdd, 0, 4, 0, 1)
	// The luma has 4 blocks.
	out = append(out, 0xff, 0xda, 0, 8, 1, 1, 0, 0, 63, 0, 0x3f, 0xff, 0xd0, 0x3f, 0xff, 0xd1, 0x3f, 0xff, 0xd2, 0x3f)
	for c := range byte(2) {
		out = append(out, 0xff, 0xda, 0, 8, 1, c+2, 0, 0, 63, 0, 0x3f)
	}
	return append(out, 0xff, 0xd9)
}

// threeScanJPEG is a grey 8 x 8 JPEG with a scan for each of its three
// components. Its Huffman tables have one code, 0, for no difference and
// for the end of the block.
func threeScanJPEG() []byte {
	out := []byte{0xff, 0xd8, 0xff, 0xdb, 0, 67, 0}
	out = append(out, bytes.Repeat([]byte{1}, 64)...)
	out = append(out, 0xff, 0xc0, 0, 17, 8, 0, 8, 0, 8, 3, 1, 0x11, 0, 2, 0x11, 0, 3, 0x11, 0)
	for _, class := range []byte{0x00, 0x10} {
		out = append(out, 0xff, 0xc4, 0, 20, class, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	}
	for c := range byte(3) {
		out = append(out, 0xff, 0xda, 0, 8, 1, c+1, 0, 0, 63, 0, 0x3f)
	}
	return append(out, 0xff, 0xd9)
}

// A narrow JPEG is charged for the whole blocks that each scan works on.
func TestDecodeImageJPEGWork(t *testing.T) {
	data := jpegBytes(t, 1, 4096)
	scans := bytes.Repeat([]byte{0xff, 0xda, 0, 8, 1, 1, 0, 0, 63, 0}, 20)
	r, s := imageReader(t, nil, dataStream("/Width 1 /Height 4096 /BitsPerComponent 8 /ColorSpace /DeviceGray /Filter /DCTDecode", append(data[:len(data)-2], scans...)))
	r.DecodeImage(s, nil)
	if want := int64(20 * 32 * 4096); r.decoded < want {
		t.Errorf("charged %d bytes, want at least %d", r.decoded, want)
	}
}

// The samples of a soft mask are opacity: a CalGray space changes nothing.
func TestDecodeImageSoftMaskCalGray(t *testing.T) {
	const dim = "/Width 1 /Height 1 /BitsPerComponent 8 "
	m := decodeImage(t, nil, dataStream(dim+"/ColorSpace /DeviceGray /SMask 5 0 R", []byte{9}),
		dataStream(dim+"/ColorSpace [/CalGray << /WhitePoint [.95 1 1.09] /Gamma 2.2 >>]", []byte{128}))
	if want := (color.NRGBA{9, 9, 9, 128}); m.At(0, 0) != want {
		t.Errorf("got %v, want %v", m.At(0, 0), want)
	}
}

// A JPEG that the rewrite refuses but image/jpeg reads is still decoded:
// one here gives a restart interval in the image's MCUs and no marker.
func TestDecodeImageJPEGRecodeFallback(t *testing.T) {
	data, err := os.ReadFile("../../internal/jpegrecode/testdata/prog420.jpg")
	if err != nil {
		t.Fatal(err)
	}
	odd := slices.Concat(data[:2], []byte{0xff, 0xdd, 0, 4, 0, 6}, data[2:])
	if !jpegrecode.Needed(odd) {
		t.Fatal("the test's JPEG is not rewritten")
	}
	img := "/Width 37 /Height 29 /BitsPerComponent 8 /ColorSpace /DeviceRGB /Filter /DCTDecode"
	want := decodeImage(t, nil, dataStream(img, data))
	if got := decodeImage(t, nil, dataStream(img, odd)); !reflect.DeepEqual(got, want) {
		t.Error("not the pixels of the JPEG without the interval")
	}
}

func zlibBytes(raw []byte) []byte {
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	w.Write(raw)
	w.Close()
	return z.Bytes()
}
