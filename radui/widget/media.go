package widget

import (
	"math"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget/internal/icons"
	"git.radon.win/radon/radgo/radui/window"
)

var (
	playIcon       = fromIcons(icons.Play)
	pauseIcon      = fromIcons(icons.Pause)
	prevIcon       = fromIcons(icons.SkipPrevious)
	nextIcon       = fromIcons(icons.SkipNext)
	volumeIcon     = fromIcons(icons.Volume)
	volumeLowIcon  = fromIcons(icons.VolumeLow)
	volumeMuteIcon = fromIcons(icons.VolumeMute)
)

// seekDefaultStep is how far a SeekBar's arrow keys move by default.
const seekDefaultStep = 5 * time.Second

// SeekBar shows and sets the position in a piece of media: a track
// with the elapsed time at its start and the time remaining (as
// "-1:23") at its end. The part already loaded (SetBuffered) shows as a
// lighter band under the played part. Resting the pointer on the track
// shows the time under it in a bubble; clicking or dragging seeks
// there. Left and Right (also Down and Up) step back and forward by
// Step, Page Down and Page Up by a tenth of the duration, Home and End
// go to the start and the end, and the scroll wheel steps while the bar
// has the focus.
//
// Times read m:ss, or h:mm:ss when the duration is an hour or more. A
// duration of 0 means it is not known (a live stream): the bar shows
// the elapsed time only and cannot seek.
//
// Time goes left to right in every locale, so NewSeekBar pins the bar
// to DirLTR (see Base.SetDirection), as media players do on every
// platform.
//
// Its accessible name is Strings.PlaybackPosition unless Base.Label is
// set; its value is the position in seconds and reads as "1:23 / 4:56".
//
// Make one with NewSeekBar; a SeekBar literal is not focusable.
type SeekBar struct {
	Base
	// OnSeek, if set, is called with the position the user picked: on
	// a click, a key, an assistive technology request, and at each
	// step of a drag. SetPosition does not call it.
	OnSeek func(pos time.Duration)
	// Step is how far the arrow keys move; 0 means 5 seconds.
	Step time.Duration

	pos, dur         time.Duration
	bufStart, bufEnd time.Duration
	marks            []time.Duration
	dragOff          float64
	stepped          bool                    // the user moved pos since Access last looked
	face             *text.Face              // the face the time width was measured in
	timeW            float64                 // the width kept for each time label
	bound            bindSlot[time.Duration] // BindPosition
}

// NewSeekBar returns a bar over a piece of media duration long, at the
// start. onSeek may be nil.
func NewSeekBar(duration time.Duration, onSeek func(pos time.Duration)) *SeekBar {
	s := &SeekBar{OnSeek: onSeek, dur: max(duration, 0)}
	s.SetFocusable(true)
	s.SetDirection(DirLTR)
	return s
}

// Position returns the position shown.
func (s *SeekBar) Position() time.Duration { return s.pos }

// SetPosition shows pos, clamped to the duration, without calling
// OnSeek. While the user drags the knob it does nothing, so a player
// that reports its position many times a second does not pull the
// knob from under the pointer.
func (s *SeekBar) SetPosition(pos time.Duration) {
	if s.pressed {
		return
	}
	s.setPos(pos)
}

func (s *SeekBar) setPos(pos time.Duration) bool {
	pos = s.clampPos(pos)
	if pos == s.pos {
		return false
	}
	s.pos = pos
	s.Invalidate()
	return true
}

func (s *SeekBar) clampPos(pos time.Duration) time.Duration {
	return min(max(pos, 0), max(s.dur, 0))
}

// BindPosition keeps the position and v in step until unbind: the bar
// shows v's position now and whenever it changes (as SetPosition:
// clamped, and not while the user drags the knob), and the user's
// seeks set v before OnSeek is called. A player that reports its
// position from another goroutine sets v with Value.PostSet. Binding
// again (or BindPosition(nil)) ends the previous binding. See Bind.
func (s *SeekBar) BindPosition(v *Value[time.Duration]) (unbind func()) {
	return s.bound.bind(v, s.SetPosition)
}

// Duration returns the length of the media; 0 when it is not known.
func (s *SeekBar) Duration() time.Duration { return s.dur }

// SetDuration sets the length of the media (a negative one is taken as
// 0, not known) and clamps the position and the buffered part to it.
func (s *SeekBar) SetDuration(d time.Duration) {
	d = max(d, 0)
	if d == s.dur {
		return
	}
	s.dur = d
	s.pos = s.clampPos(s.pos)
	s.bufStart, s.bufEnd = s.clampPos(s.bufStart), s.clampPos(s.bufEnd)
	s.Relayout() // the time labels may widen for an hour or more
}

// SetBuffered shows the part from start to end as loaded. Both are
// clamped to the duration; SetBuffered(0, 0) shows none.
func (s *SeekBar) SetBuffered(start, end time.Duration) {
	start, end = s.clampPos(start), s.clampPos(end)
	if end < start {
		start, end = end, start
	}
	if start != s.bufStart || end != s.bufEnd {
		s.bufStart, s.bufEnd = start, end
		s.Invalidate()
	}
}

// Buffered returns the loaded part as SetBuffered set it.
func (s *SeekBar) Buffered() (start, end time.Duration) { return s.bufStart, s.bufEnd }

// SetMarks shows a gap in the track at each of the moments, such as those at
// which chapters begin. Marks at the start or past the end don't show. The
// slice must not change afterwards; nil takes the marks off.
//
// Experimental: new in 1.3.
func (s *SeekBar) SetMarks(at []time.Duration) {
	s.marks = at
	s.Invalidate()
}

// seek moves to pos for the user and tells OnSeek.
func (s *SeekBar) seek(pos time.Duration) {
	if s.dur <= 0 {
		return
	}
	if !s.setPos(pos) {
		return
	}
	s.stepped = true
	s.bound.report(s.pos, s.Position, func(pos time.Duration) {
		if s.OnSeek != nil {
			s.OnSeek(pos)
		}
	})
}

func (s *SeekBar) step() time.Duration {
	if s.Step > 0 {
		return s.Step
	}
	return seekDefaultStep
}

// mediaTime formats d as m:ss, or h:mm:ss when hours is set or d is an
// hour or more, dropping the fraction of a second.
func mediaTime(d time.Duration, hours bool) string {
	sec := int64(max(d, 0) / time.Second)
	h, m, ss := sec/3600, sec/60%60, sec%60
	var b strings.Builder
	if hours || h > 0 {
		b.WriteString(strconv.FormatInt(h, 10))
		b.WriteByte(':')
		if m < 10 {
			b.WriteByte('0')
		}
	}
	b.WriteString(strconv.FormatInt(m, 10))
	b.WriteByte(':')
	if ss < 10 {
		b.WriteByte('0')
	}
	b.WriteString(strconv.FormatInt(ss, 10))
	return b.String()
}

// elapsedText and remainingText are the labels at the two ends. The
// remaining time is the difference of the whole seconds shown, so the
// two always add up to the duration.
func (s *SeekBar) elapsedText() string { return mediaTime(s.pos, s.dur >= time.Hour) }

func (s *SeekBar) remainingText() string {
	if s.dur <= 0 {
		return ""
	}
	left := s.dur.Truncate(time.Second) - s.pos.Truncate(time.Second)
	return "-" + mediaTime(left, s.dur >= time.Hour)
}

// ThemeChanged drops the measured label width (ThemeChanger).
func (s *SeekBar) ThemeChanged() { s.face = nil }

// labelWidth is the width kept for each time label: that of the widest
// the duration needs, with every digit a zero, so the track does not
// move as the times change.
func (s *SeekBar) labelWidth() float64 {
	f := s.Theme().Font(TypeSmall)
	tmpl := "-" + strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return '0'
		}
		return r
	}, mediaTime(max(s.dur, 59*time.Minute), false))
	if f != s.face {
		s.face, s.timeW = f, math.Ceil(f.Advance(tmpl))
	}
	return s.timeW
}

// track returns the x range the knob's centre moves along.
func (s *SeekBar) track() (x0, x1 float64) {
	gap := s.Theme().Spacing
	tw := s.labelWidth()
	x0 = tw + gap + knobR
	x1 = s.rect.W - tw - gap - knobR
	if x1 < x0 {
		x1 = x0
	}
	return x0, x1
}

func (s *SeekBar) xOf(d time.Duration) float64 {
	x0, x1 := s.track()
	if s.dur <= 0 {
		return x0
	}
	return x0 + float64(d)/float64(s.dur)*(x1-x0)
}

func (s *SeekBar) timeAt(x float64) time.Duration {
	x0, x1 := s.track()
	if x1 <= x0 || s.dur <= 0 {
		return 0
	}
	f := clamp((x-x0)/(x1-x0), 0, 1)
	return time.Duration(math.Round(f * float64(s.dur)))
}

// Measure returns the size the SeekBar wants within c (Widget).
func (s *SeekBar) Measure(c Constraints) Size {
	th := s.Theme()
	m := th.Font(TypeSmall).Metrics()
	w := 2*(s.labelWidth()+th.Spacing) + 160
	return c.Clamp(Size{max(c.MinW, w), max(th.ControlHeight-6, math.Ceil(m.Ascent+m.Descent))})
}

// Overflows reports that the SeekBar draws its knob and focus ring
// outside its rectangle (Overflower).
func (s *SeekBar) Overflows() bool { return true }

// PaintsHover reports that the SeekBar paints its hover state.
func (s *SeekBar) PaintsHover() bool { return true }

// Paint draws the SeekBar (Widget).
func (s *SeekBar) Paint(p *Painter) {
	t := p.Theme
	f := t.Font(TypeSmall)
	tw := s.labelWidth()
	ty := (s.rect.H - f.Metrics().LineHeight()) / 2
	fg := t.TextMuted
	if s.Disabled() {
		fg = t.TextDisabled
	}
	el := f.Layout(s.elapsedText(), text.Options{Align: text.AlignLeft})
	p.DrawLayout(el, tw-el.Width, ty, fg) // flush against the track
	if rem := s.remainingText(); rem != "" {
		p.DrawText(f, rem, s.rect.W-tw, ty, fg)
	}

	x0, x1 := s.track()
	cy := s.rect.H / 2
	tr := gfx.Rect{X: x0 - knobR, Y: cy - 2, W: x1 - x0 + 2*knobR, H: 4}
	p.FillRound(tr, 2, t.BorderStrong)
	if s.dur <= 0 {
		return
	}
	if s.bufEnd > s.bufStart {
		bx0, bx1 := s.xOf(s.bufStart), s.xOf(s.bufEnd)
		if s.bufStart == 0 {
			bx0 = tr.X
		}
		if s.bufEnd == s.dur {
			bx1 = tr.X + tr.W
		}
		p.FillRound(gfx.Rect{X: bx0, Y: tr.Y, W: bx1 - bx0, H: 4}, 2, Mix(t.BorderStrong, t.Text, 0.3))
	}
	accent := t.Accent
	if s.Disabled() {
		accent = Mix(t.Accent, t.Window, 0.55)
	}
	kx := s.xOf(s.pos)
	p.FillRound(gfx.Rect{X: tr.X, Y: tr.Y, W: kx - tr.X, H: 4}, 2, accent)
	for _, m := range s.marks {
		if m > 0 && m < s.dur {
			p.Fill(gfx.Rect{X: s.xOf(m) - 1, Y: tr.Y, W: 2, H: tr.H}, t.Window)
		}
	}
	p.FillCircle(kx, cy+1, knobR, t.Shadow.WithAlpha(t.Shadow.A/2))
	p.FillCircle(kx, cy, knobR, t.Control)
	p.StrokeCircle(kx, cy, knobR, 1, t.BorderStrong)
	if s.pressed || s.hovered {
		p.FillCircle(kx, cy, knobR-4, accent)
	}
	if s.focused && s.Root().WindowFocused() {
		p.StrokeCircle(kx, cy, knobR+t.FocusWidth, t.FocusWidth, t.Accent.WithAlpha(170))
	}
}

// showTime shows the time at x (the SeekBar's coordinates) in a bubble
// over the track.
func (s *SeekBar) showTime(x float64, d time.Duration) {
	r := s.Root()
	if r == nil || s.dur <= 0 {
		return
	}
	wx := s.WindowRect().X + clamp(x, 0, s.rect.W)
	r.showLiveTip(s, mediaTime(d, s.dur >= time.Hour), wx)
}

func (s *SeekBar) hideTime() {
	if r := s.Root(); r != nil && r.tipFor == s {
		r.hideTooltip()
	}
}

// overTrack reports whether x is on the track, knob included.
func (s *SeekBar) overTrack(x float64) bool {
	x0, x1 := s.track()
	return x >= x0-knobR && x <= x1+knobR
}

// Event handles an input event for the SeekBar and reports whether it
// used it (Widget).
func (s *SeekBar) Event(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		switch e.Kind {
		case PointerDown:
			if e.Button != window.ButtonLeft || s.dur <= 0 || !s.overTrack(e.Pos.X) {
				return false
			}
			kx := s.xOf(s.pos)
			if math.Abs(e.Pos.X-kx) <= knobR {
				s.dragOff = e.Pos.X - kx // grab the knob where it was hit
			} else {
				s.dragOff = 0
				s.seek(s.timeAt(e.Pos.X))
			}
			if s.root == nil {
				return true // OnSeek removed it
			}
			s.showTime(s.xOf(s.pos), s.pos)
			return true
		case PointerMove:
			if s.pressed {
				s.seek(s.timeAt(e.Pos.X - s.dragOff))
				if s.root == nil {
					return true // OnSeek removed it
				}
				s.showTime(s.xOf(s.pos), s.pos)
				return true
			}
			if s.overTrack(e.Pos.X) {
				s.showTime(e.Pos.X, s.timeAt(e.Pos.X))
			} else {
				s.hideTime()
			}
		case PointerLeave, PointerCancel:
			s.hideTime()
		case PointerUp:
			return true
		case PointerScroll:
			if s.focused && s.dur > 0 {
				s.seek(s.pos - time.Duration(e.Scroll.Y*float64(s.step())))
				return true
			}
		}
	case *KeyEvent:
		if !e.Pressed || commandMods(e) || s.dur <= 0 {
			return false
		}
		switch e.Key {
		case window.KeyRight, window.KeyUp:
			s.seek(s.pos + s.step())
		case window.KeyLeft, window.KeyDown:
			s.seek(s.pos - s.step())
		case window.KeyPageUp:
			s.seek(s.pos + s.dur/10)
		case window.KeyPageDown:
			s.seek(s.pos - s.dur/10)
		case window.KeyHome:
			s.seek(0)
		case window.KeyEnd:
			s.seek(s.dur)
		default:
			return false
		}
		return true
	}
	return false
}

// stringsChanged marks the accessible name, which comes from the
// Root's Strings, as changed.
func (s *SeekBar) stringsChanged() { s.accessChanged() }

// Access describes the SeekBar to assistive technology (Accessible).
func (s *SeekBar) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleSlider
	c.Node.Name = stringsOf(s).PlaybackPosition
	c.Node.States |= a11y.Horizontal
	txt := s.elapsedText()
	if s.dur > 0 {
		txt += " / " + mediaTime(s.dur, s.dur >= time.Hour)
		c.Node.Actions = []a11y.Action{a11y.Increment, a11y.Decrement}
	} else {
		c.Node.Refuses = a11y.KindsOf(a11y.SetValue)
	}
	// A position that plays on would be spoken over and over while the bar
	// has the focus: only the user's own steps are told.
	c.Node.Value = &a11y.Value{Max: s.dur.Seconds(), Step: s.step().Seconds(), Now: s.pos.Seconds(), Text: txt, Quiet: !s.stepped}
	s.stepped = false
}

// AccessRequest carries out an assistive technology request on the
// SeekBar: setting the value (in seconds; NaN is refused), increment
// and decrement (AccessActor).
func (s *SeekBar) AccessRequest(key int, r a11y.Request) bool {
	if key != -1 || s.Disabled() || s.dur <= 0 {
		return false
	}
	switch {
	case r.Kind == a11y.SetValue && math.IsNaN(r.Number):
		return false
	case r.Kind == a11y.SetValue:
		// Clamp before converting, so a huge number cannot overflow.
		s.seek(time.Duration(clamp(r.Number, 0, s.dur.Seconds()) * float64(time.Second)))
	case r.Kind == a11y.DoAction && r.Action == a11y.Increment:
		s.seek(s.pos + s.step())
	case r.Kind == a11y.DoAction && r.Action == a11y.Decrement:
		s.seek(s.pos - s.step())
	default:
		return false
	}
	return true
}

// VolumeControl sets a volume: a mute button and a slider. Moving the
// slider while muted unmutes. The button's icon shows the state (a
// crossed speaker when muted or at 0); its accessible name is
// Strings.Mute or Strings.Unmute, and the slider's Strings.Volume,
// where the slider reads the volume as a percentage.
//
// Make one with NewVolumeControl; the zero VolumeControl is not usable.
type VolumeControl struct {
	Base
	// OnChange, if set, is called when the user changes the volume or
	// mutes or unmutes. SetVolume and SetMuted do not call it.
	OnChange func(volume float64, muted bool)

	row    *Flex
	mute   *Button
	slider *Slider
	muted  bool
	boundV bindSlot[float64] // BindVolume
	boundM bindSlot[bool]    // BindMuted
}

// NewVolumeControl returns a control at volume (0 to 1), not muted.
// onChange may be nil.
func NewVolumeControl(volume float64, onChange func(volume float64, muted bool)) *VolumeControl {
	v := &VolumeControl{OnChange: onChange}
	v.mute = NewIconButton(volumeIcon, "", v.toggleMute)
	v.slider = NewSlider(0, 100, 0, v.slid)
	v.slider.SetValue(volume * 100)
	v.row = Row(v.mute, Grow(v.slider, 1))
	v.row.Align = AlignCenter
	v.SetChildren(v.row)
	v.stringsChanged()
	return v
}

// Volume returns the volume, 0 to 1, as set before any mute.
func (v *VolumeControl) Volume() float64 { return v.slider.Value() / 100 }

// SetVolume sets the volume (clamped to 0 to 1; NaN is 0) without
// calling OnChange. It does not unmute.
func (v *VolumeControl) SetVolume(vol float64) {
	v.slider.SetValue(vol * 100)
	v.stringsChanged()
}

// Muted reports whether the control is muted.
func (v *VolumeControl) Muted() bool { return v.muted }

// SetMuted mutes or unmutes without calling OnChange.
func (v *VolumeControl) SetMuted(m bool) {
	if m != v.muted {
		v.muted = m
		v.stringsChanged()
	}
}

// BindVolume keeps the volume (0 to 1) and v in step until unbind: the
// control shows v's volume now and whenever it changes (as SetVolume),
// and the user's changes set v before OnChange is called. Moving the
// slider also unmutes, which a BindMuted binding reports. Binding again
// (or BindVolume(nil)) ends the previous binding. See Bind.
func (v *VolumeControl) BindVolume(val *Value[float64]) (unbind func()) {
	return v.boundV.bind(val, v.SetVolume)
}

// BindMuted keeps the muted state and v in step until unbind: the
// control shows v's state now and whenever it changes (as SetMuted),
// and the user's mutes and unmutes set v before OnChange is called.
// Binding again (or BindMuted(nil)) ends the previous binding. See
// Bind.
func (v *VolumeControl) BindMuted(val *Value[bool]) (unbind func()) {
	return v.boundM.bind(val, v.SetMuted)
}

func (v *VolumeControl) toggleMute() {
	v.SetMuted(!v.muted)
	v.notify(false)
}

func (v *VolumeControl) slid(float64) {
	v.muted = false
	v.stringsChanged()
	v.notify(true)
}

// notify reports a user change: the volume only when the slider moved
// (slid), the muted state from both the slider and the mute button.
func (v *VolumeControl) notify(slid bool) {
	if slid {
		v.boundV.report(v.Volume(), v.Volume, nil)
	}
	v.boundM.report(v.muted, v.Muted, nil)
	if v.OnChange != nil {
		v.OnChange(v.Volume(), v.muted)
	}
}

// stringsChanged sets the button's icon and the parts' names.
func (v *VolumeControl) stringsChanged() {
	str := stringsOf(v)
	ic, name := volumeIcon, str.Mute
	switch vol := v.Volume(); {
	case v.muted:
		ic, name = volumeMuteIcon, str.Unmute
	case vol == 0:
		ic = volumeMuteIcon
	case vol < 0.5:
		ic = volumeLowIcon
	}
	v.mute.Icon, v.mute.Label, v.mute.Tooltip = ic, name, name
	v.mute.Invalidate()
	v.slider.SetLabel(str.Volume)
}

// Measure returns the size the VolumeControl wants within c (Widget).
func (v *VolumeControl) Measure(c Constraints) Size { return MeasureChild(v.row, c) }

// Arrange places the button and slider (Widget).
func (v *VolumeControl) Arrange() { v.row.SetRect(v.Bounds()) }

// TransportControls is a player's row of Previous track, Play or Pause,
// and Next track buttons. The middle button shows Play while stopped
// and Pause while playing. A click on it switches the state at once and
// calls OnPlayPause, so the button answers without waiting for the
// player; the app calls SetPlaying when the player starts or stops on
// its own.
//
// The buttons' accessible names and tooltips are Strings.PreviousTrack,
// Play or Pause, and NextTrack. PreviousButton, PlayButton and
// NextButton give the buttons themselves, to disable one (no previous
// track) or hide one (a single podcast episode).
//
// Like SeekBar, NewTransportControls pins the row to DirLTR: Previous is
// at the left in every locale.
//
// Make one with NewTransportControls; the zero TransportControls is not
// usable.
type TransportControls struct {
	Base
	// OnPlayPause, if set, is called when the user presses the middle
	// button: play is true for Play, false for Pause. SetPlaying does not
	// call it.
	OnPlayPause func(play bool)
	// OnPrevious and OnNext, if set, are called when the user presses
	// Previous track or Next track.
	OnPrevious, OnNext func()

	row              *Flex
	prev, play, next *Button
	playing          bool
	bound            bindSlot[bool] // BindPlaying
}

// NewTransportControls returns the row, showing Play. onPlayPause may
// be nil.
func NewTransportControls(onPlayPause func(play bool)) *TransportControls {
	t := &TransportControls{OnPlayPause: onPlayPause}
	t.prev = NewIconButton(prevIcon, "", func() {
		if t.OnPrevious != nil {
			t.OnPrevious()
		}
	})
	t.play = NewIconButton(playIcon, "", func() {
		t.SetPlaying(!t.playing)
		t.bound.report(t.playing, t.Playing, func(play bool) {
			if t.OnPlayPause != nil {
				t.OnPlayPause(play)
			}
		})
	})
	t.next = NewIconButton(nextIcon, "", func() {
		if t.OnNext != nil {
			t.OnNext()
		}
	})
	t.row = Row(t.prev, t.play, t.next)
	t.row.Align = AlignCenter
	t.SetChildren(t.row)
	t.SetDirection(DirLTR)
	t.stringsChanged()
	return t
}

// Playing reports whether the controls show the playing state (a Pause
// button).
func (t *TransportControls) Playing() bool { return t.playing }

// SetPlaying shows the playing state (a Pause button) or the stopped
// one (a Play button), without calling OnPlayPause.
func (t *TransportControls) SetPlaying(on bool) {
	if on != t.playing {
		t.playing = on
		t.stringsChanged()
	}
}

// BindPlaying keeps the playing state and v in step until unbind: the
// controls show v's state now and whenever it changes (as SetPlaying),
// and the user's presses of Play or Pause set v before OnPlayPause is
// called. Binding again (or BindPlaying(nil)) ends the previous
// binding. See Bind.
func (t *TransportControls) BindPlaying(v *Value[bool]) (unbind func()) {
	return t.bound.bind(v, t.SetPlaying)
}

// PreviousButton returns the Previous track button.
func (t *TransportControls) PreviousButton() *Button { return t.prev }

// PlayButton returns the Play or Pause button.
func (t *TransportControls) PlayButton() *Button { return t.play }

// NextButton returns the Next track button.
func (t *TransportControls) NextButton() *Button { return t.next }

// stringsChanged sets the play button's icon and the buttons' names.
func (t *TransportControls) stringsChanged() {
	str := stringsOf(t)
	t.prev.Tooltip, t.next.Tooltip = str.PreviousTrack, str.NextTrack
	t.prev.SetLabel(str.PreviousTrack)
	t.next.SetLabel(str.NextTrack)
	ic, name := playIcon, str.Play
	if t.playing {
		ic, name = pauseIcon, str.Pause
	}
	t.play.Icon, t.play.Label, t.play.Tooltip = ic, name, name
	t.play.Invalidate()
}

// Measure returns the size the TransportControls wants within c
// (Widget).
func (t *TransportControls) Measure(c Constraints) Size { return MeasureChild(t.row, c) }

// Arrange places the buttons (Widget).
func (t *TransportControls) Arrange() { t.row.SetRect(t.Bounds()) }
