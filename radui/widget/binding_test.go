package widget

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// bindingLog records calls, for checking order and counts.
type bindingLog struct{ calls []string }

func (l *bindingLog) add(format string, args ...any) {
	l.calls = append(l.calls, fmt.Sprintf(format, args...))
}

func (l *bindingLog) want(t *testing.T, what string, want ...string) {
	t.Helper()
	if !slices.Equal(l.calls, want) {
		t.Errorf("%s: calls %q, want %q", what, l.calls, want)
	}
	l.calls = nil
}

func TestBindingValueSetSubscribe(t *testing.T) {
	var log bindingLog
	v := NewValue(1)
	c1 := v.Subscribe(func(x int) { log.add("a%d", x) })
	v.Subscribe(func(x int) { log.add("b%d", x) })
	if v.Get() != 1 {
		t.Fatalf("Get = %d", v.Get())
	}
	log.want(t, "subscribe calls nothing")
	v.Set(2)
	log.want(t, "set", "a2", "b2")
	v.Set(2)
	log.want(t, "equal set")
	c1()
	c1()
	v.Set(3)
	log.want(t, "after cancel", "b3")

	// NewValueFunc with nil equal, and the zero Value, notify every Set.
	for _, w := range []*Value[[]int]{NewValueFunc[[]int](nil, nil), {}} {
		n := 0
		w.Subscribe(func([]int) { n++ })
		w.Set(nil)
		w.Set(nil)
		if n != 2 {
			t.Errorf("no equality: %d calls, want 2", n)
		}
	}
	// A custom equality.
	tv := NewValueFunc(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), time.Time.Equal)
	n := 0
	tv.Subscribe(func(time.Time) { n++ })
	tv.Set(time.Date(2026, 1, 1, 19, 0, 0, 0, time.FixedZone("EST", -5*3600)))
	if n != 0 {
		t.Errorf("equal instants notified %d times", n)
	}
}

// A subscriber that changes the value is not told of its own change;
// the others end with the final value.
func TestBindingValueNestedSet(t *testing.T) {
	var log bindingLog
	v := NewValue(0)
	v.Subscribe(func(x int) { log.add("first%d", x) })
	v.Subscribe(func(x int) {
		log.add("clamp%d", x)
		if x > 10 {
			v.Set(10)
		}
	})
	v.Subscribe(func(x int) { log.add("last%d", x) })
	v.Set(50)
	if v.Get() != 10 {
		t.Fatalf("Get = %d, want 10", v.Get())
	}
	log.want(t, "clamped", "first50", "clamp50", "first10", "last10")

	// Subscribing and cancelling during a round take effect next time.
	var late func()
	var cancelSelf func()
	cancelSelf = v.Subscribe(func(x int) {
		log.add("once%d", x)
		cancelSelf()
		late = v.Subscribe(func(x int) { log.add("late%d", x) })
	})
	v.Set(3)
	log.want(t, "round 1", "first3", "clamp3", "last3", "once3")
	v.Set(4)
	log.want(t, "round 2", "first4", "clamp4", "last4", "late4")
	late()
}

// Subscribers that keep changing the value end in a panic, not a hang,
// and the Value works afterwards.
func TestBindingValueLoopPanics(t *testing.T) {
	v := NewValue(0)
	ca := v.Subscribe(func(x int) { v.Set(x + 1) })
	cb := v.Subscribe(func(x int) { v.Set(x + 1) })
	func() {
		defer func() {
			if r := recover(); r == nil || !strings.Contains(fmt.Sprint(r), "keep changing") {
				t.Errorf("recover() = %v, want the loop panic", r)
			}
		}()
		v.Set(1)
	}()
	ca()
	cb()
	n := 0
	v.Subscribe(func(int) { n++ })
	v.Set(-1)
	if n != 1 || v.Get() != -1 {
		t.Errorf("after the panic: %d calls, value %d", n, v.Get())
	}

	// Two Values bound to each other without equality still settle:
	// each is not told of the change it made.
	a := NewValueFunc(0, nil)
	b := NewValueFunc(0, nil)
	calls := 0
	a.Subscribe(func(x int) { calls++; b.Set(x) })
	b.Subscribe(func(x int) { calls++; a.Set(x) })
	a.Set(7)
	if a.Get() != 7 || b.Get() != 7 || calls > 4 {
		t.Errorf("mutual binding: a %d b %d after %d calls", a.Get(), b.Get(), calls)
	}
}

// bindingFake is a view whose setter reports a change, as
// TextField.SetText calls OnChange.
type bindingFake struct {
	val      string
	OnChange func(string)
	sets     int
}

func (f *bindingFake) Set(s string) {
	f.sets++
	f.val = s
	if f.OnChange != nil {
		f.OnChange(s)
	}
}

func (f *bindingFake) userTypes(s string) {
	f.val = s
	if f.OnChange != nil {
		f.OnChange(s)
	}
}

func TestBindingBindNoEcho(t *testing.T) {
	v := NewValue("a")
	notified := 0
	v.Subscribe(func(string) { notified++ })
	f1, f2 := &bindingFake{}, &bindingFake{}
	e1, u1 := Bind(v, f1.Set)
	f1.OnChange = e1
	e2, u2 := Bind(v, f2.Set)
	f2.OnChange = e2
	if f1.val != "a" || f2.val != "a" || notified != 0 {
		t.Fatalf("bind: %q %q, %d notifications", f1.val, f2.val, notified)
	}
	// The program's Set reaches both; the setters' echoes are ignored.
	v.Set("b")
	if f1.val != "b" || f2.val != "b" || f1.sets != 2 || f2.sets != 2 || notified != 1 {
		t.Fatalf("Set: %q %q sets %d %d, %d notifications", f1.val, f2.val, f1.sets, f2.sets, notified)
	}
	// A user edit in f1 sets v and f2, and is not applied back to f1.
	f1.userTypes("c")
	if v.Get() != "c" || f2.val != "c" || f1.sets != 2 || f2.sets != 3 || notified != 2 {
		t.Fatalf("edit: v %q f2 %q sets %d %d, %d notifications", v.Get(), f2.val, f1.sets, f2.sets, notified)
	}
	// After unbind, neither direction works; unbind twice is fine.
	u1()
	u1()
	v.Set("d")
	f1.userTypes("e")
	if f1.val != "e" || v.Get() != "d" || f2.val != "d" {
		t.Errorf("after unbind: f1 %q v %q f2 %q", f1.val, v.Get(), f2.val)
	}
	u2()
	v.Set("f")
	if f2.val != "d" {
		t.Errorf("f2 still bound: %q", f2.val)
	}
}

// Bind with a TextField's own OnChange: SetText calls OnChange, which
// must not echo into the Value.
func TestBindingBindTextFieldOnChange(t *testing.T) {
	v := NewValue("a")
	n := 0
	v.Subscribe(func(string) { n++ })
	f := NewTextField("")
	r := bindingRoot(t, f)
	edited, unbind := Bind(v, f.SetText)
	defer unbind()
	f.OnChange = edited
	v.Set("b")
	if f.Text() != "b" || n != 1 {
		t.Fatalf("Set: field %q, %d notifications", f.Text(), n)
	}
	f.Focus()
	typeText(r, "c")
	if v.Get() != "bc" || n != 2 {
		t.Errorf("typing: v %q, %d notifications", v.Get(), n)
	}
}

// The app's OnChange may change the Value while a binding applies it
// (here: upper case). The widget still ends up showing the final value,
// at bind time and later.
func TestBindingChangeDuringApply(t *testing.T) {
	v := NewValue("abc")
	f := NewTextField("")
	f.OnChange = func(s string) { v.Set(strings.ToUpper(s)) }
	r := bindingRoot(t, f)
	defer f.BindText(v)()
	if v.Get() != "ABC" || f.Text() != "ABC" {
		t.Fatalf("bind: v %q field %q", v.Get(), f.Text())
	}
	v.Set("def")
	if v.Get() != "DEF" || f.Text() != "DEF" {
		t.Fatalf("Set: v %q field %q", v.Get(), f.Text())
	}
	f.Focus()
	typeText(r, "g")
	if v.Get() != "DEFG" || f.Text() != "DEFG" {
		t.Errorf("typing: v %q field %q", v.Get(), f.Text())
	}
}

// bindingPoster collects posted functions, to run them later.
type bindingPoster struct {
	mu  sync.Mutex
	fns []func()
}

func (p *bindingPoster) Post(fn func()) {
	p.mu.Lock()
	p.fns = append(p.fns, fn)
	p.mu.Unlock()
}

func (p *bindingPoster) run() int {
	p.mu.Lock()
	fns := p.fns
	p.fns = nil
	p.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
	return len(fns)
}

func TestBindingPostSetCoalesces(t *testing.T) {
	var p bindingPoster
	v := NewValue(0)
	var got []int
	v.Subscribe(func(x int) { got = append(got, x) })
	v.PostSet(&p, 1)
	v.PostSet(&p, 2)
	v.PostSet(&p, 3)
	if v.Get() != 0 || len(got) != 0 {
		t.Fatalf("PostSet changed the value before it ran: %d", v.Get())
	}
	if n := p.run(); n != 1 || v.Get() != 3 || !slices.Equal(got, []int{3}) {
		t.Fatalf("ran %d posts, value %d, calls %v", n, v.Get(), got)
	}
	v.PostSet(&p, 4)
	if n := p.run(); n != 1 || v.Get() != 4 {
		t.Fatalf("second round: ran %d, value %d", n, v.Get())
	}
}

// Workers update bound Values through Root.Post while the UI goroutine
// runs frames and the user edits the same widgets. Run with -race.
func TestBindingPostSetRace(t *testing.T) {
	level := NewValue(0.0)
	name := NewValue("")
	sl := NewSlider(0, 1000, 0, nil)
	sl.Step = 1
	f := NewTextField("")
	r, _ := newTestRoot(t, 400, 200, Column(sl, f))
	defer sl.BindValue(level)()
	defer f.BindText(name)()
	var userEdits int
	level.Subscribe(func(float64) { userEdits++ })

	const workers, per = 4, 200
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range per {
				level.PostSet(r, float64(w*per+i))
				name.PostSet(r, fmt.Sprintf("w%d-%d", w, i))
			}
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	for i, running := 0, true; running || i < 100; i++ {
		select {
		case <-done:
			running = false
		default:
		}
		sl.Focus()
		press(r, window.KeyRight, 0)
		f.Focus()
		typeText(r, "x")
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Frame(); err != nil { // the last posts
		t.Fatal(err)
	}
	if sl.Value() != level.Get() || f.Text() != name.Get() {
		t.Errorf("out of step: slider %v level %v, field %q name %q", sl.Value(), level.Get(), f.Text(), name.Get())
	}
	if userEdits == 0 {
		t.Error("no changes seen")
	}
}

// bindingRoot lays out ws in a column and returns the Root.
func bindingRoot(t *testing.T, ws ...Widget) *Root {
	t.Helper()
	r, _ := newTestRoot(t, 600, 500, Column(ws...).WithAlign(AlignStart))
	return r
}

func TestBindingCheckboxSwitch(t *testing.T) {
	var log bindingLog
	v := NewValue(true)
	cb := NewCheckbox("c", nil)
	cb.OnChange = func(on bool) { log.add("cb %v v=%v", on, v.Get()) }
	sw := NewSwitch("s", nil)
	sw.OnChange = func(on bool) { log.add("sw %v v=%v", on, v.Get()) }
	r := bindingRoot(t, cb, sw)
	ucb := cb.BindChecked(v)
	usw := sw.BindOn(v)
	if !cb.Checked() || !sw.On() {
		t.Fatal("bind did not show the value")
	}
	v.Set(false)
	if cb.Checked() || sw.On() {
		t.Fatal("Set did not reach the widgets")
	}
	log.want(t, "Set calls no OnChange")
	cb.Focus()
	press(r, window.KeySpace, 0)
	if !v.Get() || !sw.On() {
		t.Fatalf("checkbox toggle: v %v switch %v", v.Get(), sw.On())
	}
	log.want(t, "checkbox toggle", "cb true v=true")
	sw.Focus()
	press(r, window.KeySpace, 0)
	if v.Get() || cb.Checked() {
		t.Fatalf("switch toggle: v %v checkbox %v", v.Get(), cb.Checked())
	}
	log.want(t, "switch toggle", "sw false v=false")
	ucb()
	usw()
	press(r, window.KeySpace, 0)
	if v.Get() || !sw.On() {
		t.Errorf("after unbind: v %v switch %v", v.Get(), sw.On())
	}
}

func TestBindingRebind(t *testing.T) {
	a, b := NewValue(false), NewValue(true)
	sw := NewSwitch("s", nil)
	r := bindingRoot(t, sw)
	ua := sw.BindOn(a)
	ub := sw.BindOn(b) // ends the binding to a
	if !sw.On() {
		t.Fatal("second bind did not show b")
	}
	a.Set(true)
	a.Set(false)
	if !sw.On() {
		t.Fatal("old binding still applies")
	}
	ua() // a no-op now: must not end b's binding
	sw.Focus()
	press(r, window.KeySpace, 0)
	if b.Get() || a.Get() {
		t.Fatalf("toggle: a %v b %v, want b false", a.Get(), b.Get())
	}
	sw.BindOn(nil)
	press(r, window.KeySpace, 0)
	if b.Get() {
		t.Error("BindOn(nil) left the binding")
	}
	ub()
}

func TestBindingRadioGroup(t *testing.T) {
	v := NewValue(1)
	var got []string
	g := NewRadioGroup(nil)
	g.OnChange = func(i int) { got = append(got, fmt.Sprint(i, v.Get())) }
	r0, r1, r2 := g.NewRadio("a"), g.NewRadio("b"), g.NewRadio("c")
	r := bindingRoot(t, r0, r1, r2)
	defer g.BindSelected(v)()
	if g.Selected() != 1 || !r1.Checked() {
		t.Fatalf("bind: selected %d", g.Selected())
	}
	v.Set(0)
	if g.Selected() != 0 || len(got) != 0 {
		t.Fatalf("Set: selected %d, OnChange %v", g.Selected(), got)
	}
	r0.Focus()
	press(r, window.KeyDown, 0)
	if v.Get() != 1 || !slices.Equal(got, []string{"1 1"}) {
		t.Errorf("arrow: v %d OnChange %v", v.Get(), got)
	}
	v.Set(-1)
	if g.Selected() != -1 || r1.Checked() {
		t.Errorf("Set(-1): selected %d", g.Selected())
	}
}

func TestBindingSliderSpinBox(t *testing.T) {
	v := NewValue(5.0)
	var log bindingLog
	sl := NewSlider(0, 10, 0, func(x float64) { log.add("sl %v v=%v", x, v.Get()) })
	sl.Step = 1
	sp := NewSpinBox(0, 100, 1, 0, func(x float64) { log.add("sp %v v=%v", x, v.Get()) })
	r := bindingRoot(t, sl, sp)
	defer sl.BindValue(v)()
	defer sp.BindValue(v)()
	if sl.Value() != 5 || sp.Value() != 5 || sp.Field().Text() != "5" {
		t.Fatalf("bind: %v %v %q", sl.Value(), sp.Value(), sp.Field().Text())
	}
	sl.Focus()
	press(r, window.KeyRight, 0)
	if v.Get() != 6 || sp.Value() != 6 {
		t.Fatalf("slider key: v %v spin %v", v.Get(), sp.Value())
	}
	log.want(t, "slider key", "sl 6 v=6")
	sp.Field().Focus()
	press(r, window.KeyUp, 0)
	if v.Get() != 7 || sl.Value() != 7 {
		t.Fatalf("spin key: v %v slider %v", v.Get(), sl.Value())
	}
	log.want(t, "spin key", "sp 7 v=7")
	// Out of the slider's range: the slider clamps, v keeps the value.
	v.Set(50)
	if sl.Value() != 10 || sp.Value() != 50 || v.Get() != 50 {
		t.Errorf("Set(50): slider %v spin %v v %v", sl.Value(), sp.Value(), v.Get())
	}
	log.want(t, "Set calls no OnChange")
}

func TestBindingTextFieldTextArea(t *testing.T) {
	v := NewValue("hello")
	var log bindingLog
	f := NewTextField("")
	f.OnChange = func(s string) { log.add("f %q v=%q", s, v.Get()) }
	a := NewTextArea()
	a.OnChange = func(s string) { log.add("a %q v=%q", s, v.Get()) }
	sf := NewSearchField("", nil)
	r := bindingRoot(t, f, a, sf)
	uf := f.BindText(v)
	defer a.BindText(v)()
	defer sf.BindText(v)()
	if f.Text() != "hello" || a.Text() != "hello" || sf.Text() != "hello" {
		t.Fatalf("bind: %q %q %q", f.Text(), a.Text(), sf.Text())
	}
	log.want(t, "bind (SetText calls OnChange)", `f "hello" v="hello"`, `a "hello" v="hello"`)
	// Typing in the field: v and the others follow; the field keeps its
	// caret and undo history (it is not set again).
	f.Focus()
	press(r, window.KeyEnd, 0)
	typeText(r, "!")
	if v.Get() != "hello!" || a.Text() != "hello!" || sf.Text() != "hello!" {
		t.Fatalf("typing: v %q area %q search %q", v.Get(), a.Text(), sf.Text())
	}
	// v is set before the field's OnChange, so the area hears first.
	log.want(t, "typing", `a "hello!" v="hello!"`, `f "hello!" v="hello!"`)
	if s, e := f.Selection(); s != 6 || e != 6 {
		t.Errorf("field caret [%d, %d), want 6", s, e)
	}
	press(r, window.KeyZ, window.ModPrimary)
	if f.Text() != "hello" || v.Get() != "hello" {
		t.Errorf("undo after a bound edit: field %q v %q", f.Text(), v.Get())
	}
	log.calls = nil
	// Typing in the area.
	a.Focus()
	typeText(r, ">")
	if v.Get() != ">hello" || f.Text() != ">hello" {
		t.Fatalf("area typing: v %q field %q", v.Get(), f.Text())
	}
	log.want(t, "area typing", `f ">hello" v=">hello"`, `a ">hello" v=">hello"`)
	// The field turns line breaks into spaces; v keeps what was set.
	v.Set("a\nb")
	if f.Text() != "a b" || a.Text() != "a\nb" || v.Get() != "a\nb" {
		t.Errorf("line break: field %q area %q v %q", f.Text(), a.Text(), v.Get())
	}
	uf()
	f.Focus()
	typeText(r, "z")
	if v.Get() != "a\nb" {
		t.Errorf("after unbind the field still sets v: %q", v.Get())
	}
}

func TestBindingDropdowns(t *testing.T) {
	idx := NewValue(0)
	val := NewValue("a")
	var log bindingLog
	d := NewDropdown([]string{"A", "B"}, 0, func(i int) { log.add("d %d v=%d", i, idx.Get()) })
	dof := NewDropdownOf([]Choice[string]{{"A", "a"}, {"B", "b"}}, "a", func(s string) { log.add("dof %s v=%s", s, val.Get()) })
	r := bindingRoot(t, d, dof)
	defer d.BindSelected(idx)()
	defer dof.BindSelectedItem(val)()
	for _, w := range []*Dropdown{d, dof.Dropdown} {
		w.Focus()
		press(r, window.KeySpace, 0)
		press(r, window.KeyDown, 0)
		press(r, window.KeyDown, 0)
		press(r, window.KeyEnter, 0)
	}
	if idx.Get() != 1 || val.Get() != "b" {
		t.Fatalf("picks: idx %d val %q", idx.Get(), val.Get())
	}
	log.want(t, "picks", "d 1 v=1", "dof b v=b")
	idx.Set(0)
	val.Set("a")
	if d.Selected() != 0 || dof.Selected() != 0 {
		t.Errorf("Set: %d %d", d.Selected(), dof.Selected())
	}
	val.Set("zz") // no such option: no text, v keeps it
	if _, ok := dof.SelectedItem(); ok || val.Get() != "zz" {
		t.Errorf("unknown value: chosen %v, v %q", ok, val.Get())
	}
	log.want(t, "Set calls no OnChange")
}

func TestBindingSegmentedTabs(t *testing.T) {
	v := NewValue(0)
	var log bindingLog
	s := NewSegmentedControl(func(i int) { log.add("seg %d v=%d", i, v.Get()) }, "A", "B", "C")
	tabs := NewTabs().AddTab("one", NewLabel("1")).AddTab("two", NewLabel("2")).AddTab("three", NewLabel("3"))
	tabs.OnChange = func(i int) { log.add("tabs %d v=%d", i, v.Get()) }
	r := bindingRoot(t, s, tabs)
	defer s.BindSelected(v)()
	defer tabs.BindSelected(v)()
	s.Focus()
	press(r, window.KeyRight, 0)
	if v.Get() != 1 || tabs.Selected() != 1 {
		t.Fatalf("segment: v %d tabs %d", v.Get(), tabs.Selected())
	}
	tabs.Focus()
	press(r, window.KeyRight, 0)
	if v.Get() != 2 || s.Selected() != 2 {
		t.Fatalf("tabs: v %d segment %d", v.Get(), s.Selected())
	}
	log.want(t, "user", "seg 1 v=1", "tabs 2 v=2")
	v.Set(0)
	if s.Selected() != 0 || tabs.Selected() != 0 {
		t.Errorf("Set: %d %d", s.Selected(), tabs.Selected())
	}
	v.Set(9) // out of range: both ignore it
	if s.Selected() != 0 || tabs.Selected() != 0 {
		t.Errorf("Set(9): %d %d", s.Selected(), tabs.Selected())
	}
	log.want(t, "Set calls no OnChange")
}

func TestBindingCalendarDatePicker(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 12, d, 0, 0, 0, 0, time.UTC) }
	v := NewValueFunc(day(8), time.Time.Equal)
	var log bindingLog
	cal := NewCalendar(time.Time{}, func(d time.Time) { log.add("cal %d v=%d", d.Day(), v.Get().Day()) })
	dp := NewDatePicker(time.Time{}, func(d time.Time) { log.add("dp %d v=%d", d.Day(), v.Get().Day()) })
	r := bindingRoot(t, cal, dp)
	defer cal.BindSelected(v)()
	defer dp.BindSelected(v)()
	if !cal.Selected().Equal(day(8)) || !dp.Selected().Equal(day(8)) {
		t.Fatalf("bind: %v %v", cal.Selected(), dp.Selected())
	}
	cal.Focus()
	press(r, window.KeyRight, 0)
	press(r, window.KeyEnter, 0)
	if !v.Get().Equal(day(9)) || !dp.Selected().Equal(day(9)) {
		t.Fatalf("calendar pick: v %v picker %v", v.Get(), dp.Selected())
	}
	dp.Focus()
	press(r, window.KeySpace, 0)
	r.Layout()
	r.runTimers(time.Now())
	press(r, window.KeyRight, 0)
	press(r, window.KeyEnter, 0)
	if !v.Get().Equal(day(10)) || !cal.Selected().Equal(day(10)) {
		t.Fatalf("picker pick: v %v calendar %v", v.Get(), cal.Selected())
	}
	log.want(t, "picks", "cal 9 v=9", "dp 10 v=10")
	v.Set(time.Time{})
	if !cal.Selected().IsZero() || !dp.Selected().IsZero() {
		t.Errorf("Set(zero): %v %v", cal.Selected(), dp.Selected())
	}
	log.want(t, "Set calls no OnChange")
}

func TestBindingColors(t *testing.T) {
	red := gfx.RGB(255, 0, 0)
	v := NewValue(red)
	var log bindingLog
	cp := NewColorPicker(gfx.RGB(0, 0, 0), func(c gfx.Color) { log.add("cp v=%v", c == v.Get()) })
	cb := NewColorButton(gfx.RGB(0, 0, 0), func(c gfx.Color) { log.add("cb v=%v", c == v.Get()) })
	r := bindingRoot(t, cp, cb)
	defer cp.BindColor(v)()
	defer cb.BindColor(v)()
	if cp.Color() != red || cb.Color() != red {
		t.Fatalf("bind: %v %v", cp.Color(), cb.Color())
	}
	cp.plane.Focus()
	press(r, window.KeyLeft, 0)
	if v.Get() == red || cb.Color() != v.Get() || cp.Color() != v.Get() {
		t.Fatalf("picker: v %v button %v", v.Get(), cb.Color())
	}
	log.want(t, "picker", "cp v=true")
	cb.Focus()
	press(r, window.KeySpace, 0)
	r.Layout()
	r.runTimers(time.Now())
	before := v.Get()
	press(r, window.KeyLeft, 0)
	if v.Get() == before || cp.Color() != v.Get() {
		t.Fatalf("button's picker: v %v picker %v", v.Get(), cp.Color())
	}
	log.want(t, "button", "cb v=true")
	v.Set(red)
	if cp.Color() != red || cb.Color() != red {
		t.Errorf("Set: %v %v", cp.Color(), cb.Color())
	}
	log.want(t, "Set calls no OnChange")
}

func TestBindingChipAction(t *testing.T) {
	v := NewValue(false)
	var log bindingLog
	c := NewChip("filter")
	c.Selectable = true
	c.OnSelect = func(on bool) { log.add("chip %v v=%v", on, v.Get()) }
	a := NewAction("view.wrap", "Word Wrap", func() { log.add("run v=%v", v.Get()) })
	a.SetCheckable(true)
	r := bindingRoot(t, c)
	defer c.BindSelected(v)()
	defer a.BindChecked(v)()
	c.Focus()
	press(r, window.KeySpace, 0)
	if !v.Get() || !a.Checked() {
		t.Fatalf("chip: v %v action %v", v.Get(), a.Checked())
	}
	a.Run()
	if v.Get() || c.Selected() {
		t.Fatalf("action: v %v chip %v", v.Get(), c.Selected())
	}
	log.want(t, "user", "chip true v=true", "run v=false")
	v.Set(true)
	if !c.Selected() || !a.Checked() {
		t.Errorf("Set: chip %v action %v", c.Selected(), a.Checked())
	}
	log.want(t, "Set calls neither OnSelect nor OnRun")
}

func TestBindingMedia(t *testing.T) {
	pos := NewValue(10 * time.Second)
	vol := NewValue(0.5)
	muted := NewValue(false)
	playing := NewValue(false)
	var log bindingLog
	sb := NewSeekBar(time.Minute, func(p time.Duration) { log.add("seek %v v=%v", p, pos.Get()) })
	vc := NewVolumeControl(1, func(x float64, m bool) { log.add("vol %v v=%v m=%v", m, x == vol.Get(), muted.Get()) })
	tc := NewTransportControls(func(p bool) { log.add("play %v v=%v", p, playing.Get()) })
	r := bindingRoot(t, sb, vc, tc)
	defer sb.BindPosition(pos)()
	defer vc.BindVolume(vol)()
	defer vc.BindMuted(muted)()
	defer tc.BindPlaying(playing)()
	if sb.Position() != 10*time.Second || vc.Volume() != 0.5 || vc.Muted() || tc.Playing() {
		t.Fatal("bind did not show the values")
	}
	sb.Focus()
	press(r, window.KeyRight, 0)
	if pos.Get() != 15*time.Second {
		t.Fatalf("seek key: pos %v", pos.Get())
	}
	vc.mute.Click()
	if !muted.Get() {
		t.Fatal("mute click did not set muted")
	}
	vc.slider.Focus()
	press(r, window.KeyRight, 0)
	if muted.Get() || vol.Get() == 0.5 || vol.Get() != vc.Volume() {
		t.Fatalf("volume key: muted %v vol %v", muted.Get(), vol.Get())
	}
	tc.PlayButton().Click()
	if !playing.Get() {
		t.Fatal("play click did not set playing")
	}
	log.want(t, "user", "seek 15s v=15s", "vol true v=true m=true", "vol false v=true m=false", "play true v=true")
	pos.Set(30 * time.Second)
	vol.Set(0.25)
	muted.Set(true)
	playing.Set(false)
	if sb.Position() != 30*time.Second || vc.Volume() != 0.25 || !vc.Muted() || tc.Playing() {
		t.Errorf("Set: %v %v %v %v", sb.Position(), vc.Volume(), vc.Muted(), tc.Playing())
	}
	log.want(t, "Set calls no callback")
}

func TestBindingListOfItems(t *testing.T) {
	v := NewValueFunc([]string{"a", "b", "c"}, slices.Equal[[]string])
	l := NewListOf[string](nil, nil)
	l.Reorderable = true
	var moved []string
	l.OnMove = func(items []string) { moved = v.Get() }
	r := bindingRoot(t, l)
	defer l.BindItems(v)()
	if !slices.Equal(l.Items(), []string{"a", "b", "c"}) {
		t.Fatalf("bind: %v", l.Items())
	}
	l.SelectItem("a")
	l.Focus()
	press(r, window.KeyDown, window.ModAlt)
	want := []string{"b", "a", "c"}
	if !slices.Equal(v.Get(), want) || !slices.Equal(moved, want) {
		t.Fatalf("move: v %v, v in OnMove %v", v.Get(), moved)
	}
	v.Set([]string{"c", "a"})
	if !slices.Equal(l.Items(), []string{"c", "a"}) {
		t.Errorf("Set: %v", l.Items())
	}
	if it, _ := l.SelectedItem(); it != "a" {
		t.Errorf("selection after Set: %q, want a", it)
	}
}

func TestBindingLabel(t *testing.T) {
	v := NewValue("one")
	var l Label // the zero Label binds too
	u := l.BindText(v)
	if l.Text() != "one" {
		t.Fatalf("bind: %q", l.Text())
	}
	v.Set("two")
	if l.Text() != "two" {
		t.Fatalf("Set: %q", l.Text())
	}
	u()
	v.Set("three")
	if l.Text() != "two" {
		t.Errorf("after unbind: %q", l.Text())
	}
	// A value of another type, formatted, one way.
	n := NewValue(3)
	_, un := Bind(n, func(x int) { l.SetText(fmt.Sprintf("%d unread", x)) })
	n.Set(4)
	if l.Text() != "4 unread" {
		t.Errorf("formatted: %q", l.Text())
	}
	un()
}

// Widgets without a Bind... method bind with Bind and their On...
// callback.
func TestBindingGenericWidgets(t *testing.T) {
	open := NewValue(false)
	ratio := NewValue(0.3)
	tab := NewValue(0)
	x := NewExpander("more", NewLabel("inside"))
	sv := NewSplitView(Horizontal, NewLabel("a"), NewLabel("b"))
	tb := NewTabBar()
	tb.Add("one")
	tb.Add("two")
	r, _ := newTestRoot(t, 600, 400, Column(x, Grow(sv, 1), tb))
	var u []func()
	e, un := Bind(open, x.SetExpanded)
	x.OnToggle, u = e, append(u, un)
	e2, un := Bind(ratio, sv.SetRatio)
	sv.OnChange, u = e2, append(u, un)
	e3, un := Bind(tab, tb.Select)
	tb.OnSelect, u = e3, append(u, un)
	defer func() {
		for _, f := range u {
			f()
		}
	}()
	r.Layout()
	if x.Expanded() || sv.Ratio != 0.3 || tb.Selected() != 0 {
		t.Fatal("bind did not show the values")
	}
	x.Toggle()
	sv.handle.Focus()
	press(r, window.KeyRight, 0)
	tb.Focus()
	press(r, window.KeyRight, 0)
	if !open.Get() || ratio.Get() == 0.3 || ratio.Get() != sv.Ratio || tab.Get() != 1 {
		t.Fatalf("user: open %v ratio %v tab %d", open.Get(), ratio.Get(), tab.Get())
	}
	open.Set(false)
	ratio.Set(0.6)
	tab.Set(0)
	if x.Expanded() || sv.Ratio != 0.6 || tb.Selected() != 0 {
		t.Errorf("Set: %v %v %d", x.Expanded(), sv.Ratio, tb.Selected())
	}
}

// FindBar.OnChange reports the user's query edits and option toggles,
// not the program's.
func TestBindingFindBarOnChange(t *testing.T) {
	f, c, r := newFindCode(t, "foo bar\n")
	var got []string
	f.OnChange = func(q string, o FindOptions) { got = append(got, fmt.Sprintf("%s %v", q, o.MatchCase)) }
	c.Select(4, 7)
	press(r, window.KeyF, window.ModPrimary) // seeded with "bar": not the user's edit
	f.SetQuery("fo")
	f.SetOptions(FindOptions{WholeWord: true})
	if len(got) != 0 {
		t.Fatalf("program changes called OnChange: %v", got)
	}
	typeText(r, "o") // after SetQuery's text
	alt := window.ModAlt
	if macKeys {
		alt |= window.ModPrimary
	}
	press(r, window.KeyC, alt)
	if !slices.Equal(got, []string{"foo false", "foo true"}) || !f.Options().WholeWord {
		t.Errorf("OnChange %v", got)
	}
}

// A subscriber that sets a widget bound to the same Value makes the
// change itself: it is not told of it again (here it would append
// another "!" each round, toward the round limit), and the widget keeps
// the text.
func TestBindingSubscriberSetsBoundWidget(t *testing.T) {
	v := NewValue("a")
	f := NewTextField("")
	bindingRoot(t, f)
	defer f.BindText(v)()
	var log bindingLog
	v.Subscribe(func(s string) {
		log.add("sub %q", s)
		f.SetText(s + "!")
	})
	v.Set("b")
	log.want(t, "Set", `sub "b"`)
	if v.Get() != "b!" || f.Text() != "b!" {
		t.Errorf("v %q field %q, want b!", v.Get(), f.Text())
	}
}

// A Bind made inside a subscriber shows the value at once, and a change
// its apply makes (through the app's code) is not the subscriber's: the
// subscriber is told of it.
func TestBindingBindInSubscriber(t *testing.T) {
	v := NewValue("a")
	var log bindingLog
	bound := false
	v.Subscribe(func(s string) {
		log.add("sub %q", s)
		if bound {
			return
		}
		bound = true
		Bind(v, func(s string) {
			log.add("apply %q", s)
			v.Set(strings.ToUpper(s))
		})
	})
	v.Set("b")
	log.want(t, "Set", `sub "b"`, `apply "b"`, `sub "B"`, `apply "B"`)
	if v.Get() != "B" {
		t.Errorf("v %q, want B", v.Get())
	}
}

// A Set to the text a bound TextField already shows, from another
// source, leaves its caret and undo history alone.
func TestBindingTextFieldSetSameText(t *testing.T) {
	v := NewValueFunc("ab", nil) // every Set notifies
	f := NewTextField("")
	r := bindingRoot(t, f)
	defer f.BindText(v)()
	f.Focus()
	press(r, window.KeyHome, 0)
	typeText(r, "x")
	v.Set("xab")
	if s, e := f.Selection(); s != 1 || e != 1 {
		t.Errorf("caret [%d, %d), want 1", s, e)
	}
	press(r, window.KeyZ, window.ModPrimary)
	if f.Text() != "ab" {
		t.Errorf("undo: field %q, want ab", f.Text())
	}
}

// A Set to the day a bound Calendar already has chosen, from another
// source, leaves the month it shows alone.
func TestBindingCalendarSetSameDay(t *testing.T) {
	day := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	v := NewValueFunc(day, nil) // every Set notifies
	c := NewCalendar(time.Time{}, nil)
	bindingRoot(t, c)
	defer c.BindSelected(v)()
	c.ShowMonth(2027, time.March)
	v.Set(day)
	if y, m := c.Month(); y != 2027 || m != time.March {
		t.Errorf("month %d-%d, want 2027-3", y, m)
	}
}

// A Bind whose apply panics does not stay subscribed.
func TestBindingApplyPanicUnsubscribes(t *testing.T) {
	v := NewValue(1)
	func() {
		defer func() { recover() }()
		Bind(v, func(int) { panic("apply") })
	}()
	if len(v.subs) != 0 {
		t.Errorf("%d subscribers left", len(v.subs))
	}
}

// A VolumeControl reports the volume only when the slider moves; the
// mute button reports only the muted state.
func TestBindingVolumeMuteKeepsVolume(t *testing.T) {
	vol := NewValueFunc(0.5, nil) // every Set notifies
	muted := NewValue(false)
	vc := NewVolumeControl(1, nil)
	bindingRoot(t, vc)
	defer vc.BindVolume(vol)()
	defer vc.BindMuted(muted)()
	n := 0
	vol.Subscribe(func(float64) { n++ })
	vc.mute.Click()
	if !muted.Get() || n != 0 {
		t.Errorf("mute click: muted %v, %d volume reports", muted.Get(), n)
	}
}
