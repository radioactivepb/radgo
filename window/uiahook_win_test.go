package window

import (
	"testing"

	"git.radon.win/radon/radui-go/v2/internal/winhook"
)

func TestUIAHook(t *testing.T) {
	if r, ok := uiaHook(1, winhook.WM_GETOBJECT, 0, 0); r != 0 || ok {
		t.Fatalf("no hook: uiaHook = %d, %v; want 0, false", r, ok)
	}
	var seen []uint32
	remove := winhook.Set(func(hwnd uintptr, msg uint32, wp, lp uintptr) (uintptr, bool) {
		if hwnd != 9 || wp != 2 || lp != 3 {
			t.Errorf("hook got hwnd %d wp %d lp %d; want 9, 2, 3", hwnd, wp, lp)
		}
		seen = append(seen, msg)
		return 77, true
	})
	defer remove()

	if r, ok := uiaHook(9, winhook.WM_GETOBJECT, 2, 3); r != 77 || !ok {
		t.Fatalf("WM_GETOBJECT: uiaHook = %d, %v; want 77, true", r, ok)
	}
	// WM_DESTROY goes to the hook, but the window procedure always
	// handles it itself, whatever the hook answers.
	if r, ok := uiaHook(9, winhook.WM_DESTROY, 2, 3); r != 0 || ok {
		t.Fatalf("WM_DESTROY: uiaHook = %d, %v; want 0, false", r, ok)
	}
	// Other messages never reach the hook.
	const wmPaint = 0x000F
	if _, ok := uiaHook(9, wmPaint, 2, 3); ok {
		t.Fatal("WM_PAINT reported handled")
	}
	want := []uint32{winhook.WM_GETOBJECT, winhook.WM_DESTROY}
	if len(seen) != len(want) || seen[0] != want[0] || seen[1] != want[1] {
		t.Fatalf("hook saw %#x; want %#x", seen, want)
	}
}
