// Package playerview is a video player for a radui window: the picture and the
// controls over it.
//
//	p, err := player.OpenFile("film.mkv", nil)
//	if err != nil { ... }
//	w := playerview.New(p)
//	p.Play()
//
// Give the window a renderer of gfx/gpu (window.Options.Renderer). Without one
// the processor turns each picture into colours and scales it. For 60 pictures
// of 1080p a second that takes about a quarter of a core, and for HDR video
// up to a whole core. With it, HDR video has its full light on screens that can
// show it: gfx/gpu says where.
//
// The picture alone, for controls of the program's own, is widget/videoview,
// and the engine without a window is radlib/media/player. The program
// radui/examples/player is a whole player made of this widget.
//
// # Status
//
// Experimental: new in 1.3.
package playerview

import (
	"math"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/intl/displaynames"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/player"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/icon"
	"git.radon.win/radon/radgo/radui/widget/internal/videohook"
	"git.radon.win/radon/radgo/radui/widget/videoview"
	"git.radon.win/radon/radgo/radui/window"
)

const (
	tickTime = 250 * time.Millisecond // between looks at the position
	rests    = 10                     // ticks without the user, until the controls go
	fadeTime = 180 * time.Millisecond
)

// speeds are those that the menu offers.
var speeds = []float64{0.5, 0.75, 1, 1.25, 1.5, 1.75, 2}

// PlayerView shows what a player.Player plays, with controls over the lower
// edge: a seek bar with the chapters marked, play and pause, volume, subtitles,
// a menu for speed, sound track and chapters, and full screen. While a video
// plays they fade away, and the pointer with them, once the pointer has rested
// for a while.
//
// A click plays or pauses and a double click changes to full screen and back.
// With the focus in it, these keys work:
//
//	Space, K               play, pause
//	Left, Right            5 seconds back, forward
//	J, L                   10 seconds back, forward
//	Home, End              the start, the end
//	Up, Down               volume
//	M                      mute
//	C                      subtitles on, off
//	F, F11, Escape         full screen, back
//	Comma, Period          a picture back, forward, paused
//
// A screen reader is told where a key has gone to, the volume and the
// subtitles, and why nothing plays. The PlayerView is named "Video player",
// described by the file's title; Base.Label gives it another name.
//
// Make one with New.
type PlayerView struct {
	widget.Base

	// OnFullScreen, if not nil, is called in place of changing the window
	// to full screen and back. A program that shows more in its window than
	// the PlayerView has to hide that too.
	OnFullScreen func(on bool)
	// MoreItems, if not nil, returns items for the end of the menu, such as
	// one that opens a file with subtitles.
	MoreItems func() []*widget.MenuItem

	view *videoview.View
	p    *player.Player
	stop func() // of p.Watch

	bar       *bar
	seek      *widget.SeekBar
	play      *widget.Button
	volume    *widget.VolumeControl
	subtitles *widget.Button
	menu      *widget.Button
	full      *widget.Button
	busy      *widget.Spinner
	chapters  int           // how many are marked
	from      time.Duration // the moment at the left end of the seek bar

	timer  func()    // cancels the next tick
	quiet  int       // ticks since the user did something
	at     gfx.Point // where the pointer was then
	fade   float64   // of the bar; 1 is gone
	hides  bool      // it is to be gone
	tween  func()
	menus  int                        // open ones
	focus  widget.Widget              // in the bar, when last looked
	byHand bool                       // the pointer brought it there
	waits  int                        // ticks that the player has waited for the file
	on     bool                       // full screen, as told to OnFullScreen
	lastID int                        // the subtitles that C brings back
	names  *displaynames.DisplayNames // of languages
	told   [2]string                  // its accessible name and description
	speak  func(string)               // has a screen reader say something

	drag struct {
		on, play bool
		to       time.Duration
	}
}

// New returns a PlayerView for p, which may be nil. It doesn't close p.
func New(p *player.Player) *PlayerView {
	w := &PlayerView{view: videoview.New(nil), busy: widget.NewSpinner()}
	w.SetFocusable(true)
	w.speak = func(text string) {
		if r := w.Root(); r != nil {
			r.Announce(text, a11y.Polite)
		}
	}
	w.seek = widget.NewSeekBar(0, w.sought)
	w.play = widget.NewIconButton(icon.Play, "", w.toggle)
	w.volume = widget.NewVolumeControl(1, func(v float64, muted bool) {
		if w.p != nil {
			w.p.SetVolume(v)
			w.p.SetMuted(muted)
		}
	})
	w.volume.MaxW, w.volume.MinW = 130, 130
	w.subtitles = widget.NewIconButton(icon.Subtitles, "", func() { w.open(w.subtitles, w.subtitleItems()) })
	w.menu = widget.NewIconButton(icon.Settings, "", func() { w.open(w.menu, w.items()) })
	w.full = widget.NewIconButton(icon.FullScreen, "", w.toggleFull)
	w.busy.Size = 40
	w.busy.SetHidden(true)
	w.busy.SetThemeFunc(dark)
	row := widget.Row(w.play, w.volume, widget.NewSpacer(), w.subtitles, w.menu, w.full)
	row.Align = widget.AlignCenter
	row.Gap = 4
	// Players on every system have play on the left, whichever way the
	// language is written.
	row.SetDirection(widget.DirLTR)
	// Controls that the focus comes to show: otherwise it would be where
	// nobody sees it.
	w.bar = &bar{row: row, seek: w.seek, focused: w.ShowControls}
	w.bar.SetChildren(w.seek, row)
	w.bar.SetThemeFunc(dark)
	w.SetChildren(w.view, w.busy, w.bar)
	w.SetPlayer(p)
	return w
}

func dark(t *widget.Theme) *widget.Theme { return t.WithScheme(widget.Dark) }

// View returns the View inside, for its fields. Its source and OnPointer belong
// to the PlayerView.
func (w *PlayerView) View() *videoview.View { return w.view }

// Player returns the player, or nil.
func (w *PlayerView) Player() *player.Player { return w.p }

// SetPlayer shows another player, or none for nil. The one before is neither
// paused nor closed.
func (w *PlayerView) SetPlayer(p *player.Player) {
	w.unwatch()
	w.p = p
	w.drag.on, w.lastID = false, 0
	if p == nil {
		w.view.SetSource(nil)
	} else {
		w.view.SetSource(p)
	}
	w.watch()
	w.ShowControls()
}

// ShowControls brings the controls back, as a movement of the pointer does.
func (w *PlayerView) ShowControls() {
	r := w.Root()
	if r == nil {
		return
	}
	w.quiet = 0
	w.setHides(false)
	w.tick()
}

// ControlsShown reports whether the controls show, or are about to.
func (w *PlayerView) ControlsShown() bool { return !w.hides }

func (w *PlayerView) watch() {
	r := w.Root()
	if r == nil || w.p == nil || w.stop != nil {
		return
	}
	p := w.p
	w.stop = p.Watch(func() {
		r.Post(func() {
			if w.p == p && w.Root() == r {
				w.tick()
			}
		})
	})
}

func (w *PlayerView) unwatch() {
	if w.stop != nil {
		w.stop()
		w.stop = nil
	}
	if w.timer != nil {
		w.timer()
		w.timer = nil
	}
}

// Attached implements widget.Attacher.
func (w *PlayerView) Attached() {
	w.watch()
	w.ShowControls()
}

// Detached implements widget.Detacher.
func (w *PlayerView) Detached() {
	w.unwatch()
	if w.tween != nil {
		w.tween()
		w.tween = nil
	}
	w.hides, w.menus, w.focus = false, 0, nil
	w.setFade(0)
}

// tick brings the controls up to date and hides them when it is time.
func (w *PlayerView) tick() {
	r := w.Root()
	if r == nil {
		return
	}
	if w.timer != nil {
		w.timer()
		w.timer = nil
	}
	if w.drag.on && !w.seek.Pressed() {
		w.dropped()
	}
	w.sync(r)
	if w.p == nil {
		return
	}
	moving := w.p.State() == player.Playing
	if moving && !w.hides && !w.held(r) && w.quiet >= rests {
		if w.focus != nil {
			w.Focus() // the keys go on working
			w.focus = nil
		}
		w.setHides(true)
	} else if !moving {
		w.setHides(false)
	}
	if waits := w.p.Waiting(); moving || w.drag.on || waits {
		d := tickTime
		if w.hides && !waits {
			d = time.Second // a screen reader can still ask for the position
		}
		if w.drag.on {
			d /= 8 // nothing else tells that the seek bar was let go
		}
		w.timer = r.After(d, func() {
			w.quiet++
			if waits {
				w.waits++
			}
			w.tick()
		})
	}
}

// held reports whether something keeps the controls: the pointer on them, a
// menu, or the focus, if the keyboard has brought it.
func (w *PlayerView) held(r *widget.Root) bool {
	if f := within(r.Focus(), w.bar); f != w.focus {
		w.focus = f
		w.byHand = f != nil && f.WidgetBase().Hovered()
	}
	return w.menus > 0 || w.drag.on || w.bar.Hovered() || w.focus != nil && !w.byHand
}

// within returns f if it is in box, or nil.
func within(f, box widget.Widget) widget.Widget {
	for x := f; x != nil; x = x.WidgetBase().Parent() {
		if x == box {
			return f
		}
	}
	return nil
}

func (w *PlayerView) setHides(on bool) {
	r := w.Root()
	if on == w.hides || r == nil {
		return
	}
	w.hides = on
	if w.tween != nil {
		w.tween()
	}
	from, to := w.fade, 0.0
	if on {
		to = 1
	}
	w.tween = r.Tween(time.Duration(math.Abs(to-from)*float64(fadeTime)), nil, func(t float64) {
		w.setFade(from + (to-from)*t)
	})
	w.Relayout() // subtitles move with the bar
	r.CursorChanged()
}

func (w *PlayerView) setFade(f float64) {
	w.fade = f
	videohook.Fade(w.bar, f)
}

// sync shows the player's state.
func (w *PlayerView) sync(r *widget.Root) {
	s := r.Strings()
	playing := w.drag.on && w.drag.play
	if w.p == nil || !w.p.Waiting() {
		w.waits = 0
	}
	w.busy.SetHidden(w.waits == 0) // most waits are too short to tell
	w.bar.SetDisabled(w.p == nil)
	if p := w.p; p != nil {
		playing = playing || p.State() == player.Playing
		if !w.drag.on {
			// The bar is what can be played now: all of a file, and of a live
			// stream what its server has.
			from, to := p.Window()
			w.from = from
			w.seek.SetDuration(to - from)
			w.seek.SetPosition(p.Position() - from)
		}
		w.seek.SetDisabled(!p.CanSeek())
		// Of a file on this computer there is too little to show.
		if at, to := p.Position(), p.Buffered(); to > at+5*time.Second {
			w.seek.SetBuffered(at-w.from, to-w.from)
		} else {
			w.seek.SetBuffered(0, 0)
		}
		if c := p.Chapters(); len(c) != w.chapters {
			w.chapters = len(c)
			at := make([]time.Duration, len(c))
			for i := range c {
				at[i] = c[i].Start
			}
			w.seek.SetMarks(at)
		}
		w.volume.SetVolume(p.Volume())
		w.volume.SetMuted(p.Muted())
		w.volume.SetHidden(p.Track(media.KindAudio) == player.Off)
		w.subtitles.SetHidden(len(w.tracks(media.KindSubtitle)) == 0)
		accent := gfx.Color{}
		if p.Track(media.KindSubtitle) != player.Off {
			accent = w.bar.Theme().Accent
		}
		w.subtitles.Icon = icon.Subtitles
		if accent.A > 0 {
			w.subtitles.Icon = widget.TintIcon(icon.Subtitles, accent)
		}
		w.subtitles.Invalidate()
	}
	label(w.play, playing, icon.Pause, s.Pause, icon.Play, s.Play)
	label(w.full, w.isFull(), icon.LeaveFullScreen, s.LeaveFullScreen, icon.FullScreen, s.FullScreen)
	label(w.subtitles, true, w.subtitles.Icon, s.Subtitles, nil, "")
	label(w.menu, true, w.menu.Icon, s.PlaybackSettings, nil, "")
	_, can := r.Host().(fullScreener)
	w.full.SetHidden(!can && w.OnFullScreen == nil)
	w.tell(r)
}

// describe returns the accessible name and description of the PlayerView.
func (w *PlayerView) describe(r *widget.Root) (name, about string) {
	name = r.Strings().VideoPlayer
	if p := w.p; p != nil {
		about = p.Title()
		if err := p.Err(); p.State() == player.Failed && err != nil {
			about = err.Error()
		}
	}
	return name, about
}

// tell brings that up to date, and says why nothing plays as soon as that is
// so.
func (w *PlayerView) tell(r *widget.Root) {
	name, about := w.describe(r)
	if name == w.told[0] && about == w.told[1] {
		return
	}
	w.told = [2]string{name, about}
	w.Invalidate()
	if p := w.p; p != nil && p.State() == player.Failed && p.Err() != nil {
		w.speak(about)
	}
}

// seekKey goes to a place for a key.
func (w *PlayerView) seekKey(to time.Duration) {
	w.p.Seek(to)
	if d := w.p.Duration(); d > 0 {
		w.speak(videohook.Time(min(max(to, 0), d), d))
	}
}

func label(b *widget.Button, on bool, yes widget.Icon, yesName string, no widget.Icon, noName string) {
	if !on {
		yes, yesName = no, noName
	}
	b.Icon = yes
	if b.Label != yesName {
		b.Tooltip = yesName
		b.SetLabel(yesName)
		b.Invalidate()
	}
}

func (w *PlayerView) toggle() {
	if w.p != nil {
		w.p.Toggle()
	}
	w.ShowControls()
}

// sought is told of each step that the user does on the seek bar.
func (w *PlayerView) sought(to time.Duration) {
	p := w.p
	if p == nil {
		return
	}
	to += w.from
	if !w.seek.Pressed() { // a key, or a press that may become a drag
		p.Seek(to)
		w.ShowControls()
		return
	}
	if !w.drag.on {
		// Nobody wants to hear what is dragged past.
		w.drag.on, w.drag.play = true, p.State() == player.Playing
		p.Pause()
	}
	p.SeekKey(to)
	w.drag.to = to
	w.ShowControls()
}

// dropped ends a drag of the seek bar.
func (w *PlayerView) dropped() {
	w.drag.on = false
	w.p.Seek(w.drag.to)
	if w.drag.play {
		w.p.Play()
	}
}

func (w *PlayerView) skip(d time.Duration) {
	w.seekKey(max(w.p.Position()+d, 0))
	w.ShowControls()
}

// tracks returns the tracks of a kind.
func (w *PlayerView) tracks(k media.Kind) []media.Track {
	var ts []media.Track
	for _, t := range w.p.Tracks() {
		if t.Kind == k {
			ts = append(ts, t)
		}
	}
	return ts
}

// name returns what to call a track in a menu.
func (w *PlayerView) name(t media.Track, kind string, i int) string {
	language := ""
	if t.Language != "" && t.Language != "und" {
		if w.names == nil {
			w.names, _ = displaynames.New(w.Root().Locale().String(), displaynames.Options{Type: "language"})
		}
		if w.names != nil {
			language, _, _ = w.names.Of(t.Language)
		}
	}
	switch {
	case t.Name == "" && language == "":
		return kind + " " + strconv.Itoa(i+1)
	case t.Name == "":
		return language
	case language == "" || strings.Contains(strings.ToLower(t.Name), strings.ToLower(language)):
		return t.Name
	}
	return t.Name + " (" + language + ")"
}

func item(label string, on bool, do func()) *widget.MenuItem {
	return &widget.MenuItem{Label: label, Checked: &on, Action: do}
}

func (w *PlayerView) trackItems(k media.Kind, kind string) []*widget.MenuItem {
	var items []*widget.MenuItem
	now := w.p.Track(k)
	for i, t := range w.tracks(k) {
		items = append(items, item(w.name(t, kind, i), t.ID == now, func() { w.p.SetTrack(k, t.ID) }))
	}
	return items
}

func (w *PlayerView) subtitleItems() []*widget.MenuItem {
	s := w.Root().Strings()
	off := item(s.Off, w.p.Track(media.KindSubtitle) == player.Off, func() { w.p.SetTrack(media.KindSubtitle, player.Off) })
	return append([]*widget.MenuItem{off}, w.trackItems(media.KindSubtitle, s.Subtitles)...)
}

func (w *PlayerView) items() []*widget.MenuItem {
	s := w.Root().Strings()
	var speed []*widget.MenuItem
	for _, v := range speeds {
		label := strconv.FormatFloat(v, 'g', -1, 64) + "×"
		if v == 1 {
			label = s.NormalSpeed
		}
		speed = append(speed, item(label, w.p.Speed() == v, func() { w.p.SetSpeed(v) }))
	}
	items := []*widget.MenuItem{{Label: s.Speed, Submenu: speed}}
	if t := w.trackItems(media.KindAudio, s.AudioTrack); len(t) > 1 {
		items = append(items, &widget.MenuItem{Label: s.AudioTrack, Submenu: t})
	}
	if c := w.p.Chapters(); len(c) > 0 && w.p.CanSeek() {
		var parts []*widget.MenuItem
		at := w.p.Position()
		for i, x := range c {
			label := x.Title
			if label == "" {
				label = strconv.Itoa(i + 1)
			}
			now := at >= x.Start && (i == len(c)-1 || at < c[i+1].Start)
			parts = append(parts, item(label, now, func() { w.p.Seek(x.Start) }))
		}
		items = append(items, &widget.MenuItem{Label: s.Chapters, Submenu: parts})
	}
	if w.MoreItems != nil {
		if more := w.MoreItems(); len(more) > 0 {
			items = append(append(items, widget.Sep()), more...)
		}
	}
	return items
}

func (w *PlayerView) open(b *widget.Button, items []*widget.MenuItem) {
	w.menus++
	at, top := b.WindowRect(), w.seek.WindowRect().Y
	at.Y, at.H = top, at.Y+at.H-top // clear of the seek bar
	videohook.Menu(w.bar, items, at, window.PopupAbove, func() {
		w.menus = max(w.menus-1, 0)
		w.Focus() // or Space would open the menu again
		w.ShowControls()
	})
}

type fullScreener interface {
	SetFullscreen(bool)
	State() window.WindowState
}

func (w *PlayerView) isFull() bool {
	if w.OnFullScreen != nil {
		return w.on
	}
	if r := w.Root(); r != nil {
		if h, ok := r.Host().(fullScreener); ok {
			return h.State().Fullscreen
		}
	}
	return false
}

func (w *PlayerView) toggleFull() {
	on := !w.isFull()
	if w.OnFullScreen != nil {
		w.on = on
		w.OnFullScreen(on)
	} else if h, ok := w.Root().Host().(fullScreener); ok {
		h.SetFullscreen(on)
	}
	w.ShowControls()
}

// Measure implements widget.Widget.
func (w *PlayerView) Measure(c widget.Constraints) widget.Size {
	return widget.MeasureChild(w.view, c)
}

// Arrange implements widget.Widget.
func (w *PlayerView) Arrange() {
	b := w.Bounds()
	w.view.SetRect(b)
	h := widget.MeasureChild(w.bar, widget.Constraints{MinW: b.W, MaxW: b.W, MaxH: b.H}).H
	w.bar.SetRect(gfx.Rect{Y: b.H - h, W: b.W, H: h})
	s := widget.MeasureChild(w.busy, widget.Constraints{MaxW: b.W, MaxH: b.H})
	w.busy.SetRect(gfx.Rect{X: (b.W - s.W) / 2, Y: (b.H - s.H) / 2, W: s.W, H: s.H})
	bottom := 0.0
	if !w.hides {
		bottom = h - barFade
	}
	if bottom != w.view.TextBottom {
		w.view.TextBottom = bottom
		w.view.Invalidate()
	}
	if w.Root() != nil { // the window may have changed to full screen
		w.sync(w.Root())
	}
}

// Intercepts implements widget.Interceptor: controls that don't show get no
// presses.
func (w *PlayerView) Intercepts(p gfx.Point) bool { return w.hides && p.Y >= w.bar.Rect().Y }

// Cursor implements widget.Cursorer.
func (w *PlayerView) Cursor() window.Cursor {
	if w.hides {
		return window.CursorHidden
	}
	return window.CursorDefault
}

// Access implements widget.Accessible.
func (w *PlayerView) Access(c *widget.AccessContext) {
	c.Node.Role = a11y.RoleGroup
	if r := w.Root(); r != nil {
		c.Node.Name, c.Node.Description = w.describe(r)
	}
}

// Event implements widget.Widget.
func (w *PlayerView) Event(e widget.Event) bool {
	switch e := e.(type) {
	case *widget.PointerEvent:
		return w.pointer(e)
	case *widget.KeyEvent:
		return e.Pressed && w.p != nil && w.key(e)
	}
	return false
}

func (w *PlayerView) pointer(e *widget.PointerEvent) bool {
	switch e.Kind {
	case widget.PointerMove:
		// The layout under a resting pointer can move too.
		if e.Pos != w.at {
			w.at, w.quiet = e.Pos, 0
			if w.hides {
				w.ShowControls()
			}
		}
	case widget.PointerDown:
		return e.Button == window.ButtonLeft
	case widget.PointerUp:
		if e.Button != window.ButtonLeft || !w.Bounds().Contains(e.Pos) || w.p == nil {
			return false
		}
		w.toggle()
		if e.Clicks == 2 { // the first click has been undone
			w.toggleFull()
		}
		return true
	}
	return false
}

func (w *PlayerView) key(e *widget.KeyEvent) bool {
	if e.Mods&(window.ModCtrl|window.ModAlt|window.ModSuper) != 0 {
		return false
	}
	p := w.p
	switch e.Key {
	case window.KeySpace, window.KeyK:
		if !e.Repeat {
			w.toggle()
		}
	case window.KeyLeft:
		w.skip(-5 * time.Second)
	case window.KeyRight:
		w.skip(5 * time.Second)
	case window.KeyJ:
		w.skip(-10 * time.Second)
	case window.KeyL:
		w.skip(10 * time.Second)
	case window.KeyHome:
		w.seekKey(0)
	case window.KeyEnd:
		_, to := p.Window()
		w.seekKey(to)
	case window.KeyUp, window.KeyDown:
		d := 0.05
		if e.Key == window.KeyDown {
			d = -d
		}
		p.SetVolume(math.Round((p.Volume()+d)*100) / 100)
		p.SetMuted(false)
		w.speak(w.Root().Strings().Volume + " " + strconv.Itoa(int(math.Round(p.Volume()*100))) + "%")
	case window.KeyM:
		p.SetMuted(!p.Muted())
		if s := w.Root().Strings(); p.Muted() {
			w.speak(s.Mute)
		} else {
			w.speak(s.Unmute)
		}
	case window.KeyC:
		w.toggleSubtitles()
		w.saySubtitles()
	case window.KeyF, window.KeyF11:
		if !e.Repeat {
			w.toggleFull()
		}
	case window.KeyEscape:
		if !w.isFull() {
			return false
		}
		w.toggleFull()
	case window.KeyPeriod:
		p.Step()
	case window.KeyComma:
		p.Pause()
		w.back()
	default:
		return false
	}
	w.ShowControls()
	return true
}

// back goes a picture back.
func (w *PlayerView) back() {
	d := time.Second / 25
	for _, t := range w.p.Tracks() {
		if t.ID == w.p.Track(media.KindVideo) && t.FrameRate > 1 {
			d = time.Duration(float64(time.Second) / t.FrameRate)
		}
	}
	w.p.Seek(max(w.p.Position()-d, 0))
}

func (w *PlayerView) toggleSubtitles() {
	const k = media.KindSubtitle
	if now := w.p.Track(k); now != player.Off {
		w.lastID = now
		w.p.SetTrack(k, player.Off)
		return
	}
	if w.lastID != 0 && w.p.SetTrack(k, w.lastID) == nil {
		return
	}
	for _, t := range w.tracks(k) { // one of pictures can't be shown
		if w.p.SetTrack(k, t.ID) == nil {
			return
		}
	}
}

// saySubtitles says which subtitles show now, if the file has any.
func (w *PlayerView) saySubtitles() {
	const k = media.KindSubtitle
	s, now := w.Root().Strings(), w.p.Track(k)
	tracks := w.tracks(k)
	if len(tracks) == 0 {
		return
	}
	which := s.Off
	for i, t := range tracks {
		if t.ID == now {
			which = w.name(t, s.Subtitles, i)
		}
	}
	w.speak(s.Subtitles + ": " + which)
}

// PaintOver implements widget.OverPainter: it says why nothing plays.
func (w *PlayerView) PaintOver(p *widget.Painter) {
	if w.p == nil || w.p.State() != player.Failed || w.p.Err() == nil {
		return
	}
	b := w.Bounds()
	l := p.Theme.Body().Layout(w.p.Err().Error(), text.Options{MaxWidth: max(b.W-48, 40), Align: text.AlignCenter})
	box := gfx.Rect{X: (b.W-l.Width)/2 - 12, Y: (b.H-l.Height)/2 - 8, W: l.Width + 24, H: l.Height + 16}
	p.FillRound(box, p.Theme.Radius, gfx.Color{A: 190})
	p.DrawLayout(l, box.X+12, box.Y+8, gfx.Color{R: 255, G: 255, B: 255, A: 255})
}

const (
	barFade = 36.0 // of the bar's height: only shade, over which no control lies
	barSide = 12.0
	barGap  = 2.0
	barFoot = 8.0
)

// bar is the strip with the controls, on a shade that makes them readable over
// any picture.
type bar struct {
	widget.Base
	seek    *widget.SeekBar
	row     *widget.Flex
	focused func() // the focus has come to one of them
}

// FocusWithinChanged implements widget.FocusWithinWatcher.
func (b *bar) FocusWithinChanged(within bool) {
	if within {
		b.focused()
	}
}

func (b *bar) Measure(c widget.Constraints) widget.Size {
	in := widget.Constraints{MaxW: max(c.MaxW-2*barSide, 0), MaxH: math.Inf(1)}
	h := barFade + widget.MeasureChild(b.seek, in).H + barGap + widget.MeasureChild(b.row, in).H + barFoot
	return c.Clamp(widget.Size{W: c.MaxW, H: h})
}

func (b *bar) Arrange() {
	r := b.Bounds()
	w := max(r.W-2*barSide, 0)
	in := widget.Constraints{MaxW: w, MaxH: math.Inf(1)}
	rh := widget.MeasureChild(b.row, in).H
	sh := widget.MeasureChild(b.seek, in).H
	b.row.SetRect(gfx.Rect{X: barSide, Y: r.H - barFoot - rh, W: w, H: rh})
	b.seek.SetRect(gfx.Rect{X: barSide + 4, Y: r.H - barFoot - rh - barGap - sh, W: max(w-8, 0), H: sh})
}

func (b *bar) Paint(p *widget.Painter) {
	r := b.Bounds()
	stops := make([]gfx.Stop, 0, 6)
	for i := range 6 { // soft at both ends
		t := float64(i) / 5
		stops = append(stops, gfx.Stop{Offset: t, Color: gfx.Color{A: uint8(200 * t * t * (3 - 2*t))}})
	}
	p.FillRoundPaint(r, 0, &gfx.LinearGradient{Dither: true, End: gfx.Point{Y: r.H}, Stops: stops})
}

// HitTest implements widget.HitTester: the shade above the controls is part of
// the picture.
func (b *bar) HitTest(p gfx.Point) bool { return p.Y >= barFade }

func (b *bar) Event(e widget.Event) bool {
	// A press between the controls isn't one on the picture.
	p, ok := e.(*widget.PointerEvent)
	return ok && (p.Kind == widget.PointerDown || p.Kind == widget.PointerUp)
}

var _ interface {
	widget.Widget
	widget.Attacher
	widget.Detacher
	widget.Interceptor
	widget.Cursorer
	widget.OverPainter
} = (*PlayerView)(nil)
