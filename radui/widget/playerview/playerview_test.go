package playerview

import (
	"bytes"
	"errors"
	"image"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/demux"
	"git.radon.win/radon/radgo/radlib/media/matroska"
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
	return showOf(t, p)
}

func showOf(t *testing.T, p *player.Player) *show {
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

// broadcast is the clip as a live stream that has the seconds 10 to 13 of it.
type broadcast struct {
	*matroska.Reader
}

func (b broadcast) Window() (from, to time.Duration) { return 10 * time.Second, 12 * time.Second }
func (b broadcast) Begin() time.Duration             { return 12 * time.Second }
func (b broadcast) Duration() time.Duration          { return 0 }

func (b broadcast) Tracks() []media.Track {
	t := slices.Clone(b.Reader.Tracks())
	for i := range t {
		t[i].Duration = 0
	}
	return t
}

func (b broadcast) ReadPacket() (media.Packet, error) {
	p, err := b.Reader.ReadPacket()
	t := media.FromDuration(10*time.Second, b.Reader.Tracks()[max(p.Track, 1)-1].Timescale)
	p.PTS, p.DTS = p.PTS+t, p.DTS+t
	return p, err
}

func (b broadcast) Seek(track int, t time.Duration) error {
	return b.Reader.Seek(track, t-10*time.Second)
}

// The seek bar of a live stream is what its server has.
func TestLive(t *testing.T) {
	f, err := os.Open(clip)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	d, err := matroska.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	p, err := player.New(broadcast{d}, &player.Options{Audio: player.Off})
	if err != nil {
		t.Fatal(err)
	}
	s := showOf(t, p)
	bar := s.w.seek
	if bar.Duration() != 2*time.Second || bar.Position() != 2*time.Second || bar.Disabled() {
		t.Errorf("the seek bar is at %v of %v", bar.Position(), bar.Duration())
	}
	at := func(want time.Duration) {
		t.Helper()
		s.until(want.String(), func() bool { return s.p.Position() == want && bar.Position() == want-10*time.Second })
	}
	s.Press(window.KeyHome, 0)
	at(10 * time.Second)
	s.Press(window.KeyEnd, 0)
	at(12 * time.Second)
	b := bar.WindowRect()
	s.Click(b.X+b.W/2, b.Y+b.H/2)
	s.until("the middle", func() bool { return s.p.Position() > 10800*time.Millisecond && s.p.Position() < 11200*time.Millisecond })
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

// A screen reader finds the player by a name, and hears what a key has done,
// which shows only in the controls.
func TestSpoken(t *testing.T) {
	s := newShow(t)
	var said []string
	s.w.speak = func(text string) { said = append(said, text) }
	hear := func(want string) {
		t.Helper()
		if len(said) == 0 || said[len(said)-1] != want {
			t.Errorf("said %q, want %q", said, want)
		}
		said = nil
	}
	n := s.Find(a11y.RoleGroup, "Video player")
	if d := n.Description(); d != s.p.Title() {
		t.Errorf("described as %q", d)
	}
	s.Press(window.KeyEnd, 0)
	hear("0:03 / 0:03")
	s.Press(window.KeyHome, 0)
	hear("0:00 / 0:03")
	s.Press(window.KeyDown, 0)
	hear("Volume 95%")
	s.Press(window.KeyM, 0)
	hear("Mute")
	s.Press(window.KeyM, 0)
	hear("Unmute")
	s.Press(window.KeyC, 0) // there are no subtitles to speak of
	if len(said) != 0 {
		t.Errorf("said %q", said)
	}
	script, err := subtitle.Parse(strings.NewReader("1\n00:00:00,000 --> 00:00:02,000\nHello\n"))
	if err != nil {
		t.Fatal(err)
	}
	s.p.AddSubtitles(script, "", "en")
	s.until("the button", func() bool { return !s.w.subtitles.Hidden() })
	s.Press(window.KeyC, 0)
	hear("Subtitles: English")
	s.Press(window.KeyC, 0)
	hear("Subtitles: Off")
}

// Controls that have faded away come back with the focus, and the position
// is kept up to date behind them, for a screen reader that asks.
func TestFocusShows(t *testing.T) {
	s := newShow(t)
	s.p.SetLoop(true)
	s.Move(300, 100)
	s.button("Play").Click()
	s.state(player.Playing)
	s.Root().SetFocus(s.w)
	s.Move(310, 100)
	s.Advance(4 * time.Second)
	if s.w.ControlsShown() {
		t.Fatal("the controls stay")
	}
	s.p.Seek(2 * time.Second)
	s.until("the position", func() bool {
		s.Advance(100 * time.Millisecond)
		return s.w.seek.Position() >= 2*time.Second
	})
	if s.w.ControlsShown() {
		t.Fatal("a seek of the program brings the controls")
	}
	s.Press(window.KeyTab, 0)
	s.Advance(6 * time.Second)
	if !s.w.ControlsShown() || !s.w.seek.Focused() {
		t.Errorf("controls shown %v, seek bar focused %v", s.w.ControlsShown(), s.w.seek.Focused())
	}
}

// failing is a file that can no longer be read after its first packets.
type failing struct {
	media.Demuxer
	left int
}

func (f *failing) ReadPacket() (media.Packet, error) {
	if f.left--; f.left < 0 {
		return media.Packet{}, errors.New("the disk is gone")
	}
	return f.Demuxer.ReadPacket()
}

func TestSpokenFailure(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(clip)
	if err != nil {
		t.Fatal(err)
	}
	file, err := demux.Open(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	p, err := player.New(&failing{file, 20}, &player.Options{Audio: player.Off})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	w := New(p)
	w.View().AllowSleep = true
	var said []string
	w.speak = func(text string) { said = append(said, text) }
	h := widgettest.New(t, w, &widgettest.Options{Width: 640, Height: 360})
	s := &show{h, t, w, p}
	p.Play()
	s.state(player.Failed)
	s.until("the reason", func() bool { return len(said) > 0 })
	s.Advance(time.Second)
	if len(said) != 1 || said[0] != p.Err().Error() {
		t.Errorf("said %q, want %q once", said, p.Err())
	}
	if d := s.Find(a11y.RoleGroup, "Video player").Description(); d != p.Err().Error() {
		t.Errorf("described as %q", d)
	}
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
