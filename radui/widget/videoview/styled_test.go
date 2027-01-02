package videoview

import (
	"fmt"
	"image/color"
	"os"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media/player"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

var _ StyledSubtitler = (*player.Player)(nil)

// signs is a source with an ASS script.
type signs struct {
	*slides
	script *subtitle.Script
	late   time.Duration // what the clock is behind the frames
	clock  bool          // it has Position
	fonts  chan struct{} // SubtitleFonts waits for it
}

func (s *signs) now() time.Duration {
	if !s.run {
		return time.Duration(s.n) * s.step
	}
	return s.h.Now().Sub(s.start)
}

func (s *signs) Cues() ([]subtitle.Cue, time.Duration) {
	if !s.run {
		return s.script.At(s.now()), 0
	}
	return s.script.At(s.now() - s.late), time.Second
}

func (s *signs) CuesAt(t time.Duration) []subtitle.Cue { return s.script.At(t) }

func (s *signs) SubtitleFonts() []subtitle.Font {
	if s.fonts != nil {
		<-s.fonts
	}
	b, err := os.ReadFile("../../../radlib/media/subtitle/ass/testdata/sans-bold.ttf")
	if err != nil {
		panic(err)
	}
	return []subtitle.Font{{Data: b}}
}

type clocked struct{ *signs }

func (s clocked) Position() time.Duration { return s.now() - s.late }

// script makes one of events such as "0:00:00.00,0:00:01.00,text".
func script(t *testing.T, events ...string) *subtitle.Script {
	b := "[Script Info]\nPlayResX: 320\nPlayResY: 160\n[V4+ Styles]\nFormat: Name, Alignment, MarginV\nStyle: Default, 2, 10\n" +
		"[Events]\nFormat: Start, End, Text\n"
	for _, e := range events {
		b += "Dialogue: " + e + "\n"
	}
	s, err := subtitle.Parse(strings.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func openSigns(t *testing.T, s *signs) (*widgettest.Harness, *View) {
	v := New(nil)
	v.AllowSleep = true
	h := widgettest.New(t, v, &widgettest.Options{Width: 80, Height: 80}) // the picture is 80 by 40, from y 20 on
	s.h, s.start, s.w, s.hh = h, h.Now(), 32, 16
	if s.clock {
		v.SetSource(clocked{s})
	} else {
		v.SetSource(s)
	}
	settle(h, v)
	return h, v
}

// settle waits for the subtitles, which are drawn in real time.
func settle(h *widgettest.Harness, v *View) {
	h.Advance(17 * time.Millisecond)
	for range 1000 {
		v.styled.mu.Lock()
		busy := v.styled.busy
		v.styled.mu.Unlock()
		if !busy {
			break
		}
		time.Sleep(time.Millisecond)
	}
	h.Advance(time.Millisecond)
}

const (
	red   = `{\an7\pos(0,0)\p1\bord0\shad0\c&H0000FF&}m 0 0 l 40 0 40 40 0 40`
	green = `{\an7\pos(280,120)\p1\bord0\shad0\c&H00FF00&}m 0 0 l 40 0 40 40 0 40`
)

func TestStyled(t *testing.T) {
	s := &signs{slides: &slides{step: 40 * time.Millisecond}}
	s.script = script(t, "0:00:00.00,0:00:01.00,"+red, "0:00:01.00,0:00:02.00,"+green)
	h, v := openSigns(t, s)
	if len(v.texts.cues) != 0 {
		t.Error("the script is shown as plain text too")
	}
	if c := h.Pixel(5, 25); c.R < 250 || c.G > 5 {
		t.Errorf("the upper left corner is %v", c)
	}
	if a, b := h.Pixel(12, 25), h.Pixel(5, 32); a.R != a.G || b.R != b.G {
		t.Errorf("beside the sign %v, below it %v", a, b)
	}
	// A seek while it stands still.
	s.n = 30
	s.cur.Release()
	s.cur = nil
	s.watcher()
	settle(h, v)
	if a, b := h.Pixel(5, 25), h.Pixel(75, 55); a.R != a.G || b.G < 250 || b.R > 5 {
		t.Errorf("after the seek the corners are %v and %v", a, b)
	}
	v.SetSource(nil)
	h.Advance(20 * time.Millisecond)
	if c := h.Pixel(75, 55); c.G > 5 {
		t.Errorf("without a source there is %v", c)
	}
}

// Signs are made for frames: the picture of one must not have those of another,
// though the clock may be a little behind.
func TestStyledFollowsFrames(t *testing.T) {
	s := &signs{slides: &slides{step: 40 * time.Millisecond}, late: 3 * time.Millisecond, clock: true}
	var events []string
	stamp := func(n int) string { return fmt.Sprintf("0:00:0%d.%02d", n*4/100, n*4%100) }
	for n := range 20 {
		events = append(events, stamp(n)+","+stamp(n+1)+","+[2]string{red, green}[n%2])
	}
	s.script = script(t, events...)
	h, v := openSigns(t, s)
	s.play(true)
	for range 18 {
		h.Advance(22 * time.Millisecond)
		settle(h, v)
		n := s.n
		a, b := h.Pixel(5, 25), h.Pixel(75, 55)
		if n%2 == 0 && (a.R < 250 || b.G > 200) || n%2 == 1 && (b.G < 250 || a.R > a.G) {
			t.Errorf("frame %d has the corners %v and %v", n, a, b)
		}
	}
}

// Over a picture that stays, the clock moves them.
func TestStyledOverStill(t *testing.T) {
	s := &signs{slides: &slides{step: time.Hour}, clock: true}
	s.script = script(t, `0:00:00.00,0:00:02.00,{\move(0,0,280,0)\an7\p1\bord0\shad0\c&H0000FF&}m 0 0 l 40 0 40 40 0 40`)
	h, v := openSigns(t, s)
	s.play(true)
	at := func() int {
		for x := range 80 {
			if c := h.Pixel(float64(x), 25); c.R > 200 && c.G < 120 {
				return x
			}
		}
		return -1
	}
	last := at()
	if last != 0 {
		t.Fatalf("it begins at %d", last)
	}
	for range 4 {
		for range 20 {
			settle(h, v)
		}
		if x := at(); x <= last {
			t.Errorf("it went from %d to %d", last, x)
		} else {
			last = x
		}
	}
	s.play(false)
	h.Advance(time.Second)
	asked := s.asked
	h.Advance(time.Second)
	if s.asked > asked+1 {
		t.Errorf("it asks %d times a second in a pause", s.asked-asked)
	}
}

// The window doesn't wait for what takes long.
func TestStyledSlow(t *testing.T) {
	s := &signs{slides: &slides{step: 40 * time.Millisecond}, fonts: make(chan struct{})}
	s.script = script(t, "0:00:00.00,0:00:01.00,"+red)
	v := New(nil)
	v.AllowSleep = true
	h := widgettest.New(t, v, &widgettest.Options{Width: 80, Height: 80})
	s.h, s.start, s.w, s.hh = h, h.Now(), 32, 16
	v.SetSource(s)
	h.Advance(20 * time.Millisecond) // would hang
	if c := h.Pixel(60, 50); c.R == 0 {
		t.Error("no picture")
	}
	if c := h.Pixel(5, 25); c.R != c.G {
		t.Errorf("a sign already: %v", c)
	}
	close(s.fonts)
	settle(h, v)
	if c := h.Pixel(5, 25); c.R < 250 || c.G > 5 {
		t.Errorf("the sign's place is %v", c)
	}
}

func TestStyledRoom(t *testing.T) {
	s := &signs{slides: &slides{step: time.Hour}}
	s.script = script(t, `0:00:00.00,0:00:02.00,{\bord0\shad0\c&H0000FF&\fnDejaVu Sans\fs40}HHH`)
	h, v := openSigns(t, s)
	foot := func() int {
		img := h.Image()
		for y := 79; y >= 0; y-- {
			for x := range img.Rect.Dx() {
				if c := img.RGBAAt(x, y); int(c.R) > int(c.G)+60 {
					return y
				}
			}
		}
		return -1
	}
	was := foot()
	if was < 50 || was > 57 {
		t.Errorf("its foot is at %d", was)
	}
	v.TextBottom = 40 // 20 of them are below the picture
	v.Invalidate()
	settle(h, v)
	if y := foot(); y != was-20 {
		t.Errorf("above the controls its foot is at %d, before at %d", y, was)
	}
	h.Resize(160, 80)
	v.TextBottom = 0
	v.Invalidate()
	settle(h, v)
	if y := foot(); y < 2*(was-20)-2 || y > 2*(was-20)+3 {
		t.Errorf("at twice the size its foot is at %d, before at %d", y, was)
	}
}

// The file has an ASS track and its font.
func TestStyledPlayer(t *testing.T) {
	p, err := player.OpenFile("../../../radlib/media/matroska/testdata/styled.mkv", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	v := New(nil)
	v.AllowSleep = true
	h := widgettest.New(t, v, &widgettest.Options{Width: 640, Height: 360})
	for _, tr := range p.Tracks() {
		if tr.Kind.String() == "subtitle" {
			if err := p.SetTrack(tr.Kind, tr.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	v.SetSource(p)
	count := func(is func(c color.RGBA) bool) (n int) {
		img := h.Image()
		for y := 180; y < 360; y += 2 {
			for x := 0; x < 640; x += 2 {
				if is(img.RGBAAt(x, y)) {
					n++
				}
			}
		}
		return n
	}
	n := 0
	for range 500 {
		settle(h, v)
		if n = count(func(c color.RGBA) bool { return c.R > 200 && c.B < 60 }); n > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if n < 300 || n > 5000 {
		t.Errorf("%d red points of text", n)
	}
}
