package ass

import (
	"bytes"
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/font/sysfont"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

var testView = View{Width: 640, Height: 360, VideoWidth: 640, VideoHeight: 360}

// box is where a frame has something.
func (f Frame) box() image.Rectangle {
	var b image.Rectangle
	for _, l := range f.Layers {
		for y := range l.Mask.H {
			for x := range l.Mask.W {
				if l.Mask.Pix[y*l.Mask.Stride+x] != 0 {
					b = b.Union(image.Rect(l.X+x, l.Y+y, l.X+x+1, l.Y+y+1))
				}
			}
		}
	}
	return b
}

func TestKeepsWhatStays(t *testing.T) {
	r := testRenderer(t, Options{})
	s := testParse(t, testScript("", `{\blur2}Still`))
	a := r.Render(testView, 0, s.At(0))
	b := r.Render(testView, time.Second, s.At(time.Second))
	if a.Until != 5*time.Second || b.Until != a.Until || len(a.Layers) != 3 || len(b.Layers) != 3 {
		t.Fatalf("%d and %d layers, until %v and %v", len(a.Layers), len(b.Layers), a.Until, b.Until)
	}
	for i := range a.Layers {
		if a.Layers[i] != b.Layers[i] {
			t.Error("the text was drawn twice")
		}
	}
	// A new size draws it anew.
	v := testView
	v.Width, v.Height = 1280, 720
	if c := r.Render(v, 0, s.At(0)).box(); c.Dx() < 2*a.box().Dx()-8 {
		t.Errorf("at twice the size %v, before %v", c, a.box())
	}
}

func TestUntil(t *testing.T) {
	for _, c := range []struct {
		text     string
		ms, want int // 5000 is the end
	}{
		{`still`, 100, 5000}, {`{\pos(1,1)}still`, 100, 5000}, {`{\fad(0,0)}a`, 100, 5000},
		{`{\fad(500,1000)}a`, 100, 100}, {`{\fad(500,1000)}a`, 500, 4000}, {`{\fad(500,1000)}a`, 4500, 4500},
		{`{\move(0,0,10,10)}a`, 100, 100}, {`{\move(0,0,10,10,200,300)}a`, 100, 200}, {`{\move(0,0,10,10,200,300)}a`, 300, 5000},
		{`{\t(\fs10)}a`, 100, 100}, {`{\t(1000,2000,\fs10)}a`, 100, 1000}, {`{\t(1000,2000,\fs10)}a`, 2000, 5000},
		{`{\kf0}a{\kf100}b{\kf50}c`, 100, 100}, {`{\kf100}a`, 1000, 5000}, {`{\k100}a{\k100}b`, 100, 1000}, {`{\k100}a{\k100}b`, 1000, 5000},
	} {
		r := testRenderer(t, Options{})
		s := testParse(t, testScript("", c.text))
		if got := r.Render(testView, time.Duration(c.ms)*time.Millisecond, s.Cues).Until; got != time.Duration(c.want)*time.Millisecond {
			t.Errorf("%s at %d: until %v, want %d", c.text, c.ms, got, c.want)
		}
	}
	// The frame is the same until then and not after.
	r := testRenderer(t, Options{})
	s := testParse(t, testScript("", `{\k100}a{\k100}b`))
	a, b := r.Render(testView, 0, s.Cues), r.Render(testView, 999*time.Millisecond, s.Cues)
	c := r.Render(testView, time.Second, s.Cues)
	if a.Layers[4] != b.Layers[4] || a.Layers[5].Color == c.Layers[5].Color {
		t.Errorf("colours %v, %v, %v", a.Layers[5].Color, b.Layers[5].Color, c.Layers[5].Color)
	}
	if d := r.Render(testView, 0, s.Cues); d.Layers[5].Color != a.Layers[5].Color {
		t.Error("going back shows the later picture")
	}
}

// An event doesn't jump when those below it end.
func TestCollisionsStay(t *testing.T) {
	s := testParse(t, strings.ReplaceAll(testScript("", `First`, `Second`, `Third`), "0:00:05.00,Default,,0,0,0,,First", "0:00:01.00,Default,,0,0,0,,First"))
	r := testRenderer(t, Options{})
	only := func(name string, at time.Duration) image.Rectangle {
		f := r.Render(testView, at, s.At(at))
		for i, c := range s.At(at) {
			if c.Text == name {
				return Frame{Layers: f.Layers[3*i : 3*i+3]}.box()
			}
		}
		return image.Rectangle{}
	}
	first, second, third := only("First", 0), only("Second", 0), only("Third", 0)
	if first.Overlaps(second) || second.Overlaps(third) || second.Min.Y > first.Min.Y || third.Min.Y > second.Min.Y {
		t.Fatalf("lines at %v, %v, %v", first, second, third)
	}
	if s2, t2 := only("Second", 2*time.Second), only("Third", 2*time.Second); s2 != second || t2 != third {
		t.Errorf("moved from %v, %v to %v, %v", second, third, s2, t2)
	}
	// A seek to there has no such past.
	r = testRenderer(t, Options{})
	if s2 := only("Second", 2*time.Second); s2.Max.Y <= second.Max.Y {
		t.Errorf("after a seek at %v, was at %v", s2, second)
	}
}

func TestScaleAndLift(t *testing.T) {
	s := testParse(t, testScript("", `Dialogue`, `{\an7\pos(100,20)}A sign`))
	draw := func(v View) (said, sign image.Rectangle) {
		f := testRenderer(t, Options{}).Render(v, 0, s.Cues)
		return Frame{Layers: f.Layers[:3]}.box(), Frame{Layers: f.Layers[3:]}.box()
	}
	said, sign := draw(testView)
	v := testView
	v.Scale, v.Lift = 1.5, 50
	said2, sign2 := draw(v)
	if sign2 != sign {
		t.Errorf("the sign moved from %v to %v", sign, sign2)
	}
	if w := float64(said2.Dx()) / float64(said.Dx()); w < 1.45 || w > 1.55 || said2.Max.Y > said.Max.Y-45 || said2.Max.Y < said.Max.Y-70 {
		t.Errorf("the dialogue went from %v to %v", said, said2)
	}
}

// encodeFont writes a font as [Fonts] has it.
func encodeFont(data []byte) string {
	var b strings.Builder
	line := 0
	for len(data) > 0 {
		n := min(len(data), 3)
		var q [3]byte
		copy(q[:], data)
		data = data[n:]
		c := [4]byte{q[0]>>2 + 33, (q[0]&3<<4 | q[1]>>4) + 33, (q[1]&15<<2 | q[2]>>6) + 33, q[2]&63 + 33}
		b.Write(c[:n+1])
		if line += n + 1; line >= 80 {
			b.WriteByte('\n')
			line = 0
		}
	}
	return b.String()
}

func TestFontsInScript(t *testing.T) {
	bold := testFonts(t)[1]
	text := strings.Replace(testScript("", `{\b1}Bold`), "[Events]", "[Fonts]\nfontname: bold_B0.ttf\n"+encodeFont(bold.Data)+"\n\n[Events]", 1)
	s := testParse(t, text)
	fonts := s.Cues[0].ASS.Script.Fonts
	if len(fonts) != 1 || fonts[0].Name != "bold_B0.ttf" || string(fonts[0].Data) != string(bold.Data) {
		t.Fatalf("%d fonts", len(fonts))
	}
	if h := s.Cues[0].ASS.Script.Header; strings.Contains(h, "fontname:") || strings.Contains(h, "Dialogue") || !strings.Contains(h, "Style: Other") {
		t.Errorf("header %q", h)
	}
	r := New(&Options{SystemFonts: []sysfont.Font{}})
	got := r.Render(testView, 0, s.Cues).box()
	want := testRenderer(t, Options{}).Render(testView, 0, s.Cues).box()
	if got.Empty() || got != want {
		t.Errorf("drawn at %v, want %v", got, want)
	}
}

func TestNothingToDraw(t *testing.T) {
	r := New(&Options{SystemFonts: []sysfont.Font{}})
	s := testParse(t, testScript("", `No font for this`, `{\p1}m 0 0 l 100 0 100 100`, `{\pos(-5000,-5000)\p1}m 0 0 l 9 0 9 9`, `{\fs0}x`, `{\fscx0\p1}m 0 0 l 9 0 9 9`))
	if f := r.Render(testView, 0, s.Cues); f.box().Dx() != 109 {
		t.Errorf("drawn at %v, want the shape alone", f.box())
	}
	for _, v := range []View{{}, {Width: -1, Height: 5}, {Width: 1 << 30, Height: 1}} {
		if f := r.Render(v, 0, s.Cues); len(f.Layers) != 0 {
			t.Errorf("%v gives %d layers", v, len(f.Layers))
		}
	}
	cues := []subtitle.Cue{{End: time.Hour, Text: "plain"}, {End: time.Hour, ASS: &subtitle.ASSEvent{Text: `{\p1}m 0 0 l 9 0 9 9`}}}
	if f := r.Render(testView, 0, append(cues, cues...)); len(f.Layers) == 0 || len(f.Layers) > 3 {
		t.Errorf("%d layers of an event without a script, given twice", len(f.Layers))
	}
}

func TestLimits(t *testing.T) {
	s := testParse(t, testScript("", `{\pos(100,100)}One`, `{\pos(300,100)}Two`, `{\pos(500,100)}Three`))
	if n := len(testRenderer(t, Options{MaxEvents: 2}).Render(testView, 0, s.Cues).Layers); n != 6 {
		t.Errorf("two events have %d layers", n)
	}
	a := testRenderer(t, Options{MaxText: 4}).Render(testView, 0, testParse(t, testScript("", `Abcdefgh`)).Cues).box()
	b := testRenderer(t, Options{}).Render(testView, 0, testParse(t, testScript("", `Abcd`)).Cues).box()
	if a != b {
		t.Errorf("four letters are at %v and %v", a, b)
	}

	// With little work allowed, the picture is done after some more.
	all := len(testRenderer(t, Options{}).Render(testView, 0, s.Cues).Layers)
	r := testRenderer(t, Options{MaxWork: 300_000})
	f := r.Render(testView, 0, s.Cues)
	if f.Until != 0 || len(f.Layers) >= all {
		t.Errorf("at first %d of %d layers, until %v", len(f.Layers), all, f.Until)
	}
	for range 20 {
		f = r.Render(testView, 0, s.Cues)
	}
	if f.Until == 0 || len(f.Layers) != all {
		t.Errorf("in the end %d of %d layers, until %v", len(f.Layers), all, f.Until)
	}
	// What can't be done at all isn't tried for ever.
	r = testRenderer(t, Options{MaxWork: 1000})
	for range 5 {
		f = r.Render(testView, 0, s.Cues)
	}
	if f.Until == 0 {
		t.Error("still at it")
	}
}

// hostile are scripts that ask for as much as they can.
func hostile() map[string][]string {
	many := func(n int, s string) []string {
		l := make([]string, n)
		for i := range l {
			l[i] = strings.ReplaceAll(s, "#", fmt.Sprint(i))
		}
		return l
	}
	rep := func(s string, n int) string { return strings.Repeat(s, n) }
	return map[string][]string{
		"huge blur":    many(40, `{\an5\fs#00\blur100\bord500\frz#}HUGE`),
		"be":           many(40, `{\an5\fs300\be127\bord50\frz#}HUGE`),
		"fonts":        many(2000, `{\fnFont #\b#}\u4e00\u4e01`),
		"events":       many(5000, `{\blur3\frz#}Event number #`),
		"long":         many(50, rep("word ", 13000)),
		"letters":      many(50, rep("x", 65000)),
		"lines":        many(50, rep(`x\N`, 20000)),
		"runs":         many(20, rep(`{\fs20\1c&H12&}x{\fs21}`, 2500)),
		"tags":         many(200, `{`+rep(`\t(\fs20)`, 7000)+`}x`),
		"nested":       many(200, `{`+rep(`\t(`, 20000)+`\fs20`+rep(`)`, 10000)+`}x`),
		"brackets":     many(200, rep(`{\t(`, 16000)),
		"commas":       many(200, `{\clip(`+rep(`,`, 60000)+`)}x`),
		"points":       many(50, `{\an5\bord9\blur9\p1\frz#}m 0 0 b `+rep("100 0 0 100 100 100 ", 3000)),
		"zigzag":       many(50, `{\bord99\p1\frz#}m 0 0 l `+rep("600 0 0 1 ", 6000)),
		"spline":       many(50, `{\p1}m 0 0 s `+rep("9 9 ", 15000)+` c`),
		"far":          many(50, `{\fs99999\fscx99999\pos(1e9,-1e9)\org(-1e9,1e9)\frx89\fry89\p1}m -99999999 9999999 l 99999999 9 9 9999999`),
		"steep":        many(200, `{\an5\fry89.9\fs500\bord50\blur20\frz#}STEEP`),
		"clips":        many(500, `{\an5\fs300\clip(m 0 0 l 640 0 640 36# 0 360)}CLIP`),
		"arabic":       many(50, rep("\u0644\u0627\u064b\u0651", 8000)),
		"marks":        many(50, "a"+rep("\u0301", 30000)),
		"shadow":       many(50, `{\an5\fs300\xshad1e6\yshad-1e6\bord1e6\blur50}x`),
		"opaque boxes": many(50, `Box||0|{\fs400\bord100\blur50\frz#}`+rep("x", 500)),
	}
}

func TestHostile(t *testing.T) {
	v := View{Width: 1280, Height: 720, VideoWidth: 1280, VideoHeight: 720}
	for name, events := range hostile() {
		t.Run(name, func(t *testing.T) {
			s := testParse(t, testScript("", events...))
			r := testRenderer(t, Options{MaxWork: 1 << 26})
			for i := range 3 {
				start := time.Now()
				f := r.Render(v, time.Duration(i)*time.Second, s.Cues)
				d := time.Since(start)
				paintless(t, f, v)
				t.Logf("%v, %d layers, until %v", d, len(f.Layers), f.Until)
				if d > 20*time.Second {
					t.Errorf("took %v", d)
				}
			}
		})
	}
}

// paintless checks the layers without painting them.
func paintless(t *testing.T, f Frame, v View) {
	for _, l := range f.Layers {
		m := l.Mask
		if m.W <= 0 || m.H <= 0 || m.Stride < m.W || len(m.Pix) < (m.H-1)*m.Stride+m.W || m.X != 0 || m.Y != 0 ||
			!image.Rect(l.X, l.Y, l.X+m.W, l.Y+m.H).In(image.Rect(0, 0, v.Width, v.Height)) {
			t.Fatalf("mask %dx%d, stride %d, %d bytes at %d, %d", m.W, m.H, m.Stride, len(m.Pix), l.X, l.Y)
		}
	}
}

func FuzzRender(f *testing.F) {
	for _, c := range libassCases {
		f.Add(c.info, strings.Join(c.events, "\n"), uint16(c.ms))
	}
	for _, e := range hostile() {
		f.Add("", e[0][:min(len(e[0]), 200)], uint16(100))
	}
	f.Fuzz(func(t *testing.T, info, text string, ms uint16) {
		if len(info)+len(text) > 2000 {
			return
		}
		r := testRenderer(t, Options{MaxWork: 1 << 23, MaxCache: 1 << 20})
		s, err := subtitle.Parse(strings.NewReader(testScript(info, strings.Split(text, "\n")...)))
		if err != nil {
			return
		}
		v := View{Width: 320, Height: 180, VideoWidth: int(ms) % 500, VideoHeight: 180}
		defer time.AfterFunc(10*time.Second, func() { panic("too slow") }).Stop()
		for i := range 2 {
			paintless(t, r.Render(v, time.Duration(ms)*time.Millisecond+time.Duration(i)*time.Second, s.Cues), v)
		}
	})
}

func BenchmarkRender(b *testing.B) {
	for _, c := range []struct{ name, text string }{
		{"still", `A line of dialogue\Nlike any other`},
		{"moving", `{\move(100,100,500,300)\blur1}A sign that moves`},
		{"turning", `{\an5\t(0,5000,\frz360)\blur3\bord6}A sign that turns`},
	} {
		b.Run(c.name, func(b *testing.B) {
			r := testRenderer(b, Options{})
			s := testParse(b, testScript("", c.text))
			v := View{Width: 3840, Height: 2160, VideoWidth: 1920, VideoHeight: 1080}
			for i := 0; b.Loop(); i++ {
				r.Render(v, time.Duration(i%120)*time.Second/24, s.Cues)
			}
		})
	}
}

// What old versions of FFmpeg made of SubRip files has borders in the script's
// pixels, though it doesn't say so.
func TestOldFFmpeg(t *testing.T) {
	picture := func(info string) *image.NRGBA {
		s := testParse(t, "[Script Info]\n"+info+"ScriptType: v4.00+\nPlayResX: 384\nPlayResY: 288\n\n[V4+ Styles]\n"+
			"Format: "+assStyles+"\nStyle: Default,DejaVu Sans,16,&Hffffff,&Hffffff,&H0,&H0,0,0,0,0,100,100,0,0,1,1,0,2,10,10,10,0\n\n"+
			"[Events]\nFormat: "+assEvents+"\nDialogue: 0,0:00:00.00,0:00:05.00,Default,,0,0,0,,Old converter\n")
		const w, h = 1280, 720
		return paint(t, testRenderer(t, Options{}).Render(View{Width: w, Height: h, VideoWidth: w, VideoHeight: h}, 0, s.At(0)), w, h)
	}
	old, scaled := picture("; Script generated by FFmpeg/Lavc56.60.100\n"), picture("ScaledBorderAndShadow: yes\n")
	if !bytes.Equal(old.Pix, scaled.Pix) {
		t.Error("the borders are not scaled")
	}
	if bytes.Equal(old.Pix, picture("").Pix) {
		t.Error("the borders of any script are scaled")
	}
}
