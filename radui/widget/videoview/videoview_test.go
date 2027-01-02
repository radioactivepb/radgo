package videoview

import (
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media/player"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

var _ Source = (*player.Player)(nil)

// slides is a source with a grey frame every step.
type slides struct {
	h       *widgettest.Harness
	start   time.Time
	step    time.Duration
	run     bool
	cur     *video.Frame
	n       int
	asked   int
	out     int
	turn    int
	w, hh   int
	watcher func()
}

func (s *slides) at() int {
	if !s.run {
		return max(s.n, 0)
	}
	return int(s.h.Now().Sub(s.start) / s.step)
}

func (s *slides) Rotation() int { return s.turn }

func (s *slides) Frame() *video.Frame {
	s.asked++
	if n := s.at(); s.cur == nil || n != s.n {
		if s.cur != nil {
			s.cur.Release()
		}
		s.n = n
		s.cur, _ = video.NewFrame(video.Gray, s.w, s.hh)
		s.cur.Time = time.Duration(n) * s.step
		p := s.cur.Planes[0]
		for i := range p {
			p[i] = byte(50 + n%150)
		}
		for i := range s.w / 4 { // a white mark in the upper left corner
			for j := range s.hh / 4 {
				p[j*s.cur.Stride[0]+i] = 235
			}
		}
		s.out++
		s.cur.OnRelease = func(*video.Frame) { s.out-- }
	}
	s.cur.Retain()
	return s.cur
}

func (s *slides) NextFrame() (time.Duration, bool) {
	if !s.run {
		return 0, false
	}
	return s.start.Add(time.Duration(s.at()+1) * s.step).Sub(s.h.Now()), true
}

func (s *slides) Watch(fn func()) func() {
	s.watcher = fn
	return func() { s.watcher = nil }
}

func open(t *testing.T, step time.Duration) (*widgettest.Harness, *View, *slides) {
	s := &slides{step: step, w: 32, hh: 16}
	v := New(nil)
	v.AllowSleep = true
	h := widgettest.New(t, v, &widgettest.Options{Width: 80, Height: 80})
	s.h, s.start = h, h.Now()
	v.SetSource(s)
	h.Advance(20 * time.Millisecond)
	return h, v, s
}

func (s *slides) play(on bool) {
	s.run = on
	s.start = s.h.Now().Add(-time.Duration(s.n) * s.step)
	s.watcher()
}

func grey(h *widgettest.Harness, x, y int) int { return int(h.Pixel(float64(x), float64(y)).G) }

func TestShows(t *testing.T) {
	h, v, s := open(t, 40*time.Millisecond)
	if r := v.PictureRect(); r != (gfx.Rect{Y: 20, W: 80, H: 40}) {
		t.Errorf("the picture is at %v", r)
	}
	if grey(h, 40, 5) != 0 || grey(h, 40, 75) != 0 || grey(h, 5, 25) < 230 {
		t.Errorf("bars %d %d, mark %d", grey(h, 40, 5), grey(h, 40, 75), grey(h, 5, 25))
	}
	asked := s.asked
	h.Advance(time.Second)
	if s.asked != asked {
		t.Errorf("paused, it asked %d times", s.asked-asked)
	}
	before := grey(h, 60, 50)
	s.play(true)
	h.Advance(time.Second)
	if n := s.n; n < 24 || n > 25 {
		t.Errorf("frame %d after a second", n)
	}
	if n := s.asked - asked; n > 60 {
		t.Errorf("it asked %d times for 25 frames", n)
	}
	if g := grey(h, 60, 50); g <= before {
		t.Errorf("the picture didn't change: %d, then %d", before, g)
	}
	s.play(false)
	h.Advance(100 * time.Millisecond)
	asked = s.asked
	h.Advance(time.Second)
	if s.asked != asked {
		t.Error("it goes on asking after a pause")
	}
	v.SetSource(nil)
	h.Advance(20 * time.Millisecond)
	if s.watcher != nil || s.out != 1 { // the source has its own
		t.Errorf("%d frames are held", s.out)
	}
	if grey(h, 5, 25) != 0 {
		t.Error("the picture is still there")
	}
}

func TestDisplayPace(t *testing.T) {
	h, _, s := open(t, time.Second/60)
	s.play(true)
	asked := s.asked
	h.Advance(time.Second)
	if n := s.asked - asked; n < 58 || n > 63 {
		t.Errorf("asked %d times in a second", n)
	}
}

func TestOutOfSight(t *testing.T) {
	for _, step := range []time.Duration{40 * time.Millisecond, time.Second / 60} {
		h, v, s := open(t, step)
		s.play(true)
		h.Advance(200 * time.Millisecond)
		v.SetHidden(true)
		h.Advance(200 * time.Millisecond)
		asked := s.asked
		h.Advance(time.Second)
		if s.asked != asked {
			t.Errorf("%v: hidden, it asked %d times", step, s.asked-asked)
		}
		v.SetHidden(false)
		h.Advance(500 * time.Millisecond)
		if n := s.at() - s.n; n > 1 {
			t.Errorf("%v: shown again, it is %d frames behind", step, n)
		}
	}
}

func TestTurned(t *testing.T) {
	h, v, s := open(t, 40*time.Millisecond)
	for _, c := range []struct {
		turn int
		r    gfx.Rect
		x, y int // of the mark
	}{
		{90, gfx.Rect{X: 20, W: 40, H: 80}, 57, 5},
		{180, gfx.Rect{Y: 20, W: 80, H: 40}, 75, 57},
		{270, gfx.Rect{X: 20, W: 40, H: 80}, 23, 75},
	} {
		s.turn, s.cur = c.turn, nil
		s.watcher()
		h.Advance(20 * time.Millisecond)
		if r := v.PictureRect(); r != c.r {
			t.Errorf("%d: %v", c.turn, r)
		}
		if g := grey(h, c.x, c.y); g < 230 {
			t.Errorf("%d: the mark isn't at %d, %d: %d", c.turn, c.x, c.y, g)
		}
	}
}

func TestShow(t *testing.T) {
	v := New(nil)
	h := widgettest.New(t, v, &widgettest.Options{Width: 80, Height: 80})
	var px [2]int
	v.OnPixels = func(w, h int) { px = [2]int{w, h} }
	s := gfx.NewSurface(40, 20)
	s.Clear(gfx.RGB(0, 200, 0))
	done := make(chan bool)
	go func() { v.Show(s); v.Show(s); close(done) }()
	<-done
	h.Advance(20 * time.Millisecond)
	if grey(h, 40, 40) != 200 || px != [2]int{80, 40} {
		t.Errorf("green %d, pixels %v", grey(h, 40, 40), px)
	}
	v.Place = func(n widget.Size) gfx.Rect { return gfx.Rect{X: 10, Y: 10, W: n.W, H: n.H} }
	v.Invalidate()
	h.Advance(20 * time.Millisecond)
	if grey(h, 5, 5) != 0 || grey(h, 12, 12) != 200 || px != [2]int{40, 20} {
		t.Errorf("placed: %d %d %v", grey(h, 5, 5), grey(h, 12, 12), px)
	}
}

// What lies over a paused picture is painted without converting it each time.
func TestCache(t *testing.T) {
	h, v, _ := open(t, 40*time.Millisecond)
	if v.cache != nil {
		t.Error("a picture that was painted once was kept")
	}
	again := func() {
		v.Invalidate()
		h.Advance(20 * time.Millisecond)
	}
	before := grey(h, 5, 25)
	again()
	if g := grey(h, 5, 25); g != before {
		t.Errorf("the second time it is %d, not %d", g, before)
	}
	v.cache.Clear(gfx.RGB(0, 0, 0))
	again()
	if grey(h, 5, 25) != 0 {
		t.Error("it was converted again")
	}
}

// The real player in the View.
func TestPlayer(t *testing.T) {
	p, err := player.OpenFile("../../../radlib/media/player/testdata/clip.mkv", &player.Options{Audio: player.Off})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	v := New(p)
	h := widgettest.New(t, v, &widgettest.Options{Width: 80, Height: 80})
	wait := func(want int) {
		t.Helper()
		for i := 0; i < 1000; i++ {
			h.Advance(10 * time.Millisecond)
			if g := grey(h, 40, 40); g >= want-4 && g <= want+4 {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("grey %d doesn't come, it is %d", want, grey(h, 40, 40))
	}
	wait(0)
	p.Seek(2*time.Second + time.Millisecond) // luma 116
	wait((116 - 16) * 255 / 219)
	p.Play()
	wait((164 - 16) * 255 / 219)
}

// told is a source with subtitles.
type told struct {
	*slides
	cues  []subtitle.Cue
	stays time.Duration
	n     int
}

func (s *told) Cues() ([]subtitle.Cue, time.Duration) { s.n++; return s.cues, s.stays }

func TestSubtitles(t *testing.T) {
	v := New(nil)
	v.AllowSleep = true
	h := widgettest.New(t, v, &widgettest.Options{Width: 400, Height: 300})
	s := &told{slides: &slides{h: h, step: time.Hour, w: 32, hh: 16}} // 400 by 200, from y 50 on
	v.SetSource(s)
	h.Advance(20 * time.Millisecond)
	plain := h.Image()
	place := func(cues ...subtitle.Cue) []gfx.Rect {
		t.Helper()
		s.cues = cues
		s.watcher()
		h.Advance(20 * time.Millisecond)
		var rs []gfx.Rect
		for _, b := range v.texts.blocks {
			rs = append(rs, gfx.Rect{X: b.x, Y: b.y, W: b.l.Width, H: b.l.Height})
		}
		if len(rs) != len(cues) {
			t.Fatalf("%d of %d cues show", len(rs), len(cues))
		}
		return rs
	}
	near := func(what string, got, want float64) {
		t.Helper()
		if math.Abs(got-want) > 2 {
			t.Errorf("%s: %v, want %v", what, got, want)
		}
	}
	r := place(subtitle.Cue{Text: "one", Align: subtitle.Bottom}, subtitle.Cue{Text: "two\nlines", Align: subtitle.Bottom})
	near("the middle", r[0].X+r[0].W/2, 200)
	near("the foot", r[0].Y+r[0].H, 240) // 5% of the picture's height above its edge
	near("the second one's foot", r[1].Y+r[1].H, r[0].Y)
	shown, n := h.Image(), 0
	for y := int(r[0].Y); y < int(r[0].Y+r[0].H); y++ {
		for x := int(r[0].X); x < int(r[0].X+r[0].W); x++ {
			if shown.RGBAAt(x, y) != plain.RGBAAt(x, y) {
				n++
			}
		}
	}
	if n < 50 {
		t.Errorf("the text changes %d pixels", n)
	}
	v.TextBottom = 100
	v.Invalidate()
	r = place(subtitle.Cue{Text: "over controls", Align: subtitle.Bottom})
	near("above the controls", r[0].Y+r[0].H, 196)
	v.TextBottom = 0
	r = place(subtitle.Cue{Text: "top", Align: subtitle.TopLeft},
		subtitle.Cue{Text: "placed", Align: subtitle.Center, Position: &subtitle.Point{X: 0.25, Y: 0.5}},
		subtitle.Cue{Text: "right", Align: subtitle.BottomRight})
	near("top", r[0].Y, 60)
	near("left", r[0].X, 20)
	near("placed at x", r[1].X+r[1].W/2, 100)
	near("placed at y", r[1].Y+r[1].H/2, 150)
	near("right", r[2].X+r[2].W, 380)
	long := place(subtitle.Cue{Text: strings.Repeat("many words ", 20), Align: subtitle.Bottom})[0]
	if long.X < 19 || long.X+long.W > 381 || long.H < 30 {
		t.Errorf("a long one is at %v", long)
	}
	// It asks again when a cue ends, though no picture comes.
	s.stays = 100 * time.Millisecond
	place()
	n = s.n
	h.Advance(time.Second)
	if d := s.n - n; d < 9 || d > 12 {
		t.Errorf("it asked %d times in a second", d)
	}
}

// drawn is a source with subtitles that are pictures.
type drawn struct {
	*slides
	screen *subtitle.Screen
}

func (s *drawn) Pictures() (*subtitle.Screen, time.Duration) { return s.screen, 0 }

func TestPictureSubtitles(t *testing.T) {
	v := New(nil)
	v.AllowSleep = true
	h := widgettest.New(t, v, &widgettest.Options{Width: 400, Height: 300})
	block := func(x, y, w, h int) subtitle.Picture {
		m := image.NewNRGBA(image.Rect(0, 0, w, h))
		for i := range m.Pix {
			m.Pix[i] = 255
		}
		return subtitle.Picture{X: x, Y: y, Image: m}
	}
	for _, c := range []struct {
		name   string
		w, h   int // of the video
		sw, sh int // of the frame of the subtitles
		bottom float64
		in     subtitle.Picture
		want   gfx.Rect
	}{
		// The View is 400 by 300, a video of 2 to 1 is 200 high, from 50 on.
		{"same size", 1920, 960, 1920, 960, 0, block(480, 720, 960, 48), gfx.Rect{X: 100, Y: 200, W: 200, H: 10}},
		{"bars cut off", 1920, 960, 1920, 1080, 0, block(480, 540, 960, 48), gfx.Rect{X: 100, Y: 150, W: 200, H: 10}},
		{"in the bar", 1920, 960, 1920, 1080, 0, block(480, 1032, 960, 48), gfx.Rect{X: 100, Y: 252.5, W: 200, H: 10}},
		{"4K", 3840, 1920, 1920, 1080, 0, block(480, 540, 960, 48), gfx.Rect{X: 100, Y: 150, W: 200, H: 10}},
		{"sides cut off", 1440, 1080, 1920, 1080, 0, block(960, 540, 360, 108), gfx.Rect{X: 200, Y: 150, W: 100, H: 30}},
		{"DVD made larger", 960, 480, 720, 480, 0, block(180, 240, 360, 48), gfx.Rect{X: 100, Y: 150, W: 200, H: 20}},
		{"over controls", 1920, 960, 1920, 960, 100, block(480, 864, 960, 48), gfx.Rect{X: 100, Y: 190, W: 200, H: 10}},
		{"outside", 1920, 960, 1920, 960, 0, block(1900, 2000, 480, 48), gfx.Rect{X: 300, Y: 290, W: 100, H: 10}},
	} {
		s := &drawn{slides: &slides{h: h, step: time.Hour, w: c.w, hh: c.h}}
		v.SetSource(s)
		v.TextBottom = c.bottom
		h.Advance(20 * time.Millisecond)
		plain := h.Image()
		s.screen = &subtitle.Screen{Width: c.sw, Height: c.sh, Pictures: []subtitle.Picture{c.in}}
		s.watcher()
		h.Advance(20 * time.Millisecond)
		got := v.layScreen(v.PictureRect())[0]
		if math.Abs(got.X-c.want.X)+math.Abs(got.Y-c.want.Y)+math.Abs(got.W-c.want.W)+math.Abs(got.H-c.want.H) > 0.1 {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
		if x, y := int(got.X+got.W/2), int(got.Y+got.H/2); h.Image().RGBAAt(x, y) == plain.RGBAAt(x, y) || h.Image().RGBAAt(x, y).G != 255 {
			t.Errorf("%s: %v is drawn", c.name, h.Image().RGBAAt(x, y))
		}
		s.screen = nil
		s.watcher()
		h.Advance(20 * time.Millisecond)
		if len(v.screen.surfaces) != 0 {
			t.Errorf("%s: it stays", c.name)
		}
	}
	// Two lines keep their distance when controls push them up.
	v.TextBottom = 100
	v.screen.of = &subtitle.Screen{Width: 400, Height: 200, Pictures: []subtitle.Picture{block(0, 150, 9, 10), block(0, 170, 9, 10)}}
	if r := v.layScreen(gfx.Rect{Y: 50, W: 400, H: 200}); r[1].Y+r[1].H != 200 || r[1].Y-r[0].Y != 20 {
		t.Errorf("two lines are at %v", r)
	}
}

func TestAccess(t *testing.T) {
	v := New(nil)
	v.Label = "Holiday film"
	h := widgettest.New(t, v, &widgettest.Options{Width: 100, Height: 80})
	h.Find(a11y.RoleImage, "Holiday film")
}
