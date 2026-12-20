package notify

import (
	"errors"
	"image"
	"reflect"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

type fakeBalloonShell struct {
	calls []string
	nids  []win32.NotifyIconData
	live  map[win32.HICON]bool
	next  win32.HICON
	fail  error
}

func (f *fakeBalloonShell) notifyIcon(msg uint32, nid *win32.NotifyIconData) error {
	if f.fail != nil && msg == win32.NIM_ADD {
		return f.fail
	}
	f.calls = append(f.calls, [...]string{"add", "modify", "delete", "focus", "version"}[msg])
	f.nids = append(f.nids, *nid)
	return nil
}

func (f *fakeBalloonShell) icon() win32.HICON {
	f.next++
	f.live[f.next] = true
	return f.next
}

func (f *fakeBalloonShell) appIcon() win32.HICON { return f.icon() }

func (f *fakeBalloonShell) picture(img image.Image, icon string) win32.HICON {
	if img == nil && icon == "" {
		return 0
	}
	return f.icon()
}

func (f *fakeBalloonShell) destroyIcon(h win32.HICON) {
	if !f.live[h] {
		panic("icon destroyed twice or never made")
	}
	delete(f.live, h)
}

func (f *fakeBalloonShell) lastAdd() win32.NotifyIconData {
	for i := len(f.calls) - 1; i >= 0; i-- {
		if f.calls[i] == "add" {
			return f.nids[i]
		}
	}
	return win32.NotifyIconData{}
}

func newTestBalloon() (*balloon, *fakeBalloonShell, *[]Event) {
	f := &fakeBalloonShell{live: map[win32.HICON]bool{}, next: 100}
	var evs []Event
	b := &balloon{api: f, hwnd: 9, taskbarMsg: 0xC0DE, appName: "App", emit: func(e Event) { evs = append(evs, e) }}
	return b, f, &evs
}

func utf16s(u []uint16) string {
	var r []rune
	for _, c := range u {
		if c == 0 {
			break
		}
		r = append(r, rune(c))
	}
	return string(r)
}

func balloonEvent(b *balloon, uid uint32, ev uint32) {
	b.handle(balloonCallback, 0, uintptr(ev)|uintptr(uid)<<16)
}

func TestBalloonSend(t *testing.T) {
	b, f, evs := newTestBalloon()
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	if err := b.sendOn("n1", &Notification{Title: "Hi", Body: "there", Image: img, Silent: true, Urgency: Low}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.calls, []string{"add", "version"}) {
		t.Fatal(f.calls)
	}
	n := f.nids[0]
	if n.Wnd != 9 || n.ID == 0 || n.CallbackMessage != balloonCallback || n.Flags&win32.NIF_INFO == 0 || n.Icon == 0 {
		t.Fatalf("%+v", n)
	}
	if utf16s(n.InfoTitle[:]) != "Hi" || utf16s(n.Info[:]) != "there" || utf16s(n.Tip[:]) != "App" {
		t.Fatal(utf16s(n.InfoTitle[:]), utf16s(n.Info[:]))
	}
	want := uint32(win32.NIIF_USER | win32.NIIF_LARGE_ICON | win32.NIIF_NOSOUND | win32.NIIF_RESPECT_QUIET_TIME)
	if n.InfoFlags != want || n.BalloonIcon == 0 {
		t.Fatalf("flags %#x", n.InfoFlags)
	}
	if f.nids[1].TimeoutOrVersion != win32.NOTIFYICON_VERSION_4 || f.nids[1].ID != n.ID {
		t.Fatal("version")
	}
	// A title alone goes in the body: an empty szInfo shows nothing.
	b.sendOn("n2", &Notification{Title: "Only"})
	n2 := f.lastAdd()
	if utf16s(n2.InfoTitle[:]) != "" || utf16s(n2.Info[:]) != "Only" || n2.InfoFlags != 0 {
		t.Fatalf("%q %q %#x", utf16s(n2.InfoTitle[:]), utf16s(n2.Info[:]), n2.InfoFlags)
	}
	// n1 was replaced: its icon deleted, its picture freed, a close sent.
	if n2.ID == n.ID || f.calls[2] != "delete" || f.nids[2].ID != n.ID {
		t.Fatal(f.calls)
	}
	if !reflect.DeepEqual(*evs, []Event{{ID: "n1", Closed: true, Reason: ClosedUnknown}}) {
		t.Fatal(*evs)
	}
	// Same ID again replaces in place with no event.
	b.sendOn("n2", &Notification{Title: "Again"})
	if len(*evs) != 1 {
		t.Fatal(*evs)
	}
	b.closeOn()
	if len(f.live) != 0 {
		t.Fatalf("icons left: %v", f.live)
	}
	if b.sendOn("n3", &Notification{Title: "x"}) != ErrClosed || b.withdrawOn("n2") != ErrClosed {
		t.Fatal("works after close")
	}
}

func TestBalloonEvents(t *testing.T) {
	b, f, evs := newTestBalloon()
	b.sendOn("a", &Notification{Title: "a"})
	uidA := b.uid
	balloonEvent(b, uidA, win32.NIN_BALLOONSHOW) // nothing
	balloonEvent(b, uidA, win32.NIN_BALLOONUSERCLICK)
	want := []Event{{ID: "a", Action: DefaultAction}, {ID: "a", Closed: true, Reason: ClosedDismissed}}
	if !reflect.DeepEqual(*evs, want) || b.uid != 0 || f.calls[len(f.calls)-1] != "delete" {
		t.Fatal(*evs, f.calls)
	}
	*evs = nil
	b.sendOn("b", &Notification{Title: "b"})
	// A late timeout of a's icon must not close b.
	balloonEvent(b, uidA, win32.NIN_BALLOONTIMEOUT)
	if len(*evs) != 0 || b.cur != "b" {
		t.Fatal("stale event closed b")
	}
	balloonEvent(b, b.uid, win32.NIN_BALLOONTIMEOUT)
	if !reflect.DeepEqual(*evs, []Event{{ID: "b", Closed: true, Reason: ClosedUnknown}}) {
		t.Fatal(*evs)
	}
	*evs = nil
	b.sendOn("c", &Notification{Title: "c"})
	if _, ok := b.handle(0xC0DE, 0, 0); ok {
		t.Fatal("TaskbarCreated must reach DefWindowProc")
	}
	if !reflect.DeepEqual(*evs, []Event{{ID: "c", Closed: true, Reason: ClosedUnknown}}) || b.cur != "" {
		t.Fatal(*evs)
	}
	if len(f.live) != 1 { // only the app icon, kept for the next balloon
		t.Fatal(f.live)
	}
}

func TestBalloonWithdraw(t *testing.T) {
	b, f, evs := newTestBalloon()
	if b.withdrawOn("x") != ErrUnknownID {
		t.Fatal("unknown")
	}
	b.sendOn("x", &Notification{Title: "x", Icon: `C:\a.ico`})
	if err := b.withdrawOn("x"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(*evs, []Event{{ID: "x", Closed: true, Reason: ClosedWithdrawn}}) || f.calls[len(f.calls)-1] != "delete" {
		t.Fatal(*evs, f.calls)
	}
	if b.withdrawOn("x") != ErrUnknownID {
		t.Fatal("twice")
	}
}

func TestBalloonNoShell(t *testing.T) {
	b, f, _ := newTestBalloon()
	f.fail = errors.New("no taskbar")
	if err := b.sendOn("x", &Notification{Title: "x", Image: image.NewNRGBA(image.Rect(0, 0, 1, 1))}); err != ErrUnavailable {
		t.Fatal(err)
	}
	b.closeOn()
	if len(f.live) != 0 {
		t.Fatal(f.live)
	}
}

// TestBalloonIDRing: Explorer remembers notification area icons by
// program and icon ID, so balloons reuse a few IDs (review 2), never the
// tray's ID 1, and never the ID of the balloon they replace.
func TestBalloonIDRing(t *testing.T) {
	b, f, _ := newTestBalloon()
	ids := map[uint32]bool{}
	prev := uint32(0)
	for i := range 20 {
		if err := b.sendOn(string(rune('a'+i)), &Notification{Title: "x"}); err != nil {
			t.Fatal(err)
		}
		id := f.lastAdd().ID
		if id == prev || id == 1 || id == 0 || id > 0xFFFF {
			t.Fatalf("balloon %d: icon ID %d after %d", i, id, prev)
		}
		ids[id], prev = true, id
	}
	if len(ids) != balloonIDs {
		t.Fatalf("%d icon IDs for 20 balloons, want %d", len(ids), balloonIDs)
	}
}
