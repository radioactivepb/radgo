package ass

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/font/sysfont"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

const testStyles = `[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Default,DejaVu Sans,60,&H00FFFFFF,&H000000FF,&H00000000,&H80000000,0,0,0,0,100,100,0,0,1,3,3,2,10,10,10,1
Style: Other,DejaVu Sans,80,&H0000FFFF,&H000000FF,&H00FF0000,&H00000000,-1,-1,0,0,80,120,3,10,1,3,0,2,10,10,10,1
Style: Box,DejaVu Sans,60,&H00FFFFFF,&H000000FF,&H00800000,&H80000000,0,0,0,0,100,100,0,0,3,4,6,5,10,10,10,1
Style: Back,DejaVu Sans,60,&H00FFFFFF,&H000000FF,&H00800000,&H40000080,0,0,0,0,100,100,0,0,4,2,6,5,10,10,10,1
`

// testScript makes a script. Each event is the text of one, which may begin
// with "Style|Effect|Layer|".
func testScript(info string, events ...string) string {
	var b strings.Builder
	if info == "" {
		info = "PlayResX: 640\nPlayResY: 360\nScaledBorderAndShadow: yes\n"
	}
	b.WriteString("[Script Info]\nScriptType: v4.00+\n" + info + "\n" + testStyles +
		"\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n")
	for _, e := range events {
		style, effect, layer := "Default", "", "0"
		if p := strings.SplitN(e, "|", 4); len(p) == 4 {
			style, effect, layer, e = p[0], p[1], p[2], p[3]
		}
		fmt.Fprintf(&b, "Dialogue: %s,0:00:00.00,0:00:05.00,%s,,0,0,0,%s,%s\n", layer, style, effect, e)
	}
	return b.String()
}

// libassCases are drawn by libass in testdata/libass.png, in order.
var libassCases = []struct {
	name   string
	ms     int
	info   string
	events []string
}{
	{"plain", 0, "", []string{`Hello, World!`}},
	{"wrap", 0, "", []string{`{\fs40}A rather long sentence that must be wrapped at the width of the picture since it is too long`}},
	{"wrap 2", 0, "", []string{`{\q2\fs40}A rather long sentence that\nmust not be wrapped at the width`}},
	{"corners", 0, "", []string{`{\an7}7`, `{\an8}8`, `{\an9}9`, `{\an4}4`, `{\an5}5`, `{\an6}6`, `{\an1}1`, `{\an2}2`, `{\an3}3`}},
	{"pos", 0, "", []string{`{\an7\pos(200.5,120.25)}Here`, `{\pos(400,100)}Lines\Nof two`}},
	{"border", 0, "", []string{`{\xbord12\ybord2\an8}Border`, `{\bord0.5\shad0\3c&HFF&}Thin`}},
	{"shadow", 0, "", []string{`{\xshad-9\yshad6\an8}Shadow`, `{\bord0\shad8\1a&H80&}Shadow`}},
	{"colours", 0, "", []string{`{\c&HFF&}Red {\1c&HFF0000&\3c&HFFFF&}Blue {\4c&HFF00&\4a&H00&}x {\alpha&H80&}half`}},
	{"blur", 0, "", []string{`{\blur1\an8}Blur one`, `{\an5\blur6}Blur six`, `{\bord0\blur4}None`}},
	{"edges", 0, "", []string{`{\be1\an8}One`, `{\be8\bord6}Eight`}},
	{"big blur", 0, "", []string{`{\an5\bord20\blur25\fs120}BIG`}},
	{"turned", 0, "", []string{`{\an5\frz30}Turned\Nlines`}},
	{"space", 0, "", []string{`{\an5\frx50\fs90}In space`, `{\an8\fry60}Sideways`}},
	{"all axes", 0, "", []string{`{\an5\frx40\fry-30\frz20\bord6\blur1}Around`}},
	{"org", 0, "", []string{`{\pos(320,300)\org(100,100)\frz-15}Around`}},
	{"shear", 0, "", []string{`{\an8\fax0.5}Sheared`, `{\fay0.15}Down`}},
	{"scale", 0, "", []string{`{\an8\fscx180\fscy70}Wide`, `{\fscx50\fscy150}Narrow`, `{\an5\fsp12}Spaced`}},
	{"sizes", 0, "", []string{`small {\fs90}BIG{\fs-4}x{\fs}y`}},
	{"bold", 0, "", []string{`{\b1}Bold {\i1}both {\b0\u1}under{\u0} {\s1}out`}},
	{"fad", 500, "", []string{`{\fad(1000,1000)}Fading`}},
	{"fade", 3000, "", []string{`{\fade(255,32,224,0,500,2000,2200)}Faded`}},
	{"move", 1234, "", []string{`{\move(100,100,500,300)}Moving`}},
	{"change", 1200, "", []string{`{\an5\t(1000,2000,\frz90)\t(500,1500,2,\bord10\blur5\c&HFF&)}Change`}},
	{"change clip", 2500, "", []string{`{\clip(0,0,100,360)\t(\clip(0,0,640,360))}A clip that grows`}},
	{"k", 700, "", []string{`{\k50}One {\k100}two {\k100}three`}},
	{"kf", 1500, "", []string{`{\kf100}One {\kf100}two {\K100}three`}},
	{"ko", 1500, "", []string{`{\ko100}One {\ko100}two {\ko100}three`}},
	{"kf turned", 2000, "", []string{`{\an5\kf400\frz30}Karaoke`}},
	{"clip", 0, "", []string{`{\an5\clip(200,150,400,190)}Clipped text`, `{\iclip(200,300,400,330)}Clipped out`}},
	{"shape clip", 0, "", []string{`{\an5\clip(m 100 360 l 320 100 540 360)}By a shape`, `{\iclip(2,m 800 1100 l 1600 1100 1400 1440)}Without one`}},
	{"shapes", 0, "", []string{`{\an7\pos(50,50)\p1}m 0 0 l 200 0 200 200 0 200 m 50 50 l 50 150 150 150 150 50`, `{\an7\pos(350,50)\bord5\p1}m 100 0 b 156 0 200 44 200 100 b 200 156 156 200 100 200 b 44 200 0 156 0 100 b 0 44 44 0 100 0`}},
	{"splines", 0, "", []string{`{\an5\p4\bord6\blur2}m 0 0 s 1600 0 1600 1600 0 1600 c`}},
	{"shape in text", 0, "", []string{`Star {\p2\pbo20}m 0 0 l 100 50 0 100 20 50{\p0} text`}},
	{"collisions", 0, "", []string{`First`, `Second`, `{\an8}Top`, `{\an8}Top two`, `Default||1|Other layer`}},
	{"banner", 3000, "", []string{`Default|Banner;10;0;40|0|A banner goes by`}},
	{"scroll", 3500, "", []string{`Default|Scroll up;50;300;20|0|These\Nlines\Nscroll`}},
	{"opaque box", 0, "", []string{`Box||0|In a\Nlong box`}},
	{"one box", 0, "", []string{`Back||0|Behind\Nit all`}},
	{"styles", 0, "", []string{`Plain {\rOther}other {\r}again`}},
	{"hebrew", 0, "", []string{`שלום עולם, hello (world) 12`}},
	{"arabic", 1000, "", []string{`{\kf150}مرحبا {\kf100}بالعالم hello`}},
	{"marks", 0, "", []string{"e\u0301a\u0308 \u00e9 x\u0323\u0302"}},
	{"spaces", 0, "", []string{`  two\hspaces  \N\N{comment} here `}},
	{"by video", 0, "PlayResX: 320\nPlayResY: 180\n", []string{`{\fs30\blur1}By video`}},
	{"narrow pixels", 0, "PlayResX: 480\nPlayResY: 360\n", []string{`{\an5\frz30\kf100}Wide pixels`}},
	{"layout", 0, "PlayResX: 640\nPlayResY: 360\nLayoutResX: 1920\nLayoutResY: 1080\n", []string{`{\an5\frx50\blur9}Layout`}},
	{"kerning", 0, "PlayResX: 640\nPlayResY: 360\nKerning: yes\n", []string{`AVAVA To`}},
	{"sign", 0, "", []string{`{\an5\pos(320,180)\fs80\b1\bord8\3c&H2020A0&\shad0\blur1.5\frz7\frx20\fax-0.1\c&HE0F0FF&}TYPE SET`}},
	{"brackets", 0, "", []string{`שלום (12)`, `{\an8}مرحبا(12) fi(12)`}},
	{"only spaces", 0, "", []string{`Back||0|{\an5}  `, `Nothing above`}},
	{"near the eye", 0, "PlayResY: 360\n", []string{`{\an3\fry52.7}(12) é a-b   wavy{\ybord1.2}(12) \N overjumps!over`}},
	{"change edges", 300, "", []string{`Other||0|{\be9\t(0,1000,\be1)}jumps!`}},
	{"shear whole", 0, "", []string{`{\an5\fay0.3\fe-1}one {\u1}two {\u0}three`}},
	{"spacing", 0, "", []string{`{\an6\fscx80\fsp3\b1\fs40}quick wavy letters so far`}},
	{"hard spaces", 0, "", []string{`{\an6\pos(540,250)\fe-1}مرحبا wavy (12) \h jumps!   שלום jumps!`}},
	{"no such font", 0, "", []string{`{\an5\fnNone\b1}Bold`}},
}

const (
	tileW, tileH = 320, 180
	tilesAcross  = 8
)

var testBack = color.NRGBA{90, 130, 110, 255}

func testFonts(t testing.TB) []subtitle.Font {
	var fonts []subtitle.Font
	for _, n := range []string{"sans.ttf", "sans-bold.ttf"} {
		b, err := os.ReadFile(filepath.Join("testdata", n))
		if err != nil {
			t.Fatal(err)
		}
		fonts = append(fonts, subtitle.Font{Name: n, Data: b})
	}
	return fonts
}

func testRenderer(t testing.TB, opt Options) *Renderer {
	opt.Fonts, opt.SystemFonts = testFonts(t), []sysfont.Font{}
	return New(&opt)
}

func testParse(t testing.TB, s string) *subtitle.Script {
	sc, err := subtitle.Parse(strings.NewReader(s))
	if err != nil {
		t.Fatal(err)
	}
	return sc
}

// over paints a mask of one colour.
func over(img *image.NRGBA, pix []uint8, stride, x, y, w, h int, c color.NRGBA) {
	for j := range h {
		for i := range w {
			a := int(pix[j*stride+i]) * int(c.A)
			o := img.PixOffset(x+i, y+j)
			for k, v := range [3]uint8{c.R, c.G, c.B} {
				img.Pix[o+k] = uint8((int(img.Pix[o+k])*(65025-a) + int(v)*a + 32512) / 65025)
			}
		}
	}
}

func blank(w, h int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(m, m.Rect, image.NewUniform(testBack), image.Point{}, draw.Src)
	return m
}

// paint draws a frame as an app would.
func paint(t testing.TB, f Frame, w, h int) *image.NRGBA {
	m := blank(w, h)
	for _, l := range f.Layers {
		if !image.Rect(l.X, l.Y, l.X+l.Mask.W, l.Y+l.Mask.H).In(m.Rect) || l.Mask.W <= 0 || l.Mask.H <= 0 {
			t.Fatalf("layer of %dx%d at %d, %d is outside", l.Mask.W, l.Mask.H, l.X, l.Y)
		}
		over(m, l.Mask.Pix, l.Mask.Stride, l.X, l.Y, l.Mask.W, l.Mask.H, l.Color)
	}
	return m
}

// TestLibass compares pictures with those of libass. To make them anew, build
// testdata/dump.c and run
//
//	RADGO_LIBASS=/path/to/dump go test -run TestLibass
func TestLibass(t *testing.T) {
	sheet := image.NewNRGBA(image.Rect(0, 0, tilesAcross*tileW, (len(libassCases)+tilesAcross-1)/tilesAcross*tileH))
	tile := func(i int) image.Rectangle {
		return image.Rect(0, 0, tileW, tileH).Add(image.Pt(i%tilesAcross*tileW, i/tilesAcross*tileH))
	}
	name := filepath.Join("testdata", "libass.png")
	if dump := os.Getenv("RADGO_LIBASS"); dump != "" {
		for i, c := range libassCases {
			draw.Draw(sheet, tile(i), libassPicture(t, dump, testScript(c.info, c.events...), c.ms), image.Point{}, draw.Src)
		}
		var b bytes.Buffer
		if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&b, sheet); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	} else {
		f, err := os.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		img, err := png.Decode(f)
		if err != nil {
			t.Fatal(err)
		}
		if img.Bounds() != sheet.Rect {
			t.Fatalf("the picture is %v, want %v", img.Bounds(), sheet.Rect)
		}
		draw.Draw(sheet, sheet.Rect, img, image.Point{}, draw.Src)
	}
	r := testRenderer(t, Options{})
	for i, c := range libassCases {
		at := time.Duration(c.ms) * time.Millisecond
		s := testParse(t, testScript(c.info, c.events...))
		got := paint(t, r.Render(View{Width: tileW, Height: tileH, VideoWidth: 640, VideoHeight: 360}, at, s.At(at)), tileW, tileH)
		want := sheet.SubImage(tile(i)).(*image.NRGBA)
		drawn, far, sum := 0, 0, 0
		for y := range tileH {
			a, b := got.Pix[y*got.Stride:][:4*tileW], want.Pix[y*want.Stride:][:4*tileW]
			for x := 0; x < len(a); x += 4 {
				if b[x] == testBack.R && b[x+1] == testBack.G && b[x+2] == testBack.B && a[x] == b[x] && a[x+1] == b[x+1] && a[x+2] == b[x+2] {
					continue
				}
				drawn++
				d := 0
				for k := range 3 {
					d = max(d, int(a[x+k])-int(b[x+k]), int(b[x+k])-int(a[x+k]))
				}
				sum += d
				if d > 64 {
					far++
				}
			}
		}
		// Letters may be an eighth of a pixel apart.
		mean := float64(sum) / float64(max(drawn, 1))
		t.Logf("%-14s %6d pixels, %.2f apart, %d far", c.name, drawn, mean, far)
		if drawn < 500 || mean > 6 || far*200 > drawn {
			t.Errorf("%s: %d pixels are %.2f apart on average, %d by more than 64", c.name, drawn, mean, far)
			if dir := os.Getenv("RADGO_ASS_OUT"); dir != "" {
				var b bytes.Buffer
				both := image.NewNRGBA(image.Rect(0, 0, 2*tileW, tileH))
				draw.Draw(both, both.Rect, want, want.Rect.Min, draw.Src)
				draw.Draw(both, image.Rect(tileW, 0, 2*tileW, tileH), got, image.Point{}, draw.Src)
				if err := png.Encode(&b, both); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, c.name+".png"), b.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

func libassPicture(t *testing.T, dump, script string, ms int) *image.NRGBA {
	dir := t.TempDir()
	for _, f := range testFonts(t) {
		if err := os.WriteFile(filepath.Join(dir, f.Name), f.Data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(t.TempDir(), "script.ass")
	if err := os.WriteFile(file, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(dump, file, dir, "DejaVu Sans", fmt.Sprint(tileW), fmt.Sprint(tileH), "640", "360", fmt.Sprint(ms)).Output()
	if err != nil {
		t.Fatal(err)
	}
	in := bytes.NewReader(out)
	next := func() int {
		var v int32
		if err := binary.Read(in, binary.LittleEndian, &v); err != nil {
			t.Fatal(err)
		}
		return int(v)
	}
	m := blank(tileW, tileH)
	for range next() {
		w, h, x, y, c, _ := next(), next(), next(), next(), uint32(next()), next()
		pix := make([]uint8, w*h)
		if _, err := io.ReadFull(in, pix); err != nil {
			t.Fatal(err)
		}
		over(m, pix, w, x, y, w, h, colour(c))
	}
	return m
}
