//go:build unix

package portal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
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

// fakePortal implements enough of xdg-desktop-portal for the tests.
type fakePortal struct {
	t       *testing.T
	bus     *dbus.Conn
	v1      atomic.Bool // Settings version 1: no ReadOne
	empty   atomic.Bool // answer every call with an empty reply
	bare    atomic.Bool // no appearance settings, as some desktops
	mu      sync.Mutex
	calls   []fakeCall
	closed  []string // request paths closed by the client
	scheme  uint32
	pending map[string]bool
	prints  []printFakeCall // print_test.go
}

type fakeCall struct {
	member, parent, title string
	opts                  map[string]any
	flags                 uint32 // Inhibit
}

func newFakePortal(t *testing.T) *fakePortal {
	bus, err := dbus.Dial()
	if err != nil {
		t.Fatal(err)
	}
	f := &fakePortal{t: t, bus: bus, scheme: 1, pending: map[string]bool{}}
	if _, err := bus.CallValues("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName", "su", false, busName, uint32(4)); err != nil {
		t.Fatal(err)
	}
	owned := make(chan bool)
	go f.serve(owned)
	select {
	case <-owned:
	case <-time.After(testutil.Scale(5 * time.Second)):
		t.Fatal("fake portal never owned its name")
	}
	t.Cleanup(func() { bus.Close() })
	return f
}

func (f *fakePortal) serve(owned chan bool) {
	for {
		m, err := f.bus.Read()
		if err != nil {
			return
		}
		if m.Type == dbus.Signal && m.Member == "NameAcquired" {
			if vs, _ := m.Values(); len(vs) == 1 && vs[0] == busName {
				close(owned)
			}
			continue
		}
		if m.Type != dbus.MethodCall {
			continue
		}
		if f.empty.Load() {
			f.bus.ReplyValues(m, "")
			continue
		}
		vs, err := m.Values()
		if err != nil {
			f.bus.ReplyError(m, "org.freedesktop.DBus.Error.InvalidArgs")
			continue
		}
		switch m.Iface + "." + m.Member {
		case ifSettings + ".ReadOne", ifSettings + ".Read":
			if f.v1.Load() && m.Member == "ReadOne" {
				f.bus.ReplyError(m, "org.freedesktop.DBus.Error.UnknownMethod")
				continue
			}
			var v any
			if f.bare.Load() {
				// The answer of xdg-desktop-portal 1.18 for a key the
				// desktop's backends don't have (contrast on KDE 5.27 and
				// GNOME 46, accent-color on GNOME 46).
				f.bus.ReplyError(m, "org.freedesktop.portal.Error.NotFound")
				continue
			}
			switch vs[0].(string) + " " + vs[1].(string) {
			case "org.freedesktop.appearance color-scheme":
				v = dbus.Variant{Sig: "u", Value: f.scheme}
			case "org.freedesktop.appearance accent-color":
				v = dbus.Variant{Sig: "(ddd)", Value: []any{0.25, 0.5, 1.0}}
			case "org.freedesktop.appearance contrast":
				v = dbus.Variant{Sig: "u", Value: uint32(1)}
			default:
				f.bus.ReplyError(m, "org.freedesktop.portal.Error.NotFound")
				continue
			}
			if f.v1.Load() {
				v = dbus.Variant{Sig: "v", Value: v} // as old portals did
			}
			f.bus.ReplyValues(m, "v", v)
		case ifFileChooser + ".OpenFile", ifFileChooser + ".SaveFile", "org.freedesktop.portal.OpenURI.OpenURI":
			opts := vs[2].(map[string]any)
			c := fakeCall{member: m.Member, parent: vs[0].(string), title: vs[1].(string), opts: opts}
			f.mu.Lock()
			f.calls = append(f.calls, c)
			f.mu.Unlock()
			sender := strings.ReplaceAll(strings.TrimPrefix(m.Sender, ":"), ".", "_")
			handle := objPath + "/request/" + sender + "/" + opts["handle_token"].(string)
			if c.title == "empty" {
				f.bus.ReplyValues(m, "") // no handle: must not panic the client
				continue
			}
			if c.title == "slow" {
				// The dialog opens, but the reply to the call itself is
				// late: the caller's context ends before it comes.
				f.mu.Lock()
				f.pending[handle] = true
				f.mu.Unlock()
				time.Sleep(300 * time.Millisecond)
			}
			f.bus.ReplyValues(m, "o", handle)
			switch c.title {
			case "slow":
			case "badsig":
				f.bus.EmitValues(handle, ifRequest, "Response", "sa{sv}", "x", map[string]any{"uris": []string{"file:///tmp/x"}})
			case "cancel":
				f.bus.EmitValues(handle, ifRequest, "Response", "ua{sv}", uint32(1), map[string]any{})
			case "hang":
				f.mu.Lock()
				f.pending[handle] = true
				f.mu.Unlock()
			default:
				res := map[string]any{"uris": []string{"file:///tmp/a%20b.png", "file:///tmp/c.txt"}}
				if cf, ok := opts["current_filter"]; ok {
					res["current_filter"] = dbus.Variant{Sig: "(sa(us))", Value: cf}
				}
				f.bus.EmitValues(handle, ifRequest, "Response", "ua{sv}", uint32(0), res)
			}
		case "org.freedesktop.portal.OpenURI.OpenDirectory":
			opts := vs[2].(map[string]any)
			f.mu.Lock()
			f.calls = append(f.calls, fakeCall{member: m.Member, parent: vs[0].(string), title: fmt.Sprintf("%T", vs[1]), opts: opts})
			f.mu.Unlock()
			sender := strings.ReplaceAll(strings.TrimPrefix(m.Sender, ":"), ".", "_")
			handle := objPath + "/request/" + sender + "/" + opts["handle_token"].(string)
			f.bus.ReplyValues(m, "o", handle)
			f.bus.EmitValues(handle, ifRequest, "Response", "ua{sv}", uint32(0), map[string]any{})
		case "org.freedesktop.portal.Background.RequestBackground":
			opts := vs[1].(map[string]any)
			f.mu.Lock()
			f.calls = append(f.calls, fakeCall{member: m.Member, parent: vs[0].(string), opts: opts})
			f.mu.Unlock()
			sender := strings.ReplaceAll(strings.TrimPrefix(m.Sender, ":"), ".", "_")
			handle := objPath + "/request/" + sender + "/" + opts["handle_token"].(string)
			f.bus.ReplyValues(m, "o", handle)
			f.bus.EmitValues(handle, ifRequest, "Response", "ua{sv}", uint32(0),
				map[string]any{"background": true, "autostart": opts["autostart"]})
		case "org.freedesktop.portal.Inhibit.Inhibit":
			opts := vs[2].(map[string]any)
			sender := strings.ReplaceAll(strings.TrimPrefix(m.Sender, ":"), ".", "_")
			handle := objPath + "/request/" + sender + "/" + opts["handle_token"].(string)
			f.mu.Lock()
			f.pending[handle] = true
			flags, _ := vs[1].(uint32)
			f.calls = append(f.calls, fakeCall{member: m.Member, parent: vs[0].(string), opts: opts, flags: flags})
			f.mu.Unlock()
			if opts["reason"] == "slow" {
				time.Sleep(300 * time.Millisecond) // inhibited, but the reply is late
			}
			f.bus.ReplyValues(m, "o", handle)
		case ifPrint + ".PreparePrint", ifPrint + ".Print":
			f.printCall(m, vs)
		case ifScreenshot + ".Screenshot", ifScreenshot + ".PickColor":
			f.screenshotCall(m, vs)
		case ifRequest + ".Close":
			f.mu.Lock()
			f.closed = append(f.closed, m.Path)
			f.mu.Unlock()
		default:
			f.bus.ReplyError(m, "org.freedesktop.DBus.Error.UnknownMethod")
		}
	}
}

func (f *fakePortal) lastCall() fakeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[len(f.calls)-1]
}

func TestSettings(t *testing.T) {
	startBus(t)
	f := newFakePortal(t)
	p, err := Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	ctx := context.Background()
	if cs, err := p.ColorScheme(ctx); err != nil || cs != Dark {
		t.Errorf("color scheme %v %v", cs, err)
	}
	if r, g, b, ok, err := p.AccentColor(ctx); err != nil || !ok || r != 0.25 || g != 0.5 || b != 1 {
		t.Errorf("accent %v %v %v %v %v", r, g, b, ok, err)
	}
	if hc, err := p.HighContrast(ctx); err != nil || !hc {
		t.Errorf("contrast %v %v", hc, err)
	}
	var e *Error
	if _, err := p.Setting(ctx, "x", "y"); !errors.As(err, &e) || e.Name != "org.freedesktop.portal.Error.NotFound" {
		t.Errorf("missing setting: %v", err)
	}

	got := make(chan ColorScheme, 1)
	stop := p.WatchColorScheme(func(c ColorScheme) { got <- c })
	f.bus.EmitValues(objPath, ifSettings, "SettingChanged", "ssv", "org.freedesktop.appearance", "color-scheme", dbus.Variant{Sig: "u", Value: uint32(2)})
	select {
	case c := <-got:
		if c != Light {
			t.Errorf("changed to %v", c)
		}
	case <-time.After(testutil.Scale(5 * time.Second)):
		t.Fatal("no SettingChanged")
	}
	stop()

	f.v1.Store(true)
	if cs, err := p.ColorScheme(ctx); err != nil || cs != Dark {
		t.Errorf("v1 color scheme %v %v", cs, err)
	}
}

func TestFileChooser(t *testing.T) {
	startBus(t)
	f := newFakePortal(t)
	p, err := Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	ctx := context.Background()
	opts := FileOptions{
		Parent: "wayland:abc", Title: "Open", AcceptLabel: "_Open", Folder: "/home/x",
		Filters: []Filter{{Name: "Images", Patterns: []string{"*.png"}, MIMEs: []string{"image/jpeg"}}, {Name: "All", Patterns: []string{"*"}}},
		Filter:  1, Multiple: true,
	}
	r, err := p.OpenFile(ctx, &opts)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(r.Paths, []string{"/tmp/a b.png", "/tmp/c.txt"}) || !r.HasFilter || r.Filter.Name != "All" {
		t.Errorf("result %+v", r)
	}
	c := f.lastCall()
	wantFilters := []any{
		[]any{"Images", []any{[]any{uint32(0), "*.png"}, []any{uint32(1), "image/jpeg"}}},
		[]any{"All", []any{[]any{uint32(0), "*"}}},
	}
	if c.member != "OpenFile" || c.parent != "wayland:abc" || c.title != "Open" || c.opts["multiple"] != true ||
		c.opts["accept_label"] != "_Open" || !reflect.DeepEqual(c.opts["filters"], wantFilters) ||
		!reflect.DeepEqual(c.opts["current_folder"], []byte("/home/x\x00")) {
		t.Errorf("call %+v", c)
	}

	if _, err := p.OpenFolder(ctx, &FileOptions{}); err != nil || f.lastCall().opts["directory"] != true {
		t.Errorf("folder: %v %+v", err, f.lastCall())
	}
	if _, err := p.SaveFile(ctx, &FileOptions{}, "new.txt", "/tmp/old.txt"); err != nil ||
		f.lastCall().opts["current_name"] != "new.txt" || !reflect.DeepEqual(f.lastCall().opts["current_file"], []byte("/tmp/old.txt\x00")) {
		t.Errorf("save: %v %+v", err, f.lastCall())
	}
	if _, err := p.OpenFile(ctx, &FileOptions{Title: "cancel"}); err != ErrCancelled {
		t.Errorf("cancel: %v", err)
	}
	// Ending the context closes the dialog.
	cctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	if _, err := p.OpenFile(cctx, &FileOptions{Title: "hang"}); err != context.DeadlineExceeded {
		t.Errorf("hang: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	f.mu.Lock()
	if len(f.closed) != 1 || !f.pending[f.closed[0]] {
		t.Errorf("closed %v, pending %v", f.closed, f.pending)
	}
	f.mu.Unlock()

	if err := p.OpenURI(ctx, "", "https://example.com/", true); err != nil || f.lastCall().title != "https://example.com/" || f.lastCall().opts["ask"] != true {
		t.Errorf("open uri: %v %+v", err, f.lastCall())
	}
	if err := p.OpenURI(ctx, "", "FILE:///etc/passwd", false); err == nil {
		t.Error("file URI opened")
	}
	dirFile, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dirFile.Close()
	if err := p.OpenDirectory(ctx, "x11:1", dirFile); err != nil || f.lastCall().member != "OpenDirectory" || f.lastCall().parent != "x11:1" {
		t.Errorf("open directory: %v %+v", err, f.lastCall())
	} else {
		t.Logf("fd arrived as %s", f.lastCall().title)
	}

	// Many goroutines at once.
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := p.OpenFile(ctx, &FileOptions{}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
}

// A context that ends while the call itself is in flight must still close
// the dialog the portal opened: its handle is known from the token.
func TestCancelDuringCall(t *testing.T) {
	startBus(t)
	f := newFakePortal(t)
	p, err := Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := p.OpenFile(ctx, &FileOptions{Title: "slow"}); err != context.DeadlineExceeded {
		t.Fatalf("slow: %v", err)
	}
	deadline := time.Now().Add(testutil.Scale(3 * time.Second))
	for {
		f.mu.Lock()
		closed := append([]string(nil), f.closed...)
		pending := f.pending
		f.mu.Unlock()
		if len(closed) == 1 && pending[closed[0]] {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("dialog not closed: closed %v, pending %v", closed, pending)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Inhibit: release closes the request object, and so does a context that
// ends while the call is in flight (the inhibition may already exist).
func TestInhibitClose(t *testing.T) {
	startBus(t)
	f := newFakePortal(t)
	p, err := Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	waitClosed := func(n int) []string {
		t.Helper()
		deadline := time.Now().Add(testutil.Scale(3 * time.Second))
		for {
			f.mu.Lock()
			closed := append([]string(nil), f.closed...)
			f.mu.Unlock()
			if len(closed) >= n {
				return closed
			}
			if time.Now().After(deadline) {
				t.Fatalf("closed %v, want %d", closed, n)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	release, err := p.Inhibit(context.Background(), "", InhibitIdle|InhibitSuspend, "playing")
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	if n := len(f.calls); n == 0 || f.calls[n-1].member != "Inhibit" || f.calls[n-1].flags != 12 {
		t.Errorf("portal got calls %+v, want Inhibit with flags 12", f.calls)
	}
	f.mu.Unlock()
	release()
	first := waitClosed(1)[0]

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := p.Inhibit(ctx, "", InhibitSuspend, "slow"); err != context.DeadlineExceeded {
		t.Fatalf("slow inhibit: %v", err)
	}
	closed := waitClosed(2)
	f.mu.Lock()
	defer f.mu.Unlock()
	if closed[1] == first || !f.pending[closed[1]] {
		t.Fatalf("closed %v, inhibitions %v", closed, f.pending)
	}
}

// A desktop without an appearance key has no preference; it is not an
// error.
func TestSettingsMissing(t *testing.T) {
	startBus(t)
	f := newFakePortal(t)
	f.bare.Store(true)
	p, err := Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	ctx := context.Background()
	if cs, err := p.ColorScheme(ctx); err != nil || cs != NoPreference {
		t.Errorf("color scheme %v %v", cs, err)
	}
	if _, _, _, ok, err := p.AccentColor(ctx); err != nil || ok {
		t.Errorf("accent %v %v", ok, err)
	}
	if hc, err := p.HighContrast(ctx); err != nil || hc {
		t.Errorf("contrast %v %v", hc, err)
	}
	var e *Error
	if _, err := p.Setting(ctx, "org.freedesktop.appearance", "contrast"); !errors.As(err, &e) {
		t.Errorf("Setting: %v", err)
	}
}

// KDE's dialog, given current_file alone, suggests the name without its
// extension, so the name goes along. A Filter with nothing in it, which
// xdg-desktop-portal refuses ("invalid filter: no filters"), asks for
// every file.
func TestSaveNameAndEmptyFilter(t *testing.T) {
	startBus(t)
	f := newFakePortal(t)
	p, err := Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	ctx := context.Background()
	for _, tc := range []struct {
		name, file string
		want       any
	}{
		{"", "/tmp/b ü %20#.txt", "b ü %20#.txt"},
		{"new.txt", "/tmp/old.txt", "new.txt"},
		{"", "/tmp/\xff.txt", nil},
		{"", "", nil},
	} {
		if _, err := p.SaveFile(ctx, nil, tc.name, tc.file); err != nil {
			t.Fatal(err)
		}
		if got := f.lastCall().opts["current_name"]; got != tc.want {
			t.Errorf("SaveFile(%q, %q): current_name %#v, want %#v", tc.name, tc.file, got, tc.want)
		}
	}
	if _, err := p.OpenFile(ctx, &FileOptions{Filters: []Filter{{Name: "All files"}}}); err != nil {
		t.Fatal(err)
	}
	want := []any{[]any{"All files", []any{[]any{uint32(0), "*"}}}}
	if got := f.lastCall().opts["filters"]; !reflect.DeepEqual(got, want) {
		t.Errorf("filters %#v", got)
	}
}

// A portal that exits or restarts while a dialog is open never sends
// that request's Response: the call must end rather than wait for ever.
func TestPortalGone(t *testing.T) {
	startBus(t)
	f := newFakePortal(t)
	p, err := Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	ctx, cancel := context.WithTimeout(context.Background(), testutil.Scale(10*time.Second))
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := p.OpenFile(ctx, &FileOptions{Title: "hang"})
		done <- err
	}()
	for deadline := time.Now().Add(testutil.Scale(5 * time.Second)); ; time.Sleep(10 * time.Millisecond) {
		f.mu.Lock()
		n := len(f.pending)
		f.mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the request never arrived")
		}
	}
	f.bus.Close()
	if err := <-done; !errors.Is(err, ErrUnavailable) {
		t.Errorf("portal gone: %v", err)
	}
}

// The same when the portal is replaced as soon as it has taken the
// request, before the caller can ask the bus anything: the new one knows
// nothing of it.
func TestPortalReplacedAtOnce(t *testing.T) {
	startBus(t)
	own := func(flags uint32) *dbus.Conn {
		c, err := dbus.Dial()
		if err != nil {
			t.Error(err)
			return nil
		}
		t.Cleanup(func() { c.Close() })
		if _, err := c.CallValues("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus",
			"RequestName", "su", false, busName, flags); err != nil {
			t.Error(err)
		}
		return c
	}
	old := own(1 | 4) // allows its replacement
	p, err := Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	replaced := make(chan struct{})
	go func() {
		defer close(replaced)
		for {
			m, err := old.Read()
			if err != nil {
				return
			}
			if m.Type != dbus.MethodCall {
				continue
			}
			vs, err := m.Values()
			if err != nil || len(vs) != 3 {
				t.Error("bad call:", vs, err)
				return
			}
			token, _ := vs[2].(map[string]any)["handle_token"].(string)
			own(2 | 4) // replaces the old one
			old.ReplyValues(m, "o", p.prefix+token)
			return
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), testutil.Scale(5*time.Second))
	defer cancel()
	if _, err := p.OpenFile(ctx, &FileOptions{}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("portal replaced: %v", err)
	}
	<-replaced
}

// A Response whose body is not (ua{sv}) is not a success.
func TestBadResponse(t *testing.T) {
	startBus(t)
	newFakePortal(t)
	p, err := Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if r, err := p.OpenFile(context.Background(), &FileOptions{Title: "badsig"}); err == nil {
		t.Fatalf("bad response accepted: %+v", r)
	}
	if r, err := p.OpenFile(context.Background(), &FileOptions{Title: "empty"}); err == nil {
		t.Fatalf("empty reply accepted: %+v", r)
	}
}

func TestFileResultHost(t *testing.T) {
	for _, u := range []string{"file:///tmp/a", "file://localhost/tmp/a"} {
		if r, err := fileResult(map[string]any{"uris": []string{u}}); err != nil || r.Paths[0] != "/tmp/a" {
			t.Errorf("%s: %v %v", u, r, err)
		}
	}
	for _, u := range []string{"file://server/etc/passwd", "file:relative", "https://x/y"} {
		if r, err := fileResult(map[string]any{"uris": []string{u}}); err == nil {
			t.Errorf("%s accepted as %v", u, r.Paths)
		}
	}
}

func TestUnavailable(t *testing.T) {
	startBus(t)
	p, err := Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.ColorScheme(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Errorf("no portal: %v", err)
	}
	p.Close()
	if _, err := p.ColorScheme(context.Background()); err != ErrClosed {
		t.Errorf("after close: %v", err)
	}
}

// TestEmptyReplies checks that a portal answering with no values, which
// a broken or impostor portal can, gives an error rather than an index
// out of range panic in the caller.
func TestEmptyReplies(t *testing.T) {
	startBus(t)
	f := newFakePortal(t)
	f.empty.Store(true)
	p, err := Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(5*time.Second, 20*time.Second))
	defer cancel()
	for name, call := range map[string]func() error{
		"OpenFile": func() error { _, err := p.OpenFile(ctx, &FileOptions{}); return err },
		"OpenURI":  func() error { return p.OpenURI(ctx, "", "https://example.com/", false) },
		"Version":  func() error { _, err := p.Version(ctx, ifFileChooser); return err },
		"Setting":  func() error { _, err := p.ColorScheme(ctx); return err },
		"Inhibit":  func() error { _, err := p.Inhibit(ctx, "", InhibitIdle, ""); return err },
		"Network":  func() error { _, err := p.NetworkStatus(ctx); return err },
		"CanReach": func() error { _, err := p.CanReach(ctx, "example.com", 443); return err },
		"Power":    func() error { _, err := p.PowerSaver(ctx); return err },
	} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s panicked: %v", name, r)
				}
			}()
			if err := call(); err == nil {
				t.Errorf("%s: no error for an empty reply", name)
			}
		}()
	}
}

// Every options pointer may be nil, and FileOptions.Multiple reaches
// the calls that can choose more than one.
func TestOptionsPointers(t *testing.T) {
	startBus(t)
	f := newFakePortal(t)
	ctx := context.Background()
	p, err := Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	// opts is what the portal got for the last call.
	opts := func(what string, err error) map[string]any {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		return f.lastCall().opts
	}
	open := func(o *FileOptions) map[string]any {
		t.Helper()
		_, err := p.OpenFile(ctx, o)
		return opts("OpenFile", err)
	}
	folder := func(o *FileOptions) map[string]any {
		t.Helper()
		_, err := p.OpenFolder(ctx, o)
		return opts("OpenFolder", err)
	}
	save := func(o *FileOptions) map[string]any {
		t.Helper()
		_, err := p.SaveFile(ctx, o, "", "")
		return opts("SaveFile", err)
	}
	for _, o := range []*FileOptions{nil, {}} {
		if got := open(o); got["multiple"] != nil || got["directory"] != nil || len(got) != 1 { // handle_token
			t.Errorf("OpenFile(%+v) sent %v", o, got)
		}
		if got := folder(o); got["multiple"] != nil || got["directory"] != true {
			t.Errorf("OpenFolder(%+v) sent %v", o, got)
		}
		if got := save(o); len(got) != 1 {
			t.Errorf("SaveFile(%+v) sent %v", o, got)
		}
	}
	many := &FileOptions{Multiple: true}
	if got := open(many); got["multiple"] != true {
		t.Errorf("OpenFile, Multiple: sent %v", got)
	}
	if got := folder(many); got["multiple"] != true || got["directory"] != true {
		t.Errorf("OpenFolder, Multiple: sent %v", got)
	}
	if got := save(many); got["multiple"] != nil {
		t.Errorf("SaveFile, Multiple: sent %v", got)
	}
	if !reflect.DeepEqual(many, &FileOptions{Multiple: true}) {
		t.Errorf("the caller's options changed: %+v", many)
	}

	bg, auto, err := p.RequestBackground(ctx, nil)
	if got := opts("RequestBackground", err); got["autostart"] != false || got["reason"] != nil || !bg || auto {
		t.Errorf("RequestBackground(nil): sent %v, got %v %v", got, bg, auto)
	}
	bg, auto, err = p.RequestBackground(ctx, &BackgroundOptions{Parent: "x11:2", Reason: "sync", Autostart: true})
	if got := opts("RequestBackground", err); got["autostart"] != true || got["reason"] != "sync" ||
		f.lastCall().parent != "x11:2" || !bg || !auto {
		t.Errorf("RequestBackground: sent %v, got %v %v", got, bg, auto)
	}
}

// A watch function may make a request: the answer must not wait for the
// function to return.
func TestRequestInsideWatch(t *testing.T) {
	startBus(t)
	f := newFakePortal(t)
	ctx, cancel := context.WithTimeout(context.Background(), testutil.Scale(10*time.Second))
	defer cancel()
	p, err := Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	got := make(chan error, 2)
	ask := func() {
		ctx, cancel := context.WithTimeout(ctx, testutil.Scale(3*time.Second))
		defer cancel()
		got <- p.OpenURI(ctx, "", "https://example.org/", false)
	}
	defer p.Watch(func(string, string, any) { ask() })()
	stop, err := p.WatchNetwork(ask)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	f.bus.EmitValues(objPath, ifSettings, "SettingChanged", "ssv", "org.freedesktop.appearance", "color-scheme", dbus.Variant{Sig: "u", Value: uint32(2)})
	f.bus.EmitValues(objPath, ifNetworkMonitor, "changed", "")
	for range 2 {
		select {
		case err := <-got:
			if err != nil {
				t.Fatalf("a request inside a watch function: %v", err)
			}
		case <-ctx.Done():
			t.Fatal("no answer")
		}
	}
}
