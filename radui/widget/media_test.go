package widget

import (
	"math"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// mediaTip returns the text of the live tooltip bubble, or "".
func mediaTip(r *Root) string {
	if r.tipLayer == nil {
		return ""
	}
	if t, ok := r.tipLayer.Widget.(*tooltip); ok {
		return t.text
	}
	return ""
}

// mediaTrackX is the window x of position d on s's track.
func mediaTrackX(s *SeekBar, d time.Duration) float64 {
	return s.WindowRect().X + s.xOf(d)
}

func mediaCenterY(w Widget) float64 {
	wr := w.WidgetBase().WindowRect()
	return wr.Y + wr.H/2
}

func TestMediaTime(t *testing.T) {
	for _, c := range []struct {
		d     time.Duration
		hours bool
		want  string
	}{
		{0, false, "0:00"},
		{999 * time.Millisecond, false, "0:00"},
		{83 * time.Second, false, "1:23"},
		{10*time.Minute + 5*time.Second, false, "10:05"},
		{time.Hour + 2*time.Minute + 3*time.Second, false, "1:02:03"},
		{83 * time.Second, true, "0:01:23"},
		{-5 * time.Second, false, "0:00"},
		{100 * time.Hour, false, "100:00:00"},
	} {
		if got := mediaTime(c.d, c.hours); got != c.want {
			t.Errorf("mediaTime(%v, %v) = %q, want %q", c.d, c.hours, got, c.want)
		}
	}
}

func TestMediaSeekBarLabelsAndClamp(t *testing.T) {
	s := NewSeekBar(4*time.Minute, nil)
	s.SetPosition(83*time.Second + 600*time.Millisecond)
	if s.elapsedText() != "1:23" || s.remainingText() != "-2:37" {
		t.Errorf("labels %q %q", s.elapsedText(), s.remainingText())
	}
	s.SetPosition(time.Hour)
	if s.Position() != 4*time.Minute || s.remainingText() != "-0:00" {
		t.Errorf("clamped to %v, %q", s.Position(), s.remainingText())
	}
	s.SetDuration(time.Minute)
	if s.Position() != time.Minute {
		t.Errorf("SetDuration left position at %v", s.Position())
	}
	s.SetBuffered(2*time.Minute, 10*time.Second)
	if a, b := s.Buffered(); a != 10*time.Second || b != time.Minute {
		t.Errorf("buffered %v..%v", a, b)
	}
	s.SetDuration(-time.Second)
	if s.Duration() != 0 || s.Position() != 0 || s.remainingText() != "" {
		t.Errorf("negative duration: %v %v %q", s.Duration(), s.Position(), s.remainingText())
	}
	long := NewSeekBar(2*time.Hour, nil)
	long.SetPosition(5 * time.Second)
	if long.elapsedText() != "0:00:05" || long.remainingText() != "-1:59:55" {
		t.Errorf("hour labels %q %q", long.elapsedText(), long.remainingText())
	}
}

func TestMediaSeekBarPointer(t *testing.T) {
	var got []time.Duration
	s := NewSeekBar(100*time.Second, func(d time.Duration) { got = append(got, d) })
	r, _ := newTestRoot(t, 500, 100, Column(s).WithPadding(Pad(20)))
	y := mediaCenterY(s)

	click(r, mediaTrackX(s, 50*time.Second), y)
	if s.Position() < 49*time.Second || s.Position() > 51*time.Second || len(got) != 1 {
		t.Fatalf("click seeked to %v, OnSeek %v", s.Position(), got)
	}

	// Drag from the knob: the player's position reports are ignored
	// meanwhile.
	kx := mediaTrackX(s, s.Position())
	move(r, kx, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: kx, Y: y})
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: mediaTrackX(s, 75*time.Second), Y: y})
	at := s.Position()
	s.SetPosition(10 * time.Second)
	if s.Position() != at {
		t.Errorf("SetPosition moved the knob during a drag to %v", s.Position())
	}
	if tip := mediaTip(r); tip != mediaTime(at, false) {
		t.Errorf("drag bubble %q, want %q", tip, mediaTime(at, false))
	}
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: mediaTrackX(s, 75*time.Second), Y: y})
	if at < 74*time.Second || at > 76*time.Second {
		t.Errorf("dragged to %v", at)
	}
	s.SetPosition(10 * time.Second)
	if s.Position() != 10*time.Second {
		t.Errorf("SetPosition after the drag: %v", s.Position())
	}

	// A press on a time label does nothing.
	n := len(got)
	click(r, s.WindowRect().X+2, y)
	if len(got) != n || s.Position() != 10*time.Second {
		t.Errorf("press on the label seeked to %v", s.Position())
	}
}

func TestMediaSeekBarHoverTime(t *testing.T) {
	s := NewSeekBar(100*time.Second, nil)
	other := NewLabel("x")
	r, _ := newTestRoot(t, 500, 200, Column(s, other).WithPadding(Pad(40)))
	y := mediaCenterY(s)
	move(r, mediaTrackX(s, 30*time.Second), y)
	if tip := mediaTip(r); tip != "0:30" {
		t.Fatalf("hover bubble %q", tip)
	}
	move(r, mediaTrackX(s, 60*time.Second), y)
	if tip := mediaTip(r); tip != "1:00" {
		t.Errorf("moved bubble %q", tip)
	}
	r.Layout()
	tw := r.tipLayer.Widget.WidgetBase().WindowRect()
	if math.Abs(tw.X+tw.W/2-mediaTrackX(s, 60*time.Second)) > 1 || tw.Y+tw.H > s.WindowRect().Y {
		t.Errorf("bubble at %v, bar at %v", tw, s.WindowRect())
	}
	move(r, other.WindowRect().X+2, mediaCenterY(other))
	if r.tipLayer != nil {
		t.Errorf("bubble still shown after leaving: %q", mediaTip(r))
	}
	// Unknown duration: no bubble.
	s.SetDuration(0)
	move(r, mediaTrackX(s, 0)+50, y)
	if r.tipLayer != nil {
		t.Errorf("bubble for a live stream: %q", mediaTip(r))
	}
}

func TestMediaSeekBarKeys(t *testing.T) {
	var calls int
	s := NewSeekBar(100*time.Second, func(time.Duration) { calls++ })
	r, _ := newTestRoot(t, 500, 100, Column(s))
	r.SetFocus(s)
	for _, c := range []struct {
		k    window.Key
		want time.Duration
	}{
		{window.KeyRight, 5 * time.Second},
		{window.KeyUp, 10 * time.Second},
		{window.KeyLeft, 5 * time.Second},
		{window.KeyPageUp, 15 * time.Second},
		{window.KeyPageDown, 5 * time.Second},
		{window.KeyDown, 0},
		{window.KeyDown, 0},
		{window.KeyEnd, 100 * time.Second},
		{window.KeyHome, 0},
	} {
		press(r, c.k, 0)
		if s.Position() != c.want {
			t.Errorf("after %v: %v, want %v", c.k, s.Position(), c.want)
		}
	}
	if calls != 8 { // the second Down changed nothing
		t.Errorf("OnSeek called %d times", calls)
	}
	s.Step = 30 * time.Second
	press(r, window.KeyRight, 0)
	if s.Position() != 30*time.Second {
		t.Errorf("Step 30s: %v", s.Position())
	}
	// Right to left: still left to right.
	r.Content().WidgetBase().SetDirection(DirRTL)
	press(r, window.KeyRight, 0)
	if s.Position() != time.Minute || s.Direction() != DirLTR {
		t.Errorf("RTL window: %v, %v", s.Position(), s.Direction())
	}
	s.SetDuration(0)
	if press(r, window.KeyRight, 0); s.Position() != 0 {
		t.Errorf("unknown duration seeked to %v", s.Position())
	}
}

func TestMediaSeekBarAccess(t *testing.T) {
	s := NewSeekBar(4*time.Minute+56*time.Second, nil)
	s.SetPosition(83 * time.Second)
	r, _ := newTestRoot(t, 500, 100, Column(s))
	tr := r.AccessTree("Player")
	n := find(tr, a11y.RoleSlider, "Playback position")
	if n == nil || n.Value == nil {
		t.Fatalf("no seek bar node\n%s", dump(tr))
	}
	if v := *n.Value; v.Now != 83 || v.Max != 296 || v.Step != 5 || v.Text != "1:23 / 4:56" {
		t.Errorf("value %+v", v)
	}
	for _, c := range []struct {
		req  a11y.Request
		want time.Duration
	}{
		{a11y.Request{Node: n.ID, Kind: a11y.SetValue, Number: 120.5}, 120*time.Second + 500*time.Millisecond},
		{a11y.Request{Node: n.ID, Kind: a11y.SetValue, Number: math.NaN()}, 120*time.Second + 500*time.Millisecond},
		{a11y.Request{Node: n.ID, Kind: a11y.SetValue, Number: 1e300}, 296 * time.Second},
		{a11y.Request{Node: n.ID, Kind: a11y.SetValue, Number: math.Inf(-1)}, 0},
		{a11y.Request{Node: n.ID, Kind: a11y.DoAction, Action: a11y.Increment}, 5 * time.Second},
	} {
		r.HandleAccess(c.req)
		if s.Position() != c.want {
			t.Errorf("%+v: %v, want %v", c.req, s.Position(), c.want)
		}
	}
	r.SetStrings(Strings{PlaybackPosition: "Wiedergabeposition"})
	if find(r.AccessTree("Player"), a11y.RoleSlider, "Wiedergabeposition") == nil {
		t.Error("name did not follow SetStrings")
	}
	s.SetLabel("Episode position")
	if find(r.AccessTree("Player"), a11y.RoleSlider, "Episode position") == nil {
		t.Error("Label did not win over Strings")
	}
}

func TestMediaSeekBarPaint(t *testing.T) {
	s := NewSeekBar(100*time.Second, nil)
	s.SetPosition(50 * time.Second)
	s.SetBuffered(0, 80*time.Second)
	r, h := newTestRoot(t, 400, 60, Column(s).WithPadding(Pad(10)))
	fb := h.Framebuffer()
	r.Paint(fb)
	snapshot(t, r, "media-seekbar")
	y := int(mediaCenterY(s))
	px := func(d time.Duration) gfx.Color {
		x := int(mediaTrackX(s, d))
		i := y*fb.Stride + x*4
		return gfx.RGBA(fb.Pix[i+2], fb.Pix[i+1], fb.Pix[i], fb.Pix[i+3]) // BGRA
	}
	th := r.Theme()
	played, buffered, rest := px(25*time.Second), px(65*time.Second), px(90*time.Second)
	if played != th.Accent {
		t.Errorf("played part %v, want accent %v", played, th.Accent)
	}
	if buffered == rest || buffered == played {
		t.Errorf("buffered part %v not distinct (played %v, rest %v)", buffered, played, rest)
	}
}

func TestMediaVolumeControl(t *testing.T) {
	type change struct {
		v     float64
		muted bool
	}
	var got []change
	v := NewVolumeControl(0.8, func(vol float64, m bool) { got = append(got, change{vol, m}) })
	r, _ := newTestRoot(t, 400, 100, Column(v))
	tr := r.AccessTree("Player")
	b := find(tr, a11y.RoleButton, "Mute")
	sn := find(tr, a11y.RoleSlider, "Volume")
	if b == nil || sn == nil || sn.Value.Now != 80 {
		t.Fatalf("nodes button %v slider %+v\n%s", b, sn, dump(tr))
	}
	r.HandleAccess(a11y.Request{Node: b.ID, Kind: a11y.DoAction, Action: a11y.Click})
	if !v.Muted() || v.Volume() != 0.8 || len(got) != 1 || got[0] != (change{0.8, true}) {
		t.Errorf("after mute: %v %v %v", v.Muted(), v.Volume(), got)
	}
	tr = r.AccessTree("Player")
	if find(tr, a11y.RoleButton, "Unmute") == nil {
		t.Errorf("muted button not named Unmute\n%s", dump(tr))
	}
	// Moving the slider unmutes.
	r.HandleAccess(a11y.Request{Node: sn.ID, Kind: a11y.SetValue, Number: 30})
	if v.Muted() || math.Abs(v.Volume()-0.3) > 1e-9 || len(got) != 2 || got[1].muted {
		t.Errorf("after slide: %v %v %v", v.Muted(), v.Volume(), got)
	}
	// Setters do not call OnChange.
	v.SetMuted(true)
	v.SetVolume(2)
	v.SetVolume(math.NaN())
	if len(got) != 2 || v.Volume() != 0 || !v.Muted() {
		t.Errorf("setters: %v %v %v", got, v.Volume(), v.Muted())
	}
	r.SetStrings(Strings{Unmute: "Ton an", Volume: "Lautstärke"})
	tr = r.AccessTree("Player")
	if find(tr, a11y.RoleButton, "Ton an") == nil || find(tr, a11y.RoleSlider, "Lautstärke") == nil {
		t.Errorf("names did not follow SetStrings\n%s", dump(tr))
	}
}

func TestMediaTransportControls(t *testing.T) {
	var plays []bool
	var prev, next int
	tc := NewTransportControls(func(p bool) { plays = append(plays, p) })
	tc.OnPrevious = func() { prev++ }
	tc.OnNext = func() { next++ }
	r, _ := newTestRoot(t, 400, 100, Column(tc))
	tc.PlayButton().Click()
	if !tc.Playing() || len(plays) != 1 || !plays[0] {
		t.Fatalf("play click: %v %v", tc.Playing(), plays)
	}
	tr := r.AccessTree("Player")
	if find(tr, a11y.RoleButton, "Pause") == nil || find(tr, a11y.RoleButton, "Play") != nil {
		t.Errorf("playing names\n%s", dump(tr))
	}
	if tc.PlayButton().Tooltip != "Pause" {
		t.Errorf("tooltip %q", tc.PlayButton().Tooltip)
	}
	tc.SetPlaying(false)
	if len(plays) != 1 || find(r.AccessTree("Player"), a11y.RoleButton, "Play") == nil {
		t.Errorf("SetPlaying(false): %v", plays)
	}
	tc.PreviousButton().Click()
	tc.NextButton().Click()
	tc.NextButton().Click()
	if prev != 1 || next != 2 {
		t.Errorf("prev %d next %d", prev, next)
	}
	// Previous stays at the left in a right-to-left window.
	r.Content().WidgetBase().SetDirection(DirRTL)
	r.Layout()
	if tc.PreviousButton().WindowRect().X >= tc.NextButton().WindowRect().X {
		t.Error("Previous is right of Next in a right-to-left window")
	}
	r.SetStrings(Strings{PreviousTrack: "Zurück", NextTrack: "Weiter", Play: "Abspielen"})
	tr = r.AccessTree("Player")
	for _, n := range []string{"Zurück", "Weiter", "Abspielen"} {
		if find(tr, a11y.RoleButton, n) == nil {
			t.Errorf("no button %q after SetStrings\n%s", n, dump(tr))
		}
	}
}

func TestMediaSeekBarDurationClampsBuffered(t *testing.T) {
	s := NewSeekBar(2*time.Minute, nil)
	s.SetBuffered(0, 90*time.Second)
	s.SetDuration(50 * time.Second)
	if a, b := s.Buffered(); a < 0 || b > 50*time.Second || a > b {
		t.Errorf("buffered %v..%v after SetDuration(50s), want within 0..50s", a, b)
	}
}

// Without a duration there is nowhere to seek to (radgo #257).
func TestSeekBarRefusesValue(t *testing.T) {
	s := NewSeekBar(0, nil)
	r, _ := newTestRoot(t, 300, 40, s)
	for _, d := range []time.Duration{0, time.Minute} {
		s.SetDuration(d)
		for _, n := range r.AccessTree("Demo").Nodes {
			if n.Value != nil && n.Refuses.Has(a11y.SetValue) != (d == 0) {
				t.Errorf("duration %v: refuses %b", d, n.Refuses)
			}
		}
	}
}

// The position that a player moves on is not told to screen readers, which
// would speak it all the time the bar has the focus; the user's steps are.
func TestSeekBarQuiet(t *testing.T) {
	bar := NewSeekBar(time.Minute, nil)
	r, _ := newTestRoot(t, 300, 40, bar)
	check := func(what string, now float64, quiet bool) {
		t.Helper()
		for _, n := range r.AccessTree("Demo").Nodes {
			if n.Value != nil {
				if n.Value.Now != now || n.Value.Quiet != quiet {
					t.Errorf("%s: at %v, quiet %v; want %v, %v", what, n.Value.Now, n.Value.Quiet, now, quiet)
				}
				return
			}
		}
		t.Fatal("no value")
	}
	bar.SetPosition(10 * time.Second)
	check("the player", 10, true)
	step := func() {
		for id, n := range r.AccessTree("Demo").Nodes {
			if n.Value != nil {
				r.HandleAccess(a11y.Request{Node: id, Kind: a11y.DoAction, Action: a11y.Increment})
			}
		}
	}
	step()
	at := bar.Position()
	check("a step", at.Seconds(), false)
	bar.SetPosition(20 * time.Second)
	check("the player after it", 20, true)
	step()
	// The player moves on before the tree is built: still a step of the user.
	bar.SetPosition(30 * time.Second)
	check("a step that the player overtook", 30, false)
}
