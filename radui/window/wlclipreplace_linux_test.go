//go:build linux

package window

import (
	"fmt"
	"slices"
	"sync"
	"testing"
)

// A second copy sets the new source before the old one is destroyed, so
// that there is a selection all the time (#284); the old source is
// destroyed once the compositor cancels it.
func TestWaylandCopyAgainKeepsSelection(t *testing.T) {
	t.Setenv("RADUI_BACKEND", "wayland")
	var mu sync.Mutex
	var log []string
	add := func(s string) { mu.Lock(); log = append(log, s); mu.Unlock() }
	fake := newWlFake(t, wlFakeOptions{
		Globals: []wlFakeGlobal{{"wl_seat", 9}, {"wl_data_device_manager", 3}, {"zwp_primary_selection_device_manager_v1", 1}},
		Hook: func(s *wlFake, iface string, id uint32, op uint16, a []byte) bool {
			switch iface {
			case "wl_data_device_manager", "zwp_primary_selection_device_manager_v1":
				if op == 0 {
					s.bind(wle.Uint32(a), "source")
				} else if iface == "wl_data_device_manager" {
					s.bind(wle.Uint32(a), "wl_data_device")
				} else {
					s.bind(wle.Uint32(a), "primary_device")
				}
			case "source":
				if op == 1 {
					add(fmt.Sprint("destroy ", id))
				}
			case "wl_data_device":
				if op == 1 {
					add(fmt.Sprint("set ", wle.Uint32(a)))
				}
			case "primary_device":
				if op == 0 {
					add(fmt.Sprint("set ", wle.Uint32(a)))
				}
			default:
				return false
			}
			return true
		},
	})
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	if _, err := a.NewWindow(Options{}); err != nil {
		t.Fatal(err)
	}
	c := &a.be.(*wlBackend).clip
	entries := func(n int) func() bool {
		return func() bool { mu.Lock(); defer mu.Unlock(); return len(log) >= n }
	}
	for _, tc := range []struct {
		name     string
		set      func(s string)
		id       func() uint32
		cancelOp uint16
	}{
		{"text", a.SetClipboard, func() uint32 { return c.src.ID() }, 2},
		{"data", func(s string) {
			a.SetClipboardData(map[string][]byte{MimeText: []byte(s), MimeHTML: []byte(s)})
		}, func() uint32 { return c.src.ID() }, 2},
		{"primary", a.SetPrimarySelection, func() uint32 { return c.psrc.ID() }, 1},
	} {
		mu.Lock()
		log = nil
		mu.Unlock()
		tc.set("one")
		first := tc.id()
		tc.set("two")
		second := tc.id()
		wlPump(t, a, tc.name+": two copies", entries(2))
		fake.send(first, tc.cancelOp)
		wlPump(t, a, tc.name+": the old source goes", entries(3))
		want := []string{fmt.Sprint("set ", first), fmt.Sprint("set ", second), fmt.Sprint("destroy ", first)}
		mu.Lock()
		if !slices.Equal(log, want) {
			t.Errorf("%s: %v, want %v", tc.name, log, want)
		}
		mu.Unlock()
		if tc.id() != second {
			t.Errorf("%s: the new source was forgotten", tc.name)
		}
		// The next kind of copy starts without a source of this one.
		if tc.cancelOp == 2 {
			fake.send(second, 2)
			wlPump(t, a, tc.name+": cancelled", entries(4))
		}
	}
}
