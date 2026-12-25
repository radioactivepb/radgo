//go:build linux

package window

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// wlSelFake is a compositor with both selections that can refuse a copy
// as real ones do, by ignoring it, and offers the client its own copies.
type wlSelFake struct {
	*wlFake
	t *testing.T
	a *App

	mu     sync.Mutex
	refuse bool
	sets   int
	dev    map[bool]uint32     // the data device, and the primary one (true)
	sel    map[bool]uint32     // the client's source that is the selection
	mimes  map[uint32][]string // by source
	gone   map[uint32]bool     // sources destroyed
	data   map[uint32]string   // what another client's offer gives
}

func newWlSelFake(t *testing.T) *wlSelFake {
	t.Setenv("RADUI_BACKEND", "wayland")
	f := &wlSelFake{t: t, dev: map[bool]uint32{}, sel: map[bool]uint32{}, mimes: map[uint32][]string{}, gone: map[uint32]bool{}, data: map[uint32]string{}}
	f.mu.Lock() // the hook runs on another goroutine
	f.wlFake = newWlFake(t, wlFakeOptions{
		Globals: []wlFakeGlobal{{"wl_seat", 9}, {"wl_data_device_manager", 3}, {"zwp_primary_selection_device_manager_v1", 1}},
		Hook:    f.hook,
	})
	f.mu.Unlock()
	f.a = NewApp()
	if f.a.Err() != nil {
		t.Fatal(f.a.Err())
	}
	t.Cleanup(f.a.Close)
	w, err := f.a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	f.focus(w.be.(*wlWindow))
	return f
}

// focus gives the window the keyboard focus, or takes it (nil).
func (f *wlSelFake) focus(ww *wlWindow) { f.a.be.(*wlBackend).kbFocus = ww }

func (f *wlSelFake) hook(s *wlFake, iface string, id uint32, op uint16, a []byte) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	primary := strings.HasPrefix(iface, "zwp_primary") || strings.HasPrefix(iface, "primary")
	switch iface {
	case "wl_data_device_manager", "zwp_primary_selection_device_manager_v1":
		kind := map[bool]string{false: "data ", true: "primary "}[primary]
		if op == 0 {
			s.bind(wle.Uint32(a), kind+"source")
		} else {
			s.bind(wle.Uint32(a), kind+"device")
			f.dev[primary] = wle.Uint32(a)
		}
	case "data source", "primary source":
		if op == 0 {
			m, _ := str(a)
			f.mimes[id] = append(f.mimes[id], m)
		} else if op == 1 {
			f.gone[id] = true
		}
	case "data device", "primary device":
		if want := map[bool]uint16{false: 1, true: 0}[primary]; op != want {
			break
		}
		f.sets++
		if f.refuse {
			break
		}
		src := wle.Uint32(a)
		if old := f.sel[primary]; old != 0 {
			s.send(old, map[bool]uint16{false: 2, true: 1}[primary]) // cancelled
		}
		f.sel[primary] = src
		f.announce(primary, f.mimes[src], "own")
	case "data offer", "primary offer":
		if op == map[bool]uint16{false: 1, true: 0}[primary] { // receive
			serve(s.takeFD(), f.data[id])
		}
	default:
		return false
	}
	return true
}

// announce sends an offer as the selection. f.mu is held.
func (f *wlSelFake) announce(primary bool, mimes []string, data string) {
	id := f.newID(map[bool]string{false: "data offer", true: "primary offer"}[primary])
	f.data[id] = data
	f.send(f.dev[primary], 0, id)
	for _, m := range mimes {
		f.send(id, 0, m)
	}
	f.send(f.dev[primary], map[bool]uint16{false: 5, true: 1}[primary], id)
}

// other makes another client's text the selection.
func (f *wlSelFake) other(primary bool, mime, data string) {
	f.mu.Lock()
	if old := f.sel[primary]; old != 0 {
		f.send(old, map[bool]uint16{false: 2, true: 1}[primary])
		f.sel[primary] = 0
	}
	f.announce(primary, []string{mime}, data)
	f.mu.Unlock()
	f.settle()
}

func (f *wlSelFake) setRefuse(on bool) { f.mu.Lock(); f.refuse = on; f.mu.Unlock() }

// settle lets the client see everything sent so far.
func (f *wlSelFake) settle() {
	f.t.Helper()
	b := f.a.be.(*wlBackend)
	for range 2 { // the client's own sync may be sent by the first
		if err := b.conn.Roundtrip(); err != nil {
			f.t.Fatal(err)
		}
	}
}

func wantClip(t *testing.T, what string, get func() (string, bool), want string) {
	t.Helper()
	if s, ok := get(); s != want || !ok {
		t.Errorf("%s: %q, %v; want %q", what, s, ok, want)
	}
}

// A copy the compositor refuses is forgotten once the compositor names
// another client's selection, or had named one (#439).
func TestWaylandRefusedCopy(t *testing.T) {
	for _, tc := range []struct {
		name    string
		primary bool
		set     func(a *App, s string)
		get     func(a *App) (string, bool)
	}{
		{"text", false, (*App).SetClipboard, (*App).Clipboard},
		{"data", false, func(a *App, s string) {
			a.SetClipboardData(map[string][]byte{MimeText: []byte(s), MimeHTML: []byte("<b>" + s)})
		}, (*App).Clipboard},
		{"primary", true, (*App).SetPrimarySelection, (*App).PrimarySelection},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newWlSelFake(t)
			set := func(s string, refuse bool) { f.setRefuse(refuse); tc.set(f.a, s); f.settle() }
			get := func() (string, bool) { return tc.get(f.a) }

			// Before any input, with nothing on the clipboard.
			set("startup", true)
			wantClip(t, "refused, empty clipboard", get, "startup")
			f.other(tc.primary, MimeText, "theirs 1")
			wantClip(t, "after another program's copy", get, "theirs 1")

			set("mine 1", false)
			wantClip(t, "accepted", get, "mine 1")
			if !tc.primary {
				want := []string{MimeText}
				if tc.name == "data" {
					want = append(want, MimeHTML)
				}
				if got := f.a.ClipboardTypes(); !slices.Equal(got, want) {
					t.Errorf("own types %v, want %v", got, want)
				}
			}
			f.other(tc.primary, MimeText, "theirs 2")
			wantClip(t, "after another program's second copy", get, "theirs 2")

			// Refused while the other program's text is known.
			set("mine 2", true)
			wantClip(t, "refused", get, "theirs 2")
			if !tc.primary {
				if got := f.a.ClipboardTypes(); !slices.Equal(got, []string{MimeText}) {
					t.Errorf("types after the refusal %v", got)
				}
				if _, ok := f.a.ClipboardData(MimeHTML); ok {
					t.Error("HTML of the refused copy read")
				}
			}

			// Without the focus the selection is not known: our own
			// text, until the focus brings it.
			b := f.a.be.(*wlBackend)
			ww := b.kbFocus
			f.focus(nil)
			set("mine 3", true)
			wantClip(t, "refused without the focus", get, "mine 3")
			f.other(tc.primary, MimeText, "theirs 2")
			f.focus(ww)
			wantClip(t, "the focus is back", get, "theirs 2")

			// Refused sources do not pile up.
			for range 5 {
				set("again", true)
			}
			set("mine 4", false)
			wantClip(t, "accepted again", get, "mine 4")
			f.mu.Lock()
			left := 0
			for id := range f.mimes {
				if !f.gone[id] {
					left++
				}
			}
			f.mu.Unlock()
			if left > 1 {
				t.Errorf("%d sources left, want 1", left)
			}
		})
	}
}

// Another radgo program's mark is not listed among the types.
func TestWaylandMarkHidden(t *testing.T) {
	f := newWlSelFake(t)
	f.a.SetClipboard("x")
	f.settle()
	o := f.a.be.(*wlBackend).clip.offer
	if !slices.ContainsFunc(o.Mimes, func(m string) bool { return !textAliases[m] }) {
		t.Fatalf("no mark in %v", o.Mimes)
	}
	if got := normalTypes(o.Mimes); !slices.Equal(got, []string{MimeText}) {
		t.Errorf("types %v", got)
	}
}

// If the offer of a copy comes late, the copy counts again when it does.
func TestWaylandLateOffer(t *testing.T) {
	var k wlCopies[*wayland.DataSource]
	f := newWlSelFake(t)
	b := f.a.be.(*wlBackend)
	src, err := b.dataMgr.CreateDataSource()
	if err != nil {
		t.Fatal(err)
	}
	k.add(src)
	k.asked = true
	cur := src
	if k.check(&cur, []string{MimeText}); cur != nil {
		t.Error("still ours with another client's offer")
	}
	if k.check(&cur, []string{MimeText, k.live[0].mark}); cur != src {
		t.Error("not ours with our offer")
	}
}

// Text that is not UTF-8 is made so.
func TestWaylandTextEncodings(t *testing.T) {
	f := newWlSelFake(t)
	for _, tc := range []struct{ mime, sent, want string }{
		{"STRING", "caf\xe9", "café"},
		{MimeText, "caf\xe9 ok", "caf\uFFFD ok"},
		{MimeText, "café", "café"},
	} {
		f.other(false, tc.mime, tc.sent)
		wantClip(t, "clipboard "+tc.mime, f.a.Clipboard, tc.want)
		f.other(true, tc.mime, tc.sent)
		wantClip(t, "primary "+tc.mime, f.a.PrimarySelection, tc.want)
	}
}

// RequestClipboard gives UTF-8 too, and reads the selection after a
// refused copy (#439).
func TestWaylandRequestAfterRefusal(t *testing.T) {
	f := newWlSelFake(t)
	w := f.a.be.(*wlBackend).kbFocus.w
	for _, primary := range []bool{false, true} {
		f.setRefuse(true)
		f.a.SetClipboard("mine")
		f.a.SetPrimarySelection("mine")
		f.settle()
		for _, tc := range []struct{ mime, sent, want string }{
			{"STRING", "caf\xe9", "café"},
			{MimeText, "caf\xe9 ok", "caf\uFFFD ok"},
		} {
			f.other(primary, tc.mime, tc.sent)
			w.RequestClipboard(ClipboardRequest{Primary: primary})
			var got *ClipboardEvent
			for end := time.Now().Add(5 * time.Second); got == nil && time.Now().Before(end); {
				for e := range f.a.PollTimeout(10 * time.Millisecond) {
					if ce, ok := e.(ClipboardEvent); ok {
						got = &ce
					}
				}
			}
			if got == nil || got.Err != nil || string(got.Data) != tc.want {
				t.Errorf("primary %v, %s: %+v, want %q", primary, tc.mime, got, tc.want)
			}
		}
	}
}
