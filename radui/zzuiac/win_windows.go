//go:build windows && (amd64 || arm64)

// Win32 helpers, from the Narrator driver zzsrrun. Not for committing.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

var (
	user32          = syscall.NewLazyDLL("user32.dll")
	enumWindows     = user32.NewProc("EnumWindows")
	windowProcessID = user32.NewProc("GetWindowThreadProcessId")
	isWindowVisible = user32.NewProc("IsWindowVisible")
	setForeground   = user32.NewProc("SetForegroundWindow")
	getForeground   = user32.NewProc("GetForegroundWindow")
	sendInput       = user32.NewProc("SendInput")
	mapVirtualKey   = user32.NewProc("MapVirtualKeyW")
	postMessage     = user32.NewProc("PostMessageW")
	findPID         uint32
	found           uintptr
	enumCallback    = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		var pid uint32
		windowProcessID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		if v, _, _ := isWindowVisible.Call(hwnd); pid == findPID && v != 0 {
			found = hwnd
			return 0
		}
		return 1
	})
)

// window waits for the visible window of process pid.
func window(pid int) uintptr {
	findPID, found = uint32(pid), 0
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		enumWindows.Call(enumCallback, 0)
		if found != 0 {
			return found
		}
	}
	return 0
}

// input is INPUT holding a KEYBDINPUT, sized as the 64-bit union.
type input struct {
	typ uint32
	ki  struct {
		vk, scan    uint16
		flags, time uint32
		extra       uintptr
	}
	_ [8]byte
}

const (
	inputKeyboard = 1
	keyExtended   = 0x1
	keyUp         = 0x2
	wmClose       = 0x10
)

type key struct {
	name  string
	vk    uint16
	flags uint32
}

func press(k key) error {
	scan, _, _ := mapVirtualKey.Call(uintptr(k.vk), 0)
	for _, up := range []uint32{0, keyUp} {
		in := input{typ: inputKeyboard}
		in.ki.vk, in.ki.scan, in.ki.flags = k.vk, uint16(scan), k.flags|up
		if n, _, err := sendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in)); n != 1 {
			return fmt.Errorf("SendInput %s: %w", k.name, err)
		}
		time.Sleep(40 * time.Millisecond)
	}
	return nil
}

// What Narrator said last: Narrator key + Ctrl + X copies it to the
// clipboard. No speech recap window is needed.
var (
	kernel32     = syscall.NewLazyDLL("kernel32.dll")
	openClip     = user32.NewProc("OpenClipboard")
	closeClip    = user32.NewProc("CloseClipboard")
	emptyClip    = user32.NewProc("EmptyClipboard")
	getClip      = user32.NewProc("GetClipboardData")
	setClip      = user32.NewProc("SetClipboardData")
	globalAlloc  = kernel32.NewProc("GlobalAlloc")
	globalLock   = kernel32.NewProc("GlobalLock")
	globalUnlock = kernel32.NewProc("GlobalUnlock")
)

const (
	cfUnicodeText = 13
	gmemMoveable  = 2
	notCopied     = "(not copied)"
)

func withClipboard(f func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for i := 0; i < 50; i++ {
		if r, _, _ := openClip.Call(0); r != 0 {
			f()
			closeClip.Call()
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func clipboard() (s string) {
	withClipboard(func() {
		h, _, _ := getClip.Call(cfUnicodeText)
		if h == 0 {
			return
		}
		p, _, _ := globalLock.Call(h)
		if p == 0 {
			return
		}
		defer globalUnlock.Call(h)
		var u []uint16
		for ; *(*uint16)(unsafe.Pointer(p)) != 0; p += 2 {
			u = append(u, *(*uint16)(unsafe.Pointer(p)))
		}
		s = string(utf16.Decode(u))
	})
	return s
}

func setClipboard(s string) {
	u := append(utf16.Encode([]rune(s)), 0)
	withClipboard(func() {
		emptyClip.Call()
		h, _, _ := globalAlloc.Call(gmemMoveable, uintptr(2*len(u)))
		if h == 0 {
			return
		}
		p, _, _ := globalLock.Call(h)
		if p == 0 {
			return
		}
		copy(unsafe.Slice((*uint16)(unsafe.Pointer(p)), len(u)), u)
		globalUnlock.Call(h)
		setClip.Call(cfUnicodeText, h)
	})
}

func send(vk uint16, flags uint32) {
	scan, _, _ := mapVirtualKey.Call(uintptr(vk), 0)
	in := input{typ: inputKeyboard}
	in.ki.vk, in.ki.scan, in.ki.flags = vk, uint16(scan), flags
	sendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	time.Sleep(20 * time.Millisecond)
}

// said is Narrator's last phrase, or notCopied.
func said() string {
	setClipboard(notCopied)
	const insert, control = 0x2D, 0x11
	send(insert, keyExtended)
	send(control, 0)
	send('X', 0)
	send('X', keyUp)
	send(control, keyUp)
	send(insert, keyExtended|keyUp)
	time.Sleep(200 * time.Millisecond)
	return strings.Join(strings.Fields(clipboard()), " ")
}

var showWindow = user32.NewProc("ShowWindow")

const (
	vkControl = 0x11
	vkMenu    = 0x12
	vkShift   = 0x10
	vkReturn  = 0x0D
	vkLWin    = 0x5B
	swRestore = 9
)

// chord presses keys in order and releases them in reverse.
func chord(ks ...key) {
	for _, k := range ks {
		send(k.vk, k.flags)
	}
	for i := len(ks) - 1; i >= 0; i-- {
		send(ks[i].vk, ks[i].flags|keyUp)
	}
}

func minimizeAll() {
	chord(key{vk: vkLWin, flags: keyExtended}, key{vk: 'M'})
	time.Sleep(time.Second)
}

func restoreAll() {
	chord(key{vk: vkLWin, flags: keyExtended}, key{vk: vkShift}, key{vk: 'M'})
}

func toggleNarrator() {
	chord(key{vk: vkControl}, key{vk: vkLWin, flags: keyExtended}, key{vk: vkReturn})
}

func narratorRunning() bool {
	out, err := exec.Command("tasklist", "/FI", "IMAGENAME eq Narrator.exe", "/NH").Output()
	return err == nil && strings.Contains(strings.ToLower(string(out)), "narrator.exe")
}

func isFront(hwnd uintptr) bool {
	f, _, _ := getForeground.Call()
	return f == hwnd
}

// front brings hwnd to the front and reports whether it got there.
func front(hwnd uintptr) bool {
	for i := range 10 {
		if i > 0 {
			// A key press of our own lets SetForegroundWindow take the front.
			chord(key{vk: vkMenu})
		}
		showWindow.Call(hwnd, swRestore)
		setForeground.Call(hwnd)
		time.Sleep(300 * time.Millisecond)
		if isFront(hwnd) {
			return true
		}
	}
	return false
}

// start starts the window in a mode; stop closes it.
func start(exe, mode string) (hwnd uintptr, stop func(), err error) {
	cmd := exec.Command(exe, "-mode", mode)
	if mode == "edge" {
		dir, _ := os.MkdirTemp("", "edge")
		page, _ := filepath.Abs("pictures.html")
		cmd = exec.Command(`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
			"--user-data-dir="+dir, "--no-first-run", "--no-default-browser-check",
			"--app=file:///"+filepath.ToSlash(page))
	}
	if mode == "quiet" {
		cmd = exec.Command("pwsh", "-NoProfile", "-STA", "-File", exe)
		cmd.Env = append(os.Environ(), "CONTROL_QUIET=1")
	}
	if mode == "control" {
		cmd = exec.Command("pwsh", "-NoProfile", "-STA", "-File", exe)
	}
	if err := cmd.Start(); err != nil {
		return 0, nil, err
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	hwnd = window(cmd.Process.Pid)
	stop = func() {
		if hwnd != 0 {
			postMessage.Call(hwnd, wmClose, 0, 0)
		}
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			cmd.Process.Kill()
			<-done
		}
	}
	if hwnd == 0 {
		stop()
		return 0, nil, fmt.Errorf("no window")
	}
	return hwnd, stop, nil
}
