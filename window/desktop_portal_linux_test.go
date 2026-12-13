//go:build linux

package window

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/sys/dbus"
)

// isolatedBus starts a private dbus-daemon with no service directories,
// so nothing on it can activate a real service, and points the session
// bus at it. Its socket and runtime files stay in the test's directory.
func isolatedBus(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("no dbus-daemon")
	}
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	sock := filepath.Join(dir, "bus")
	conf := filepath.Join(dir, "bus.conf")
	err := os.WriteFile(conf, []byte(`<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>unix:path=`+sock+`</listen>
  <auth>EXTERNAL</auth>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
  </policy>
</busconfig>
`), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	daemon := exec.Command("dbus-daemon", "--nofork", "--config-file="+conf)
	// Killed with the test binary too: a test that hangs until go test's
	// -timeout panics, and its Cleanup never runs.
	daemon.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { daemon.Process.Kill(); daemon.Wait() })
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+sock)
	for i := 0; ; i++ {
		if c, err := dbus.Dial(); err == nil {
			c.Close()
			return
		}
		if i == 250 {
			t.Fatal("dbus-daemon did not come up")
		}
		time.Sleep(20 * time.Millisecond) // waiting for the daemon, not a bound on the code under test
	}
}

// heldPortal is a fake xdg-desktop-portal that does not answer Settings
// reads until told to, as a slow portal backend would not, and answers
// file dialogs at once.
type heldPortal struct {
	bus      *dbus.Conn
	readOne  chan struct{} // a Settings read arrived
	opened   chan string   // a FileChooser call arrived, with its parent
	mu       sync.Mutex
	held     []*dbus.Message // Settings reads not answered yet
	heldAtFC int             // len(held) when the first FileChooser call came
	free     bool            // answer Settings reads at once from now on
}

func newHeldPortal(t *testing.T) *heldPortal {
	t.Helper()
	bus, err := dbus.Dial()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bus.Close() })
	if _, err := bus.CallValues("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName", "su", false, "org.freedesktop.portal.Desktop", uint32(4)); err != nil {
		t.Fatal(err)
	}
	h := &heldPortal{bus: bus, readOne: make(chan struct{}, 16), opened: make(chan string, 4), heldAtFC: -1}
	go h.serve()
	return h
}

func (h *heldPortal) serve() {
	for {
		m, err := h.bus.Read()
		if err != nil {
			return
		}
		if m.Type != dbus.MethodCall {
			continue
		}
		vs, _ := m.Values()
		switch m.Member {
		case "ReadOne", "Read":
			h.mu.Lock()
			free := h.free
			if !free {
				h.held = append(h.held, m)
			}
			h.mu.Unlock()
			if free {
				h.answer(m)
			} else {
				h.readOne <- struct{}{}
			}
		case "OpenFile", "SaveFile":
			h.mu.Lock()
			if h.heldAtFC < 0 {
				h.heldAtFC = len(h.held)
			}
			h.mu.Unlock()
			opts := vs[2].(map[string]any)
			sender := strings.ReplaceAll(strings.TrimPrefix(m.Sender, ":"), ".", "_")
			handle := "/org/freedesktop/portal/desktop/request/" + sender + "/" + opts["handle_token"].(string)
			h.bus.ReplyValues(m, "o", handle)
			h.bus.EmitValues(handle, "org.freedesktop.portal.Request", "Response", "ua{sv}", uint32(0),
				map[string]any{"uris": []string{"file:///tmp/chosen.txt"}})
			h.opened <- vs[0].(string)
		default:
			h.bus.ReplyError(m, "org.freedesktop.DBus.Error.UnknownMethod")
		}
	}
}

// release answers the held Settings reads, and later ones at once.
func (h *heldPortal) release() {
	h.mu.Lock()
	held := h.held
	h.held, h.free = nil, true
	h.mu.Unlock()
	for _, m := range held {
		h.answer(m)
	}
}

// answer answers a Settings read: dark for color-scheme, else not found.
func (h *heldPortal) answer(m *dbus.Message) {
	vs, _ := m.Values()
	if len(vs) == 2 && vs[1] == "color-scheme" {
		h.bus.ReplyValues(m, "v", dbus.Variant{Sig: "u", Value: uint32(1)})
	} else {
		h.bus.ReplyError(m, "org.freedesktop.portal.Error.NotFound")
	}
}

// wakeBackend is an App backend that only reports Post's wake-ups.
type wakeBackend struct {
	backend
	woke chan struct{}
}

func (b *wakeBackend) wake() {
	select {
	case b.woke <- struct{}{}:
	default:
	}
}

// handleWindow is a window backend that only names itself to the portal.
type handleWindow struct{ windowBackend }

func (handleWindow) exportHandle() string { return "wayland:test-handle" }

// nextPosted waits for the next event the desktop posts that ok accepts.
func nextPosted(a *App, woke chan struct{}, ok func(Event) bool) Event {
	for {
		a.pmu.Lock()
		posted := a.posted
		a.posted = nil
		a.pmu.Unlock()
		for _, e := range posted {
			if ok(e) {
				return e
			}
		}
		<-woke
	}
}

// Issue #90: on KDE Plasma the file dialog took a long time to appear.
// File dialogs waited for the portal goroutine to finish reading the
// appearance settings (color-scheme, contrast, accent-color, up to 5
// seconds) as well as for the bus connection. Here the Settings reads
// are never answered until the dialog has come and gone: the dialog
// must reach the portal while a Settings read is still outstanding, and
// the settings must still arrive afterwards. Before the fix the request
// never left this process while the read was held, so the test hung
// until go test's -timeout.
func TestFileDialogDoesNotWaitForSettings(t *testing.T) {
	isolatedBus(t)
	h := newHeldPortal(t)
	defer h.release()
	old := settingsTimeout
	settingsTimeout = time.Hour // only the held reads decide when they end
	defer func() { settingsTimeout = old }()

	be := &wakeBackend{woke: make(chan struct{}, 1)}
	a := &App{be: be}
	d := newDesktop(a).(*portalDesktop)
	defer d.close()
	<-h.readOne // the appearance read is outstanding from here on

	w := &Window{app: a, be: handleWindow{}}
	d.fileDialog(w, 7, FileDialog{Mode: OpenFile, Title: "Open"})
	if parent := <-h.opened; parent != "wayland:test-handle" {
		t.Errorf("parent %q", parent)
	}
	ev := nextPosted(a, be.woke, func(e Event) bool { _, ok := e.(FileDialogEvent); return ok }).(FileDialogEvent)
	if ev.ID != 7 || ev.Err != nil || len(ev.Paths) != 1 || ev.Paths[0] != "/tmp/chosen.txt" || ev.Window != w {
		t.Errorf("dialog event %+v", ev)
	}
	h.mu.Lock()
	heldAtFC := h.heldAtFC
	h.mu.Unlock()
	if heldAtFC < 1 {
		t.Errorf("%d Settings reads outstanding when the dialog was asked for, want 1 or more", heldAtFC)
	}

	// The settings still come through once the portal answers.
	h.release()
	for {
		look := nextPosted(a, be.woke, func(e Event) bool { _, ok := e.(AppearanceEvent); return ok }).(AppearanceEvent)
		if look.Scheme == PreferDark {
			break
		}
	}
}
