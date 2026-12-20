package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

func TestFlexLayout(t *testing.T) {
	a := WithSize(&Spacer{}, 50, 20)
	b := Grow(WithSize(&Spacer{}, 0, 20), 1)
	c := WithSize(&Spacer{}, 30, 40)
	row := Row(a, b, c).WithGap(10).WithPadding(Pad(5))
	r, _ := newTestRoot(t, 300, 100, row)
	_ = r
	want := map[Widget]gfx.Rect{
		a: {X: 5, Y: 5, W: 50, H: 90},
		b: {X: 65, Y: 5, W: 190, H: 90},
		c: {X: 265, Y: 5, W: 30, H: 90},
	}
	for w, rect := range want {
		if got := w.WidgetBase().Rect(); got != rect {
			t.Errorf("rect = %+v, want %+v", got, rect)
		}
	}
	row.WithAlign(AlignCenter)
	r.Layout()
	if got := c.WidgetBase().Rect(); got != (gfx.Rect{X: 265, Y: 30, W: 30, H: 40}) {
		t.Errorf("centered rect = %+v", got)
	}
	row.WithAlign(AlignStretch).WithJustify(JustifyEnd)
	b.Grow = 0
	b.Relayout()
	r.Layout()
	// a 50 + b 0 + c 30 + gaps 20 = 100; free 190 at the start
	if got := a.WidgetBase().Rect().X; got != 5+190 {
		t.Errorf("justify end: a.X = %v", got)
	}
}

func TestColumnMeasureWrap(t *testing.T) {
	p := NewParagraph("The quick brown fox jumps over the lazy dog. The quick brown fox jumps over the lazy dog.")
	col := Column(NewLabel("Title"), p)
	r, _ := newTestRoot(t, 120, 400, col)
	_ = r
	if h := p.Rect().H; h < 3*14 {
		t.Errorf("paragraph did not wrap: height %v", h)
	}
	if w := p.Rect().W; w > 120 {
		t.Errorf("paragraph wider than the window: %v", w)
	}
}

func TestButtonClickAndKeys(t *testing.T) {
	n := 0
	btn := NewButton("Press me", func() { n++ })
	other := NewButton("Other", nil)
	col := Column(btn, other).WithPadding(Pad(10)).WithAlign(AlignStart)
	r, host := newTestRoot(t, 300, 200, col)
	br := btn.WindowRect()
	click(r, br.X+5, br.Y+5)
	if n != 1 {
		t.Fatalf("clicks = %d", n)
	}
	if r.Focus() != btn {
		t.Error("click did not focus the button")
	}
	// Press inside, release outside: no click.
	move(r, br.X+5, br.Y+5)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: br.X + 5, Y: br.Y + 5})
	move(r, 290, 190)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: 290, Y: 190})
	if n != 1 {
		t.Errorf("release outside clicked")
	}
	press(r, window.KeySpace, 0)
	if n != 2 {
		t.Errorf("space did not click")
	}
	press(r, window.KeyTab, 0)
	if r.Focus() != other {
		t.Errorf("tab did not move focus")
	}
	press(r, window.KeyTab, window.ModShift)
	if r.Focus() != btn {
		t.Errorf("shift-tab did not move focus back")
	}
	btn.SetDisabled(true)
	if r.Focus() == btn {
		t.Errorf("disabled button kept focus")
	}
	click(r, br.X+5, br.Y+5)
	if n != 2 {
		t.Errorf("disabled button clicked")
	}
	if err := r.Frame(); err != nil || host.presents != 1 {
		t.Errorf("frame: %v, %d presents", err, host.presents)
	}
	if r.Frame(); host.presents != 1 {
		t.Errorf("idle frame presented")
	}
	snapshot(t, r, "buttons")
}

func TestHoverEnterLeave(t *testing.T) {
	var log []string
	a := &probe{name: "a", log: &log}
	b := &probe{name: "b", log: &log}
	WithSize(a, 100, 50)
	WithSize(b, 100, 50)
	r, _ := newTestRoot(t, 300, 200, Column(a, b).WithGap(0).WithAlign(AlignStart))
	move(r, 10, 10)
	move(r, 10, 60)
	r.Handle(window.PointerEvent{Kind: window.PointerLeave})
	want := "a:enter a:move a:leave b:enter b:move b:leave"
	if got := join(log); got != want {
		t.Errorf("events %q, want %q", got, want)
	}
}

type probe struct {
	Base
	name string
	log  *[]string
}

func (p *probe) Event(e Event) bool {
	if pe, ok := e.(*PointerEvent); ok {
		*p.log = append(*p.log, p.name+":"+[]string{"move", "enter", "leave", "down", "up", "scroll", "cancel"}[pe.Kind])
	}
	return false
}

func join(s []string) string {
	out := ""
	for i, x := range s {
		if i > 0 {
			out += " "
		}
		out += x
	}
	return out
}

type dialogHost struct {
	*testHost
	shown []window.FileDialog
}

func (h *dialogHost) ShowFileDialog(d window.FileDialog) int {
	h.shown = append(h.shown, d)
	return len(h.shown)
}

type myEvent struct{}

func (myEvent) Target() *window.Window { return nil }

func TestFollowSystemAndDialogs(t *testing.T) {
	host := &dialogHost{testHost: newTestHost(200, 100)}
	r := NewRoot(host, testTheme(t, Light))
	r.SetContent(NewLabel("x"))
	r.Frame()
	accent := gfx.RGB(200, 40, 120)
	r.Handle(window.AppearanceEvent{Scheme: window.PreferDark, Accent: accent, HasAccent: true})
	if r.Theme().Scheme != Dark || r.Theme().Accent != accent || r.Theme().Window != DarkPalette.Window {
		t.Errorf("theme after dark appearance: %v %v", r.Theme().Scheme, r.Theme().Accent)
	}
	// No preference keeps the scheme; no accent restores the built-in one.
	r.Handle(window.AppearanceEvent{})
	if r.Theme().Scheme != Dark || r.Theme().Accent != DarkPalette.Accent {
		t.Errorf("theme after no preference: %v %v", r.Theme().Scheme, r.Theme().Accent)
	}
	r.FollowSystem = false
	r.Handle(window.AppearanceEvent{Scheme: window.PreferLight})
	if r.Theme().Scheme != Dark {
		t.Error("theme followed with FollowSystem off")
	}

	var got []window.FileDialogEvent
	r.ShowFileDialog(window.FileDialog{Mode: window.SaveFile, Name: "a.txt"}, func(e window.FileDialogEvent) { got = append(got, e) })
	r.ShowFileDialog(window.FileDialog{Mode: window.OpenFile}, func(e window.FileDialogEvent) { got = append(got, e) })
	if len(host.shown) != 2 || host.shown[0].Name != "a.txt" {
		t.Fatalf("shown %+v", host.shown)
	}
	r.Handle(window.FileDialogEvent{ID: 2, Paths: []string{"/b"}})
	r.Handle(window.FileDialogEvent{ID: 2, Paths: []string{"/again"}}) // answered once only
	r.Handle(window.FileDialogEvent{ID: 1, Err: window.ErrDialogCancelled})
	if len(got) != 2 || got[0].Paths[0] != "/b" || got[1].Err != window.ErrDialogCancelled {
		t.Errorf("answers %+v", got)
	}

	var other []window.Event
	r.OnEvent = func(e window.Event) { other = append(other, e) }
	r.Handle(myEvent{})
	if len(other) != 1 {
		t.Errorf("OnEvent got %v", other)
	}
}

// tallBox wants up to want pixels of height, whatever it is offered.
type tallBox struct {
	Base
	want float64
}

func (b *tallBox) Measure(c Constraints) Size { return c.Clamp(Size{W: 10, H: b.want}) }

func TestFlexGrowFitsSiblings(t *testing.T) {
	// A growing child with more content than fits (a long note in a
	// scroll view) must leave room for its fixed siblings.
	top := WithSize(&Spacer{}, 10, 30)
	big := &tallBox{want: 1000}
	big.Grow = 1
	bottom := WithSize(&Spacer{}, 10, 20)
	col := Column(top, big, bottom).WithGap(0)
	r, _ := newTestRoot(t, 100, 200, col)
	_ = r
	if got := big.Rect(); got.Y != 30 || got.H != 150 {
		t.Errorf("growing child %+v, want y 30 h 150", got)
	}
	if got := bottom.WidgetBase().Rect(); got.Y != 180 {
		t.Errorf("bottom child at y %v, want 180", got.Y)
	}
	// Two growing children split what is left by Grow.
	big2 := &tallBox{want: 1000}
	big2.Grow = 3
	col.SetChildren(top, big, big2, bottom)
	r.Layout()
	if h1, h2 := big.Rect().H, big2.Rect().H; h1 != 37.5 || h2 != 112.5 {
		t.Errorf("growing children %v and %v, want 37.5 and 112.5", h1, h2)
	}
}
