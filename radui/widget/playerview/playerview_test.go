package playerview

import (
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/player"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

const clip = "../../../radlib/media/player/testdata/clip.mkv" // 3 s

type show struct {
	*widgettest.Harness
	t *testing.T
	w *PlayerView
	p *player.Player
}

func newShow(t *testing.T) *show {
	t.Parallel()
	p, err := player.OpenFile(clip, &player.Options{Audio: player.Off})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	w := New(p)
	w.View().AllowSleep = true
	h := widgettest.New(t, w, &widgettest.Options{Width: 640, Height: 360})
	h.Root().SetFocus(w)
	h.Advance(20 * time.Millisecond)
	return &show{h, t, w, p}
}

// until lets both clocks run until ok.
func (s *show) until(what string, ok func() bool) {
	s.t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); {
		if time.Now().After(end) {
			s.t.Fatalf("never came: %s", what)
		}
		time.Sleep(2 * time.Millisecond)
		s.Advance(2 * time.Millisecond)
	}
}

func (s *show) state(want player.State) {
	s.t.Helper()
	s.until(want.String(), func() bool { return s.p.State() == want })
	s.Advance(20 * time.Millisecond)
}

func (s *show) button(name string) *widgettest.Element {
	s.t.Helper()
	// The player tells of a change from a goroutine of its own.
	s.until("button "+name, func() bool { return len(s.FindAll(a11y.RoleButton, name)) > 0 })
	return s.Find(a11y.RoleButton, name)
}

func TestControls(t *testing.T) {
	s := newShow(t)
	s.p.SetLoop(true)
	s.Move(300, 100)
	s.button("Play").Click()
	s.state(player.Playing)
	s.button("Pause")
	s.Move(320, 100)
	s.Advance(2 * time.Second)
	if !s.w.ControlsShown() {
		t.Error("the controls go too early")
	}
	s.Advance(2 * time.Second)
	if s.w.ControlsShown() || s.Cursor() != window.CursorHidden {
		t.Errorf("the controls don't go: shown %v, cursor %v", s.w.ControlsShown(), s.Cursor())
	}
	if s.w.fade != 1 {
		t.Errorf("the bar has faded to %v", s.w.fade)
	}
	if s.w.view.TextBottom != 0 {
		t.Error("the subtitles don't move down")
	}
	s.Move(330, 100)
	s.Advance(time.Second)
	if !s.w.ControlsShown() || s.Cursor() == window.CursorHidden || s.w.fade != 0 {
		t.Error("the controls don't come back")
	}
	// The pointer on the controls keeps them.
	s.Move(320, 345)
	s.Advance(6 * time.Second)
	if !s.w.ControlsShown() {
		t.Error("the controls go from under the pointer")
	}
	// So does the keyboard's focus in them.
	s.Move(330, 100)
	s.Press(window.KeyTab, 0)
	s.Advance(6 * time.Second)
	if !s.w.ControlsShown() {
		t.Error("the controls go although the focus is in them")
	}
	s.Click(330, 100)
	s.state(player.Paused)
	s.Advance(6 * time.Second)
	if !s.w.ControlsShown() {
		t.Error("the controls go while it is paused")
	}
}

func TestKeys(t *testing.T) {
	s := newShow(t)
	var full []bool
	s.w.OnFullScreen = func(on bool) { full = append(full, on) }
	s.Press(window.KeyEnd, 0)
	s.until("the end", func() bool { return s.p.Position() == s.p.Duration() })
	s.Press(window.KeyLeft, 0)
	s.until("5 s back", func() bool { return s.p.Position() == 0 })
	s.Press(window.KeyDown, 0)
	s.Press(window.KeyDown, 0)
	if v := s.p.Volume(); math.Abs(v-0.9) > 1e-9 {
		t.Errorf("volume %v", v)
	}
	s.Press(window.KeyM, 0)
	if !s.p.Muted() {
		t.Error("it isn't muted")
	}
	s.Press(window.KeyF, 0)
	s.Press(window.KeyEscape, 0)
	s.DoubleClick(300, 100)
	if len(full) != 3 || !full[0] || full[1] || !full[2] {
		t.Errorf("full screen: %v", full)
	}
	s.Advance(20 * time.Millisecond)
	s.button("Leave full screen").Click()
	if len(full) != 4 || full[3] {
		t.Errorf("full screen: %v", full)
	}
	s.state(player.Paused)
}

func TestDrag(t *testing.T) {
	s := newShow(t)
	s.p.SetLoop(true)
	s.w.toggle()
	s.state(player.Playing)
	b := s.w.seek.WindowRect()
	y := b.Y + b.H/2
	x := func(f float64) float64 { return b.X + 60 + f*(b.W-120) }
	s.MouseDown(window.ButtonLeft, x(0.2), y)
	s.Move(x(0.22), y)
	s.state(player.Paused)
	s.button("Pause") // it goes on after
	for f := 0.25; f < 0.8; f += 0.05 {
		s.Move(x(f), y)
	}
	s.MouseUp(window.ButtonLeft, x(0.75), y)
	s.state(player.Playing)
	if at := s.p.Position(); at < 2*time.Second || at > 2900*time.Millisecond {
		t.Errorf("it goes on at %v", at)
	}
}

func TestSubtitles(t *testing.T) {
	s := newShow(t)
	if s.w.subtitles.Hidden() != true {
		t.Error("a button for subtitles that there aren't")
	}
	dark := s.Image()
	script, err := subtitle.Parse(strings.NewReader("1\n00:00:00,000 --> 00:00:02,000\nHello <i>you</i>\n\n2\n00:00:01,000 --> 00:00:03,000\nMore\n"))
	if err != nil {
		t.Fatal(err)
	}
	id := s.p.AddSubtitles(script, "", "en")
	s.until("the button", func() bool { return !s.w.subtitles.Hidden() })
	s.Press(window.KeyC, 0)
	if s.p.Track(media.KindSubtitle) != id {
		t.Fatal("C shows no subtitles")
	}
	s.until("the text", func() bool { return differ(dark, s.Image()) > 200 })
	s.button("Subtitles").Click()
	s.Advance(20 * time.Millisecond)
	s.Find(a11y.RoleCheckMenuItem, "Off")
}

func differ(a, b *image.RGBA) (n int) {
	for i := 0; i < len(a.Pix); i += 4 {
		if [4]byte(a.Pix[i:i+4]) != [4]byte(b.Pix[i:i+4]) {
			n++
		}
	}
	return n
}

func TestMenu(t *testing.T) {
	s := newShow(t)
	opened := false
	s.w.MoreItems = func() []*widget.MenuItem {
		return []*widget.MenuItem{{Label: "Open…", Action: func() { opened = true }}}
	}
	s.button("Playback settings").Click()
	s.Advance(300 * time.Millisecond)
	if s.w.menus != 1 {
		t.Errorf("%d menus are open", s.w.menus)
	}
	s.Find(a11y.RoleMenuItem, "Open…").Click()
	s.Advance(300 * time.Millisecond)
	if !opened || s.w.menus != 0 {
		t.Errorf("opened %v, %d menus are open", opened, s.w.menus)
	}
	for _, it := range s.w.items()[0].Submenu {
		if it.Label == "1.5×" {
			it.Action()
		}
	}
	if s.p.Speed() != 1.5 {
		t.Errorf("speed %v", s.p.Speed())
	}
	s.w.SetPlayer(nil)
	s.Advance(20 * time.Millisecond)
	s.Press(window.KeySpace, 0)
	s.Click(300, 100)
	s.w.toggle()
}
