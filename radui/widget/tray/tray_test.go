package tray

import (
	"context"
	"errors"
	"image"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/notify"
	systray "git.radon.win/radon/radgo/radlib/sys/tray"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// trayFake stands in for radlib's tray. Its callbacks are called from
// another goroutine, as the Linux backend does.
type trayFake struct {
	mu     sync.Mutex
	opts   *systray.Options
	menu   []*systray.MenuItem
	menus  int // SetMenu calls
	polls  int
	calls  []string
	closed bool
}

func (f *trayFake) Poll() { f.mu.Lock(); f.polls++; f.mu.Unlock() }
func (f *trayFake) Close() error {
	f.note("close")
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	return nil
}
func (f *trayFake) SetTitle(s string)                    { f.note("title " + s) }
func (f *trayFake) SetIcon(s string)                     { f.note("icon " + s) }
func (f *trayFake) SetImage(image.Image, bool)           { f.note("image") }
func (f *trayFake) SetAttention(s string, _ image.Image) { f.note("attention " + s) }
func (f *trayFake) SetTooltip(s string)                  { f.note("tooltip " + s) }
func (f *trayFake) SetStatus(s systray.Status)           { f.note("status " + string(s)) }
func (f *trayFake) SetMenu(m []*systray.MenuItem) {
	f.mu.Lock()
	f.menu, f.menus = m, f.menus+1
	f.mu.Unlock()
}

func (f *trayFake) note(s string) { f.mu.Lock(); f.calls = append(f.calls, s); f.mu.Unlock() }

// trayInstall makes New use a fresh trayFake for the rest of the test.
func trayInstall(t *testing.T) *trayFake {
	t.Helper()
	f := &trayFake{}
	old := newBackend
	newBackend = func(_ context.Context, o *systray.Options) (backend, error) {
		f.opts, f.menu = o, o.Menu
		return f, nil
	}
	t.Cleanup(func() { newBackend = old })
	return f
}

// trayFrames runs frames until cond holds, letting other goroutines run.
func trayFrames(t *testing.T, h *widgettest.Harness, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		h.Frame()
		time.Sleep(time.Millisecond)
	}
}

// trayClickFromOtherGoroutine calls an item's OnClick as the backend does.
func trayClickFromOtherGoroutine(m *systray.MenuItem) {
	done := make(chan struct{})
	go func() { m.OnClick(); close(done) }()
	<-done
}

func TestTrayMenuAndCallbacks(t *testing.T) {
	f := trayInstall(t)
	h := widgettest.New(t, widget.NewLabel("x"), nil)
	r := h.Root()

	var ran []string
	mute := widget.NewAction("mute", "Mute", func() { ran = append(ran, "mute") })
	mute.SetCheckable(true)
	show := widget.NewAction("show", "Show_Window", func() { ran = append(ran, "show") })
	plain := false
	activated := 0
	tr, err := New(context.Background(), r, &Options{
		ID: "org.example.Test", Tooltip: "tip", Status: NeedsAttention,
		OnActivate: func() { activated++ },
		Menu: []*widget.MenuItem{
			show.MenuItem(),
			mute.MenuItem(),
			widget.Sep(),
			{Label: "Plain", Checked: &plain},
			{Label: "More", Submenu: []*widget.MenuItem{{Label: "Deep", Action: func() { ran = append(ran, "deep") }}}},
			nil,
		},
		PollEvery: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()

	o := f.opts
	if o.ID != "org.example.Test" || o.Tooltip != "tip" || o.Status != systray.NeedsAttention {
		t.Errorf("options %+v", o)
	}
	m := o.Menu
	if len(m) != 5 || m[0].Label != "Show__Window" || m[1].Check != systray.Checkbox || m[1].Checked ||
		!m[2].Separator || m[3].Check != systray.Checkbox || m[4].Submenu[0].Label != "Deep" || m[4].OnClick != nil {
		t.Fatalf("menu %+v", m)
	}

	// Callbacks come from another goroutine and run on the UI goroutine.
	done := make(chan struct{})
	go func() { o.OnActivate(); close(done) }()
	<-done
	if activated != 0 {
		t.Fatal("OnActivate ran off the UI goroutine")
	}
	trayFrames(t, h, func() bool { return activated == 1 })

	trayClickFromOtherGoroutine(m[0])
	trayFrames(t, h, func() bool { return len(ran) == 1 })
	if ran[0] != "show" || f.menus != 0 {
		t.Errorf("ran %v, %d menus", ran, f.menus)
	}

	// A checkable action: the click flips it, and the tray is sent the
	// new state.
	trayClickFromOtherGoroutine(m[1])
	trayFrames(t, h, func() bool { return len(ran) == 2 })
	if !mute.Checked() || f.menus != 1 || !f.menu[1].Checked {
		t.Errorf("mute %v, %d menus, %+v", mute.Checked(), f.menus, f.menu[1])
	}

	// An item whose Action leaves Checked alone: the tray flipped its
	// own mark, so it is sent the item's state again.
	trayClickFromOtherGoroutine(f.menu[3])
	trayFrames(t, h, func() bool { return f.menus == 2 })
	if f.menu[3].Checked {
		t.Error("plain item shown checked")
	}

	trayClickFromOtherGoroutine(f.menu[4].Submenu[0])
	trayFrames(t, h, func() bool { return len(ran) == 3 })

	// Changes to actions and items show at the next Update, once.
	show.SetEnabled(false)
	mute.SetLabel("Silence")
	tr.Update()
	if f.menus != 3 {
		t.Fatalf("%d menus", f.menus)
	}
	n := f.menus
	if !f.menu[0].Disabled || f.menu[1].Label != "Silence" {
		t.Errorf("menu %+v %+v", f.menu[0], f.menu[1])
	}
	tr.Update()
	if f.menus != n || f.polls != 2 {
		t.Errorf("%d menus, %d polls", f.menus, f.polls)
	}

	// A disabled action's item does nothing.
	trayClickFromOtherGoroutine(f.menu[0])
	h.Frame()
	h.Frame()
	if len(ran) != 3 {
		t.Errorf("ran %v", ran)
	}

	tr.SetMenu([]*widget.MenuItem{{Label: "Only"}})
	if f.menus != n+1 || len(f.menu) != 1 || len(tr.Menu()) != 1 {
		t.Errorf("SetMenu: %d menus %+v", f.menus, f.menu)
	}
	tr.SetTooltip("t2")
	tr.SetStatus(Passive)
	tr.SetIcon("i")
	tr.SetTitle("T")
	tr.SetAttention("a", nil)
	tr.SetImage(nil, false)

	// After Close, queued callbacks are dropped and setters do nothing.
	go o.OnActivate()
	if err := tr.Close(); err != nil {
		t.Fatal(err)
	}
	tr.SetTooltip("late")
	if err := tr.Close(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	h.Frame()
	if activated != 1 {
		t.Errorf("activated %d times", activated)
	}
	want := []string{"tooltip t2", "status Passive", "icon i", "title T", "attention a", "image", "close"}
	if len(f.calls) != len(want) {
		t.Fatalf("calls %v", f.calls)
	}
	for i := range want {
		if f.calls[i] != want[i] {
			t.Errorf("calls %v", f.calls)
			break
		}
	}
}

func TestTrayTimer(t *testing.T) {
	f := trayInstall(t)
	h := widgettest.New(t, widget.NewLabel("x"), nil)
	label := "One"
	item := &widget.MenuItem{Label: label}
	tr, err := New(context.Background(), h.Root(), &Options{Menu: []*widget.MenuItem{item}, PollEvery: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	item.Label = "Two" // changed in place
	trayFrames(t, h, func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.menus == 1 && f.polls > 0 })
	if f.menu[0].Label != "Two" {
		t.Errorf("label %q", f.menu[0].Label)
	}
	// The timer keeps going: more polls, and a later change is sent too.
	item.Label = "Three"
	trayFrames(t, h, func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.menus == 2 && f.polls >= 3 })
	if f.menu[0].Label != "Three" {
		t.Errorf("label %q", f.menu[0].Label)
	}
	tr.Close()
	polls := f.polls
	for range 5 {
		h.Frame()
		time.Sleep(2 * time.Millisecond)
	}
	if f.polls != polls {
		t.Error("polled after Close")
	}
}

// A disabled item that is not an action's is not run when clicked.
func TestTrayDisabledItem(t *testing.T) {
	f := trayInstall(t)
	h := widgettest.New(t, widget.NewLabel("x"), nil)
	ran := 0
	tr, err := New(context.Background(), h.Root(), &Options{
		Menu:      []*widget.MenuItem{{Label: "Off", Disabled: true, Action: func() { ran++ }}},
		PollEvery: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	if !f.opts.Menu[0].Disabled {
		t.Fatal("item not shown disabled")
	}
	trayClickFromOtherGoroutine(f.opts.Menu[0])
	for range 3 {
		h.Frame()
	}
	if ran != 0 {
		t.Errorf("disabled item ran %d times", ran)
	}
}

// A click looks at the action as it is then (SyncMenuItems), not as the
// tray last showed it.
func TestTrayClickSyncsAction(t *testing.T) {
	f := trayInstall(t)
	h := widgettest.New(t, widget.NewLabel("x"), nil)
	ran := 0
	a := widget.NewAction("go", "Go", func() { ran++ })
	a.SetEnabled(false)
	b := widget.NewAction("stop", "Stop", func() { ran += 10 })
	tr, err := New(context.Background(), h.Root(), &Options{
		Menu:      []*widget.MenuItem{a.MenuItem(), b.MenuItem()},
		PollEvery: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	m := f.opts.Menu
	if !m[0].Disabled || m[1].Disabled {
		t.Fatalf("menu shown %+v %+v", m[0], m[1])
	}

	// Enabled after the tray showed it disabled, before the click runs.
	trayClickFromOtherGoroutine(m[0])
	a.SetEnabled(true)
	trayFrames(t, h, func() bool { return ran == 1 })

	// Disabled just before the posted click runs: not run, and the tray
	// is sent the new state.
	trayClickFromOtherGoroutine(m[1])
	b.SetEnabled(false)
	n := f.menus
	trayFrames(t, h, func() bool { return f.menus > n })
	if ran != 1 || !f.menu[1].Disabled {
		t.Errorf("ran %d, item %+v", ran, f.menu[1])
	}
}

func TestTrayErrors(t *testing.T) {
	if _, err := New(context.Background(), nil, nil); err == nil {
		t.Error("nil Root accepted")
	}
	old := newBackend
	defer func() { newBackend = old }()
	newBackend = func(context.Context, *systray.Options) (backend, error) { return nil, systray.ErrUnavailable }
	h := widgettest.New(t, widget.NewLabel("x"), nil)
	if _, err := New(context.Background(), h.Root(), nil); !errors.Is(err, ErrUnavailable) {
		t.Errorf("err %v", err)
	}
}

func TestTrayNotifyEvents(t *testing.T) {
	h := widgettest.New(t, widget.NewLabel("x"), nil)
	ch := make(chan notify.Event, 2)
	var got []notify.Event
	go forward(h.Root(), ch, func(ev notify.Event) { got = append(got, ev) })
	ch <- notify.Event{ID: "1", Action: notify.DefaultAction}
	ch <- notify.Event{ID: "1", Closed: true, Reason: notify.ClosedDismissed}
	close(ch)
	trayFrames(t, h, func() bool { return len(got) == 2 })
	if got[0].Action != notify.DefaultAction || !got[1].Closed {
		t.Errorf("events %+v", got)
	}
	NotifyEvents(nil, nil, nil) // does nothing
}

// A click from a menu made before an item was changed in place runs what
// the item said then, not what it says now (#390): radlib's tray passes
// on a click in a menu that has just been replaced. An Action changed
// under the same label, which makes no new menu, runs as it is now.
func TestTrayClickAfterItemChanged(t *testing.T) {
	f := trayInstall(t)
	h := widgettest.New(t, widget.NewLabel("x"), nil)
	var ran []string
	say := func(s string) func() { return func() { ran = append(ran, s) } }
	it := &widget.MenuItem{Label: "Open A", Action: say("open A")}
	tr, err := New(context.Background(), h.Root(), &Options{Menu: []*widget.MenuItem{it}, PollEvery: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	old := f.opts.Menu[0]
	it.Label, it.Action = "Delete B", say("delete B")
	tr.Update()
	trayClickFromOtherGoroutine(old)
	trayFrames(t, h, func() bool { return len(ran) > 0 })
	it.Action = say("delete B, as it is now")
	trayClickFromOtherGoroutine(f.menu[0])
	trayFrames(t, h, func() bool { return len(ran) > 1 })
	if ran[0] != "open A" || ran[1] != "delete B, as it is now" {
		t.Errorf("ran %q", ran)
	}
}
