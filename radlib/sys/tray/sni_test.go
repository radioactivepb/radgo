//go:build unix && !darwin

package tray

import (
	"context"
	"errors"
	"image"
	"image/color"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// startBus runs a private session bus for the test, one that starts no
// services (#187), and points DBUS_SESSION_BUS_ADDRESS at it.
func startBus(t *testing.T) {
	t.Helper()
	testutil.StartBus(t, testutil.SessionBusEnv)
}

// startWatcher runs a StatusNotifierWatcher (what the panel provides)
// and returns the services that register with it.
func startWatcher(t *testing.T) (*dbus.Client, chan string) {
	bus, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bus.Close() })
	reg := make(chan string, 4)
	bus.Export(watcherPath, watcherIface, &dbus.Interface{Methods: map[string]dbus.Method{
		"RegisterStatusNotifierItem": {In: "s", Call: func(m *dbus.Message, a []any) ([]any, error) {
			reg <- a[0].(string)
			return nil, nil
		}},
	}})
	if _, err := bus.RequestName(context.Background(), watcherName, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	return bus, reg
}

func recv[T any](t *testing.T, ch chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(testutil.Scale(5 * time.Second)):
		t.Fatal("timed out")
	}
	var zero T
	return zero
}

func TestSNI(t *testing.T) {
	startBus(t)
	host, reg := startWatcher(t)
	ctx := context.Background()

	img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.NRGBA{10, 20, 30, 128})
	clicks := make(chan string, 8)
	toggles := make(chan bool, 8)
	activated := make(chan bool, 1)
	tr, err := New(context.Background(), &Options{
		ID: "org.example.Test", Title: "Test", Icon: "mail-unread", Image: img, Tooltip: "tip",
		OnActivate: func() { activated <- true },
		Menu: []*MenuItem{
			{Label: "_Open", OnClick: func() { clicks <- "open" }},
			{Label: "DND", Check: Checkbox, OnToggle: func(on bool) { toggles <- on }},
			{Separator: true},
			{Label: "Small", Check: Radio, Checked: true, OnToggle: func(on bool) { clicks <- "small" + map[bool]string{true: "+", false: "-"}[on] }},
			{Label: "Large", Check: Radio, OnToggle: func(on bool) { clicks <- "large" + map[bool]string{true: "+", false: "-"}[on] }},
			{Label: "More", Submenu: []*MenuItem{{Label: "Deep", Disabled: true}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	svc := recv(t, reg)

	props, err := host.GetAllProperties(ctx, svc, itemPath, itemIface)
	if err != nil {
		t.Fatal(err)
	}
	if props["Id"] != "org.example.Test" || props["IconName"] != "mail-unread" || props["Status"] != "Active" || props["Menu"] != menuPath || props["ItemIsMenu"] != false {
		t.Errorf("props %v", props)
	}
	pix := props["IconPixmap"].([]any)[0].([]any)
	if pix[0] != int32(1) || string(pix[2].([]byte)) != "\x80\x0a\x14\x1e" {
		t.Errorf("pixmap %v", pix)
	}
	if tt := props["ToolTip"].([]any); tt[2] != "tip" {
		t.Errorf("tooltip %v", tt)
	}
	if _, err := host.Call(ctx, svc, itemPath, itemIface, "Activate", "ii", int32(0), int32(0)); err != nil {
		t.Fatal(err)
	}
	recv(t, activated)

	vs, err := host.Call(ctx, svc, menuPath, menuIface, "GetLayout", "iias", int32(0), int32(-1), []string{})
	if err != nil {
		t.Fatal(err)
	}
	root := vs[1].([]any)
	items := root[2].([]any)
	if len(items) != 6 {
		t.Fatalf("%d items", len(items))
	}
	label := func(i int) map[string]any { return items[i].([]any)[1].(map[string]any) }
	if label(0)["label"] != "_Open" || label(1)["toggle-type"] != "checkmark" || label(2)["type"] != "separator" ||
		label(3)["toggle-state"] != int32(1) || label(5)["children-display"] != "submenu" {
		t.Errorf("layout %v", items)
	}
	deep := items[5].([]any)[2].([]any)[0].([]any)
	if deep[1].(map[string]any)["enabled"] != false {
		t.Errorf("submenu %v", deep)
	}

	updates := make(chan []any, 4)
	host.Subscribe(ctx, dbus.Match{Iface: menuIface, Member: "ItemsPropertiesUpdated"}, func(m *dbus.Message) {
		vs, _ := m.Values()
		updates <- vs[0].([]any)
	})
	event := func(id int32) {
		t.Helper()
		if _, err := host.Call(ctx, svc, menuPath, menuIface, "Event", "isvu", id, "clicked", int32(0), uint32(0)); err != nil {
			t.Fatal(err)
		}
	}
	event(1)
	if c := recv(t, clicks); c != "open" {
		t.Error(c)
	}
	event(2)
	if !recv(t, toggles) {
		t.Error("checkbox not on")
	}
	if u := recv(t, updates); u[0].([]any)[0] != int32(2) {
		t.Errorf("update %v", u)
	}
	event(5) // Large: Small turns off, Large on
	if a, b := recv(t, clicks), recv(t, clicks); a != "small-" || b != "large+" {
		t.Errorf("radio %s %s", a, b)
	}
	if u := recv(t, updates); len(u) != 2 {
		t.Errorf("radio update %v", u)
	}
	if _, err := host.Call(ctx, svc, menuPath, menuIface, "Event", "isvu", int32(99), "clicked", int32(0), uint32(0)); err == nil {
		t.Error("unknown item accepted")
	}

	// Setters signal the host.
	sigs := make(chan string, 4)
	host.Subscribe(ctx, dbus.Match{Iface: itemIface}, func(m *dbus.Message) { sigs <- m.Member })
	tr.SetTooltip("new")
	if s := recv(t, sigs); s != "NewToolTip" {
		t.Error(s)
	}
	tr.SetStatus(NeedsAttention)
	if s := recv(t, sigs); s != "NewStatus" {
		t.Error(s)
	}
	if v, _ := host.GetProperty(ctx, svc, itemPath, itemIface, "Status"); v != "NeedsAttention" {
		t.Errorf("status %v", v)
	}
	layouts := make(chan uint32, 1)
	host.Subscribe(ctx, dbus.Match{Iface: menuIface, Member: "LayoutUpdated"}, func(m *dbus.Message) {
		vs, _ := m.Values()
		layouts <- vs[0].(uint32)
	})
	tr.SetMenu([]*MenuItem{{Label: "Only"}})
	if rev := recv(t, layouts); rev != 2 {
		t.Errorf("revision %d", rev)
	}
}

func TestReregister(t *testing.T) {
	startBus(t)
	host, reg := startWatcher(t)
	tr, err := New(context.Background(), &Options{ID: "x", Icon: "y"})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	first := recv(t, reg)
	// The panel restarts: a new watcher takes the name.
	host.Close()
	_, reg2 := startWatcher(t)
	if again := recv(t, reg2); again != first {
		t.Errorf("registered %q then %q", first, again)
	}
}

func TestNoWatcher(t *testing.T) {
	startBus(t)
	if _, err := New(context.Background(), &Options{ID: "x"}); err != ErrUnavailable {
		t.Errorf("got %v", err)
	}
}

// TestGroupPropertiesBounded checks that GetGroupProperties answers each
// item once however often a caller repeats its ID. A 1 MB call naming
// one item with a 64x64 image 130,000 times took 106 s and allocated
// 105 GB (a PNG encoding per repeat) on the tray's handler goroutine.
func TestGroupPropertiesBounded(t *testing.T) {
	tr := &Tray{}
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for i := range img.Pix {
		img.Pix[i] = byte(i * 7)
	}
	tr.buildMenu([]*MenuItem{{Label: "x", Image: img}, {Label: "y"}})
	ids := make([]any, 130000)
	for i := range ids {
		ids[i] = int32(1 + i%2)
	}
	ids[0] = int32(99) // unknown IDs are skipped
	out, err := tr.menuInterface().Methods["GetGroupProperties"].Call(nil, []any{ids, []string{}})
	if err != nil {
		t.Fatal(err)
	}
	got := out[0].([]any)
	if len(got) != 2 {
		t.Fatalf("%d entries for 2 items", len(got))
	}
	for _, e := range got {
		f := e.([]any)
		if _, ok := f[1].(map[string]any)["icon-data"].([]byte); ok != (f[0] == int32(1)) {
			t.Errorf("item %v: icon-data %v", f[0], ok)
		}
	}
}

// TestNilOptionsAndCopy checks that New(ctx, nil) means all defaults and
// that New keeps its own copy of *o.
func TestNilOptionsAndCopy(t *testing.T) {
	startBus(t)
	if _, err := New(context.Background(), nil); err != ErrUnavailable {
		t.Errorf("no watcher: got %v", err)
	}
	_, reg := startWatcher(t)
	tr, err := New(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	tr.Close()
	recv(t, reg)
	o := &Options{ID: "x", Tooltip: "before"}
	tr, err = New(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	o.Tooltip = "after"
	if tr.o.Tooltip != "before" {
		t.Errorf("tooltip %q: New did not copy *o", tr.o.Tooltip)
	}
}

// TestNewCanceledContext checks that ctx bounds New's setup calls.
func TestNewCanceledContext(t *testing.T) {
	startBus(t)
	startWatcher(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if tr, err := New(ctx, &Options{ID: "x"}); err == nil {
		tr.Close()
		t.Error("New with a canceled context succeeded")
	} else if !errors.Is(err, context.Canceled) || errors.Is(err, ErrUnavailable) {
		t.Errorf("err %v, want context.Canceled and not ErrUnavailable", err)
	}
}

// TestNewStuckWatcher checks that New with a context that has no
// deadline stops on a watcher that accepts the registration but never
// replies, and that a deadline on ctx replaces the default bound.
func TestNewStuckWatcher(t *testing.T) {
	startBus(t)
	bus, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bus.Close() })
	release := make(chan struct{})
	t.Cleanup(func() { close(release) }) // runs before bus.Close
	bus.Export(watcherPath, watcherIface, &dbus.Interface{Methods: map[string]dbus.Method{
		"RegisterStatusNotifierItem": {In: "s", Call: func(*dbus.Message, []any) ([]any, error) {
			<-release
			return nil, nil
		}},
	}})
	if _, err := bus.RequestName(context.Background(), watcherName, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}

	// A deadline on ctx replaces the default bound, so a short one ends
	// New quickly.
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if tr, err := New(ctx, &Options{ID: "x"}); err == nil {
		tr.Close()
		t.Fatal("New with a short deadline on a stuck watcher succeeded")
	}

	// No deadline: the default bound ends it. The limit only keeps a
	// regression from hanging the run.
	done := make(chan error, 1)
	go func() {
		tr, err := New(context.Background(), &Options{ID: "x"})
		if err == nil {
			tr.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("New on a stuck watcher succeeded")
		}
	case <-time.After(testutil.Scale(defaultSetupTimeout + 25*time.Second)):
		t.Fatal("New(Background) still blocked on a stuck watcher")
	}
}

// Plasma 5.27 calls Activate on a left click whatever ItemIsMenu says, and
// opens the menu if that fails.
func TestActivateWithoutActionFails(t *testing.T) {
	startBus(t)
	host, reg := startWatcher(t)
	ctx := context.Background()
	tr, err := New(ctx, &Options{ID: "org.example.Test", Menu: []*MenuItem{{Label: "Only"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	svc := recv(t, reg)
	var ce *dbus.CallError
	if _, err := host.Call(ctx, svc, itemPath, itemIface, "Activate", "ii", int32(0), int32(0)); !errors.As(err, &ce) {
		t.Errorf("Activate = %v, want an error", err)
	}
	if v, err := host.GetProperty(ctx, svc, itemPath, itemIface, "ItemIsMenu"); err != nil || v != true {
		t.Errorf("ItemIsMenu = %v, %v", v, err)
	}
}

// menuHost is a panel's side of a tray with a menu: the calls it makes
// about the menu and what OnMenu was given.
type menuHost struct {
	t     *testing.T
	tr    *Tray
	bus   *dbus.Client
	svc   string
	calls chan bool
}

// newMenuHost starts a tray whose OnMenu reports to calls and then runs
// onMenu, if set. An AboutToShow without "opened" counts as closed after
// wait.
func newMenuHost(t *testing.T, wait time.Duration, onMenu func(*Tray, bool)) *menuHost {
	t.Helper()
	old := openWait
	openWait = testutil.Scale(wait)
	t.Cleanup(func() { openWait = old })
	startBus(t)
	bus, reg := startWatcher(t)
	h := &menuHost{t: t, bus: bus, calls: make(chan bool, 16)}
	ready := make(chan *Tray, 1)
	var err error
	h.tr, err = New(context.Background(), &Options{ID: "x",
		Menu: []*MenuItem{{Label: "Item"}, {Label: "Sub", Submenu: []*MenuItem{{Label: "Deep"}}}},
		OnMenu: func(open bool) {
			h.calls <- open
			if onMenu != nil {
				tr := <-ready
				ready <- tr
				onMenu(tr, open)
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ready <- h.tr
	t.Cleanup(func() { h.tr.Close() })
	h.svc = recv(t, reg)
	return h
}

func (h *menuHost) call(method, sig string, args ...any) []any {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testutil.Scale(5*time.Second))
	defer cancel()
	vs, err := h.bus.Call(ctx, h.svc, menuPath, menuIface, method, sig, args...)
	if err != nil {
		h.t.Fatal(method, ": ", err)
	}
	return vs
}

func (h *menuHost) aboutToShow(id int32) bool { return h.call("AboutToShow", "i", id)[0].(bool) }

func (h *menuHost) event(id int32, what string) {
	h.call("Event", "isvu", id, what, int32(0), uint32(0))
}

// ran checks the OnMenu calls made before the last call was answered.
func (h *menuHost) ran(want ...bool) {
	h.t.Helper()
	var got []bool
	for len(h.calls) > 0 {
		got = append(got, <-h.calls)
	}
	if !slices.Equal(got, want) {
		h.t.Errorf("OnMenu ran %v, want %v", got, want)
	}
}

// quiet checks that OnMenu does not run for longer than the wait for
// "opened".
func (h *menuHost) quiet() {
	h.t.Helper()
	select {
	case v := <-h.calls:
		h.t.Errorf("OnMenu(%v) ran unasked", v)
	case <-time.After(openWait * 3 / 2):
	}
}

// KDE Plasma calls AboutToShow as the menu opens and sends "opened" right
// after.
func TestOnMenuPlasma(t *testing.T) {
	h := newMenuHost(t, 200*time.Millisecond, nil)
	for range 2 {
		if h.aboutToShow(0) {
			t.Error("AboutToShow: true for an unchanged menu")
		}
		h.ran(true) // before the answer
		h.event(0, "opened")
		h.quiet()
		h.event(0, "closed")
		h.ran(false)
		h.event(0, "closed")
		h.ran()
	}
}

// GNOME sends "opened" and then calls AboutToShow.
func TestOnMenuGNOME(t *testing.T) {
	h := newMenuHost(t, 200*time.Millisecond, nil)
	h.event(0, "opened")
	h.ran(true)
	h.aboutToShow(0)
	h.ran()
	h.quiet()
	h.event(0, "closed")
	h.ran(false)
}

// GNOME also calls AboutToShow as it loads the menu, with nothing opened.
func TestOnMenuAboutToShowAlone(t *testing.T) {
	h := newMenuHost(t, 50*time.Millisecond, nil)
	for range 2 {
		h.aboutToShow(0)
		h.ran(true)
		if recv(t, h.calls) {
			t.Fatal("OnMenu(true) twice")
		}
		h.quiet()
	}
}

// The answer to AboutToShow says whether OnMenu changed the menu.
func TestOnMenuChanges(t *testing.T) {
	var n atomic.Int32
	h := newMenuHost(t, 5*time.Second, func(tr *Tray, open bool) {
		if open && n.Add(1) != 3 {
			tr.SetMenu([]*MenuItem{{Label: "Fresh"}})
		}
	})
	if !h.aboutToShow(0) {
		t.Error("AboutToShow: false after SetMenu in OnMenu")
	}
	layout := h.call("GetLayout", "iias", int32(0), int32(-1), []string{})[1].([]any)
	if got := layout[2].([]any)[0].([]any)[1].(map[string]any)["label"]; got != "Fresh" {
		t.Errorf("label %v", got)
	}
	if h.aboutToShow(0) {
		t.Error("AboutToShow: true with the menu open already")
	}
	h.call("EventGroup", "a(isvu)", []any{[]any{int32(0), "closed", dbus.Variant{Sig: "i", Value: int32(0)}, uint32(0)}})
	h.ran(true, false)

	vs := h.call("AboutToShowGroup", "ai", []any{int32(2), int32(0)})
	if !reflect.DeepEqual(vs[0], []any{int32(0)}) || len(vs[1].([]any)) != 0 {
		t.Errorf("AboutToShowGroup after a change: %v", vs)
	}
	h.event(0, "closed")
	h.ran(true, false)

	vs = h.call("AboutToShowGroup", "ai", []any{int32(0)})
	if len(vs[0].([]any)) != 0 {
		t.Errorf("AboutToShowGroup without a change: %v", vs)
	}
	h.call("EventGroup", "a(isvu)", []any{
		[]any{int32(0), "closed", dbus.Variant{Sig: "i", Value: int32(0)}, uint32(0)},
		[]any{int32(0), "opened", dbus.Variant{Sig: "i", Value: int32(0)}, uint32(0)},
	})
	h.ran(true, false, true)
}

// Submenus open and close without OnMenu.
func TestOnMenuSubmenus(t *testing.T) {
	h := newMenuHost(t, 50*time.Millisecond, nil)
	h.aboutToShow(2)
	h.event(2, "opened")
	h.event(2, "closed")
	h.call("AboutToShowGroup", "ai", []any{int32(2)})
	h.ran()
	h.event(0, "opened")
	h.event(2, "closed")
	h.ran(true)
	h.quiet()
}

// Close ends the wait for "opened", also from OnMenu itself.
func TestOnMenuClose(t *testing.T) {
	h := newMenuHost(t, 200*time.Millisecond, nil)
	h.aboutToShow(0)
	h.ran(true)
	h.tr.Close()
	h.quiet()

	closed := make(chan struct{}, 2)
	h = newMenuHost(t, 200*time.Millisecond, func(tr *Tray, open bool) {
		tr.Close()
		closed <- struct{}{}
	})
	ctx, cancel := context.WithTimeout(context.Background(), testutil.Scale(5*time.Second))
	defer cancel()
	// The answer is lost with the connection.
	h.bus.CallNoReply(h.svc, menuPath, menuIface, "AboutToShow", "i", int32(0))
	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal("Close in OnMenu hangs")
	}
	h.ran(true)
	h.quiet()
}
