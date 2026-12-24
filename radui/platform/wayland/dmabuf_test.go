//go:build unix

package wayland_test

import (
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// words are little-endian 32-bit arguments.
func words(v ...uint32) (b []byte) {
	for _, v := range v {
		b = le.AppendUint32(b, v)
	}
	return b
}

func arrayArg(b []byte) []byte {
	a := append(words(uint32(len(b))), b...)
	for len(a)%4 != 0 {
		a = append(a, 0)
	}
	return a
}

func TestDmabufWire(t *testing.T) {
	p := newWirePair(t)
	m, s := &wayland.DmabufManager{}, &wayland.Surface{}
	p.reg(&m.Proxy, m)
	p.reg(&s.Proxy, s)
	f, err := m.GetDefaultFeedback()
	noErr(t, err)
	p.expect("get_default_feedback", m.ID(), 2, f.ID())
	f, err = m.GetSurfaceFeedback(s)
	noErr(t, err)
	p.expect("get_surface_feedback", m.ID(), 3, f.ID(), s.ID())

	// Without callbacks the events do nothing, and close the descriptor.
	table := filepath.Join(t.TempDir(), "table")
	noErr(t, os.WriteFile(table, []byte("sixteen bytes..."), 0o600))
	feedback := func() {
		file, err := os.Open(table)
		noErr(t, err)
		defer file.Close()
		p.eventFD(f.ID(), 1, words(16), file)
		p.event(f.ID(), 2, arrayArg([]byte("mainmain")))
		p.event(f.ID(), 4, arrayArg([]byte("devicedv")))
		p.event(f.ID(), 6, words(1))
		p.event(f.ID(), 5, arrayArg([]byte{0, 0, 1, 0, 5, 0}))
		p.event(f.ID(), 3, nil)
		p.event(f.ID(), 0, nil)
	}
	feedback()
	var log []string
	f.OnFormatTable = func(fd int, size uint32) {
		file := os.NewFile(uintptr(fd), "")
		defer file.Close()
		b, err := io.ReadAll(file)
		if err != nil || size != 16 {
			t.Errorf("table: %v, size %d", err, size)
		}
		log = append(log, string(b))
	}
	f.OnMainDevice = func(b []byte) { log = append(log, string(b)) }
	f.OnTrancheTargetDevice = func(b []byte) { log = append(log, string(b)) }
	f.OnTrancheFlags = func(v uint32) { log = append(log, "flags", string(rune('0'+v))) }
	f.OnTrancheFormats = func(b []byte) { log = append(log, string(b)) }
	f.OnTrancheDone = func() { log = append(log, "tranche") }
	f.OnDone = func() { log = append(log, "done") }
	feedback()
	want := []string{"sixteen bytes...", "mainmain", "devicedv", "flags", "1", "\x00\x00\x01\x00\x05\x00", "tranche", "done"}
	if len(log) != len(want) {
		t.Fatalf("events: %q", log)
	}
	for i := range want {
		if log[i] != want[i] {
			t.Errorf("event %d: %q, want %q", i, log[i], want[i])
		}
	}
	noErr(t, f.Destroy())
	p.expect("feedback destroy", f.ID(), 0)
	log = nil
	feedback() // crossed the destroy on the way
	if log != nil {
		t.Errorf("events after Destroy: %q", log)
	}

	b, err := m.CreateParams()
	noErr(t, err)
	p.expect("create_params", m.ID(), 1, b.ID())
	file, err := os.Open(table)
	noErr(t, err)
	defer file.Close()
	noErr(t, b.Add(int(file.Fd()), 1, 4096, 512, 0x0123456789abcdef))
	p.expect("add", b.ID(), 1, uint32(1), uint32(4096), uint32(512), uint32(0x01234567), uint32(0x89abcdef))
	noErr(t, b.Create(300, 200, 0x34325258))
	p.expect("create", b.ID(), 2, int32(300), int32(200), uint32(0x34325258), uint32(0))
	now, err := b.CreateImmed(300, 200, 0x34325258)
	noErr(t, err)
	p.expect("create_immed", b.ID(), 3, now.ID(), int32(300), int32(200), uint32(0x34325258), uint32(0))
	failed := false
	var made *wayland.Buffer
	p.event(b.ID(), 1, nil)
	b.OnFailed = func() { failed = true }
	b.OnCreated = func(w *wayland.Buffer) { made = w }
	p.event(b.ID(), 1, nil)
	p.event(b.ID(), 0, words(0xff000001))
	if !failed || made == nil || made.ID() != 0xff000001 {
		t.Fatalf("failed %v, buffer %v", failed, made)
	}
	released := false
	made.OnRelease = func() { released = true }
	p.event(made.ID(), 0, nil)
	if !released {
		t.Error("no release")
	}
	noErr(t, b.Destroy())
	p.expect("params destroy", b.ID(), 0)
	noErr(t, m.Destroy())
	p.expect("destroy", m.ID(), 0)
}

func TestSyncobjWire(t *testing.T) {
	p := newWirePair(t)
	m, s := &wayland.SyncobjManager{}, &wayland.Surface{}
	p.reg(&m.Proxy, m)
	p.reg(&s.Proxy, s)
	o, err := m.GetSurface(s)
	noErr(t, err)
	p.expect("get_surface", m.ID(), 1, o.ID(), s.ID())
	file, err := os.Open(os.DevNull)
	noErr(t, err)
	defer file.Close()
	l, err := m.ImportTimeline(int(file.Fd()))
	noErr(t, err)
	p.expect("import_timeline", m.ID(), 2, l.ID())
	noErr(t, o.SetAcquirePoint(l, 1<<32|7))
	p.expect("set_acquire_point", o.ID(), 1, l.ID(), uint32(1), uint32(7))
	noErr(t, o.SetReleasePoint(l, 8))
	p.expect("set_release_point", o.ID(), 2, l.ID(), uint32(0), uint32(8))
	noErr(t, l.Destroy())
	p.expect("timeline destroy", l.ID(), 0)
	noErr(t, o.Destroy())
	p.expect("surface destroy", o.ID(), 0)
	noErr(t, m.Destroy())
	p.expect("destroy", m.ID(), 0)
}

func TestPresentationWire(t *testing.T) {
	p := newWirePair(t)
	m, s := &wayland.Presentation{}, &wayland.Surface{}
	p.reg(&m.Proxy, m)
	p.reg(&s.Proxy, s)
	clock := uint32(0)
	m.OnClockID = func(id uint32) { clock = id }
	p.event(m.ID(), 0, words(1))
	if clock != 1 {
		t.Errorf("clock %d", clock)
	}
	f, err := m.Feedback(s)
	noErr(t, err)
	p.expect("feedback", m.ID(), 1, s.ID(), f.ID())
	var got wayland.Presented
	f.OnPresented = func(p wayland.Presented) { got = p }
	p.event(f.ID(), 0, words(99)) // sync_output
	p.event(f.ID(), 1, words(1, 2, 3, 4, 5, 6, 8|1))
	want := wayland.Presented{Sec: 1<<32 | 2, Nsec: 3, Refresh: 4, Seq: 5<<32 | 6, Flags: wayland.PresentedZeroCopy | wayland.PresentedVsync}
	if got != want {
		t.Errorf("%+v, want %+v", got, want)
	}
	// The event destroyed the object, so its id is free after delete_id.
	id := f.ID()
	p.event(1, 1, words(id))
	f, err = m.Feedback(s)
	noErr(t, err)
	if f.ID() != id {
		t.Errorf("id %d, want %d again", f.ID(), id)
	}
	p.expect("feedback", m.ID(), 1, s.ID(), f.ID())
	discarded := false
	f.OnDiscarded = func() { discarded = true }
	p.event(f.ID(), 2, nil)
	if !discarded {
		t.Error("no discarded")
	}
	noErr(t, m.Destroy())
	p.expect("destroy", m.ID(), 0)
}

// eventFD is event with a descriptor.
func (p *wirePair) eventFD(id uint32, op uint16, body []byte, file *os.File) {
	p.t.Helper()
	if _, _, err := p.server.WriteMsgUnix(msg(id, op, body), syscall.UnixRights(int(file.Fd())), nil); err != nil {
		p.t.Fatal(err)
	}
	noErr(p.t, p.d.Conn().Dispatch())
}
