package vt

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"slices"
	"strings"
	"testing"
	"time"
)

func itermPNG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

func itermSeq(args string, data []byte) string {
	return "\x1b]1337;File=" + args + ":" + base64.StdEncoding.EncodeToString(data) + "\a"
}

// itermScreen has 20 x 10 cells of 10 x 20 pixels.
func itermScreen(opt *Options) *Screen {
	s := NewScreen(20, 10, opt)
	s.SetCellPixels(10, 20)
	return s
}

// The size comes from the arguments, and the cursor ends after the picture
// on its last row.
func TestItermSize(t *testing.T) {
	for _, tt := range []struct {
		args       string
		w, h       int // of the picture
		showW      int
		showH      int
		curX, curY int
	}{
		{"inline=1", 25, 30, 25, 30, 5, 1},
		{"name=eD1hO2lubGluZT0w;size=10;inline=1", 25, 30, 25, 30, 5, 1},
		{"inline=1;width=4", 20, 20, 40, 40, 6, 1},
		{"inline=1;width=40px;height=auto", 20, 20, 40, 40, 6, 1},
		{"inline=1;height=3", 20, 20, 60, 60, 8, 2},
		{"inline=1;width=50%", 100, 20, 100, 20, 12, 0},
		{"inline=1;height=50%", 100, 100, 100, 100, 12, 4},
		// In a box: as large as fits, or stretched.
		{"inline=1;width=10;height=2", 20, 20, 40, 40, 6, 1},
		{"inline=1;width=2;height=9", 20, 20, 20, 20, 4, 0},
		{"inline=1;width=10;height=2;preserveAspectRatio=0", 20, 20, 100, 40, 12, 1},
		// Never wider than the screen.
		{"inline=1", 400, 100, 200, 50, 19, 2},
		{"inline=1;width=30;height=2;preserveAspectRatio=0", 20, 20, 200, 40, 19, 1},
		{"inline=1;doNotMoveCursor=1", 25, 30, 25, 30, 2, 0},
		// Sizes that mean nothing.
		{"inline=1;width=0;height=x", 25, 30, 25, 30, 5, 1},
		{"inline=1;width=5em;height=-3", 25, 30, 25, 30, 5, 1},
		{"inline=1;width=99999999999999999999", 25, 30, 25, 30, 5, 1},
	} {
		s := itermScreen(nil)
		s.Write([]byte("ab" + itermSeq(tt.args, itermPNG(tt.w, tt.h))))
		v := s.Images(0)
		if len(v) != 1 {
			t.Errorf("%s: %d images", tt.args, len(v))
			continue
		}
		x, y := s.Cursor()
		if v[0].W != tt.showW || v[0].H != tt.showH || v[0].Col != 2 || v[0].Row != 0 || x != tt.curX || y != tt.curY {
			t.Errorf("%s, %dx%d: shown as %dx%d at %d,%d, cursor %d,%d; want %dx%d, cursor %d,%d", tt.args, tt.w, tt.h,
				v[0].W, v[0].H, v[0].Col, v[0].Row, x, y, tt.showW, tt.showH, tt.curX, tt.curY)
		}
		checkImageBytes(t, s, DefaultMaxImageBytes)
	}
}

// A file that is not to be shown, or is no picture, leaves nothing behind.
func TestItermNotShown(t *testing.T) {
	pic := itermPNG(20, 20)
	for name, in := range map[string]string{
		"download":     itermSeq("name=eA==", pic),
		"inline=0":     itermSeq("inline=0", pic),
		"no arguments": itermSeq("", pic),
		"text":         itermSeq("inline=1", []byte("hello")),
		"empty":        itermSeq("inline=1", nil),
		"cut PNG":      itermSeq("inline=1", pic[:40]),
		"cut JPEG":     itermSeq("inline=1", []byte("\xff\xd8\xff")),
		"cut GIF":      itermSeq("inline=1", []byte("GIF89a")),
		"bad base64":   "\x1b]1337;File=inline=1:!!!!\a",
		"no data":      "\x1b]1337;File=inline=1\a",
		"too tall":     itermSeq("inline=1;width=1;height=1001;preserveAspectRatio=0", pic),
		"end alone":    "\x1b]1337;FileEnd\a",
		"part alone":   "\x1b]1337;FilePart=AAAA\a\x1b]1337;FileEnd\a",
	} {
		s := itermScreen(nil)
		s.Write([]byte(in + "x"))
		if x, y := s.Cursor(); len(s.Images(0)) != 0 || s.gfx.bytes != 0 || s.gfx.file != nil || x != 1 || y != 0 || s.Cell(0, 0).Rune != 'x' {
			t.Errorf("%s: %d images, %d bytes, cursor %d,%d", name, len(s.Images(0)), s.gfx.bytes, x, y)
		}
	}
}

// imgcat sends a file in parts of any length.
func TestItermParts(t *testing.T) {
	pic := itermPNG(20, 20)
	parts := func(chunks ...string) string {
		out := "\x1b]1337;MultipartFile=inline=1;size=5\a"
		for _, c := range chunks {
			out += "\x1b]1337;FilePart=" + c + "\x1b\\"
		}
		return out + "\x1b]1337;FileEnd\a"
	}
	all := base64.StdEncoding.EncodeToString(pic)
	for _, n := range []int{1, 2, 3, 4, 5, 7, 200, len(all)} {
		var cut, own []string
		for c := range slices.Chunk([]byte(all), n) {
			cut = append(cut, string(c))
		}
		for c := range slices.Chunk(pic, n) { // each padded on its own
			own = append(own, base64.StdEncoding.EncodeToString(c))
		}
		for _, chunks := range [][]string{cut, own} {
			s := itermScreen(nil)
			s.Write([]byte(parts(chunks...)))
			if v := s.Images(0); len(v) != 1 || v[0].W != 20 {
				t.Errorf("parts of %d: %d images", n, len(v))
			}
		}
	}
	s := itermScreen(nil)
	s.Write([]byte(parts("AAAA", "!!!!", all)))
	if len(s.Images(0)) != 0 {
		t.Error("a file with a part that is no base64 was shown")
	}
	// A new file drops the unfinished one, and so does a reset.
	s.Write([]byte("\x1b]1337;MultipartFile=inline=1\a\x1b]1337;FilePart=AAAA\a" + parts(all)))
	if len(s.Images(0)) != 1 {
		t.Error("a file after an unfinished one was not shown")
	}
	s.Write([]byte("\x1b]1337;MultipartFile=inline=1\a\x1b]1337;FilePart=AAAA\a\x1bc"))
	if s.gfx.file != nil {
		t.Error("a reset kept the unfinished file")
	}
}

// What an unfinished file holds is bounded.
func TestItermPartsLimit(t *testing.T) {
	s := itermScreen(&Options{MaxImageBytes: 320 << 20})
	s.Write([]byte("\x1b]1337;MultipartFile=inline=1\a"))
	part := []byte("\x1b]1337;FilePart=" + strings.Repeat("AAAA", 1<<20) + "\a") // 3 MiB
	most := 0
	for range 30 {
		s.Write(part)
		most = max(most, len(s.gfx.file.data))
	}
	if most > maxPayload || most < maxPayload-4<<20 {
		t.Errorf("held %d bytes, limit %d", most, maxPayload)
	}
	if s.gfx.file.data != nil {
		t.Error("a file over the limit is still held")
	}
	s.Write([]byte("\x1b]1337;MultipartFile=inline=1;name=" + strings.Repeat("A", maxItermArgs) + "\a"))
	if s.gfx.file.args != nil {
		t.Error("arguments over the limit are held")
	}
}

// A photo is larger than other OSC strings may be. What is not a file still
// stops at maxOSC.
func TestItermLongOSC(t *testing.T) {
	pic := append(itermPNG(20, 20), make([]byte, maxOSC)...)
	s := itermScreen(nil)
	s.Write([]byte(itermSeq("inline=1", pic)))
	if len(s.Images(0)) != 1 {
		t.Error("a file over maxOSC was not shown")
	}
	s.Write([]byte("\x1b]1337;SetUserVar=" + strings.Repeat("A", maxOSC+100)))
	if n := len(s.parser.osc); n > maxOSC {
		t.Errorf("%d bytes held of another OSC", n)
	}
	s.Write([]byte("\a"))
	if cap(s.parser.osc) > keepOSC {
		t.Error("the buffer was kept")
	}
}

// withOrientation puts an EXIF orientation into a JPEG.
func withOrientation(jpg []byte, o uint16) []byte {
	tiff := []byte("Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01")
	tiff = binary.BigEndian.AppendUint16(tiff, o)
	tiff = append(tiff, 0, 0, 0, 0, 0, 0)
	seg := binary.BigEndian.AppendUint16([]byte{0xff, 0xe1}, uint16(len(tiff)+2))
	return append(append(append([]byte{}, jpg[:2]...), append(seg, tiff...)...), jpg[2:]...)
}

func TestItermFormats(t *testing.T) {
	// Left half red, right half blue.
	img := image.NewPaletted(image.Rect(0, 0, 32, 16), color.Palette{color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}})
	for i := range img.Pix {
		img.Pix[i] = uint8(i % 32 / 16)
	}
	var j, g, small bytes.Buffer
	jpeg.Encode(&j, img, &jpeg.Options{Quality: 100})
	gif.Encode(&g, img, nil)
	part := img.SubImage(image.Rect(16, 0, 32, 16)).(*image.Paletted)
	if err := gif.EncodeAll(&small, &gif.GIF{Image: []*image.Paletted{part, img}, Delay: []int{1, 1}, Config: image.Config{ColorModel: img.Palette, Width: 32, Height: 16}}); err != nil {
		t.Fatal(err)
	}
	red := func(c color.RGBA) bool { return c.R > 200 && c.B < 50 && c.A == 255 }
	blue := func(c color.RGBA) bool { return c.B > 200 && c.R < 50 && c.A == 255 }
	clear := func(c color.RGBA) bool { return c == color.RGBA{} }
	for _, tt := range []struct {
		name        string
		data        []byte
		w, h        int
		first, last func(color.RGBA) bool // the top left and bottom right pixels
	}{
		{"JPEG", j.Bytes(), 32, 16, red, blue},
		{"JPEG upside down", withOrientation(j.Bytes(), 3), 32, 16, blue, red},
		{"JPEG on its side", withOrientation(j.Bytes(), 6), 16, 32, red, blue},
		{"GIF", g.Bytes(), 32, 16, red, blue},
		{"GIF with a smaller first picture", small.Bytes(), 32, 16, clear, blue},
	} {
		s := itermScreen(nil)
		s.Write([]byte(itermSeq("inline=1", tt.data)))
		v := s.Images(0)
		if len(v) != 1 {
			t.Errorf("%s: %d images", tt.name, len(v))
			continue
		}
		p := v[0].Image.Pix
		if p.Rect != image.Rect(0, 0, tt.w, tt.h) || !tt.first(p.RGBAAt(0, 0)) || !tt.last(p.RGBAAt(tt.w-1, tt.h-1)) {
			t.Errorf("%s: %v, %v to %v", tt.name, p.Rect, p.RGBAAt(0, 0), p.RGBAAt(tt.w-1, tt.h-1))
		}
	}
}

// A small file must not make the terminal allocate or work without end.
func TestItermLimits(t *testing.T) {
	big := itermPNG(10, 10)
	binary.BigEndian.PutUint32(big[16:], 9000) // the width, with a wrong checksum
	var g, j bytes.Buffer
	gif.Encode(&g, image.NewPaletted(image.Rect(0, 0, 8, 8), color.Palette{color.Black, color.White}), nil)
	hugeGIF := g.Bytes()
	binary.LittleEndian.PutUint16(hugeGIF[6:], 60000)
	binary.LittleEndian.PutUint16(hugeGIF[8:], 60000)
	jpeg.Encode(&j, image.NewGray(image.Rect(0, 0, 600, 600)), nil)
	scans := append(bytes.Clone(j.Bytes()), bytes.Repeat([]byte{0xff, 0xda}, maxJPEGScans)...)
	for name, data := range map[string][]byte{"PNG": big, "GIF": hugeGIF, "JPEG": j.Bytes(), "scans": scans} {
		opt := &Options{MaxImageBytes: 1 << 20}
		if name == "scans" {
			opt = nil
		}
		s := itermScreen(opt)
		s.Write([]byte(itermSeq("inline=1", data)))
		if n := len(s.Images(0)); n != 0 {
			t.Errorf("%s: shown", name)
		}
	}
}

// Decoding is paid for from the image work budget.
func TestItermWork(t *testing.T) {
	var b bytes.Buffer
	png.Encode(&b, image.NewPaletted(image.Rect(0, 0, 4000, 4000), color.Palette{color.Black, color.White}))
	s := itermScreen(nil)
	now := time.Now()
	s.gfx.work.now = func() time.Time { return now }
	in := []byte("\x1b[H" + itermSeq("inline=1", b.Bytes()))
	for range 6 {
		s.Write(in)
	}
	if n := s.gfx.nextID; n < 1 || n > 3 {
		t.Errorf("%d pictures of 16 megapixels at once", n)
	}
	now = now.Add(time.Second)
	was := s.gfx.nextID
	if s.Write(in); s.gfx.nextID != was+1 {
		t.Error("no picture after a second")
	}
}

// A picture drawn over an older one replaces it, as a sixel does.
func TestItermRedraw(t *testing.T) {
	s := itermScreen(nil)
	in := []byte("\x1b[2;2H" + itermSeq("inline=1", itermPNG(20, 20)))
	for range 5 {
		s.Write(in)
	}
	if len(s.Images(0)) != 1 || len(s.gfx.images) != 1 {
		t.Errorf("%d placements, %d images", len(s.Images(0)), len(s.gfx.images))
	}
}

// The other uses of OSC 1337 go on working.
func TestItermOthers(t *testing.T) {
	s := itermScreen(nil)
	s.Write([]byte("\x1b]1337;SetUserVar=a=Yg==\a\x1b]1337;CurrentDir=/x\a"))
	if s.UserVars()["a"] != "b" || s.cwdPath != "/x" {
		t.Errorf("%v %q", s.UserVars(), s.cwdPath)
	}
}

func FuzzItermFile(f *testing.F) {
	var g, j bytes.Buffer
	gif.Encode(&g, image.NewPaletted(image.Rect(0, 0, 8, 8), color.Palette{color.Black, color.White}), nil)
	jpeg.Encode(&j, image.NewGray(image.Rect(0, 0, 8, 8)), nil)
	f.Add("inline=1", itermPNG(3, 3), 5)
	f.Add("inline=1;width=3;height=200%", g.Bytes(), 1)
	f.Add("inline=1;width=99999999999px;height=1;preserveAspectRatio=0", j.Bytes(), 4)
	f.Fuzz(func(t *testing.T, args string, data []byte, n int) {
		s := NewScreen(20, 10, &Options{MaxImageBytes: fuzzImageBytes})
		s.Write([]byte(itermSeq(args, data)))
		fmt.Fprintf(s, "\x1b]1337;MultipartFile=%s\a", args)
		for c := range slices.Chunk([]byte(base64.StdEncoding.EncodeToString(data)), min(max(n, 1), 1000)) {
			fmt.Fprintf(s, "\x1b]1337;FilePart=%s\a", c)
		}
		s.Write([]byte("\x1b]1337;FileEnd\a"))
		checkImageBytes(t, s, fuzzImageBytes)
	})
}
