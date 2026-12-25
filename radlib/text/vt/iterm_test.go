package vt

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/image/exif"
	"git.radon.win/radon/radgo/radlib/image/tiff"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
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
		// Never wider than what is right of the cursor.
		{"inline=1", 360, 100, 180, 50, 19, 2},
		{"inline=1;width=30;height=2;preserveAspectRatio=0", 20, 20, 180, 40, 19, 1},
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
	if n := cap(s.parser.osc); n != 0 {
		t.Errorf("%d bytes held of another OSC", n)
	}
	s.Write([]byte("AAA\ax"))
	if s.Cell(2, 0).Rune != 'x' && s.Cell(0, 0).Rune != 'x' {
		t.Errorf("after it: %q", text(s))
	}
	// A file that never ends is let go of too.
	s.Write([]byte("\x1b]1337;File=inline=1:"))
	chunk := bytes.Repeat([]byte("A"), 1<<20)
	for range maxStr>>20 + 2 {
		s.Write(chunk)
	}
	if n := cap(s.parser.osc); n != 0 {
		t.Errorf("%d bytes held of a file that is too long", n)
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
	var tif, lzw bytes.Buffer
	rgba := image.NewNRGBA(img.Rect)
	draw.Draw(rgba, rgba.Rect, img, image.Point{}, draw.Src)
	if err := tiff.Encode(&tif, rgba, nil); err != nil {
		t.Fatal(err)
	}
	tiff.Encode(&lzw, rgba, &tiff.Options{Compression: tiff.CompressionLZW})
	if s := itermScreen(nil); true {
		s.Write([]byte(itermSeq("inline=1", lzw.Bytes())))
		if len(s.Images(0)) != 0 {
			t.Error("a compressed TIFF was shown")
		}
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
		{"TIFF", tif.Bytes(), 32, 16, red, blue},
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
	for name, data := range map[string][]byte{"PNG": big, "GIF": hugeGIF, "JPEG": j.Bytes()} {
		s := itermScreen(&Options{MaxImageBytes: 1 << 20})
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

// Pictures of more rows than a placement can have are made smaller.
func TestItermTall(t *testing.T) {
	s := itermScreen(nil)
	s.Write([]byte(itermSeq("inline=1;width=2;height=2000;preserveAspectRatio=0", itermPNG(20, 20)) + itermSeq("inline=1;height=4000", itermPNG(1, 200))))
	var got []string
	for _, p := range s.gfx.placements {
		got = append(got, fmt.Sprintf("%dx%d", p.W, p.H))
	}
	if want := []string{"20x20000", "100x20000"}; !slices.Equal(got, want) {
		t.Errorf("shown as %v, want %v", got, want)
	}
}

// When there is no work left to scroll for a picture, the one it would
// replace stays.
func TestItermKeepsOld(t *testing.T) {
	s := itermScreen(nil)
	now := time.Now()
	s.gfx.work.now = func() time.Time { return now }
	s.Write([]byte("\x1b[H" + itermSeq("inline=1", itermPNG(20, 20))))
	in := []byte("\x1b[H" + itermSeq("inline=1;width=1;height=1000;preserveAspectRatio=0", itermPNG(20, 20)))
	s.addWork(s.workLimit() + int64(len(in))*workPerByte - s.scrollWork(500))
	s.Write(in)
	if v := s.Images(0); len(v) != 1 || v[0].H != 20 {
		t.Errorf("%d images", len(v))
	}
}

// jpegScans returns a JPEG of w by h with its data n times.
func jpegScans(w, h, n int) []byte {
	var b bytes.Buffer
	jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h)), nil)
	raw := b.Bytes()
	sos := bytes.LastIndex(raw, []byte{0xff, 0xda, 0, 12})
	out := bytes.Clone(raw[:sos])
	for range n {
		out = append(out, raw[sos:len(raw)-2]...)
	}
	return append(out, 0xff, 0xd9)
}

// progressiveJPEG returns a grey one whose n scans after the first refine
// all of the other coefficients, which are 0, with comps components.
func progressiveJPEG(w, h, n, comps int) []byte {
	out := []byte{0xff, 0xd8, 0xff, 0xdb, 0, 67, 0}
	out = append(out, bytes.Repeat([]byte{1}, 64)...)
	out = append(out, 0xff, 0xc2, 0, byte(8+3*comps), 8, byte(h>>8), byte(h), byte(w>>8), byte(w), byte(comps))
	for i := range comps {
		out = append(out, byte(i+1), 0x11, 0)
	}
	// One code of one bit each: a DC difference of 0, and for AC a run of
	// 16384 blocks and more.
	for _, t := range [][2]byte{{0x00, 0x00}, {0x10, 0xe0}} {
		out = append(out, 0xff, 0xc4, 0, 20, t[0], 1)
		out = append(append(out, make([]byte, 15)...), t[1])
	}
	if comps == 4 { // only with Adobe's marker, here for CMYK
		out = append(out, "\xff\xee\x00\x0eAdobe\x00\x64\x00\x00\x00\x00\x00"...)
	}
	blocks := ((w + 7) / 8) * ((h + 7) / 8)
	out = append(out, 0xff, 0xda, 0, byte(6+2*comps), byte(comps))
	for i := range comps {
		out = append(out, byte(i+1), 0)
	}
	out = append(append(out, 0, 0, 0), make([]byte, blocks*comps/8+1)...)
	for range n {
		out = append(out, 0xff, 0xda, 0, 8, 1, 1, 0, 1, 63, 0x10)
		out = append(out, make([]byte, blocks/16384*2+3)...)
	}
	return append(out, 0xff, 0xd9)
}

// A JPEG can go over its picture any number of times. These took 23 and
// over 3 seconds, and the ones that are just allowed must not take long either.
func TestItermJPEGTime(t *testing.T) {
	if testutil.RaceEnabled {
		t.Skip("one goroutine, and its time says nothing under the race detector")
	}
	for _, tt := range []struct {
		name string
		data []byte
		show int
	}{
		{"baseline, 100 scans", jpegScans(4096, 4096, 100), 0},
		{"baseline, most scans", jpegScans(4096, 4096, maxJPEGScans), 1},
		{"progressive, 100 scans", progressiveJPEG(4096, 4096, 99, 1), 0},
		{"progressive, most scans", progressiveJPEG(4096, 4096, maxProgressiveScans-1, 1), 0},
		{"progressive, 9 scans", progressiveJPEG(4096, 4096, 8, 1), 1},
		{"progressive, most scans of a smaller one", progressiveJPEG(2048, 2048, maxProgressiveScans-1, 1), 1},
	} {
		s := itermScreen(nil)
		in := []byte(itermSeq("inline=1", tt.data))
		start := time.Now()
		s.Write(in)
		d := time.Since(start)
		t.Logf("%s: %d KB, %v", tt.name, len(in)>>10, d)
		limit := 10 * time.Second
		if tt.show == 0 {
			limit = 3 * time.Second
		}
		if n := len(s.Images(0)); n != tt.show || d > Slowly(limit) {
			t.Errorf("%s: %d images in %v", tt.name, n, d)
		}
	}
}

// Decoding a JPEG takes at most four times the limit, whatever it holds.
func TestItermJPEGMemory(t *testing.T) {
	const limit = 4 << 20 // one megapixel
	shown := 0
	for _, side := range []int{300, 500, 700, 860, 1000, 1024} {
		for _, comps := range []int{1, 3, 4} {
			for _, turn := range []uint16{1, 6} {
				for _, progressive := range []bool{false, true} {
					data := jpegScans(side, side, 1)
					if progressive {
						data = progressiveJPEG(side, side, 1, comps)
					}
					data = withOrientation(data, turn)
					s := itermScreen(&Options{MaxImageBytes: limit})
					var a, b runtime.MemStats
					runtime.ReadMemStats(&a)
					work := s.workCount()
					pix, _ := decodePicture(data, s.imageLimit(), &work)
					runtime.ReadMemStats(&b)
					if pix != nil {
						shown++
					}
					if n := b.TotalAlloc - a.TotalAlloc; n > 4*limit+256<<10 {
						t.Errorf("%d pixels a side, %d components, orientation %d, progressive %v: %d KB", side, comps, turn, progressive, n>>10)
					}
				}
			}
		}
	}
	if shown < 50 {
		t.Errorf("only %d of 72 shown", shown)
	}
}

// Scans are counted in the picture only, not in what comes after it, as in
// a photo with a film.
func TestItermJPEGTail(t *testing.T) {
	tail := bytes.Repeat([]byte{0xff, 0xda, 0, 1}, 200)
	s := itermScreen(nil)
	s.Write([]byte(itermSeq("inline=1", append(jpegScans(16, 16, 1), tail...))))
	if len(s.Images(0)) != 1 {
		t.Error("not shown")
	}
	for name, data := range map[string][]byte{
		"baseline":    jpegScans(40, 24, 3),
		"progressive": progressiveJPEG(40, 24, 2, 3),
		"restarts":    bytes.ReplaceAll(jpegScans(40, 24, 3), []byte{0xff, 0xda}, []byte{0xff, 0xd0, 0xff, 0, 0xff, 0xff, 0xff, 0xda}),
	} {
		if _, err := jpeg.Decode(bytes.NewReader(data)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if c := measureJPEG(data); c.scans != 3 || c.progressive != (name == "progressive") {
			t.Errorf("%s: %+v", name, c)
		}
	}
}

// rawTIFF is a TIFF without compression whose strips or tiles all have the
// same bytes.
type rawTIFF struct {
	w, h, samples, bits, photometric, predictor, planar int
	tileW, tileH                                        int // strips of tileH rows if tileW is 0
}

// encode returns the file. Each strip or tile has the same n bytes; what is
// missing of it is 0.
func (o rawTIFF) encode(n int) []byte {
	data := make([]byte, n)
	le := binary.LittleEndian
	tileW, off, tag, sizes := o.tileW, 324, [][2]int{{322, o.tileW}, {323, o.tileH}}, 325
	if tileW == 0 {
		tileW, off, tag, sizes = o.w, 273, [][2]int{{278, o.tileH}}, 279
	}
	n = ((o.w + tileW - 1) / tileW) * ((o.h + o.tileH - 1) / o.tileH)
	if o.planar == 2 {
		n *= o.samples
	}
	const at = 8 + 2 + 12*13 + 4
	out := append([]byte("II*\x00"), 8, 0, 0, 0)
	tags := append([][2]int{{256, o.w}, {257, o.h}, {258, o.bits}, {259, 1}, {262, o.photometric}, {277, o.samples},
		{284, o.planar}, {317, o.predictor}, {338, 2}}, tag...)
	out = le.AppendUint16(out, 13)
	add := func(tag, typ, n, v int) {
		out = le.AppendUint16(le.AppendUint16(out, uint16(tag)), uint16(typ))
		out = le.AppendUint32(le.AppendUint32(out, uint32(n)), uint32(v))
	}
	for _, t := range tags {
		add(t[0], 4, 1, t[1])
	}
	first, second := at, at+4*n
	if n == 1 {
		first, second = at+8, len(data)
	}
	add(off, 4, n, first)
	add(sizes, 4, n, second)
	for len(out) < at-4 {
		add(60000, 4, 1, 0)
	}
	out = le.AppendUint32(out, 0)
	for range n {
		out = le.AppendUint32(out, uint32(at+8*n))
	}
	for range n {
		out = le.AppendUint32(out, uint32(len(data)))
	}
	return append(out, data...)
}

// overlappingTIFF has 1024 directories of 4096 entries in 61 KB: each starts
// one entry after the one before.
func overlappingTIFF() []byte {
	le := binary.LittleEndian
	const n, dirs = 4096, 1024
	out := append([]byte("II*\x00"), 8, 0, 0, 0)
	out = le.AppendUint16(out, n)
	add := func(tag uint32, v uint32) { // of the type LONG
		out = le.AppendUint32(le.AppendUint32(le.AppendUint32(out, tag|4<<16), 1), v)
	}
	for range dirs {
		add(60000, n<<16) // the count of the next directory
	}
	for _, t := range [][2]uint32{{256, 1}, {257, 1}, {258, 8}, {262, 1}, {273, 8}, {279, 1}} {
		add(t[0], t[1])
	}
	for i := range n - 6 {
		if j := dirs + 6 + i - n; j < 0 {
			add(60000, 0)
		} else { // where the directory after j is, or 0 at the end
			next := uint32(8 + 12*(j+1))
			if j == dirs-1 {
				next = 0
			}
			out = append(le.AppendUint32(out, next), 0, 0, 0, 0, 0, 0, 0, 0)
		}
	}
	return append(out, 0, 0, 0, 0)
}

// A few bytes of TIFF can ask for a lot of work: tiles much larger than the
// picture, samples that are not shown, many directories in the same bytes.
func TestItermTIFFTime(t *testing.T) {
	if testutil.RaceEnabled {
		t.Skip("one goroutine, and its time says nothing under the race detector")
	}
	huge := rawTIFF{w: 8, h: 1, samples: 16, bits: 8, photometric: 1, predictor: 2, planar: 1, tileW: 1, tileH: 8388608}
	four := huge
	four.samples = 4
	samples := rawTIFF{w: 4096, h: 4096, samples: 16, bits: 8, photometric: 1, predictor: 2, planar: 1, tileH: 1}
	most := rawTIFF{w: 4096, h: 4000, samples: 4, bits: 8, photometric: 2, predictor: 2, planar: 1, tileH: 4000}
	for _, tt := range []struct {
		name string
		data []byte
		n    int
		show bool
	}{
		{"huge tiles, 16 samples", huge.encode(1), 100, false},
		{"huge tiles", four.encode(1), 100, false},
		{"16 samples", samples.encode(1), 100, false},
		{"directories", overlappingTIFF(), 20, false},
		{"most work", most.encode(4096 * 4000 * 4), 1, true},
		{"most work with shared strips", rawTIFF{w: 4096, h: 4096, samples: 4, bits: 8, photometric: 2, predictor: 2, planar: 1, tileH: 16}.encode(4096 * 4 * 16), 20, true},
	} {
		s := itermScreen(nil)
		in := []byte(strings.Repeat(itermSeq("inline=1", tt.data), tt.n))
		start := time.Now()
		s.Write(in)
		d := time.Since(start)
		t.Logf("%s: %d KB, %v", tt.name, len(in)>>10, d)
		limit := time.Second
		if tt.show {
			limit = 10 * time.Second
		}
		if shown := len(s.Images(0)) > 0; shown != tt.show || d > Slowly(limit) {
			t.Errorf("%s: shown %v in %v", tt.name, shown, d)
		}
	}
}

// Decoding a TIFF takes at most four times the limit too.
func TestItermTIFFMemory(t *testing.T) {
	const limit = 4 << 20
	shown := 0
	for _, side := range []int{300, 1000, 1024} {
		for _, samples := range []int{1, 3, 4, 16} {
			for _, planar := range []int{1, 2} {
				for _, tiles := range []int{0, 16, 512, 1024} {
					o := rawTIFF{w: side, h: side, samples: samples, bits: 8, photometric: 1, predictor: 2, planar: planar, tileW: tiles, tileH: max(tiles, side)}
					if samples > 1 && samples < 16 {
						o.photometric = 2
					}
					w := tiles
					if w == 0 {
						w = side
					}
					data := o.encode(w * o.tileH * samples / []int{1, samples}[planar-1])
					s := itermScreen(&Options{MaxImageBytes: limit})
					var a, b runtime.MemStats
					runtime.ReadMemStats(&a)
					work := s.workCount()
					pix, _ := decodePicture(data, s.imageLimit(), &work)
					runtime.ReadMemStats(&b)
					if pix != nil {
						shown++
					}
					if n := b.TotalAlloc - a.TotalAlloc; n > 4*limit+512<<10 {
						t.Errorf("%+v: %d KB", o, n>>10)
					}
				}
			}
		}
	}
	if shown < 40 {
		t.Errorf("only %d of 96 shown", shown)
	}
}

// The work of a JPEG, a GIF and a TIFF is paid for too.
func TestItermWorkFormats(t *testing.T) {
	var g, tif bytes.Buffer
	img := image.NewPaletted(image.Rect(0, 0, 1000, 1000), color.Palette{color.Black, color.White})
	gif.Encode(&g, img, nil)
	tiff.Encode(&tif, img, nil)
	for name, data := range map[string][]byte{"JPEG": jpegScans(1000, 1000, 1), "GIF": g.Bytes(), "TIFF": tif.Bytes()} {
		s := itermScreen(nil)
		work := s.workCount()
		if _, err := decodePicture(data, s.imageLimit(), &work); err != nil || work.done < 4e6 {
			t.Errorf("%s: %v, %d counted", name, err, work.done)
		}
	}
}

func TestTurnRGBA(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 5, 3))
	for i := range src.Pix {
		src.Pix[i] = uint8(i) | 3 // the fourth is alpha
		if i%4 == 3 {
			src.Pix[i] = 255
		}
	}
	for o := range 10 {
		want := exif.Orient(src, o)
		got := turnRGBA(src, o)
		if got.Rect != want.Bounds() {
			t.Fatalf("%d: %v, want %v", o, got.Rect, want.Bounds())
		}
		for y := range got.Rect.Dy() {
			for x := range got.Rect.Dx() {
				if a, b := got.RGBAAt(x, y), color.RGBAModel.Convert(want.At(x, y)); a != b {
					t.Fatalf("%d: %v at %d,%d, want %v", o, a, x, y, b)
				}
			}
		}
	}
}

func FuzzItermFile(f *testing.F) {
	var g, j bytes.Buffer
	gif.Encode(&g, image.NewPaletted(image.Rect(0, 0, 8, 8), color.Palette{color.Black, color.White}), nil)
	jpeg.Encode(&j, image.NewGray(image.Rect(0, 0, 8, 8)), nil)
	f.Add("inline=1", itermPNG(3, 3), 5)
	f.Add("inline=1", progressiveJPEG(20, 9, 2, 3), 7)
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
