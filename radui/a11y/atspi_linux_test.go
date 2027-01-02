//go:build linux

package a11y

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testutil"
)

// privateBus starts a private bus for the test (testutil.StartBus: no
// service is ever activated on it, and the rest of the desktop session
// is cut off) and points both the session and the accessibility bus at
// it.
func privateBus(t *testing.T) string {
	t.Helper()
	testutil.StartBus(t, testutil.SessionBusEnv)
	addr := os.Getenv(testutil.SessionBusEnv)
	t.Setenv("AT_SPI_BUS_ADDRESS", addr)
	return addr
}

// client is a test-side bus connection that collects signals.
type client struct {
	t   *testing.T
	k   *conn
	sig chan *dbus.Message
}

func newClient(t *testing.T, serve func(c *dbus.Conn, m *dbus.Message)) *client {
	c, err := dbus.Dial()
	if err != nil {
		t.Fatal(err)
	}
	cl := &client{t: t, sig: make(chan *dbus.Message, 256)}
	cl.k = newConn(c, func(m *dbus.Message) {
		if m.Type == dbus.Signal && m.Sender != "org.freedesktop.DBus" {
			select {
			case cl.sig <- m:
			default:
			}
		} else if serve != nil {
			serve(c, m)
		}
	}, nil)
	t.Cleanup(cl.k.close)
	return cl
}

func (c *client) call(dest, path, iface, member, sig string, args ...any) []any {
	c.t.Helper()
	vs, err := c.k.call(dest, path, iface, member, sig, args...)
	if err != nil {
		c.t.Fatalf("%s.%s on %s: %v", iface, member, path, err)
	}
	return vs
}

func (c *client) prop(dest, path, iface, name string) any {
	c.t.Helper()
	return c.call(dest, path, ifProps, "Get", "ss", iface, name)[0]
}

func sampleTree(name string, text string, focus uint64) *Tree {
	t := &Tree{Root: 1, Focus: focus, Nodes: map[uint64]*Node{
		1: {ID: 1, Role: RoleWindow, Name: "Window", States: Active, Bounds: gfx.Rect{W: 400, H: 300}, Children: []uint64{2, 3, 4}},
		2: {ID: 2, Role: RoleButton, Name: name, States: Focusable | Default, Bounds: gfx.Rect{X: 10, Y: 10, W: 80, H: 30}, Actions: []Action{Click}},
		3: {ID: 3, Role: RoleTextField, Name: "Name", States: Focusable | Editable, Bounds: gfx.Rect{X: 10, Y: 50, W: 200, H: 30},
			Text: &Text{Value: text, Caret: len(text), SelStart: len(text), SelEnd: len(text)}},
		4: {ID: 4, Role: RoleSlider, States: Focusable | Horizontal, Bounds: gfx.Rect{X: 10, Y: 90, W: 200, H: 20},
			Value: &Value{Min: 0, Max: 10, Step: 1, Now: 3}, Actions: []Action{Increment, Decrement}},
	}}
	if n := t.Nodes[focus]; n != nil {
		n.States |= Focused
	}
	return t
}

func TestAdapter(t *testing.T) {
	privateBus(t)
	t.Setenv("RADUI_A11Y", "1")
	// The registry: answers Embed with the desktop's reference.
	embedded := make(chan []any, 1)
	reg := newClient(t, func(c *dbus.Conn, m *dbus.Message) {
		if m.Member == "Embed" {
			vs, _ := m.Values()
			embedded <- vs
			c.ReplyValues(m, "(so)", []any{c.Name, rootPath})
		} else {
			c.ReplyValues(m, "")
		}
	})
	reg.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName", "su", "org.a11y.atspi.Registry", uint32(4))

	reqs := make(chan Request, 16)
	a, err := Open(context.Background(), &Options{AppName: "test app", Version: "1.0", OnRequest: func(r Request) { reqs <- r }})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	app := a.bus.c.Name
	select {
	case vs := <-embedded:
		if ref := vs[0].([]any); ref[0] != app || ref[1] != rootPath {
			t.Errorf("embedded %v", ref)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no Embed")
	}
	if !a.Active() {
		t.Error("not active with RADUI_A11Y=1")
	}

	cl := newClient(t, nil)
	cl.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "AddMatch", "s", "type='signal',sender='"+app+"'")
	a.Update(7, sampleTree("OK", "héllo wörld", 2))
	if m := <-cl.sig; m.Member != "ChildrenChanged" || m.Path != rootPath {
		t.Errorf("first signal %s on %s", m.Member, m.Path)
	}
	// The window is active already, which only the first tree says (radgo
	// #264).
	if m := <-cl.sig; m.Iface != evWindow || m.Member != "Activate" || m.Path != nodePath(7, 1) {
		t.Errorf("second signal %s.%s on %s", m.Iface, m.Member, m.Path)
	}
	m := <-cl.sig
	if vs, _ := m.Values(); m.Member != "StateChanged" || m.Path != nodePath(7, 2) || vs[0] != "focused" || vs[1] != int32(1) {
		t.Errorf("third signal %s %v on %s", m.Member, vs, m.Path)
	}
	// A window without the keyboard is only added.
	quiet := sampleTree("OK", "", 2)
	quiet.Nodes[1].States &^= Active
	a.Update(8, quiet)
	a.Update(8, sampleTree("OK", "", 2)) // its focus was known before
	a.Update(8, quiet)
	a.Remove(8)
	// An active window without a focus, or with one not in the tree.
	lost := sampleTree("OK", "", 99)
	a.Update(8, lost)
	a.Remove(8)
	for _, want := range []string{
		"root ChildrenChanged add", "8_1 Activate ", "8_1 StateChanged active", "8_2 StateChanged focused",
		"8_1 Deactivate ", "8_1 StateChanged active", "root ChildrenChanged remove",
		"root ChildrenChanged add", "8_1 Activate ", "root ChildrenChanged remove",
	} {
		m := <-cl.sig
		vs, _ := m.Values()
		if got := fmt.Sprintf("%s %s %s", strings.TrimPrefix(m.Path, pathPrefix), m.Member, vs[0]); got != want {
			t.Errorf("second window: %s, want %s", got, want)
		}
	}

	// The application.
	if v := cl.prop(app, rootPath, ifAcc, "Name"); v != "test app" {
		t.Errorf("app name %v", v)
	}
	if v := cl.call(app, rootPath, ifAcc, "GetRole", "")[0]; v != uint32(75) {
		t.Errorf("app role %v", v)
	}
	if v := cl.prop(app, rootPath, ifApp, "ToolkitName"); v != "radui" {
		t.Errorf("toolkit %v", v)
	}
	kids := cl.call(app, rootPath, ifAcc, "GetChildren", "")[0].([]any)
	if len(kids) != 1 || kids[0].([]any)[1] != nodePath(7, 1) {
		t.Fatalf("app children %v", kids)
	}
	win := nodePath(7, 1)
	if v := cl.prop(app, win, ifAcc, "Parent"); !reflect.DeepEqual(v, []any{app, rootPath}) {
		t.Errorf("window parent %v", v)
	}
	if v := cl.call(app, win, ifAcc, "GetRoleName", "")[0]; v != "frame" {
		t.Errorf("window role %v", v)
	}

	btn := nodePath(7, 2)
	if v := cl.prop(app, btn, ifAcc, "Name"); v != "OK" {
		t.Errorf("button name %v", v)
	}
	if v := cl.call(app, btn, ifAcc, "GetIndexInParent", "")[0]; v != int32(0) {
		t.Errorf("index %v", v)
	}
	st := cl.call(app, btn, ifAcc, "GetState", "")[0].([]any)
	lo := st[0].(uint32)
	hi := st[1].(uint32)
	for _, b := range []int{sFocusable, sFocused, sEnabled, sSensitive, sShowing, sVisible} {
		if lo&(1<<b) == 0 {
			t.Errorf("button lacks state %d (%b)", b, lo)
		}
	}
	if hi&(1<<(sIsDefault-32)) == 0 {
		t.Errorf("button not default (%b)", hi)
	}
	ifaces := cl.call(app, btn, ifAcc, "GetInterfaces", "")[0]
	if !reflect.DeepEqual(ifaces, []string{ifAcc, ifComp, ifAction}) {
		t.Errorf("interfaces %v", ifaces)
	}
	if v := cl.call(app, btn, ifComp, "GetExtents", "u", uint32(1))[0]; !reflect.DeepEqual(v, []any{int32(10), int32(10), int32(80), int32(30)}) {
		t.Errorf("extents %v", v)
	}
	if v := cl.call(app, win, ifComp, "GetAccessibleAtPoint", "iiu", int32(20), int32(60), uint32(1))[0]; v.([]any)[1] != nodePath(7, 3) {
		t.Errorf("at point %v", v)
	}
	if v := cl.call(app, btn, ifAction, "GetActions", "")[0]; !reflect.DeepEqual(v, []any{[]any{"click", "", ""}}) {
		t.Errorf("actions %v", v)
	}
	if v := cl.call(app, btn, ifAction, "DoAction", "i", int32(0))[0]; v != true {
		t.Errorf("DoAction %v", v)
	}
	if r := <-reqs; r != (Request{Window: 7, Node: 2, Kind: DoAction, Action: Click}) {
		t.Errorf("request %+v", r)
	}

	// Text, in characters.
	field := nodePath(7, 3)
	if v := cl.prop(app, field, ifText, "CharacterCount"); v != int32(11) {
		t.Errorf("character count %v", v)
	}
	if v := cl.prop(app, field, ifText, "CaretOffset"); v != int32(11) {
		t.Errorf("caret %v", v)
	}
	if v := cl.call(app, field, ifText, "GetText", "ii", int32(1), int32(-1))[0]; v != "éllo wörld" {
		t.Errorf("GetText %q", v)
	}
	if v := cl.call(app, field, ifText, "GetStringAtOffset", "iu", int32(8), uint32(1)); !reflect.DeepEqual(v, []any{"wörld", int32(6), int32(11)}) {
		t.Errorf("word at 8: %v", v)
	}
	if v := cl.call(app, field, ifText, "GetTextAtOffset", "iu", int32(2), uint32(0)); !reflect.DeepEqual(v, []any{"l", int32(2), int32(3)}) {
		t.Errorf("char at 2: %v", v)
	}
	if v := cl.call(app, field, ifText, "GetCharacterAtOffset", "i", int32(1))[0]; v != int32('é') {
		t.Errorf("char %v", v)
	}
	cl.call(app, field, ifText, "SetSelection", "iii", int32(0), int32(1), int32(7))
	if r := <-reqs; r.Kind != SetSelection || r.Start != len("h") || r.End != len("héllo w") {
		t.Errorf("selection request %+v", r)
	}
	cl.call(app, field, ifEdit, "InsertText", "isi", int32(5), "!!", int32(1))
	if r := <-reqs; r.Kind != InsertText || r.Start != len("héllo") || r.Str != "!" {
		t.Errorf("insert request %+v", r)
	}

	// Value.
	slider := nodePath(7, 4)
	if v := cl.prop(app, slider, ifValue, "MaximumValue"); v != 10.0 {
		t.Errorf("max %v", v)
	}
	cl.call(app, slider, ifProps, "Set", "ssv", ifValue, "CurrentValue", dbus.Variant{Sig: "d", Value: 6.5})
	if r := <-reqs; r.Kind != SetValue || r.Number != 6.5 || r.Node != 4 {
		t.Errorf("value request %+v", r)
	}

	// Errors for what isn't there.
	if _, err := cl.k.call(app, pathPrefix+"7_99", ifAcc, "GetRole", ""); err == nil {
		t.Error("missing node answered")
	}
	if _, err := cl.k.call(app, btn, ifText, "GetText", "ii", int32(0), int32(1)); err == nil {
		t.Error("button answered as text")
	}

	// Events for a changed tree: focus moves to the field, the button
	// is renamed, text is typed, the slider moves.
	for len(cl.sig) > 0 {
		<-cl.sig
	}
	next := sampleTree("Save", "héllo, wörld", 3)
	next.Nodes[4].Value.Now = 4
	next.Nodes[3].Description = "Copy"
	a.Update(7, next)
	var got []string
	deadline := time.After(5 * time.Second)
	for len(got) < 5 {
		select {
		case m := <-cl.sig:
			vs, _ := m.Values()
			got = append(got, strings.TrimPrefix(m.Path, pathPrefix)+" "+m.Member+":"+vs[0].(string)+":"+fmtArgs(vs[1:4]))
		case <-deadline:
			t.Fatalf("events so far: %q", got)
		}
	}
	// The field gets the focus and changes at once: nothing of its text
	// is told, as Orca would take the caret as the focus having moved and
	// say nothing (radgo #651). The focus comes last.
	want := []string{
		"7_2 StateChanged:focused:0 0 0",
		"7_2 PropertyChange:accessible-name:0 0 Save",
		"7_3 PropertyChange:accessible-description:0 0 Copy",
		"7_4 PropertyChange:accessible-value:0 0 4",
		"7_3 StateChanged:focused:1 0 0",
	}
	if !reflect.DeepEqual(got[:len(want)], want) {
		t.Errorf("events\n got %q\nwant %q", got, want)
	}
	// Typing in the field that has the focus is told.
	typed := sampleTree("Save", "héllo, wörld!", 3)
	typed.Nodes[4].Value.Now = 4
	typed.Nodes[3].Description = "Copy"
	a.Update(7, typed)
	for _, want := range []string{"TextChanged insert", "TextCaretMoved ", "TextSelectionChanged "} {
		select {
		case m := <-cl.sig:
			vs, _ := m.Values()
			if got := fmt.Sprintf("%s %s", m.Member, vs[0]); m.Path != field || got != want {
				t.Errorf("typing: %s on %s, want %s", got, m.Path, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no text event", want)
		}
	}
	// A value that moved by itself is not told, but is there when asked.
	still := sampleTree("Saved", "héllo, wörld!", 3)
	still.Nodes[4].Value.Now, still.Nodes[4].Value.Quiet = 5, true
	still.Nodes[3].Description = "Copy"
	a.Update(7, still)
	select {
	case m := <-cl.sig:
		vs, _ := m.Values()
		if got := fmt.Sprintf("%s %s", m.Member, vs[0]); got != "PropertyChange accessible-name" {
			t.Errorf("a quiet value: %s on %s", got, m.Path)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no name event")
	}
	if got := cl.call(app, slider, ifProps, "Get", "ss", ifValue, "CurrentValue"); got[0] != 5.0 {
		t.Errorf("value %v", got)
	}
	a.Remove(7)
	select {
	case m := <-cl.sig:
		vs, _ := m.Values()
		if m.Member != "ChildrenChanged" || vs[0] != "remove" {
			t.Errorf("remove event %s %v", m.Member, vs)
		}
	case <-time.After(5 * time.Second):
		t.Error("no remove event")
	}
}

// skipWindow reads the events of an active window's first tree: the
// window is added, active, and has a focused node.
func (c *client) skipWindow() {
	for range 3 {
		<-c.sig
	}
}

func fmtArgs(vs []any) string {
	var parts []string
	for _, v := range vs {
		parts = append(parts, fmt.Sprint(v))
	}
	return strings.Join(parts, " ")
}

// registryPaths are where distributions install the AT-SPI registry
// daemon.
var registryPaths = []string{
	"/usr/libexec/at-spi2-registryd",
	"/usr/lib/at-spi2-core/at-spi2-registryd",
	"/usr/lib/at-spi2/at-spi2-registryd",
}

// TestPyatspi checks the adapter against the real AT-SPI registry and
// libatspi through pyatspi, the way Orca sees an app. It needs
// at-spi2-core and python3-pyatspi.
//
// Everything runs on one private bus that activates nothing: the test
// starts the registry itself and answers org.a11y.Bus.GetAddress in
// place of at-spi-bus-launcher. The launcher was used before (#87): it
// starts an accessibility bus of its own, which on Fedora is dbus-broker
// and activates the registry through the user's systemd, so the
// registry ran in the real session and the test could not register
// with it. The test skips when no registry can be started.
func TestPyatspi(t *testing.T) {
	py := os.Getenv("RADUI_PYATSPI") // a python with pyatspi
	if py == "" {
		py = "python3"
	}
	registryd := ""
	for _, p := range registryPaths {
		if _, err := os.Stat(p); err == nil {
			registryd = p
			break
		}
	}
	if registryd == "" {
		t.Skip("no at-spi2-registryd")
	}
	if exec.Command(py, "-c", "import pyatspi").Run() != nil {
		t.Skip("no pyatspi (set RADUI_PYATSPI to a python that has it)")
	}
	addr := privateBus(t)
	t.Setenv("RADUI_A11Y", "1")
	home := t.TempDir()
	t.Setenv("HOME", home)
	// The adapter finds the accessibility bus as on a desktop, by asking
	// org.a11y.Bus on the session bus; the registry and pyatspi are told
	// it with AT_SPI_BUS_ADDRESS.
	os.Unsetenv("AT_SPI_BUS_ADDRESS")
	childEnv := append(os.Environ(), "AT_SPI_BUS_ADDRESS="+addr)
	owned := make(chan struct{})
	var ownedOnce sync.Once
	launcher := newClient(t, func(c *dbus.Conn, m *dbus.Message) {
		switch {
		case m.Type == dbus.Signal && m.Member == "NameOwnerChanged":
			if vs, _ := m.Values(); len(vs) == 3 && vs[0] == "org.a11y.atspi.Registry" && vs[2] != "" {
				ownedOnce.Do(func() { close(owned) })
			}
		case m.Type == dbus.MethodCall && m.Member == "GetAddress":
			c.ReplyValues(m, "s", addr)
		case m.Type == dbus.MethodCall:
			c.ReplyError(m, "org.freedesktop.DBus.Error.UnknownMethod")
		}
	})
	launcher.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "AddMatch", "s",
		"type='signal',sender='org.freedesktop.DBus',member='NameOwnerChanged',arg0='org.a11y.atspi.Registry'")
	launcher.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName", "su", "org.a11y.Bus", uint32(4))

	reg := exec.Command(registryd)
	reg.Env = childEnv
	reg.Dir = home
	var stderr bytes.Buffer
	reg.Stderr = &stderr
	reg.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // to stop anything it starts too
	if err := reg.Start(); err != nil {
		t.Skipf("no AT-SPI registry: %v", err)
	}
	exited := make(chan struct{})
	go func() { reg.Wait(); close(exited) }()
	t.Cleanup(func() { syscall.Kill(-reg.Process.Pid, syscall.SIGKILL); <-exited })
	// Wait until the registry owns its name or exits; no clock.
	select {
	case <-owned:
	case <-exited:
		t.Skipf("no AT-SPI registry reachable: %s exited: %s", registryd, stderr.String())
	}

	reqs := make(chan Request, 16)
	a, err := Open(context.Background(), &Options{AppName: "pyatspi test", OnRequest: func(r Request) { reqs <- r }})
	if err != nil {
		t.Fatalf("couldn't register with the AT-SPI registry: %v", err)
	}
	defer a.Close()
	a.Update(1, sampleTree("OK", "héllo wörld", 2))

	check := exec.Command(py, "testdata/pyatspi_check.py")
	check.Env = childEnv
	out, err := check.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := `application 'pyatspi test'
  frame 'Window' 0,0,400,300 active
    push button 'OK' 10,10,80,30 focused is default
    entry 'Name' 10,50,200,30 editable
    slider '' 10,90,200,20
action click True
text 'héllo wörld' 11 11
word ('wörld', 6, 11)
value 0.0 3.0 10.0
parent Window 1
at Name
`
	if got := string(out); got != want {
		t.Errorf("pyatspi saw\n%s\nwant\n%s", got, want)
	}
	var got []Request
	for len(reqs) > 0 {
		got = append(got, <-reqs)
	}
	wantReqs := []Request{
		{Window: 1, Node: 2, Kind: DoAction, Action: Click},
		{Window: 1, Node: 3, Kind: SetText, Str: "new"},
		{Window: 1, Node: 4, Kind: SetValue, Number: 6},
	}
	if !reflect.DeepEqual(got, wantReqs) {
		t.Errorf("requests %+v", got)
	}
}

func TestTextExtents(t *testing.T) {
	nan := math.NaN()
	// "ab cd\nxy": "ab " soft-wraps before "cd", then a hard break.
	// "x" and "y" form one cluster, as in a ligature.
	tx := &Text{Value: "ab cd\nxy", Lines: []TextLine{
		{Start: 0, End: 3, Bounds: gfx.Rect{X: 10, Y: 20, W: 30, H: 10}, X: []float64{10, 20, 30, 40}},
		{Start: 3, End: 5, Bounds: gfx.Rect{X: 10, Y: 30, W: 20, H: 10}, X: []float64{10, 20, 30}},
		{Start: 6, End: 8, Bounds: gfx.Rect{X: 10, Y: 40, W: 20, H: 10}, X: []float64{10, nan, 30}},
	}}
	for _, c := range []struct {
		b    int
		want gfx.Rect
	}{
		{0, gfx.Rect{X: 10, Y: 20, W: 10, H: 10}},
		{2, gfx.Rect{X: 30, Y: 20, W: 10, H: 10}},
		{3, gfx.Rect{X: 10, Y: 30, W: 10, H: 10}}, // the wrap belongs to the next line
		{5, gfx.Rect{X: 30, Y: 30, W: 0, H: 10}},  // hard line break
		{6, gfx.Rect{X: 10, Y: 40, W: 20, H: 10}}, // whole cluster
		{7, gfx.Rect{X: 10, Y: 40, W: 20, H: 10}},
		{8, gfx.Rect{X: 30, Y: 40, W: 0, H: 10}}, // end of text
	} {
		if got := charBox(tx, c.b); got != c.want {
			t.Errorf("charBox(%d) = %v, want %v", c.b, got, c.want)
		}
	}
	for _, c := range []struct {
		x, y float64
		want int
	}{
		{15, 25, 0}, {35, 25, 2}, {12, 35, 3}, {25, 45, 6}, {5, 25, -1}, {45, 35, -1}, {15, 55, -1},
	} {
		if got := offsetAt(tx, c.x, c.y); got != c.want {
			t.Errorf("offsetAt(%v, %v) = %d, want %d", c.x, c.y, got, c.want)
		}
	}
	for _, c := range []struct{ off, st, en int }{{0, 0, 3}, {2, 0, 3}, {3, 3, 6}, {5, 3, 6}, {6, 6, 8}, {8, 6, 8}} {
		if st, en := span(tx.Value, tx.Lines, c.off, 3); st != c.st || en != c.en {
			t.Errorf("line span at %d = %d..%d, want %d..%d", c.off, st, en, c.st, c.en)
		}
	}
	// Without a layout, lines end at line breaks.
	if st, en := span(tx.Value, nil, 1, 3); st != 0 || en != 6 {
		t.Errorf("unlaid-out line span %d..%d", st, en)
	}
}

// Radui-go issue #168: Text.Lines may be only the lines on screen. The
// last supplied line ended at the end of the whole text, and an offset
// before the first supplied line got the last line's range.
func TestSpanPartialLines(t *testing.T) {
	s := "aaa\nbbb\nccc\nddd"
	lines := []TextLine{{Start: 4, End: 7}, {Start: 8, End: 11}} // "bbb", "ccc"
	for _, c := range []struct{ off, st, en int }{
		{0, 0, 4}, {3, 0, 4}, // above the supplied lines: its own line
		{4, 4, 8}, {7, 4, 8},
		{8, 8, 12}, {9, 8, 12}, {11, 8, 12}, // the last supplied line ends at its break
		{12, 12, 15}, {13, 12, 15}, {15, 12, 15}, // below: its own line
	} {
		if st, en := span(s, lines, c.off, 3); st != c.st || en != c.en {
			t.Errorf("line span at %d = %d..%d %q, want %d..%d", c.off, st, en, sub(s, st, en), c.st, c.en)
		}
	}
	// A soft-wrapped hard line partly on screen: rows "ef" and "gh" of
	// "abcdefgh\nij" are supplied; text around them is cut at the rows.
	s = "abcdefgh\nij"
	lines = []TextLine{{Start: 4, End: 6}, {Start: 6, End: 8}}
	for _, c := range []struct{ off, st, en int }{
		{1, 0, 4}, {4, 4, 6}, {6, 6, 9}, {8, 6, 9}, {9, 9, 11},
	} {
		if st, en := span(s, lines, c.off, 3); st != c.st || en != c.en {
			t.Errorf("wrapped line span at %d = %d..%d %q, want %d..%d", c.off, st, en, sub(s, st, en), c.st, c.en)
		}
	}
	// "\r\n" breaks belong to the last supplied line.
	s = "aa\r\nbb\r\ncc"
	lines = []TextLine{{Start: 0, End: 2}}
	if st, en := span(s, lines, 1, 3); st != 0 || en != 4 {
		t.Errorf("CRLF line span = %d..%d, want 0..4", st, en)
	}
	if st, en := span(s, lines, 5, 3); st != 4 || en != 8 {
		t.Errorf("line after CRLF span = %d..%d, want 4..8", st, en)
	}
}

// An incremental tree patches the parent links to what a full update
// makes.
func TestIncrementalParents(t *testing.T) {
	node := func(id uint64, kids ...uint64) *Node { return &Node{ID: id, Role: RoleLabel, Children: kids} }
	t1 := &Tree{Root: 1, Nodes: map[uint64]*Node{1: node(1, 2, 3), 2: node(2, 4, 5), 3: node(3), 4: node(4), 5: node(5)}}
	// 5 moves under 3, 4 goes, 6 arrives under 2.
	t2 := &Tree{Root: 1, Nodes: map[uint64]*Node{1: t1.Nodes[1], 2: node(2, 6), 3: node(3, 5), 5: t1.Nodes[5], 6: node(6)},
		Prev: t1, Changed: []uint64{2, 3, 6}, Removed: []uint64{4}}
	a := &Adapter{windows: map[uint32]*window{}}
	a.Update(7, t1)
	a.Update(7, t2)
	got := a.windows[7].parent
	want := map[uint64]uint64{2: 1, 3: 1, 5: 3, 6: 2}
	if !maps.Equal(got, want) {
		t.Errorf("parents %v, want %v", got, want)
	}
	// A tree made from another one than the window has is taken whole.
	t3 := &Tree{Root: 1, Nodes: map[uint64]*Node{1: node(1, 9), 9: node(9)}, Prev: t1, Changed: []uint64{}}
	a.Update(7, t3)
	if got := a.windows[7].parent; !maps.Equal(got, map[uint64]uint64{9: 1}) {
		t.Errorf("stale Prev: parents %v", got)
	}
}

// TestPropertiesSetMalformed checks that Properties.Set refuses calls
// with too few arguments or a value of the wrong type instead of
// panicking or storing zero.
func TestPropertiesSetMalformed(t *testing.T) {
	a := &Adapter{windows: map[uint32]*window{}}
	a.appID.Store(7)
	tree := sampleTree("OK", "", 0)
	slider := target{win: 1, w: &window{tree: tree}, n: tree.Nodes[4]}
	root := target{root: true}
	for _, c := range []struct {
		name string
		t    target
		vs   []any
	}{
		{"no args", root, nil},
		{"iface only", root, []any{ifApp}},
		{"Id no value", root, []any{ifApp, "Id"}},
		{"Id string", root, []any{ifApp, "Id", "x"}},
		{"Id uint32", root, []any{ifApp, "Id", uint32(3)}},
		{"Id bad iface type", root, []any{int32(1), "Id", int32(3)}},
		{"CurrentValue no value", slider, []any{ifValue, "CurrentValue"}},
		{"CurrentValue int32", slider, []any{ifValue, "CurrentValue", int32(6)}},
		{"CurrentValue string", slider, []any{ifValue, "CurrentValue", "6"}},
		{"CurrentValue nil", slider, []any{ifValue, "CurrentValue", nil}},
	} {
		_, _, req, ok := a.answer(c.t, ifProps, "Set", c.vs)
		if ok || req != nil {
			t.Errorf("%s: ok %v, request %v; want refused", c.name, ok, req)
		}
	}
	if id := a.appID.Load(); id != 7 {
		t.Errorf("app id %d after malformed sets, want 7", id)
	}
	// Well-formed calls still work.
	if _, _, _, ok := a.answer(root, ifProps, "Set", []any{ifApp, "Id", int32(9)}); !ok || a.appID.Load() != 9 {
		t.Errorf("Set Id: ok %v, id %d", ok, a.appID.Load())
	}
	_, _, req, ok := a.answer(slider, ifProps, "Set", []any{ifValue, "CurrentValue", 6.5})
	if !ok || req == nil || req.Kind != SetValue || req.Number != 6.5 || req.Node != 4 || req.Window != 1 {
		t.Errorf("Set CurrentValue: ok %v, request %+v", ok, req)
	}
}

// TestMissingParent checks that a parent link to a node the tree does
// not have gives no parent instead of a nil-pointer panic.
func TestMissingParent(t *testing.T) {
	a := &Adapter{bus: &conn{c: &dbus.Conn{Name: ":1.1"}}, windows: map[uint32]*window{}}
	tree := sampleTree("OK", "", 0)
	delete(tree.Nodes, 1) // the root, parent of node 2
	w := &window{tree: tree, parent: map[uint64]uint64{2: 1}}
	tg := target{win: 1, w: w, n: tree.Nodes[2]}
	if i := a.indexInParent(tg); i != -1 {
		t.Errorf("indexInParent %d, want -1", i)
	}
	if ref := a.parentRef(tg); !reflect.DeepEqual(ref, a.nullRef()) {
		t.Errorf("parentRef %v, want %v", ref, a.nullRef())
	}
	b := tree.Nodes[2].Bounds
	if x, y, _, _ := a.rel(tg, b, 2); x != int32(b.X) || y != int32(b.Y) {
		t.Errorf("parent-relative position %d,%d, want %v,%v", x, y, b.X, b.Y)
	}
}

// TestCloseTwice checks that Close may be called again, and from
// several goroutines at once, and unregisters the application once.
func TestCloseTwice(t *testing.T) {
	privateBus(t)
	unembeds := make(chan struct{}, 64)
	reg := newClient(t, func(c *dbus.Conn, m *dbus.Message) {
		switch m.Member {
		case "Embed":
			c.ReplyValues(m, "(so)", []any{c.Name, rootPath})
		case "Unembed":
			unembeds <- struct{}{}
		default:
			c.ReplyValues(m, "")
		}
	})
	reg.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName", "su", "org.a11y.atspi.Registry", uint32(4))
	const n = 32
	for _, concurrent := range []bool{false, true} {
		a, err := Open(context.Background(), &Options{AppName: "test app"})
		if err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		done := make(chan struct{}, n)
		for range n {
			if concurrent {
				go func() { <-start; a.Close(); done <- struct{}{} }()
			} else {
				a.Close()
				done <- struct{}{}
			}
		}
		close(start)
		for range n {
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("Close hangs")
			}
		}
		select {
		case <-unembeds:
		case <-time.After(5 * time.Second):
			t.Fatal("no Unembed")
		}
		select {
		case <-unembeds:
			t.Errorf("concurrent %v: Unembed sent more than once", concurrent)
		case <-time.After(100 * time.Millisecond):
		}
		for len(unembeds) > 0 {
			<-unembeds
		}
		// The connections are gone: a later Close must not touch them.
		a.bus, a.session = nil, nil
		a.Close()
	}
}

// TestConcurrentServe races requests on the bus goroutine against
// Update and Remove on another goroutine, then against Close. Run it
// with -race.
func TestConcurrentServe(t *testing.T) {
	privateBus(t)
	t.Setenv("RADUI_A11Y", "1")
	reg := newClient(t, func(c *dbus.Conn, m *dbus.Message) {
		if m.Member == "Embed" {
			c.ReplyValues(m, "(so)", []any{c.Name, rootPath})
		} else if m.Member != "Unembed" {
			c.ReplyValues(m, "")
		}
	})
	reg.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName", "su", "org.a11y.atspi.Registry", uint32(4))
	a, err := Open(context.Background(), &Options{AppName: "test app", OnRequest: func(Request) {}})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	app := a.bus.c.Name
	a.Update(7, sampleTree("OK", "text", 2))

	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		cl := newClient(t, nil)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				// Errors are expected once the adapter closes.
				for _, id := range []uint64{1, 2, 3, 4} {
					p := nodePath(7, id)
					cl.k.call(app, p, ifAcc, "GetIndexInParent", "")
					cl.k.call(app, p, ifProps, "Get", "ss", ifAcc, "Parent")
					cl.k.call(app, p, ifComp, "GetExtents", "u", uint32(2))
				}
				cl.k.call(app, rootPath, ifAcc, "GetChildren", "")
				cl.k.call(app, nodePath(7, 4), ifProps, "Set", "ssv", ifValue, "CurrentValue", dbus.Variant{Sig: "d", Value: 1.0})
			}
		}()
	}
	// Updates, full and incremental, and removals while requests run.
	deadline := time.Now().Add(300 * time.Millisecond)
	for i := 0; time.Now().Before(deadline); i++ {
		prev := sampleTree("OK", fmt.Sprint(i), 2)
		a.Update(7, prev)
		next := sampleTree("OK", fmt.Sprint(i+1), 3)
		delete(next.Nodes, 4)
		next.Nodes[1].Children = []uint64{2, 3}
		next.Prev, next.Changed, next.Removed = prev, []uint64{1, 3}, []uint64{4}
		a.Update(7, next)
		if i%5 == 0 {
			a.Remove(7)
		}
	}
	// Close while requests are still in flight.
	closed := make(chan struct{})
	go func() { a.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("Close hangs with requests in flight")
	}
	close(stop)
	wg.Wait()
}

// RADUI_A11Y forces Active on only for true values (strconv.ParseBool),
// checked through Open on a private bus with no org.a11y.Status.
func TestOpenRADUIA11YEnv(t *testing.T) {
	privateBus(t)
	reg := newClient(t, func(c *dbus.Conn, m *dbus.Message) {
		if m.Member == "Embed" {
			c.ReplyValues(m, "(so)", []any{c.Name, rootPath})
		} else {
			c.ReplyValues(m, "")
		}
	})
	reg.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName", "su", "org.a11y.atspi.Registry", uint32(4))
	for _, tc := range []struct {
		env  string
		want bool
	}{{"true", true}, {"1", true}, {"0", false}, {"", false}, {"yes", false}} {
		t.Run("env="+tc.env, func(t *testing.T) {
			t.Setenv("RADUI_A11Y", tc.env)
			a, err := Open(context.Background(), &Options{AppName: "env test"})
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			if got := a.Active(); got != tc.want {
				t.Errorf("RADUI_A11Y=%q: Active() = %v, want %v", tc.env, got, tc.want)
			}
		})
	}
}

// An open popup (Expanded without Expandable, as a combo box whose list
// shows) reports the expanded state, as its StateChanged event says.
func TestStatesExpanded(t *testing.T) {
	has := func(s State, b int) bool {
		lo, hi := atspiStates(target{n: &Node{States: s}})
		if b < 32 {
			return lo&(1<<b) != 0
		}
		return hi&(1<<(b-32)) != 0
	}
	if !has(Expanded|HasPopup, sExpanded) || has(Expanded|HasPopup, sCollapsed) {
		t.Error("expanded popup")
	}
	if !has(Expandable, sCollapsed) || has(Expandable, sExpanded) {
		t.Error("collapsed")
	}
	if !has(Expandable|Expanded, sExpanded) {
		t.Error("expanded")
	}
}

// A toast is a notification (the role Orca announces), and appearing
// sends showing, which is when Orca reads it.
func TestNotificationShowing(t *testing.T) {
	privateBus(t)
	t.Setenv("RADUI_A11Y", "1")
	reg := newClient(t, func(c *dbus.Conn, m *dbus.Message) {
		if m.Member == "Embed" {
			c.ReplyValues(m, "(so)", []any{c.Name, rootPath})
		} else {
			c.ReplyValues(m, "")
		}
	})
	reg.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName", "su", "org.a11y.atspi.Registry", uint32(4))
	a, err := Open(context.Background(), &Options{AppName: "toast"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	app := a.bus.c.Name
	cl := newClient(t, nil)
	cl.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "AddMatch", "s", "type='signal',sender='"+app+"'")
	tr := sampleTree("OK", "", 2)
	a.Update(1, tr)
	cl.skipWindow()

	next := sampleTree("OK", "", 2)
	next.Nodes[5] = &Node{ID: 5, Role: RoleAlert, Name: "Saved", Bounds: gfx.Rect{X: 100, Y: 200, W: 100, H: 40}}
	next.Nodes[1].Children = append(next.Nodes[1].Children, 5)
	a.Update(1, next)
	var got []string
	deadline := time.After(5 * time.Second)
	for len(got) < 2 {
		select {
		case m := <-cl.sig:
			vs, _ := m.Values()
			got = append(got, strings.TrimPrefix(m.Path, pathPrefix)+" "+m.Member+":"+vs[0].(string)+":"+fmtArgs(vs[1:3]))
		case <-deadline:
			t.Fatalf("events so far: %q", got)
		}
	}
	want := []string{"1_1 ChildrenChanged:add:3 0", "1_5 StateChanged:showing:1 0"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("events\n got %q\nwant %q", got, want)
	}
	if v := cl.call(app, nodePath(1, 5), ifAcc, "GetRole", "")[0]; v != uint32(101) {
		t.Errorf("toast role %v, want 101 (notification)", v)
	}
	if v := cl.call(app, nodePath(1, 5), ifAcc, "GetRoleName", "")[0]; v != "notification" {
		t.Errorf("toast role name %v", v)
	}
}

// silentRegistry claims the registry's name on the private bus and never
// answers Embed, so Open waits there until its context is done. It
// reports each Unembed on the returned channel.
func silentRegistry(t *testing.T) <-chan []any {
	unembed := make(chan []any, 4)
	reg := newClient(t, func(c *dbus.Conn, m *dbus.Message) {
		switch m.Member {
		case "Embed":
			// no reply
		case "Unembed":
			vs, _ := m.Values()
			unembed <- vs
		default:
			c.ReplyValues(m, "")
		}
	})
	reg.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName", "su", "org.a11y.atspi.Registry", uint32(4))
	return unembed
}

// TestOpenCancelWhileRegistering cancels ctx while Open waits for the
// registry: Open must return with the context's error (not
// ErrUnsupported), unregister, and leave no goroutine behind. The call
// timeout is raised out of reach, so only the cancel can end the wait.
func TestOpenCancelWhileRegistering(t *testing.T) {
	privateBus(t)
	unembed := silentRegistry(t)
	old := callTimeout
	callTimeout = 24 * time.Hour
	t.Cleanup(func() { callTimeout = old })
	base := runtime.NumGoroutine()

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	a, err := Open(ctx, nil)
	if a != nil {
		a.Close()
		t.Fatal("got an adapter")
	}
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want context.Canceled and not ErrUnsupported", err)
	}
	<-unembed
	waitGoroutines(t, base)
}

func TestOpenDeadline(t *testing.T) {
	privateBus(t)
	silentRegistry(t)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_, err := Open(ctx, &Options{AppName: "deadline"})
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want context.DeadlineExceeded and not ErrUnsupported", err)
	}
}

// TestOpenNoServiceIsUnsupported checks that with a live ctx a bus with
// no accessibility service still gives ErrUnsupported.
func TestOpenNoServiceIsUnsupported(t *testing.T) {
	privateBus(t)
	t.Setenv("AT_SPI_BUS_ADDRESS", "")
	_, err := Open(context.Background(), nil)
	if !errors.Is(err, ErrUnsupported) || errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

// TestOpenCancelAfterOpen checks that ctx bounds the opening only: once
// Open returned, cancelling ctx leaves the Adapter working.
func TestOpenCancelAfterOpen(t *testing.T) {
	privateBus(t)
	t.Setenv("RADUI_A11Y", "1")
	reg := newClient(t, func(c *dbus.Conn, m *dbus.Message) {
		if m.Member == "Embed" {
			c.ReplyValues(m, "(so)", []any{c.Name, rootPath})
		} else if m.Member != "Unembed" {
			c.ReplyValues(m, "")
		}
	})
	reg.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName", "su", "org.a11y.atspi.Registry", uint32(4))
	ctx, cancel := context.WithCancel(context.Background())
	a, err := Open(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	cancel()
	a.Update(1, sampleTree("OK", "", 2))
	cl := newClient(t, nil)
	if got := cl.prop(a.bus.c.Name, nodePath(1, 2), ifAcc, "Name"); got != "OK" {
		t.Errorf("Name after cancel = %v, want OK", got)
	}
	if got := cl.prop(a.bus.c.Name, rootPath, ifAcc, "Name"); got != filepath.Base(os.Args[0]) {
		t.Errorf("default AppName = %v, want %q", got, filepath.Base(os.Args[0]))
	}
}

// silentBus listens on a unix socket in a test directory and never
// answers, so a bus dial to it waits in the handshake. Each accepted
// connection is offered on the returned channel (the test need not take
// it) and closed at the end of the test.
func silentBus(t *testing.T) (addr string, accepted <-chan *net.UnixConn) {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "silent")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	ch := make(chan *net.UnixConn, 4)
	stop := make(chan struct{})
	done := make(chan struct{})
	var mu sync.Mutex
	var conns []net.Conn
	go func() {
		defer close(done)
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
			select {
			case ch <- c.(*net.UnixConn):
			case <-stop:
				return
			}
		}
	}()
	t.Cleanup(func() {
		close(stop)
		l.Close()
		<-done
		mu.Lock()
		for _, c := range conns {
			c.Close()
		}
		mu.Unlock()
	})
	return "unix:path=" + sock, ch
}

// TestOpenCancelWhileDialing cancels ctx while Open waits in a bus
// handshake: Open must return the context's error and leave no
// goroutine behind, for the session bus and for the accessibility bus.
func TestOpenCancelWhileDialing(t *testing.T) {
	for _, which := range []string{"session", "accessibility"} {
		t.Run(which, func(t *testing.T) {
			addr, accepted := silentBus(t)
			if which == "session" {
				t.Setenv("DBUS_SESSION_BUS_ADDRESS", addr)
			} else {
				privateBus(t)
				t.Setenv("AT_SPI_BUS_ADDRESS", addr)
			}
			base := runtime.NumGoroutine()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			server := make(chan *net.UnixConn, 1)
			go func() {
				c := <-accepted // Open is in the handshake now
				server <- c
				cancel()
			}()
			a, err := Open(ctx, nil)
			if a != nil {
				a.Close()
				t.Fatal("got an adapter")
			}
			if !errors.Is(err, context.Canceled) || errors.Is(err, ErrUnsupported) {
				t.Fatalf("err = %v, want context.Canceled and not ErrUnsupported", err)
			}
			// The dial must have been interrupted, not left to finish in
			// the background: its socket is closed by the time Open
			// returns.
			if !peerClosed(t, <-server) {
				t.Error("the bus dial's socket is still open after Open returned")
			}
			waitGoroutines(t, base)
		})
	}
}

// TestOpenDeadlineWhileDialing gives Open short deadlines that expire
// in a bus handshake. The socket's deadline is ctx's and can fire just
// before ctx records it; Open must still return ctx's error, never
// ErrUnsupported.
func TestOpenDeadlineWhileDialing(t *testing.T) {
	addr, _ := silentBus(t) // accepted conns are not taken; silentBus copes
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", addr)
	n := 200
	if testing.Short() {
		n = 50
	}
	for i := range n {
		d := time.Duration(1+i%5) * time.Millisecond
		ctx, cancel := context.WithTimeout(context.Background(), d)
		a, err := Open(ctx, nil)
		cancel()
		if a != nil {
			a.Close()
			t.Fatal("got an adapter")
		}
		if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrUnsupported) {
			t.Fatalf("try %d (deadline %v): err = %v, want context.DeadlineExceeded and not ErrUnsupported", i, d, err)
		}
	}
}

// peerClosed reports whether the other end of c has closed, reading
// what is queued without waiting.
func peerClosed(t *testing.T, c *net.UnixConn) bool {
	t.Helper()
	rc, err := c.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	buf := make([]byte, 4096)
	err = rc.Read(func(fd uintptr) bool {
		for {
			n, _, err := syscall.Recvfrom(int(fd), buf, syscall.MSG_DONTWAIT)
			switch {
			case err == syscall.EINTR:
				continue
			case err != nil: // EAGAIN: nothing queued, still open
				return true
			case n == 0:
				closed = true
				return true
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return closed
}

// waitGoroutines waits for the goroutine count to fall back to base.
// It has no time limit of its own: a leak hangs the test until go
// test's -timeout, whose dump shows the goroutines left.
func waitGoroutines(t *testing.T, base int) {
	t.Helper()
	for runtime.NumGoroutine() > base {
		time.Sleep(10 * time.Millisecond)
	}
}

// TestForeignBus is issue #107: an accessibility bus whose daemon runs as
// another user, or whose user can't be read, is refused before Open
// registers anything on it, with an error wrapping ErrUnsupported. The
// private bus really runs as this user, so the uid is faked through
// peerUID; the last case leaves the real SO_PEERCRED read in place.
func TestForeignBus(t *testing.T) {
	privateBus(t)
	embedded := make(chan struct{}, 4)
	reg := newClient(t, func(c *dbus.Conn, m *dbus.Message) {
		if m.Member == "Embed" {
			embedded <- struct{}{}
			c.ReplyValues(m, "(so)", []any{c.Name, rootPath})
		} else {
			c.ReplyValues(m, "")
		}
	})
	reg.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName", "su", "org.a11y.atspi.Registry", uint32(4))

	for _, tc := range []struct {
		name string
		uid  func(*dbus.Conn) (int, error)
	}{
		{"other user", func(*dbus.Conn) (int, error) { return os.Getuid() + 1, nil }},
		{"root", func(*dbus.Conn) (int, error) { return 0, nil }},
		{"not a unix socket", func(*dbus.Conn) (int, error) { return -1, dbus.ErrNotUnixSocket }},
		{"unreadable", func(*dbus.Conn) (int, error) { return -1, errors.ErrUnsupported }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "root" && os.Getuid() == 0 {
				t.Skip("running as root")
			}
			old := peerUID
			peerUID = tc.uid
			defer func() { peerUID = old }()
			a, err := Open(context.Background(), &Options{AppName: "test"})
			if err == nil {
				a.Close()
				t.Fatal("opened on another user's bus")
			}
			if !errors.Is(err, ErrUnsupported) || !errors.Is(err, errForeignBus) {
				t.Errorf("err = %v, want ErrUnsupported and errForeignBus", err)
			}
		})
	}
	t.Run("same user", func(t *testing.T) {
		a, err := Open(context.Background(), &Options{AppName: "test"})
		if err != nil {
			t.Fatal(err)
		}
		a.Close()
	})
	// Embed reached the registry exactly once: from "same user", and
	// never from a refused Open. The same-user Open waited for Embed's
	// reply, so the registry has already seen every Embed sent to it.
	if n := len(embedded); n != 1 {
		t.Errorf("registry saw %d Embed calls, want 1", n)
	}
}
