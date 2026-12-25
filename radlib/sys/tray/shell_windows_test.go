//go:build windows

package tray

import (
	"context"
	"errors"
	"image"
	"image/color"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// TestWindowsTray puts a real icon in the notification area for a moment
// and takes it away again. It skips with -short and without a taskbar.
func TestWindowsTray(t *testing.T) {
	if testing.Short() {
		t.Skip("shows a real tray icon")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for i := range img.Pix {
		img.Pix[i] = 0xFF
	}
	img.SetNRGBA(4, 4, color.NRGBA{255, 0, 0, 255})
	tr, err := New(ctx, &Options{Title: "radlib test", Image: img, Menu: []*MenuItem{{Label: "_Test"}}})
	if errors.Is(err, ErrUnavailable) {
		t.Skip("no taskbar")
	}
	if err != nil {
		t.Fatal(err)
	}
	tr.SetTooltip("radlib tray test")
	tr.SetStatus(NeedsAttention)
	tr.SetMenu([]*MenuItem{{Label: "Other", Check: Checkbox}})
	tr.SetIcon("")
	tr.SetStatus(Passive)
	done := make(chan struct{})
	go func() { tr.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Close hangs")
	}
	tr.SetTooltip("after close") // dropped, no panic
	if err := tr.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestWindowsTrayWaitForHost adds a real icon, waiting for a taskbar if
// there is none yet.
func TestWindowsTrayWaitForHost(t *testing.T) {
	if testing.Short() {
		t.Skip("shows a real tray icon")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	tr, err := New(ctx, &Options{Title: "radlib test", WaitForHost: true})
	if err != nil {
		if !errors.Is(err, ErrUnavailable) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		t.Skip("no taskbar")
	}
	if err := tr.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestMenuItemInfoSize(t *testing.T) {
	want := uintptr(48)
	if unsafe.Sizeof(uintptr(0)) == 8 {
		want = 80
	}
	if got := unsafe.Sizeof(menuItemInfo{}); got != want {
		t.Errorf("MENUITEMINFOW is %d bytes, want %d", got, want)
	}
}

// refresh changes a real menu where it is, read back with the system's
// own calls. It needs no popup.
func TestSetWinMenu(t *testing.T) {
	getInfo := menuUser32.Proc("GetMenuItemInfoW")
	getState := menuUser32.Proc("GetMenuState")

	before := []shellEntry{
		{id: 1, label: "one"},
		{flags: win32.MF_SEPARATOR},
		{id: 2, label: "two", flags: win32.MF_GRAYED | win32.MF_CHECKED},
		{label: "sub", flags: win32.MF_POPUP, sub: []shellEntry{{id: 3, label: "deep"}, {id: 4, label: "radio", radio: true}}},
	}
	after := []shellEntry{
		{id: 11, label: "a longer &one", flags: win32.MF_GRAYED | win32.MF_CHECKED},
		{flags: win32.MF_SEPARATOR},
		{id: 12, label: "2", radio: true},
		{label: "submenu", flags: win32.MF_POPUP | win32.MF_GRAYED, sub: []shellEntry{{id: 13, label: "deeper", flags: win32.MF_CHECKED}, {id: 14, label: "no radio"}}},
	}
	m, err := buildWinMenu(before)
	if err != nil {
		t.Fatal(err)
	}
	defer win32.DestroyMenu(m)
	setWinMenu(m, after)

	var check func(m win32.HMENU, entries []shellEntry)
	check = func(m win32.HMENU, entries []shellEntry) {
		for i, e := range entries {
			if e.flags&win32.MF_SEPARATOR != 0 {
				continue
			}
			var buf [64]uint16
			info := menuItemInfo{mask: miimFType | miimString | miimID, typeData: &buf[0], cch: uint32(len(buf))}
			info.size = uint32(unsafe.Sizeof(info))
			if ok, _, err := getInfo.Call(uintptr(m), uintptr(i), 1, uintptr(unsafe.Pointer(&info))); ok == 0 {
				t.Fatal("GetMenuItemInfo:", err)
			}
			if got := syscall.UTF16ToString(buf[:]); got != e.label {
				t.Errorf("label %q, want %q", got, e.label)
			}
			if e.flags&win32.MF_POPUP == 0 && info.id != e.id {
				t.Errorf("%q: ID %d, want %d", e.label, info.id, e.id)
			}
			if radio := info.ftype&mftRadioCheck != 0; radio != e.radio {
				t.Errorf("%q: radio %v, want %v", e.label, radio, e.radio)
			}
			// For a submenu the high byte is its number of items.
			state, _, _ := getState.Call(uintptr(m), uintptr(i), uintptr(win32.MF_BYPOSITION))
			if got, want := uint32(state)&win32.MF_GRAYED, e.flags&win32.MF_GRAYED; got != want {
				t.Errorf("%q: grayed %#x, want %#x", e.label, got, want)
			}
			if got, want := uint32(state)&win32.MF_CHECKED != 0, e.radio || e.flags&win32.MF_CHECKED != 0; got != want {
				t.Errorf("%q: checked %v, want %v", e.label, got, want)
			}
			if e.flags&win32.MF_POPUP != 0 {
				sub, _, _ := procGetSubMenu.Call(uintptr(m), uintptr(i))
				if sub == 0 {
					t.Fatalf("%q lost its submenu", e.label)
				}
				check(win32.HMENU(sub), e.sub)
			}
		}
	}
	check(m, after)
}
