//go:build windows

package window

import (
	"os"
	"runtime"
	"syscall"
	"testing"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// TestWinKeyLayout reads keys on the German and French layouts, which it
// loads for as long as it runs (#277).
func TestWinKeyLayout(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to load keyboard layouts")
	}
	user32 := syscall.NewLazyDLL("user32.dll")
	load := func(id string) uintptr {
		name, _ := syscall.UTF16PtrFromString(id)
		var before [64]uintptr
		n, _, _ := user32.NewProc("GetKeyboardLayoutList").Call(uintptr(len(before)), uintptr(unsafe.Pointer(&before[0])))
		const noTellShell = 0x80
		h, _, _ := user32.NewProc("LoadKeyboardLayoutW").Call(uintptr(unsafe.Pointer(name)), noTellShell)
		for _, b := range before[:min(int(n), len(before))] {
			if b == h {
				return h // the user's own: keep it
			}
		}
		if h != 0 {
			t.Cleanup(func() { user32.NewProc("UnloadKeyboardLayout").Call(h) })
		}
		return h
	}
	const altgr = ModCtrl | ModAlt
	for _, l := range []struct {
		id   string
		keys []struct {
			vk, code uint32
			key      Key
			held     Mods
			want     KeyLayout
		}
	}{
		{"00000407", []struct {
			vk, code uint32
			key      Key
			held     Mods
			want     KeyLayout
		}{
			{0xBA, 0x1A, KeyUnknown, ModCtrl, KeyLayout{KeyLeftBracket, 'ü', 'Ü', 'ü', 0}},
			{'7', 0x08, Key7, ModCtrl | ModShift, KeyLayout{Key7, '7', '/', '/', ModShift}},
			{'Q', 0x10, KeyQ, altgr, KeyLayout{KeyQ, 'q', 'Q', '@', altgr}},
			{'A', 0x1E, KeyA, altgr, KeyLayout{KeyA, 'a', 'A', 'a', 0}},
			{0xDD, 0x0D, KeyUnknown, 0, KeyLayout{Position: KeyEqual}}, // the dead acute
			{'E', 0x12, KeyE, ModCapsLock, KeyLayout{KeyE, 'e', 'E', 'E', ModCapsLock}},
			{win32.VK_DECIMAL, 0x53, KeyKPDecimal, ModNumLock, KeyLayout{KeyKPDecimal, ',', 0, ',', ModNumLock}},
			{win32.VK_HOME, 0x47, KeyKP7, ModNumLock | ModShift, KeyLayout{KeyKP7, '7', 0, 0, ModShift}},
			{win32.VK_HOME, 0x147, KeyHome, ModShift, KeyLayout{Position: KeyHome}},
			{win32.VK_RETURN, 0x1C, KeyEnter, 0, KeyLayout{Position: KeyEnter}},
		}},
		{"0000040C", []struct {
			vk, code uint32
			key      Key
			held     Mods
			want     KeyLayout
		}{
			{'0', 0x0B, Key0, ModAlt, KeyLayout{Key0, 'à', '0', 'à', 0}},
			{'7', 0x08, Key7, ModAlt | ModShift, KeyLayout{Key7, 'è', '7', '7', ModShift}},
			{'2', 0x03, Key2, altgr, KeyLayout{Key2, 'é', '2', 0, altgr}}, // the dead tilde
		}},
	} {
		hkl := load(l.id)
		if hkl == 0 {
			t.Errorf("layout %s: not loaded", l.id)
			continue
		}
		if l.id == "00000407" {
			// The + key has a virtual key of its own, and types "+" (#496).
			runtime.LockOSThread()
			activate := user32.NewProc("ActivateKeyboardLayout")
			was, _, _ := activate.Call(hkl, 0)
			got := winKey(0xBB, 0x1B, false)
			activate.Call(was, 0)
			runtime.UnlockOSThread()
			if got != KeyEqual {
				t.Errorf("layout %s: the + key is %v, want %v", l.id, got, KeyEqual)
			}
		}
		for _, c := range l.keys {
			if got := winLayout(hkl, c.vk, c.code, c.key, c.held); got != c.want {
				t.Errorf("layout %s, key %#x, %v: %+v, want %+v", l.id, c.vk, c.held, got, c.want)
			}
		}
	}
}
