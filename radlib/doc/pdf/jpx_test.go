package pdf

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"slices"
	"testing"
)

// jpxFile reads one of the files of image/jpx, which hold picture.png.
func jpxFile(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("../../image/jpx/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func jpxPicture(t testing.TB) image.Image {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(jpxFile(t, "picture.png")))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

const jpxDim = "/Subtype /Image /Width 117 /Height 83 /Filter /JPXDecode "

func rgb8(c color.Color) [3]int {
	n := color.NRGBAModel.Convert(c).(color.NRGBA)
	return [3]int{int(n.R), int(n.G), int(n.B)}
}

func TestDecodeImageJPX(t *testing.T) {
	want := jpxPicture(t)
	gray := func(c [3]int) [3]int {
		v := (19595*c[0] + 38470*c[1] + 7471*c[2] + 1<<15) >> 16
		return [3]int{v, v, v}
	}
	same := func(c [3]int) [3]int { return c }
	invert := func(c [3]int) [3]int { v := 255 - gray(c)[0]; return [3]int{v, v, v} }
	var inverse []byte // a table from the number to its opposite
	for i := range 256 {
		inverse = append(inverse, byte(255-i), byte(255-i), byte(255-i))
	}
	for _, c := range []struct {
		name  string
		img   string
		more  []string
		kind  string
		color func([3]int) [3]int
		off   int
	}{
		{"grey", dataStream(jpxDim, jpxFile(t, "gray.jp2")), nil, "*image.Gray", gray, 0},
		{"colour", dataStream(jpxDim, jpxFile(t, "color.jp2")), nil, "*image.RGBA", same, 0},
		{"CMYK", dataStream(jpxDim, jpxFile(t, "cmyk.jp2")), nil, "*image.CMYK", same, 0},
		{"YCC", dataStream(jpxDim, jpxFile(t, "lossy-ycc.jp2")), nil, "*image.RGBA", same, 5},
		{"bare", dataStream(jpxDim, jpxFile(t, "stream.j2k")), nil, "*image.Gray", gray, 0},
		{"colour space", dataStream(jpxDim+"/ColorSpace /DeviceRGB /BitsPerComponent 8", jpxFile(t, "color.jp2")), nil, "*image.RGBA", same, 0},
		{"profile", dataStream(jpxDim+"/ColorSpace [/ICCBased 5 0 R]", jpxFile(t, "color.jp2")), []string{dataStream("/N 3", nil)}, "*image.RGBA", same, 0},
		{"another number of colours", dataStream(jpxDim+"/ColorSpace /DeviceGray", jpxFile(t, "color.jp2")), nil, "*image.RGBA", same, 0},
		{"Decode is ignored", dataStream(jpxDim+"/ColorSpace /DeviceRGB /Decode [1 0 1 0 1 0] /BitsPerComponent 1", jpxFile(t, "color.jp2")), nil, "*image.RGBA", same, 0},
		{"opacity is left out", dataStream(jpxDim, jpxFile(t, "alpha.jp2")), nil, "*image.RGBA", same, 0},
		{"opacity 0", dataStream(jpxDim+"/SMaskInData 0", jpxFile(t, "alpha.jp2")), nil, "*image.RGBA", same, 0},
		{"no opacity there", dataStream(jpxDim+"/SMaskInData 1", jpxFile(t, "color.jp2")), nil, "*image.RGBA", same, 0},
		{"indexed", dataStream(jpxDim+fmt.Sprintf("/ColorSpace [/Indexed /DeviceRGB 255 <%x>]", inverse), jpxFile(t, "gray.jp2")), nil, "*image.Paletted", invert, 0},
		{"another size", dataStream("/Subtype /Image /Width 1 /Height 1 /Filter /JPXDecode", jpxFile(t, "gray.jp2")), nil, "*image.Gray", gray, 0},
		{"behind another filter", dataStream("/Subtype /Image /Width 117 /Height 83 /Filter [/FlateDecode /JPXDecode]", zlibBytes(jpxFile(t, "gray.jp2"))), nil, "*image.Gray", gray, 0},
		{"soft mask", dataStream(jpxDim+"/SMask 5 0 R", jpxFile(t, "color.jp2")), []string{dataStream("/Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray", []byte{255})}, "*image.NRGBA", same, 0},
	} {
		img := decodeImage(t, nil, c.img, c.more...)
		if kind := fmt.Sprintf("%T", img); kind != c.kind || img.Bounds() != want.Bounds() {
			t.Errorf("%s: %s, %v", c.name, kind, img.Bounds())
			continue
		}
		for i := range 117 * 83 {
			got, want := rgb8(img.At(i%117, i/117)), c.color(rgb8(want.At(i%117, i/117)))
			for k := range got {
				if d := got[k] - want[k]; d > c.off || d < -c.off {
					t.Fatalf("%s: pixel %d: %v, want %v", c.name, i, got, want)
				}
			}
		}
	}
}

func TestDecodeImageJPXMasks(t *testing.T) {
	want := jpxPicture(t)
	grayOf := func(i int) int {
		c := rgb8(want.At(i%117, i/117))
		return (19595*c[0] + 38470*c[1] + 7471*c[2] + 1<<15) >> 16
	}
	// The opacity inside.
	alpha := jpxFile(t, "alpha.jp2")
	in, ok := decodeImage(t, nil, dataStream(jpxDim+"/ColorSpace /DeviceRGB /SMaskInData 1", alpha)).(*image.NRGBA)
	if !ok || in.Pix[3] > 5 || in.Pix[len(in.Pix)-1] < 250 {
		t.Fatalf("opacity: %T", in)
	}
	for i := range 117 * 83 {
		if a := in.Pix[4*i+3]; a != 0 && rgb8(in.At(i%117, i/117)) != rgb8(want.At(i%117, i/117)) {
			t.Fatalf("pixel %d: %v", i, in.Pix[4*i:][:4])
		}
	}
	pre := decodeImage(t, nil, dataStream(jpxDim+"/SMaskInData 2", alpha)).(*image.NRGBA)
	for i := range 117 * 83 {
		p, q := in.Pix[4*i:][:4], pre.Pix[4*i:][:4]
		if a := int(p[3]); q[3] != p[3] || a > 0 && int(q[0]) != min(255, (int(p[0])*255+a/2)/a) {
			t.Fatalf("premultiplied, pixel %d: %v, stored %v", i, q, p)
		}
	}
	// As a stencil mask, a soft mask and with a colour key. Decode counts for
	// masks.
	gray := jpxFile(t, "gray.jp2")
	px := dataStream("/Width 117 /Height 83 /BitsPerComponent 1 /ColorSpace /DeviceGray /%s 5 0 R", bytes.Repeat([]byte{0}, 15*83))
	for _, c := range []struct {
		name  string
		img   string
		more  []string
		alpha func(v int) int
	}{
		{"stencil", dataStream(jpxDim+"/ImageMask true", gray), nil, func(v int) int { return 255 * b2i(v < 128) }},
		{"stencil with Decode", dataStream(jpxDim+"/ImageMask true /Decode [1 0]", gray), nil, func(v int) int { return 255 * b2i(v >= 128) }},
		{"SMask", fmt.Sprintf(px, "SMask"), []string{dataStream(jpxDim+"/ColorSpace /DeviceGray", gray)}, func(v int) int { return v }},
		{"SMask with Decode", fmt.Sprintf(px, "SMask"), []string{dataStream(jpxDim+"/ColorSpace /DeviceGray /Decode [1 0]", gray)}, func(v int) int { return 255 - v }},
		{"Mask", fmt.Sprintf(px, "Mask"), []string{dataStream(jpxDim+"/ImageMask true", gray)}, func(v int) int { return 255 * b2i(v < 128) }},
		{"colour key", dataStream(jpxDim+"/Mask [50 90]", gray), nil, func(v int) int { return 255 * b2i(v < 50 || v > 90) }},
	} {
		img := decodeImage(t, nil, c.img, c.more...)
		for i := range 117 * 83 {
			_, _, _, a := img.At(i%117, i/117).RGBA()
			if want := c.alpha(grayOf(i)); int(a>>8) != want {
				t.Fatalf("%s: pixel %d of %d: opacity %d, want %d", c.name, i, grayOf(i), a>>8, want)
			}
		}
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// flatJPX is a codestream of w x h pixels, of components of depth bits whose
// samples are all in the middle: each has a packet without data.
func flatJPX(w, h, depth, comps int) []byte { return jpxOf(w, h, depth, comps, []byte{0}) }

// jpxOf is flatJPX with another packet for each component.
func jpxOf(w, h, depth, comps int, packet []byte) []byte {
	be := func(n, size int) (b []byte) {
		for size--; size >= 0; size-- {
			b = append(b, byte(n>>(8*size)))
		}
		return b
	}
	siz := slices.Concat(be(0, 2), be(w, 4), be(h, 4), be(0, 8), be(w, 4), be(h, 4), be(0, 8), be(comps, 2), bytes.Repeat([]byte{byte(depth - 1), 1, 1}, comps))
	b := slices.Concat([]byte{0xFF, 0x4F, 0xFF, 0x51}, be(len(siz)+2, 2), siz,
		[]byte{0xFF, 0x52, 0, 12, 0, 0, 0, 1, 0, 0, 4, 4, 0, 1},
		[]byte{0xFF, 0x5C, 0, 4, 0x40, byte(depth << 3)})
	data := bytes.Repeat(packet, comps)
	return slices.Concat(b, []byte{0xFF, 0x90, 0, 10, 0, 0}, be(14+len(data), 4), []byte{0, 1, 0xFF, 0x93}, data, []byte{0xFF, 0xD9})
}

// TestDecodeImageJPXDepth has samples of other depths than 8.
func TestDecodeImageJPXDepth(t *testing.T) {
	const dim = "/Width 3 /Height 2 /Filter /JPXDecode "
	for _, c := range []struct {
		name  string
		dict  string
		depth int
		comps int
		want  color.Color
	}{
		{"1 bit", "", 1, 1, color.Gray{255}},
		{"4 bits", "", 4, 1, color.Gray{136}},
		{"4 bits, key", "/Mask [8 8]", 4, 1, color.NRGBA{136, 136, 136, 0}},
		{"4 bits, another key", "/Mask [128 255]", 4, 1, color.NRGBA{136, 136, 136, 255}},
		{"12 bits", "", 12, 1, color.Gray16{32776}},
		{"12 bits, colours", "/ColorSpace /DeviceRGB", 12, 3, color.RGBA64{32776, 32776, 32776, 65535}},
		{"12 bits, key", "/Mask [2048 2048]", 12, 1, color.NRGBA64{32776, 32776, 32776, 0}},
		{"16 bits", "", 16, 1, color.Gray16{32768}},
		{"4 of them for a space of 3", "/ColorSpace /DeviceRGB", 8, 4, color.RGBA{128, 128, 128, 255}},
		{"4 of them, opacity said by the PDF", "/SMaskInData 1", 8, 4, color.NRGBA{128, 128, 128, 128}},
		{"4 of them, a space and opacity", "/ColorSpace /DeviceRGB /SMaskInData 1", 8, 4, color.NRGBA{128, 128, 128, 128}},
		{"4 of them", "", 8, 4, color.CMYK{128, 128, 128, 128}},
		{"2 of them", "/SMaskInData 1", 16, 2, color.NRGBA64{32768, 32768, 32768, 128 * 257}},
		{"indexed, 2 bits", "/ColorSpace [/Indexed /DeviceRGB 3 <000000 111111 0A0B0C 333333>]", 2, 1, color.RGBA{10, 11, 12, 255}},
		{"indexed, short table", "/ColorSpace [/Indexed /DeviceRGB 1 <000000 0A0B0C>]", 2, 1, color.RGBA{10, 11, 12, 255}},
		{"CalGray", "/ColorSpace [/CalGray << /WhitePoint [.95 1 1.09] >>]", 1, 1, color.Gray{255}},
	} {
		img := decodeImage(t, nil, dataStream(dim+c.dict, flatJPX(3, 2, c.depth, c.comps)))
		if got := img.At(2, 1); got != c.want {
			t.Errorf("%s: %T %v, want %v", c.name, img, got, c.want)
		}
	}
	for _, c := range []struct {
		name string
		img  []byte
		dict string
		want error
	}{
		{"5 channels", flatJPX(3, 2, 8, 5), "", ErrUnsupportedImage},
		{"25 bits", flatJPX(3, 2, 25, 1), "", ErrUnsupportedImage},
		{"premultiplied and indexed", flatJPX(3, 2, 8, 2), "/ColorSpace [/Indexed /DeviceRGB 1 <000000 0A0B0C>] /SMaskInData 2", ErrUnsupportedImage},
		{"Lab", flatJPX(3, 2, 8, 3), "/ColorSpace [/Lab << /WhitePoint [.95 1 1.09] >>]", ErrUnsupportedImage},
		{"12 bits, indexed", flatJPX(3, 2, 12, 1), "/ColorSpace [/Indexed /DeviceRGB 1 <000000 0A0B0C>]", ErrMalformed},
		{"cut short", jpxFile(t, "gray.jp2")[:3000], "", ErrMalformed},
	} {
		r, s := imageReader(t, nil, dataStream(dim+c.dict, c.img))
		if img, err := r.DecodeImage(s, nil); !errors.Is(err, c.want) || img != nil {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestDecodeImageJPXLimits(t *testing.T) {
	const size = 1000 * 800
	const dim64 = "/Width 64 /Height 64 /Filter /JPXDecode /ColorSpace /DeviceRGB"
	small := dataStream("/Width 1 /Height 1 /Filter /JPXDecode", flatJPX(1000, 800, 8, 3))
	for _, c := range []struct {
		name string
		opt  Options
		img  ImageOptions
		want error
	}{
		{"pixels", Options{}, ImageOptions{MaxPixels: size}, nil},
		{"too many pixels", Options{}, ImageOptions{MaxPixels: size - 1}, ErrTooLarge},
		{"no pixel limit", Options{}, ImageOptions{MaxPixels: -1}, nil},
		{"stream", Options{MaxStreamSize: 3 * size}, ImageOptions{}, nil},
		{"stream too large", Options{MaxStreamSize: 3*size - 1}, ImageOptions{}, ErrTooLarge},
		{"stream of the image", Options{MaxStreamSize: 3 * size}, ImageOptions{MaxStreamSize: 3*size - 1}, ErrTooLarge},
		{"total", Options{MaxDecodeTotal: 3*size + 1000}, ImageOptions{}, nil},
		{"total too small", Options{MaxDecodeTotal: 3 * size}, ImageOptions{}, ErrDecodeBudget},
	} {
		r, s := imageReader(t, &c.opt, small)
		if _, err := r.DecodeImage(s, &c.img); !errors.Is(err, c.want) || c.want == ErrTooLarge && errors.Is(err, ErrDecodeBudget) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	// A block of 64 x 64 samples for each component, with all 164 coding
	// passes that a packet can have: more than the samples pay for.
	busy := dataStream(dim64, jpxOf(64, 64, 8, 60, []byte{0xFF, 0x7F, 0xF0, 0}))
	for total, want := range map[int64]error{64*64*60 + 1000: ErrDecodeBudget, 300_000: ErrDecodeBudget, 900_000: nil} {
		r, s := imageReader(t, &Options{MaxDecodeTotal: total}, busy)
		if _, err := r.DecodeImage(s, nil); !errors.Is(err, want) {
			t.Errorf("many passes, %d bytes: %v", total, err)
		}
	}
	// A size that nothing can hold.
	r, s := imageReader(t, &Options{MaxStreamSize: -1, MaxDecodeTotal: -1}, dataStream("/Width 1 /Height 1 /Filter /JPXDecode", flatJPX(1<<29, 1<<22, 8, 3)))
	if _, err := r.DecodeImage(s, &ImageOptions{MaxPixels: -1}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("2^51 pixels: %v", err)
	}
}

func TestImageICCJPX(t *testing.T) {
	icc := dataStream("/N 3", []byte("a profile"))
	for name, want := range map[string]string{"color.jp2": "a profile", "gray.jp2": ""} {
		r, s := imageReader(t, nil, dataStream(jpxDim+"/ColorSpace [/ICCBased 5 0 R]", jpxFile(t, name)), icc)
		if got, err := r.ImageICC(s, nil); err != nil || string(got) != want {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
}

// jp2Of puts a codestream into a JP2 file that names the enumerated colour
// space n, and says nothing about its channels.
func jp2Of(n byte, code []byte) []byte {
	return slices.Concat([]byte("\x00\x00\x00\x0cjP  \r\n\x87\n\x00\x00\x00\x17jp2h\x00\x00\x00\x0fcolr\x01\x00\x00\x00\x00\x00"), []byte{n}, []byte("\x00\x00\x00\x00jp2c"), code)
}

// TestDecodeImageJPXMore has a channel more than the file's colour space.
func TestDecodeImageJPXMore(t *testing.T) {
	const dim = "/Width 3 /Height 2 /Filter /JPXDecode "
	rgbx, grayx := jp2Of(16, flatJPX(3, 2, 8, 4)), jp2Of(17, flatJPX(3, 2, 8, 2))
	for _, c := range []struct {
		name string
		dict string
		data []byte
		want color.Color
	}{
		{"not said", "", rgbx, color.RGBA{128, 128, 128, 255}},
		{"opacity", "/SMaskInData 1", rgbx, color.NRGBA{128, 128, 128, 128}},
		{"opacity of a space", "/SMaskInData 1 /ColorSpace /DeviceRGB", rgbx, color.NRGBA{128, 128, 128, 128}},
		{"opacity of another space", "/SMaskInData 1 /ColorSpace /DeviceGray", rgbx, color.NRGBA{128, 128, 128, 128}},
		{"opacity of grey", "/SMaskInData 1", grayx, color.NRGBA{128, 128, 128, 128}},
		{"the space has four", "/ColorSpace /DeviceCMYK", rgbx, color.CMYK{128, 128, 128, 128}},
		{"the space has four, no opacity left", "/SMaskInData 1 /ColorSpace /DeviceCMYK", rgbx, color.CMYK{128, 128, 128, 128}},
		{"bare, four", "/SMaskInData 1 /ColorSpace /DeviceCMYK", flatJPX(3, 2, 8, 4), color.CMYK{128, 128, 128, 128}},
		{"bare, three and no opacity", "/SMaskInData 1", flatJPX(3, 2, 8, 3), color.RGBA{128, 128, 128, 255}},
	} {
		img := decodeImage(t, nil, dataStream(dim+c.dict, c.data))
		if got := img.At(2, 1); got != c.want {
			t.Errorf("%s: %T %v, want %v", c.name, img, got, c.want)
		}
	}
}

// TestDecodeImageJPXCharges has work that comes from the data, not from the
// samples, and data that costs none.
func TestDecodeImageJPXCharges(t *testing.T) {
	// 600 tiles of one pixel, with 32 levels in each of 3 components.
	const tiles = 600
	code := flatJPX(tiles, 1, 8, 3)
	tile := func(i int) []byte {
		return []byte{0xFF, 0x90, 0, 10, byte(i >> 8), byte(i), 0, 0, 0, 15, 0, 1, 0xFF, 0x93, 0}
	}
	at := bytes.Index(code, []byte{0xFF, 0x90})
	head := bytes.Clone(code[:at])
	copy(head[24:], []byte{0, 0, 0, 1}) // the width of a tile
	head[bytes.Index(head, []byte{0xFF, 0x52})+9] = 32
	steps := bytes.Index(head, []byte{0xFF, 0x5C})
	head = append(head[:steps:steps], 0xFF, 0x5C, 0, 5, 0x41, 8<<3, 0)
	for i := range tiles {
		head = append(head, tile(i)...)
	}
	parts := dataStream("/Width 1 /Height 1 /Filter /JPXDecode", append(head, 0xFF, 0xD9))
	for total, want := range map[int64]error{50_000: ErrDecodeBudget, 500_000: nil} {
		r, s := imageReader(t, &Options{MaxDecodeTotal: total}, parts)
		if _, err := r.DecodeImage(s, nil); !errors.Is(err, want) {
			t.Errorf("many tiles, %d bytes: %v", total, err)
		}
	}
	r, s := imageReader(t, nil, dataStream("/Width 1 /Height 1 /Filter /JPXDecode", flatJPX(1000, 800, 8, 1)[:60]))
	if _, err := r.DecodeImage(s, nil); !errors.Is(err, ErrMalformed) || r.decoded > 1000*800+1000 {
		t.Errorf("only a header: %v, %d bytes are charged", err, r.decoded)
	}
}

// TestImageICCJPXOther has data for another decoder: the profile counts as
// it did before there was one here.
func TestImageICCJPXOther(t *testing.T) {
	icc := dataStream("/N 3", []byte("a profile"))
	r, s := imageReader(t, nil, dataStream(jpxDim+"/ColorSpace [/ICCBased 5 0 R]", []byte("another")), icc)
	if got, err := r.ImageICC(s, nil); err != nil || string(got) != "a profile" {
		t.Errorf("%q, %v", got, err)
	}
}
