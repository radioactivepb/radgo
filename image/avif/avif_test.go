package avif

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/image/exif"
)

// goldenSum hashes what DecodeAll (animations) or DecodeImage (stills)
// returns, with transforms applied.
func goldenSum(data []byte) (string, error) {
	h := sha256.New()
	d := &Decoder{}
	in, err := d.Parse(data)
	if err != nil {
		return "", err
	}
	if in.Animated {
		a, _, err := d.DecodeAll(data)
		if err != nil {
			return "", err
		}
		for _, f := range a.Frames {
			fmt.Fprintf(h, "%v %v %d\n", f.Image.Rect, f.Duration, a.LoopCount)
			h.Write(f.Image.Pix)
		}
	} else {
		img, _, err := d.DecodeImage(data)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%v\n", img.Bounds())
		h.Write(rawRGBA(img))
	}
	return hex.EncodeToString(h.Sum(nil)[:16]), nil
}

func goldenInputs(t *testing.T) map[string][]byte {
	in := map[string][]byte{}
	files, _ := filepath.Glob("testdata/*.avif")
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		in[filepath.Base(f)] = b
	}
	for _, f := range synthFiles(t) {
		in["synth/"+f.name] = f.data
	}
	return in
}

// TestGolden checks decodes against testdata/sums.txt, written from output
// that TestReference and TestSynthReference verified against libavif.
// RADLIB_AVIF_UPDATE=1 rewrites the file.
func TestGolden(t *testing.T) {
	inputs := goldenInputs(t)
	var names []string
	for n := range inputs {
		names = append(names, n)
	}
	sort.Strings(names)
	got := map[string]string{}
	for _, n := range names {
		s, err := goldenSum(inputs[n])
		if err != nil {
			s = "error: " + err.Error()
		}
		got[n] = s
	}
	if os.Getenv("RADLIB_AVIF_UPDATE") != "" {
		var b strings.Builder
		for _, n := range names {
			fmt.Fprintf(&b, "%s %s\n", n, got[n])
		}
		if err := os.WriteFile("testdata/sums.txt", []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	f, err := os.Open("testdata/sums.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	want := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		n, s, _ := strings.Cut(sc.Text(), " ")
		want[n] = s
	}
	for _, n := range names {
		if w, ok := want[n]; !ok {
			t.Errorf("%s: no golden sum", n)
		} else if got[n] != w {
			t.Errorf("%s: got %s, want %s", n, got[n], w)
		}
	}
}

func TestOrientations(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	for i := range src.Pix {
		src.Pix[i] = uint8(i * 7)
	}
	// EXIF orientation -> irot angle, imir axis (libavif src/exif.c).
	cases := []struct{ o, angle, axis int }{
		{2, 0, 1}, {3, 2, -1}, {4, 0, 0}, {5, 1, 0}, {6, 3, -1}, {7, 3, 0}, {8, 1, -1},
	}
	for _, c := range cases {
		var props []*property
		if c.angle != 0 {
			props = append(props, &property{typ: "irot", angle: uint8(c.angle)})
		}
		if c.axis >= 0 {
			props = append(props, &property{typ: "imir", axis: uint8(c.axis)})
		}
		got := transform(src, props).(*image.NRGBA)
		want := exif.Orient(src, c.o).(*image.NRGBA)
		if got.Rect != want.Rect || !bytes.Equal(got.Pix, want.Pix) {
			t.Errorf("orientation %d: irot %d imir %d differs", c.o, c.angle, c.axis)
		}
	}
}

func TestClap(t *testing.T) {
	cl := func(w, wd, h, hd, x, xd, y, yd int32) [8]uint32 {
		return [8]uint32{uint32(w), uint32(wd), uint32(h), uint32(hd), uint32(x), uint32(xd), uint32(y), uint32(yd)}
	}
	cases := []struct {
		c    [8]uint32
		w, h int
		want image.Rectangle
		ok   bool
	}{
		{cl(96, 1, 132, 1, 0, 1, 0, 1), 120, 160, image.Rect(12, 14, 108, 146), true},
		{cl(96, 1, 132, 1, -12, 1, -14, 1), 120, 160, image.Rect(0, 0, 96, 132), true},
		{cl(96, 1, 132, 1, -13, 1, 0, 1), 120, 160, image.Rectangle{}, false}, // negative x
		{cl(95, 1, 132, 1, 0, 1, 0, 1), 120, 160, image.Rectangle{}, false},   // non-integer x
		{cl(95, 1, 132, 1, 1, 2, 0, 1), 120, 160, image.Rect(13, 14, 108, 146), true},
		{cl(3, 2, 4, 1, 0, 1, 0, 1), 10, 10, image.Rectangle{}, false},  // non-integer width
		{cl(4, 1, 4, 1, 0, 0, 0, 1), 10, 10, image.Rectangle{}, false},  // zero denominator
		{cl(12, 1, 4, 1, 0, 1, 0, 1), 10, 10, image.Rectangle{}, false}, // out of bounds
		{cl(5, 1, 5, 1, 0, 1, 0, 1), 11, 11, image.Rect(3, 3, 8, 8), true},
		{cl(0, 1, 5, 1, 0, 1, 0, 1), 10, 10, image.Rectangle{}, false},
	}
	for i, c := range cases {
		r, ok := clapRect(c.c, c.w, c.h)
		if ok != c.ok || r != c.want {
			t.Errorf("case %d: got %v %v, want %v %v", i, r, ok, c.want, c.ok)
		}
	}
}

func TestInfo(t *testing.T) {
	read := func(n string) []byte {
		b, err := os.ReadFile("testdata/" + n)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	in, err := (&Decoder{}).Parse(read("colors-animated-8bpc-alpha-exif-xmp.avif"))
	if err != nil {
		t.Fatal(err)
	}
	if !in.Animated || in.Frames != 5 || !in.HasAlpha || in.Width != 150 || in.Height != 150 {
		t.Errorf("animated info: %+v", in)
	}
	in, err = (&Decoder{}).Parse(read("circle_auxl_two_targets.avif"))
	if err != nil {
		t.Fatal(err)
	}
	if len(in.EXIF) < 8 || (string(in.EXIF[:2]) != "II" && string(in.EXIF[:2]) != "MM") {
		t.Errorf("EXIF should start at the TIFF header: %q", in.EXIF[:min(8, len(in.EXIF))])
	} else if _, err := exif.Parse(in.EXIF); err != nil {
		t.Errorf("EXIF: %v", err)
	}
	in, err = (&Decoder{}).Parse(read("clop_irot_imor.avif"))
	if err != nil {
		t.Fatal(err)
	}
	if in.Rotation != 1 || in.Width != 34 || in.Height != 12 {
		t.Errorf("irot info: %+v", in)
	}
	// image.Decode finds the format.
	img, format, err := image.Decode(bytes.NewReader(read("white_1x1.avif")))
	if err != nil || format != "avif" || img.Bounds().Dx() != 1 {
		t.Errorf("image.Decode: %v %q %v", err, format, img)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(read("extended_pixi.avif")))
	if err != nil || format != "avif" || cfg.Width != 4 {
		t.Errorf("image.DecodeConfig: %v %q %+v", err, format, cfg)
	}
}

func TestHostile(t *testing.T) {
	b, err := os.ReadFile("testdata/color_grid_alpha_grid_shared_tiles.avif")
	if err != nil {
		t.Fatal(err)
	}
	d := &Decoder{MaxPixels: 64 * 64}
	if _, _, err := d.DecodeImage(b); err != errTooBig {
		t.Errorf("MaxPixels: got %v", err)
	}
	// Every truncation fails cleanly.
	for n := 0; n < len(b); n += 7 {
		(&Decoder{}).DecodeImage(b[:n])
	}
	// Every single-byte corruption of the header boxes fails or decodes.
	for i := 0; i < 600 && i < len(b); i++ {
		c := append([]byte(nil), b...)
		c[i] ^= 0x55
		(&Decoder{}).DecodeImage(c)
		c[i] = 0xFF
		(&Decoder{}).DecodeAll(c)
	}
}

func FuzzDecode(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.avif")
	for _, p := range files {
		if b, err := os.ReadFile(p); err == nil && len(b) < 8000 {
			f.Add(b)
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		d := &Decoder{MaxPixels: 1 << 16}
		d.Parse(b)
		d.DecodeImage(b)
		d.DecodeAll(b)
	})
}
