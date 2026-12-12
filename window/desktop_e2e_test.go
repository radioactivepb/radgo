//go:build linux

package window

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/sys/dbus"
)

// TestDesktopE2E runs the app against a fake desktop portal on a private
// session bus: appearance at startup and on change, and file dialogs
// (with the window's xdg-foreign handle as parent where the compositor
// has xdg-foreign, as sway does).
func TestDesktopE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 and WAYLAND_DISPLAY (Wayland) or DISPLAY (X11)")
	}
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("no dbus-daemon")
	}
	sock := filepath.Join(t.TempDir(), "bus")
	daemon := exec.Command("dbus-daemon", "--session", "--nofork", "--address=unix:path="+sock)
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { daemon.Process.Kill(); daemon.Wait() })
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+sock)
	var bus *dbus.Conn
	for i := 0; bus == nil; i++ {
		bus, _ = dbus.Dial()
		if i == 100 {
			t.Fatal("no bus")
		}
		time.Sleep(20 * time.Millisecond)
	}
	defer bus.Close()
	bus.CallValues("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName", "su", false, "org.freedesktop.portal.Desktop", uint32(4))
	parents := make(chan string, 4)
	go func() {
		for {
			m, err := bus.Read()
			if err != nil {
				return
			}
			if m.Type != dbus.MethodCall {
				continue
			}
			vs, _ := m.Values()
			switch m.Member {
			case "ReadOne":
				switch vs[1] {
				case "color-scheme":
					bus.ReplyValues(m, "v", dbus.Variant{Sig: "u", Value: uint32(1)})
				case "accent-color":
					bus.ReplyValues(m, "v", dbus.Variant{Sig: "(ddd)", Value: []any{1.0, 0.5, 0.0}})
				default:
					bus.ReplyError(m, "org.freedesktop.portal.Error.NotFound")
				}
			case "OpenFile", "SaveFile":
				parents <- vs[0].(string)
				opts := vs[2].(map[string]any)
				sender := strings.ReplaceAll(strings.TrimPrefix(m.Sender, ":"), ".", "_")
				handle := "/org/freedesktop/portal/desktop/request/" + sender + "/" + opts["handle_token"].(string)
				bus.ReplyValues(m, "o", handle)
				if vs[1] == "cancel" {
					bus.EmitValues(handle, "org.freedesktop.portal.Request", "Response", "ua{sv}", uint32(1), map[string]any{})
					continue
				}
				res := map[string]any{"uris": []string{"file:///home/u/My%20File.txt"}}
				if f, ok := opts["filters"].([]any); ok && len(f) > 1 {
					res["current_filter"] = dbus.Variant{Sig: "(sa(us))", Value: f[1]}
				}
				bus.EmitValues(handle, "org.freedesktop.portal.Request", "Response", "ua{sv}", uint32(0), res)
			default:
				bus.ReplyError(m, "org.freedesktop.DBus.Error.UnknownMethod")
			}
		}
	}()

	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Title: "desktop"})
	if err != nil {
		t.Fatal(err)
	}
	w.Framebuffer().Clear(gfxWhite)
	w.Present()
	next := func(what string, ok func(Event) bool) Event {
		end := time.Now().Add(5 * time.Second)
		for time.Now().Before(end) {
			for ev := range a.PollTimeout(time.Second) {
				if ok(ev) {
					return ev
				}
			}
		}
		t.Fatalf("no %s", what)
		return nil
	}
	look := next("appearance", func(e Event) bool { _, ok := e.(AppearanceEvent); return ok }).(AppearanceEvent)
	if look.Scheme != PreferDark || !look.HasAccent || look.Accent.R != 255 || look.Accent.G != 128 || look.Accent.B != 0 {
		t.Errorf("appearance %+v", look)
	}
	if a.Appearance() != look {
		t.Errorf("App.Appearance %+v", a.Appearance())
	}
	bus.EmitValues("/org/freedesktop/portal/desktop", "org.freedesktop.portal.Settings", "SettingChanged", "ssv",
		"org.freedesktop.appearance", "color-scheme", dbus.Variant{Sig: "u", Value: uint32(2)})
	look = next("changed appearance", func(e Event) bool { _, ok := e.(AppearanceEvent); return ok }).(AppearanceEvent)
	if look.Scheme != PreferLight || !look.HasAccent {
		t.Errorf("changed appearance %+v", look)
	}

	// The poll waits with no timeout: the answer from the portal's
	// goroutine has to wake it.
	id := w.ShowFileDialog(FileDialog{Mode: OpenFile, Title: "Open", Filters: []FileFilter{{Name: "Text", Patterns: []string{"*.txt"}}, {Name: "All", Patterns: []string{"*"}}}})
	var fev FileDialogEvent
	done := make(chan bool)
	go func() {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			a.Post(FileDialogEvent{ID: -1}) // unstick the test
		}
	}()
	// Other events (a frame callback, a configure) may come first.
	for got := false; !got; {
		for ev := range a.Poll() {
			if e, ok := ev.(FileDialogEvent); ok {
				fev, got = e, true
				break
			}
		}
	}
	close(done)
	if fev.ID != id || fev.Err != nil || len(fev.Paths) != 1 || fev.Paths[0] != "/home/u/My File.txt" || fev.Filter != 1 || fev.Window != w {
		t.Errorf("dialog event %+v", fev)
	}
	parent := <-parents
	if os.Getenv("WAYLAND_DISPLAY") == "wayland-1" && !strings.HasPrefix(parent, "wayland:") {
		t.Errorf("parent %q", parent)
	}
	id = w.ShowFileDialog(FileDialog{Mode: SaveFile, Title: "cancel"})
	fev = next("cancelled dialog", func(e Event) bool { _, ok := e.(FileDialogEvent); return ok }).(FileDialogEvent)
	if fev.ID != id || fev.Err != ErrDialogCancelled {
		t.Errorf("cancel %+v", fev)
	}
}
